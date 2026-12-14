// Package state persists dispatch records and the lifecycle event log.
//
// Layout under ~/.local/state/claude-dispatcher/ (override with
// CLAUDE_DISPATCHER_STATE):
//
//	dispatches/<id>.json   one record per dispatch, atomically replaced
//	events.jsonl           append-only lifecycle event log
//
// The cockpit is a stateless viewer over this directory; the hook subcommand
// is its writer. tmux, not the cockpit, owns the session processes.
package state

import (
	"bufio"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

type Status string

const (
	StatusLaunching  Status = "launching"
	StatusWorking    Status = "working"
	StatusNeedsInput Status = "needs-input" // turn complete, waiting on the human
	StatusBlocked    Status = "blocked"     // waiting on a menu: a permission approval, or a question
	StatusDone       Status = "done"        // shipped ("done means live")
	StatusExited     Status = "exited"
)

// ReasonQuestion is the StatusReason behind a record blocked on a question
// menu, as against a permission prompt. Both are blocked, so the status alone
// cannot tell them apart and the reason is what does — which makes this string
// an interface between two packages rather than a sentence: hookcmd writes it
// and the cockpit's cqKind matches it. A drifting letter would not fail, it
// would quietly file every question under "approve a permission", so neither
// side spells it out.
const ReasonQuestion = "asked you a question — ⏎ to answer it in the session"

// ReasonTurnComplete leads the StatusReason of a record whose turn ended with
// something for the human. It is a lead rather than the whole reason: a turn
// that ended on a question while background work was still running carries
// both facts, and only one of them needs a human. The cockpit's cqKind matches
// this prefix to classify the ask, which is the other half of why it is named.
const ReasonTurnComplete = "turn complete — waiting on you"

// ReasonUntrustedLaunch is a launching record's reason when its worktree could
// not be marked trusted, so claude will stop on its trust prompt before it
// reads the prompt. Named for the same reason as ReasonQuestion: dispatch
// writes it and the cockpit's lead for a stalled launch matches it.
const ReasonUntrustedLaunch = "starting session · not marked trusted, so claude will ask first"

// ReasonHandedOff leads the StatusReason of a dispatcher that ended its run by
// handing its work on to another repo of its product, followed by what it was
// handed to. Named for the same reason as ReasonQuestion: dispatch writes it
// and hookcmd's guard reads it (HandedOff), so the session's own trailing
// events cannot put a finished run back on the table.
const ReasonHandedOff = "handed off to "

// Priority orders statuses by how urgently they need the human's attention.
func (s Status) Priority() int {
	switch s {
	case StatusBlocked:
		return 0
	case StatusNeedsInput:
		return 1
	case StatusLaunching:
		return 2
	case StatusWorking:
		return 3
	case StatusExited:
		return 4
	case StatusDone:
		return 5
	}
	return 6
}

type Dispatch struct {
	ID       string `json:"id"`
	Feature  string `json:"feature"`
	Slug     string `json:"slug"`
	RepoPath string `json:"repo_path"`
	RepoName string `json:"repo_name"`
	Product  string `json:"product,omitempty"`
	Branch   string `json:"branch"`
	// Root is the ref Branch was cut from, short — "origin/main". It is the
	// answer to "what is this work on top of", which nothing else on the record
	// gives: BaseSHA is the commit, and a commit does not say which branch it
	// was the tip of. Empty when the branch already existed and this dispatch
	// picked it up rather than cutting it, and on records written before a
	// dispatch recorded where it started.
	Root string `json:"root,omitempty"`
	// Branchless records that this dispatch cut no branch (dispatch.BranchNone):
	// a session over a product rather than a feature in a repo, for a
	// conversation whose answer is the conversation. It has no checkout of
	// its own: WorktreePath is a folder under the state dir holding its brief,
	// and AddDirs are the canonical checkouts of the product's repos, which
	// the session reaches through --add-dir. Branch stays "", which every
	// forge read takes as nothing to ask. RepoName is the repo the
	// conversation started on, or "" for the product as a whole; Product
	// then says which one.
	Branchless bool `json:"branchless,omitempty"`
	// AddDirs are the directories a branchless session was given beyond its
	// own (claude --add-dir). On the record because Resume has to give them
	// again — they are a property of the session, not of its transcript — and
	// because config may have moved a repo since.
	AddDirs []string `json:"add_dirs,omitempty"`
	// Checkout is the worktree a branchless dispatcher's conversation moved
	// into when it turned into work (dispatch.TakeBranch), and CheckoutCut says
	// this cockpit cut it, so kill and tidy may remove it as they would any
	// dispatch's. A branch that already had a worktree — somebody's PR branch
	// checked out beside the repo — is entered, not cut, and is never removed.
	// WorktreePath stays the conversation's own folder: the transcript is keyed
	// by where the session started, and that is where Resume reopens it.
	Checkout    string `json:"checkout,omitempty"`
	CheckoutCut bool   `json:"checkout_cut,omitempty"`
	// DispatchedBy is the record id of the dispatcher that sent this one — a
	// conversation turned orchestrator, sending out dispatchers with
	// `claude-dispatcher dispatch`. Empty for everything a human dispatched.
	DispatchedBy string `json:"dispatched_by,omitempty"`
	// WorktreePath is the dispatch's own checkout of Branch (a git worktree
	// under WorktreesDir); the claude session runs there so concurrent
	// dispatches never fight over the repo's working copy. RepoPath stays the
	// main repo — refs, PRs, and commit provenance are read from there.
	WorktreePath string `json:"worktree_path,omitempty"`
	Prompt       string `json:"prompt"`
	// Goal is the dispatch form's DONE WHEN: the condition the dispatcher was
	// told to keep working until, read back off the prompt at launch
	// (dispatch.GoalOf), "" when none was given. It was a sentence in the
	// prompt and nowhere else, so nothing could be handed it — not the triage
	// row, not the steward whose job is to push a dispatcher toward it.
	Goal string `json:"goal,omitempty"`
	// Mode is the permission mode the session was dispatched in — one of
	// dispatch.Mode's values. It is on the record because a resumed session has
	// to reopen the way it went out and the transcript does not carry it, and
	// because every screen that says a dispatcher is unattended should be
	// reading the mode it was actually launched with. Empty on records written
	// before the mode was a choice: those ran in whatever claude defaulted to,
	// which is not the same fact as "auto".
	Mode string `json:"mode,omitempty"`
	// Model is the model the session was asked to run — one of
	// dispatch.Models(): "default" for "no --model passed", or a claude alias
	// like "opus". On the record for the same reason Mode is: Resume reopens
	// the session the way it went out. Empty on records written before the
	// model was a choice — those sessions ran whatever claude defaulted to,
	// which is the same behaviour as "default" but not the same fact.
	Model string `json:"model,omitempty"`
	// FanOut records that the prompt closed with the ultracode fan-out
	// sentence (see dispatch/fanout.go): the session was invited to spread the
	// work across multiple agents where the task warranted it. The sentence
	// itself lives in Prompt; this flag is what lets screens say so without
	// grepping the prompt for a keyword.
	FanOut bool `json:"fan_out,omitempty"`
	// Account names the Claude subscription the session runs under — one of
	// the config's [accounts], or "" for the human's own Claude Code login.
	// ConfigDir is the CLAUDE_CONFIG_DIR it was launched with, kept beside the
	// name because it is the fact Resume needs: the transcript --resume reads
	// lives under that directory's projects/, and an account renamed or
	// removed from the config since must not send a resume to the wrong login
	// looking for a conversation that is not there. Both empty on the default
	// account and on records from before accounts existed — the same session.
	Account     string `json:"account,omitempty"`
	ConfigDir   string `json:"config_dir,omitempty"`
	TmuxSession string `json:"tmux_session"`
	// TmuxSocket is the supervisor server the session lives on — a repo names
	// one to keep its own toolchain (see repos.Repo.Socket). Empty is the
	// default server, which is every dispatch made before this existed.
	//
	// It is on the record rather than worked out from the repo's config at the
	// time of asking, for the reason Root and Mode are: config changes, and a
	// session looked for on the wrong server answers "no such session" with
	// complete confidence. Together with TmuxSession it is the whole address.
	TmuxSocket string `json:"tmux_socket,omitempty"`
	// EnvCommand is the command prefix the tmux client was run under, so that
	// the session sees the repo's own binaries — repos.NixDevelop for a flake
	// repo, the same naming the checkout's flake where the worktree has none
	// (repos.EnvIn), a [session_env] entry as written, empty everywhere else.
	// A `nix develop` also carries the --profile its shell is kept under as a
	// GC root (internal/gcroot), so resume and attach keep the same one.
	//
	// Recorded for the same reason: a dispatch launched before nix was on the
	// machine, resumed after it arrived, would otherwise come back in a
	// different world than it went out in — and the record is the only account
	// of which world that was.
	EnvCommand     string `json:"env_command,omitempty"`
	SessionID      string `json:"session_id,omitempty"`
	TranscriptPath string `json:"transcript_path,omitempty"`
	// BaseSHA is the branch tip at launch; commits in BaseSHA..Branch were
	// produced under this dispatch. That provenance — not commit trailers —
	// is how work is attributed to dispatchers.
	BaseSHA      string     `json:"base_sha,omitempty"`
	Commits      []string   `json:"commits,omitempty"`
	PRNumber     int        `json:"pr_number,omitempty"`
	PRState      string     `json:"pr_state,omitempty"` // OPEN, MERGED, CLOSED
	PRURL        string     `json:"pr_url,omitempty"`
	PRMergedAt   *time.Time `json:"pr_merged_at,omitempty"`
	DeployedAt   *time.Time `json:"deployed_at,omitempty"`
	Status       Status     `json:"status"`
	StatusReason string     `json:"status_reason,omitempty"`
	// WaitingOnTasks records that the last Stop event carried in-flight
	// background tasks: the session is paused, not waiting on the human, and
	// will wake itself. Guards against a later idle_prompt notification (whose
	// payload has no task info) downgrading the status to needs-input.
	WaitingOnTasks bool `json:"waiting_on_tasks,omitempty"`
	// ParkedReason and ParkedAt are the human's shelf, not the machine's truth:
	// the session asked something they cannot answer right now, and they said
	// why. Parking is an annotation rather than a Status because Status belongs
	// to the lifecycle hooks — a "parked" status would be overwritten by the
	// next event the session emitted, and guarded everywhere one is applied.
	// The cockpit sets and clears the pair together; hookcmd clears it on
	// UserPromptSubmit, because a prompt reaching the session means the
	// question it was parked on got its answer.
	ParkedReason string     `json:"parked_reason,omitempty"`
	ParkedAt     *time.Time `json:"parked_at,omitempty"`
	// Subagents is the session's fan-out as the SubagentStart/SubagentStop
	// hooks reported it: the agents the session has spun out through its Agent
	// tool, each with the type name Claude Code gave it. Like parking it is an
	// annotation, never a Status — a fleet of subagents changes nothing about
	// whether the session is working or waiting. hookcmd owns the lifecycle:
	// cleared on SessionStart, stopped entries dropped on UserPromptSubmit
	// (each turn tells its own story), and any entry still live at a Stop with
	// no background tasks is swept, because a subagent cannot outlive the turn
	// unless it is one of those tasks.
	Subagents []Subagent `json:"subagents,omitempty"`
	// Menus are the dialogs the session has on screen for the human — a
	// permission prompt or a question — and whose each one is. A record with
	// one open is blocked, whatever else the session is doing; see Menu.
	Menus []Menu `json:"menus,omitempty"`
	// AdoptedAt is when the human handed this cockpit a session it did not
	// start — an orchestrator they had been running for hours, with the
	// context that makes it worth keeping. Everything after it is ordinary:
	// the hooks report, the row waits, `r` replies, history remembers.
	//
	// Two things are NOT ordinary, and both are about the directory. An
	// adopted dispatcher runs in the human's own checkout rather than a
	// worktree we cut, so nothing may delete it — not the kill key's
	// CleanupWorktree, not the disk reclaim — and `x` releases the record
	// instead of killing a session this cockpit never started (ADR 0026).
	// WorktreePath still names the directory, because every screen that shows
	// where a dispatcher works reads it; the flag is what says we do not own
	// it.
	AdoptedAt *time.Time `json:"adopted_at,omitempty"`
	// AdoptBriefAt is when an adopted session was handed the one convention a
	// dispatched one is launched with — end your message on the question you
	// need answered, because a turn that ends is the hook that says so. Nil on
	// an adopted record still owed it, and on every record that was dispatched
	// (those carry it in the prompt). Stamped before the keys are sent, so a
	// brief is spent once however many loads race.
	AdoptBriefAt *time.Time `json:"adopt_brief_at,omitempty"`
	// Color is the prompt-bar colour the session is given with Claude Code's
	// own /color (config's [colors]), "" for none; ColorAt is when it was
	// typed in, stamped before the keys go so it is sent once. Claude Code
	// keeps the colour in the transcript, so a resumed session — and one moved
	// to another account — comes back in it without being told again.
	Color   string     `json:"color,omitempty"`
	ColorAt *time.Time `json:"color_at,omitempty"`
	// ReleasedAt is the human giving an adopted session back: the record stops
	// claiming it, so it returns to the sessions tab, and stays in history as
	// the account of the time it was managed. Only ever set on an adopted
	// record.
	ReleasedAt *time.Time `json:"released_at,omitempty"`
	// PaneShell is the interactive shell this dispatch's pane drops to when
	// claude exits, as config named it at launch — "" for the sessions that
	// work it out from their own tmux server. It is on the record for the
	// reason TmuxSocket and EnvCommand are: a resumed dispatcher comes back the
	// way it went out, not the way config has been edited since.
	PaneShell string `json:"pane_shell,omitempty"`
	// SessionStartedAt is the supervisor accepting the session: new-session
	// returned, so at that instant the session existed. It is what makes a
	// launching record's missing session evidence. Without it, a launching
	// record is in the window where its session may not exist yet, and absence
	// proves nothing; with it, the session was there and has gone before claude
	// fired a single hook, which is a launch that died — a pane whose command
	// could not run — and nothing else will ever report it. Stamped by Launch
	// and Resume after the supervisor says yes, never before, and by Adopt at
	// the adoption. It is also the record's hold on its address: a session
	// created after it has only taken the name (HoldsSessionBorn).
	SessionStartedAt *time.Time `json:"session_started_at,omitempty"`
	// StartOutput is the file holding everything the supervisor printed the
	// last time this dispatch's session would not start — a launch, a
	// relaunch or a resume (WriteOutput). The reason on the record is one line
	// of it (internal/cause) and that line is usually enough; when it is not,
	// this is the rest, and the row offers it. Set only when there was more
	// than the line; cleared when a session does start.
	StartOutput string `json:"start_output,omitempty"`
	// Failure is the API error that ended the session's last turn, as Claude
	// Code's StopFailure hook reported it. That hook fires *instead of* Stop, so
	// without it a turn killed by an overloaded API left the record saying
	// "working" over a session sitting at an idle prompt — a stall nothing on
	// the screen could tell from progress. An annotation, never a Status: the
	// status is needs-input like any other stopped turn, and this says why.
	// Cleared by the next Stop (a turn that completed) and by SessionStart.
	Failure *Failure `json:"failure,omitempty"`
	// Said is the session's last message, as the Stop (or StopFailure) hook
	// handed it over in last_assistant_message — the whole message, where the
	// transcript preview keeps only each block's first line. The difference is
	// the point: a turn ends with its headline first and its question last
	// ("PR #700 is open…" … "Want me to merge it?"), so the preview showed the
	// one line that needed no answer and cut the one that did. Cleared when the
	// next turn starts, because by then it has been answered. Capped at
	// MaxSaid, keeping the end, since the end is where the ask is.
	Said string `json:"said,omitempty"`
	// WaitingSince is when the session last stopped to wait on someone — a
	// turn ending (Stop, StopFailure) or a permission prompt — and nil while it
	// is working. It is what "handled" is measured against: a steward's note
	// written before it is about an earlier wait.
	WaitingSince *time.Time `json:"waiting_since,omitempty"`
	// StewardNote is the steward session's reading of this dispatcher's
	// current wait — "yours: the merge ships billing; CI green, no review" —
	// written with `claude-dispatcher note`. An annotation like parking, never
	// a Status. It only speaks for the wait it was written in (StewardNoteAt
	// after WaitingSince), with one exception: a later wait that closes on the
	// same question (NotedAsk) is the same wait asked again, and the note
	// carries to it. Otherwise the next wait clears it.
	StewardNote   string     `json:"steward_note,omitempty"`
	StewardNoteAt *time.Time `json:"steward_note_at,omitempty"`
	// NotedAsk is the question the note was written about, in the session's
	// own words (ask.Of of Said at the note), "" when the wait asked nothing.
	// A dispatcher watching CI ends a turn on every tick, and each one closes
	// on the same "want me to merge #743?": measured on the first steward's
	// night, 108 stops on one record and 72 notes rewritten on it, one per
	// tick, each waking the steward to say what it had said a minute before.
	NotedAsk string `json:"noted_ask,omitempty"`
	// Answer is the line last typed into the session to end this wait — by the
	// cockpit's r or the reply command, the human's or the steward's — stamped
	// at the send, under the hook lock. The hook that proves it landed
	// (UserPromptSubmit) comes a moment later, and in that moment the wait
	// still looks open: a steward polling for open waits would answer it a
	// second time. Cleared with the wait, so a reply that never took stays on
	// the row for the human to see.
	Answer     string     `json:"answer,omitempty"`
	AnsweredAt *time.Time `json:"answered_at,omitempty"`
	CreatedAt  time.Time  `json:"created_at"`
	UpdatedAt  time.Time  `json:"updated_at"`
	// FinishedAt is the instant this dispatcher's status first said it was over
	// — stamped by Stop, at the transition, and nowhere else. UpdatedAt cannot
	// answer that question: Save stamps it on every write, and a finished record
	// goes on being written for as long as it exists (the tracker catching a
	// merge, a reconcile marking a ghost exited, a PR field catching up), so a
	// dispatcher whose last act was a week ago routinely carries an UpdatedAt
	// from this morning.
	//
	// It is also what tells a dispatcher that finished under this build from one
	// that finished before it existed: only the former is held on the triage
	// table (see DismissedAt), so shipping this cannot flush a year of history
	// onto the fleet.
	FinishedAt *time.Time `json:"finished_at,omitempty"`
	// HandedOffFrom is the record id of the dispatcher that handed its work on
	// to this one — a dispatcher in another repo of the same product whose
	// work this one consumes (`claude-dispatcher handoff`, ADR 0034).
	// HandedOffTo is the other end of the same link: the dispatchers this one
	// handed its work on to, in the order it did, since one change can need
	// consuming in more than one repo. Lineage, never a status — what the
	// handoff did to the status is ReasonHandedOff's to say.
	HandedOffFrom string   `json:"handed_off_from,omitempty"`
	HandedOffTo   []string `json:"handed_off_to,omitempty"`
	// DismissedAt is the human taking a finished dispatcher off the triage
	// table. Like parking it is an annotation, never a Status: it says the
	// finish has been read, not that anything about the work changed. Until it
	// is set, a dispatcher that finished under this build keeps its row — a
	// dispatch that ends is a thing that happened, and a table that clears
	// itself is a table that never told anyone.
	DismissedAt *time.Time `json:"dismissed_at,omitempty"`
}

// Parked reports whether the human has shelved this dispatch — see ParkedReason.
func (d *Dispatch) Parked() bool { return d.ParkedAt != nil || d.ParkedReason != "" }

// Finished reports whether this dispatcher's session is over for good.
func (d *Dispatch) Finished() bool {
	return d.Status == StatusDone || d.Status == StatusExited
}

// HandedOff reports a dispatcher whose run is over because it handed its work
// on (ReasonHandedOff), and that nothing has reopened since: the status is the
// one the handoff left. Its session is usually still up — the handoff is run
// from inside it, and claude sits at its prompt afterwards — so, like a done
// record, only proof of a new turn may move it (hookcmd.reopensDone).
func (d *Dispatch) HandedOff() bool {
	return d != nil && d.Finished() && strings.HasPrefix(d.StatusReason, ReasonHandedOff)
}

// Held reports whether the triage table should still be carrying this finished
// dispatcher: it ended while this build was the one running (FinishedAt), and
// nobody has said they have seen it (DismissedAt).
func (d *Dispatch) Held() bool {
	return d.Finished() && d.FinishedAt != nil && d.DismissedAt == nil
}

// Adopted reports that this record was wrapped around a session the cockpit
// did not start, and still claims it. Every caller that deletes a directory,
// or offers to kill a session, asks this first.
func (d *Dispatch) Adopted() bool {
	return d != nil && d.AdoptedAt != nil && d.ReleasedAt == nil
}

// OwnsWorktree reports whether WorktreePath is a checkout this cockpit cut and
// may therefore remove. An adopted dispatcher's directory is the human's own,
// and was there before the record.
//
// A branchless dispatcher's folder is not a checkout at all: it holds the
// session's brief, and it is where its transcript is keyed, so a resume needs
// it back. Nothing that removes a worktree has anything to do there.
func (d *Dispatch) OwnsWorktree() bool {
	return d != nil && d.WorktreePath != "" && d.AdoptedAt == nil && !d.Branchless
}

// RemovableCheckout is the checkout kill and tidy may remove for this record,
// or "": a dispatch's own worktree, or the one a branchless conversation cut
// when it turned into work. Never a folder that is not a checkout, and never
// one somebody else made.
func (d *Dispatch) RemovableCheckout() string {
	switch {
	case d == nil:
		return ""
	case d.Branchless && d.CheckoutCut:
		return d.Checkout
	case d.OwnsWorktree():
		return d.WorktreePath
	}
	return ""
}

// WholeProduct reports a branchless dispatcher about its product as a whole,
// rather than one that started on a repo in it.
func (d *Dispatch) WholeProduct() bool { return d != nil && d.Branchless && d.RepoName == "" }

// Conversation reports a dispatcher that started with no branch and is still
// only talking: it has not taken one (dispatch.TakeBranch). Once it has, it is
// branch work like any other — tracked by its branch, shipped by its PR.
func (d *Dispatch) Conversation() bool { return d != nil && d.Branchless && d.Branch == "" }

// HoldsSessionBorn reports whether a session found at this record's address
// (TmuxSocket, TmuxSession), created at born, is the session the record took
// hold of — or a younger one that has the name now.
//
// An address is a slot, not a session. The name is free the moment its session
// ends, and a per-project wrapper names every session it makes after the repo
// and the branch, so `player-app__main` today is not the `player-app__main` a
// record adopted two days ago. Reported as a session started that afternoon
// missing from the sessions tab: a record adopted on another day, finished and
// dismissed since, still claimed the name, and so the session under it.
//
// SessionStartedAt is the moment the record took hold: stamped after the
// supervisor accepted the session at launch and at resume, and at adoption of a
// session that already existed. Any session that is the record's was therefore
// created no later than it. tmux keeps whole seconds, which rounds a creation
// down and so never makes the record's own session look younger. A record with
// no stamp, or a backend that cannot say when a session was made, keeps the
// claim it always had on the name alone.
func (d *Dispatch) HoldsSessionBorn(born time.Time) bool {
	return d != nil && (born.IsZero() || d.SessionStartedAt == nil || !born.After(*d.SessionStartedAt))
}

// Release gives an adopted session back: the record stops claiming it, so the
// sessions tab lists it again, and it is finished and read, so it goes to
// history rather than sitting on the triage table asking to be dismissed.
func (d *Dispatch) Release(now time.Time) {
	d.ReleasedAt = &now
	// The join key goes with it. The session keeps running and keeps firing
	// hooks, and a record still answering to its id would be dragged back to
	// "working" by the next turn of a session it no longer claims. The
	// transcript path stays: history reads it, and it is a fact about what
	// happened rather than a claim on what is happening.
	d.SessionID = ""
	d.Stop(StatusExited, "released — its session is yours again", now)
	d.Dismiss(now)
}

// Stop moves a dispatcher into a finished status and stamps when it got there.
//
// Every place that ends a dispatch goes through here — the SessionEnd hook, the
// ghost sweep, the cockpit's kill and its two ship keys, the tracker's deploy
// flip — because FinishedAt has to mean "the moment it stopped" and only the
// transition knows that. A record already finished keeps the stamp it has: the
// tracker re-writing a merged PR's fields months later is not a second ending.
func (d *Dispatch) Stop(status Status, reason string, now time.Time) {
	was := d.Finished()
	d.Status, d.StatusReason = status, reason
	if !was && d.Finished() && d.FinishedAt == nil {
		d.FinishedAt = &now
	}
}

// Dismiss takes a finished dispatcher off the triage table.
func (d *Dispatch) Dismiss(now time.Time) { d.DismissedAt = &now }

// Subagent is one agent the session fanned out, as the hooks named it. The
// hooks are the source, not the transcript: transcript JSONL is best-effort
// preview only, and a count read from an internal format would be a guess
// wearing a number.
type Subagent struct {
	ID   string `json:"id"`
	Type string `json:"type,omitempty"` // e.g. "Explore", "general-purpose"
	// StartedAt/StoppedAt are stamped at hook receipt. A nil StoppedAt is a
	// subagent still running.
	StartedAt time.Time  `json:"started_at"`
	StoppedAt *time.Time `json:"stopped_at,omitempty"`
}

// Waiting reports whether the session has stopped for someone: its turn ended
// on the human, or it is on a permission prompt.
func (d *Dispatch) Waiting() bool {
	return d.Status == StatusNeedsInput || d.Status == StatusBlocked
}

// Note is the steward's note on the current wait, or "" when there is none or
// it was written about an earlier one.
func (d *Dispatch) Note() string {
	if d.StewardNote == "" || d.StewardNoteAt == nil || !d.Waiting() {
		return ""
	}
	if d.WaitingSince != nil && d.StewardNoteAt.Before(*d.WaitingSince) {
		return ""
	}
	return d.StewardNote
}

// Answered is the line typed into the current wait, or "".
func (d *Dispatch) Answered() string {
	if d.Answer == "" || d.AnsweredAt == nil || !d.Waiting() {
		return ""
	}
	if d.WaitingSince != nil && d.AnsweredAt.Before(*d.WaitingSince) {
		return ""
	}
	return d.Answer
}

// Handled reports whether the current wait has been acted on — answered, or
// read by the steward and left for the human with a note.
func (d *Dispatch) Handled() bool { return d.Note() != "" || d.Answered() != "" }

// MaxSaid bounds Dispatch.Said. The record is rewritten on every hook event.
const MaxSaid = 4000

// SetSaid records a turn's last message, keeping the end when it is too long.
func (d *Dispatch) SetSaid(msg string) {
	msg = strings.TrimSpace(msg)
	if r := []rune(msg); len(r) > MaxSaid {
		msg = "…" + string(r[len(r)-MaxSaid:])
	}
	d.Said = msg
}

// Failure is one API error that ended a turn, in Claude Code's own words.
type Failure struct {
	// Error is StopFailure's category, verbatim: "overloaded", "server_error",
	// "rate_limit", "authentication_failed", "max_output_tokens", "unknown"…
	Error string `json:"error"`
	// Detail is the hook's error_details, verbatim, when it sent any.
	Detail string    `json:"detail,omitempty"`
	At     time.Time `json:"at"`
	// Retries is how many times the cockpit has typed "continue" at the
	// session since its last completed turn. It survives the UserPromptSubmit
	// its own retry causes — the hook cannot tell that prompt from the human's —
	// and is only reset by a Stop, which is the one proof the retries worked.
	Retries   int        `json:"retries,omitempty"`
	RetriedAt *time.Time `json:"retried_at,omitempty"`
}

// Transient reports whether the error is one that "continue" can get past:
// the API was briefly unavailable, or the reply ran out of room. It is what
// the human typed after 20 of the 24 API errors in the transcripts measured
// for ADR 0018. Everything else — a usage limit, a credential, a billing
// problem, a bad model name — is a fact the human has to act on, and typing
// at it again only buries it.
func (f *Failure) Transient() bool {
	if f == nil {
		return false
	}
	switch f.Error {
	case "overloaded", "server_error", "unknown", "max_output_tokens":
		return true
	}
	return false
}

// maxSubagents bounds the annotation. The record is rewritten on every hook
// event and a runaway loop can spawn agents by the hundred; past the cap the
// oldest stopped entry makes room, so the live picture stays exact and only
// deep history is shed. The done count then reads low, which the cap accepts:
// a bounded record that undercounts a marathon beats an unbounded one.
const maxSubagents = 256

// SubagentStarted records a subagent spinning up. A restarted id is reset
// rather than duplicated. It reports whether anything changed.
func (d *Dispatch) SubagentStarted(id, typ string, at time.Time) bool {
	if id == "" {
		return false // cannot track what nothing names
	}
	for i := range d.Subagents {
		if d.Subagents[i].ID == id {
			d.Subagents[i] = Subagent{ID: id, Type: typ, StartedAt: at}
			return true
		}
	}
	if len(d.Subagents) >= maxSubagents && !d.shedStoppedSubagent() {
		return false // cap reached and everything is live; drop the event
	}
	d.Subagents = append(d.Subagents, Subagent{ID: id, Type: typ, StartedAt: at})
	return true
}

// SubagentStopped records a subagent finishing. A stop whose start was never
// seen (the hook landed mid-turn) still appends, already stopped, so the done
// count stays honest. It reports whether anything changed.
func (d *Dispatch) SubagentStopped(id, typ string, at time.Time) bool {
	if id == "" {
		return false
	}
	for i := range d.Subagents {
		if d.Subagents[i].ID == id {
			if d.Subagents[i].StoppedAt != nil {
				return false
			}
			d.Subagents[i].StoppedAt = &at
			return true
		}
	}
	if len(d.Subagents) >= maxSubagents && !d.shedStoppedSubagent() {
		return false
	}
	d.Subagents = append(d.Subagents, Subagent{ID: id, Type: typ, StartedAt: at, StoppedAt: &at})
	return true
}

// SweepSubagents marks every still-live subagent stopped. hookcmd calls it on
// a Stop with no background tasks: the turn is over and nothing is in flight,
// so an entry still claiming to run is a stop event that never arrived.
func (d *Dispatch) SweepSubagents(at time.Time) bool {
	changed := false
	for i := range d.Subagents {
		if d.Subagents[i].StoppedAt == nil {
			t := at
			d.Subagents[i].StoppedAt = &t
			changed = true
		}
	}
	return changed
}

// DropStoppedSubagents clears the finished entries; live ones (background
// agents crossing the turn boundary) stay. hookcmd calls it on
// UserPromptSubmit so each turn reports its own fan-out.
func (d *Dispatch) DropStoppedSubagents() bool {
	kept := d.Subagents[:0]
	for _, a := range d.Subagents {
		if a.StoppedAt == nil {
			kept = append(kept, a)
		}
	}
	changed := len(kept) != len(d.Subagents)
	d.Subagents = kept
	if len(d.Subagents) == 0 {
		d.Subagents = nil
	}
	return changed
}

// shedStoppedSubagent drops the oldest stopped entry to make room at the cap.
func (d *Dispatch) shedStoppedSubagent() bool {
	for i := range d.Subagents {
		if d.Subagents[i].StoppedAt != nil {
			d.Subagents = append(d.Subagents[:i], d.Subagents[i+1:]...)
			return true
		}
	}
	return false
}

// SubagentsLive counts the fan-out still running.
func (d *Dispatch) SubagentsLive() int {
	n := 0
	for _, a := range d.Subagents {
		if a.StoppedAt == nil {
			n++
		}
	}
	return n
}

// SubagentsDone counts the fan-out that has finished this turn.
func (d *Dispatch) SubagentsDone() int {
	n := 0
	for _, a := range d.Subagents {
		if a.StoppedAt != nil {
			n++
		}
	}
	return n
}

// Menu is one dialog waiting on the human, and whose it is.
//
// A blocked record used to be one fact, cleared by any tool completing, on the
// reasoning that the tool returns once the human has picked. With a fan-out
// that stopped being true: a session sat on a question while its background
// agent ran 29 tools in five minutes, the first of which cleared the wait, and
// the table read "0 want you" for the hour the question stood. Measured on
// claude 2.1.296, every hook a subagent fires carries its agent_id — the
// PermissionRequest that opens a dialog for it and the PostToolUse that closes
// it — so a dialog can be closed by its own agent and by nobody else's. Two
// can be open at once (a question on the session and a subagent's permission
// prompt queued behind it), which is why this is a list.
type Menu struct {
	// Agent is the subagent the dialog is for, "" for the session itself.
	Agent string `json:"agent,omitempty"`
	// Tool is what it is about: "AskUserQuestion" for a question, the tool
	// asking permission otherwise. "" is a dialog only a Notification told us
	// of — that hook says neither whose nor what — which any tool completing
	// closes, because that is all an install without PermissionRequest knows.
	Tool string    `json:"tool,omitempty"`
	At   time.Time `json:"at"`
}

// QuestionTool is the tool a session asks the human a question through.
const QuestionTool = "AskUserQuestion"

// OpenMenu records a dialog going up. The same agent's dialog for the same tool
// is one dialog however many hooks report it — a question is announced by both
// its PreToolUse and its PermissionRequest. It reports whether anything changed.
func (d *Dispatch) OpenMenu(agent, tool string, at time.Time) bool {
	for _, m := range d.Menus {
		if m.Agent == agent && m.Tool == tool {
			return false
		}
	}
	d.Menus = append(d.Menus, Menu{Agent: agent, Tool: tool, At: at})
	return true
}

// SettleMenus closes what a tool completing proves answered: the agent's dialog
// for that tool, or — when it has none — every dialog that agent had, since it
// has moved past them. That second half is how a refusal is ever seen: denying
// a prompt fires no hook at all, and the agent simply goes on to its next tool.
// A dialog nobody named closes on any tool. Another agent's tools close nothing.
func (d *Dispatch) SettleMenus(agent, tool string) bool {
	exact := false
	for _, m := range d.Menus {
		if m.Agent == agent && m.Tool == tool {
			exact = true
		}
	}
	kept := d.Menus[:0]
	for _, m := range d.Menus {
		mine := m.Agent == agent && (!exact || m.Tool == tool)
		if !mine && m.Tool != "" {
			kept = append(kept, m)
		}
	}
	return d.keepMenus(kept)
}

// DropMenus closes every dialog an agent had: it ended (SubagentStop), or for
// the session itself, its turn did. A dialog nobody named goes with the
// session's, since the session is the one that cannot say whose it was.
func (d *Dispatch) DropMenus(agent string) bool {
	kept := d.Menus[:0]
	for _, m := range d.Menus {
		if m.Agent != agent && m.Tool != "" {
			kept = append(kept, m)
		}
	}
	return d.keepMenus(kept)
}

func (d *Dispatch) keepMenus(kept []Menu) bool {
	changed := len(kept) != len(d.Menus)
	d.Menus = kept
	if len(d.Menus) == 0 {
		d.Menus = nil
	}
	return changed
}

// MenuAsks reports whether one of the open dialogs is a question rather than
// a permission prompt.
func (d *Dispatch) MenuAsks() bool {
	for _, m := range d.Menus {
		if m.Tool == QuestionTool {
			return true
		}
	}
	return false
}

func Dir() string {
	if d := os.Getenv("CLAUDE_DISPATCHER_STATE"); d != "" {
		return d
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".local", "state", "claude-dispatcher")
}

func DispatchesDir() string { return filepath.Join(Dir(), "dispatches") }

// WorktreesDir holds per-dispatch git worktrees, worktrees/<repo>/<slug>.
func WorktreesDir() string { return filepath.Join(Dir(), "worktrees") }

// BranchlessDir holds a folder per branchless dispatch, branchless/<slug>-<id>: the
// directory its session runs in, with nothing in it but its brief. It is not
// a checkout — the session reads the product's own (see dispatch.Scope).
func BranchlessDir() string { return filepath.Join(Dir(), "branchless") }

// GCRootsDir is where each checkout's dev shell is kept as a nix GC root,
// gcroots/<checkout path, every "/" as "%">/profile, unless config names
// another directory (gc_roots). See internal/gcroot.
func GCRootsDir() string { return filepath.Join(Dir(), "gcroots") }

// PromptsDir holds the prompt each dispatch was launched with, one file per
// dispatch. The file is the transport, not a copy: the launch command reads it
// rather than carrying the prompt inside itself, because the command is one
// argument to the supervisor and every supervisor caps that (tmux at 16KB, a
// Windows console at 8191 characters) — see dispatch.launchCommand.
func PromptsDir() string { return filepath.Join(Dir(), "prompts") }

// PromptPath is where a dispatch's prompt file lives. name is the dispatch id,
// optionally suffixed for a prompt that is not the launch one (a resume's
// opening message), so a resume can never overwrite the record of what the
// dispatch was originally sent.
func PromptPath(name string) string { return filepath.Join(PromptsDir(), name+".txt") }

// WritePrompt puts prompt on disk and returns the path the launch command
// should read it from. Unlike AppendEvent this does NOT swallow its error: the
// prompt is the whole of what the dispatcher was asked to do, and a session
// started against a file that is not there would open on an empty prompt and
// sit waiting, which is worse than not starting at all.
func WritePrompt(name, prompt string) (string, error) {
	if err := os.MkdirAll(PromptsDir(), 0o755); err != nil {
		return "", err
	}
	path := PromptPath(name)
	if err := os.WriteFile(path, []byte(prompt), 0o600); err != nil {
		return "", err
	}
	return path, nil
}

// OutputDir holds what a session that would not start printed, one file per
// dispatch (Dispatch.StartOutput).
func OutputDir() string { return filepath.Join(Dir(), "output") }

// WriteOutput keeps text as the start output of dispatch id and returns where.
// A later failure of the same dispatch replaces it: what is worth reading is
// why it does not start now.
func WriteOutput(id, text string) (string, error) {
	if err := os.MkdirAll(OutputDir(), 0o755); err != nil {
		return "", err
	}
	path := filepath.Join(OutputDir(), id+".txt")
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		return "", err
	}
	return path, nil
}

func EnsureDirs() error { return os.MkdirAll(DispatchesDir(), 0o755) }

func NewID() string {
	b := make([]byte, 6)
	rand.Read(b)
	return hex.EncodeToString(b)
}

// Save atomically writes the record (tmp file + rename).
func Save(d *Dispatch) error {
	if err := EnsureDirs(); err != nil {
		return err
	}
	d.UpdatedAt = time.Now()
	// An invariant, not a guess: a record whose status is not a finished one has
	// not finished, so it can carry neither the instant it stopped nor the
	// human's reading of that. This is what clears both when a dispatcher is
	// resumed or reopened — the next event to save it puts it back in the live
	// table with no stale ending attached.
	if !d.Finished() {
		d.FinishedAt, d.DismissedAt = nil, nil
	}
	b, err := json.MarshalIndent(d, "", "  ")
	if err != nil {
		return err
	}
	final := filepath.Join(DispatchesDir(), d.ID+".json")
	// A per-call temp name, not final+".tmp": concurrent savers sharing one
	// temp path can interleave write and rename and install a torn file. With
	// unique names the loser only overwrites the winner whole — last-writer-
	// wins, never half-of-each. (Subagent hook events made concurrent savers
	// the routine case; see Lock.)
	tmp, err := os.CreateTemp(DispatchesDir(), d.ID+".*.tmp")
	if err != nil {
		return err
	}
	if _, err := tmp.Write(b); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmp.Name())
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmp.Name())
		return err
	}
	if err := os.Chmod(tmp.Name(), 0o644); err != nil {
		_ = os.Remove(tmp.Name())
		return err
	}
	return os.Rename(tmp.Name(), final)
}

// Load reads the record with this id as it stands on disk, or nil when there is
// none to read. It is the copy to act on: a screen's copy of a record is as old
// as the load that read it, and an act decided on a stale copy decides on a
// session that may since have been started, or saved back over the hooks.
func Load(id string) *Dispatch {
	if id == "" || strings.ContainsAny(id, `/\`) {
		return nil
	}
	b, err := os.ReadFile(filepath.Join(DispatchesDir(), id+".json"))
	if err != nil {
		return nil
	}
	var d Dispatch
	if json.Unmarshal(b, &d) != nil || d.ID != id {
		return nil
	}
	return &d
}

// LoadAll returns every dispatch record, most urgent first, most recent within
// equal urgency.
func LoadAll() []*Dispatch {
	entries, err := os.ReadDir(DispatchesDir())
	if err != nil {
		return nil
	}
	var out []*Dispatch
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		b, err := os.ReadFile(filepath.Join(DispatchesDir(), e.Name()))
		if err != nil {
			continue
		}
		var d Dispatch
		if json.Unmarshal(b, &d) != nil || d.ID == "" {
			continue
		}
		out = append(out, &d)
	}
	sort.Slice(out, func(i, j int) bool {
		pi, pj := out[i].Status.Priority(), out[j].Status.Priority()
		if pi != pj {
			return pi < pj
		}
		return out[i].UpdatedAt.After(out[j].UpdatedAt)
	})
	return out
}

type Event struct {
	Time         time.Time `json:"time"`
	Event        string    `json:"event"`
	DispatcherID string    `json:"dispatcher_id,omitempty"`
	SessionID    string    `json:"session_id,omitempty"`
	Cwd          string    `json:"cwd,omitempty"`

	// Feature, Repo and Reason belong to the dispatch audit (the Dispatch*
	// events below), which is the only writer that has no dispatcher id to
	// offer: a launch that fails before the record is written has nothing else
	// to name itself by. Reason is why it failed, verbatim.
	Feature string `json:"feature,omitempty"`
	Repo    string `json:"repo,omitempty"`
	Reason  string `json:"reason,omitempty"`
}

// The dispatch audit's event names. Every attempt to dispatch writes one of
// these, whether or not it produces a record, because a launch that fails
// before state.Save leaves nothing else behind — no record, no worktree, no
// session — and "it disappeared" was the whole account the human got.
//
// They are deliberately not lifecycle events: nothing derives status from them,
// and velDwellState leaves them unbilled, so they can be added to a log that
// other readers already walk without changing a single figure.
const (
	// EventDispatchAsked is written before anything is created, so the log
	// carries the ask even if the process dies in the middle of serving it.
	EventDispatchAsked = "DispatchAsked"
	// EventDispatchFailed is a launch that produced no running session, with
	// the reason it gave.
	EventDispatchFailed = "DispatchFailed"
	// EventDispatchLaunched is a session actually started.
	EventDispatchLaunched = "DispatchLaunched"
	// EventRetried is the cockpit typing "continue" into a session whose turn
	// a transient API error ended (dispatch.RetryFailed), with the error as
	// the reason. Not a lifecycle event either: the UserPromptSubmit it causes
	// is the one that says the session is working again.
	EventRetried = "Retried"
	// EventTidied is a finished dispatcher's worktree removed by a tidy, or
	// its node_modules removed from a worktree kept for its uncommitted work
	// (dispatch.Tidy), with what was taken as the reason. Not a lifecycle
	// event: the dispatcher had already ended.
	EventTidied = "Tidied"
	// EventAccountSwapped is a dispatcher's conversation moved onto another
	// Claude subscription and resumed there (dispatch.SwapAccount), "from →
	// to" as the reason. Not a lifecycle event: the resumed session's
	// SessionStart is what says it is running again.
	EventAccountSwapped = "AccountSwapped"
	// EventStewardMerged is a product steward merging a pull request under a
	// ruling that allows it (fleetcmd merge), with the PR as the feature and
	// the ruling as the reason. Not a lifecycle event: the tracker reads the
	// merge off the forge as it reads any other.
	EventStewardMerged = "StewardMerged"
	// EventResumed is a finished dispatcher reopened (dispatch.Resume), with
	// what the resume did as the reason: "started" a claude, found its
	// conversation still "live" and attached, or "relaunched" a launch that
	// never ran, each "in <session>"; or "failed: " and why. Not a lifecycle
	// event: the session's own SessionStart says it is running. It exists
	// because two resumes of one record used to leave nothing behind but two
	// tmux sessions, and telling that apart from one resume took their
	// creation times.
	EventResumed = "Resumed"
)

// EventCompact is a SessionStart that a compaction fired: the same
// conversation, summarised in place, and nothing new about whether it is
// working or waiting. hookcmd logs it under this name — the event and its
// matcher, as Notification:idle_prompt is — so the state machine leaves the
// record alone and velDwellState bills the time after it to whatever held
// before it.
//
// It is a constant because hookcmd writes it and the cockpit matches it, and a
// drifting letter would not fail: the velocity lens would quietly bill every
// idle compaction's hour to the wrong side again.
const EventCompact = "SessionStart:compact"

// AppendEvent appends one line to events.jsonl; failures are swallowed because
// event logging must never disturb a live session.
func AppendEvent(ev Event) {
	if err := EnsureDirs(); err != nil {
		return
	}
	ev.Time = time.Now()
	b, err := json.Marshal(ev)
	if err != nil {
		return
	}
	f, err := os.OpenFile(filepath.Join(Dir(), "events.jsonl"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return
	}
	defer func() { _ = f.Close() }()
	_, _ = f.Write(append(b, '\n'))
}

// LoadEvents reads events.jsonl, oldest first (the order it was appended in).
// A missing log and a malformed line are both non-events: the writer swallows
// its own failures so it can never disturb a session, which means a truncated
// last line is normal and must not cost the reader the rest of the log.
//
// Callers that need the log grouped or ordered per dispatcher should do that
// themselves — this returns the file as written, one Event per line.
func LoadEvents() []Event {
	f, err := os.Open(filepath.Join(Dir(), "events.jsonl"))
	if err != nil {
		return nil
	}
	defer func() { _ = f.Close() }()

	var out []Event
	sc := bufio.NewScanner(f)
	// Lines carry a cwd, so the default 64K token limit is generous already;
	// raise the cap anyway rather than have one long path end the scan.
	sc.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		var ev Event
		if json.Unmarshal([]byte(line), &ev) != nil {
			continue
		}
		out = append(out, ev)
	}
	return out
}
