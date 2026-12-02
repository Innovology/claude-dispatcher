// Package hookcmd is the receiving end of the global Claude Code lifecycle
// hook. Claude Code invokes `claude-dispatcher hook <event>` with JSON on
// stdin; we translate events into dispatch status transitions:
//
//	SessionStart                   -> working (binds session_id/transcript)
//	SessionStart, source "compact" -> no change: the same conversation,
//	                                  summarised (logged as state.EventCompact)
//	UserPromptSubmit               -> working
//	PermissionRequest              -> blocked: a dialog is up, and whose
//	PreToolUse:AskUserQuestion     -> blocked (a menu, so attach to answer it)
//	PostToolUse                    -> working, once it closes the last dialog
//	                                  open (only its own agent's — state.Menu)
//	Stop                           -> needs-input (turn complete), or working
//	                                  if background tasks are still in flight
//	                                  AND the message asked nothing
//	StopFailure                    -> needs-input, with the API error that
//	                                  ended the turn recorded as its Failure
//	Notification:idle_prompt       -> needs-input (unless waiting on tasks)
//	Notification:permission_prompt -> blocked, if nothing reported the dialog
//	SessionEnd                     -> exited (unless already done)
//	SubagentStart/SubagentStop     -> no status change; the fan-out is an
//	                                  annotation on the record (state.Subagent)
//	                                  — but a subagent ending closes its dialogs
//
// Any event leaves the record blocked while a dialog is still open: the
// session can end its turn under a subagent's permission prompt.
//
// A Stop with background work in flight (pendingTasks: a standing artifact
// watch is not work) means the session is paused waiting for that work to
// wake it, not waiting on the human —
// unless its message asked something, in which case the ask wins and the
// record is needs-input with both facts in its reason. The idle_prompt payload
// carries no task info, so the Stop's verdict is persisted (WaitingOnTasks)
// and idle_prompt defers to it either way.
//
// A done record is terminal for every event but those that prove its
// session is still going — see reopensDone. So is a record that handed its
// work on (state.HandedOff): the handoff runs inside the session, which goes
// on to end the very turn it ran in.
//
// Events are attributed to a dispatch by, in order: the CLAUDE_DISPATCHER_ID
// env var (set at launch, inherited through tmux -> claude -> hook), the
// session_id, or — for SessionStart only — the newest still-launching
// dispatch for the event's cwd. Unattributed events (sessions started outside
// the cockpit) are logged to events.jsonl and otherwise ignored for now.
//
// This process must never disturb the Claude session: it always exits 0.
package hookcmd

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"claude-dispatcher/internal/ask"
	"claude-dispatcher/internal/state"
)

type hookInput struct {
	SessionID      string `json:"session_id"`
	TranscriptPath string `json:"transcript_path"`
	Cwd            string `json:"cwd"`
	HookEventName  string `json:"hook_event_name"`
	// SessionStart only: why the session (re)started — "startup", "resume",
	// "clear" or "compact". Read through eventFor.
	Source string `json:"source"`
	// Stop/SubagentStop only; read through pendingTasks, which counts the
	// entries the session is waiting on and leaves out standing watches.
	BackgroundTasks []json.RawMessage `json:"background_tasks"`
	// SubagentStart/SubagentStop carry which agent the event is about; other
	// events fired from within a subagent carry them too, and are handled the
	// same as from the main thread.
	AgentID   string `json:"agent_id"`
	AgentType string `json:"agent_type"`
	// PermissionRequest/PreToolUse/PostToolUse: the tool the event is about,
	// which with AgentID says which dialog a tool completing closes.
	ToolName string `json:"tool_name"`
	// StopFailure only: Claude Code's category for the API error that ended
	// the turn, and whatever detail it sent with it. error_details is decoded
	// loosely — its shape is Claude Code's business, and a detail we cannot
	// read must not cost us the category beside it.
	Error        string          `json:"error"`
	ErrorDetails json.RawMessage `json:"error_details"`
	// Stop/StopFailure: the text of the turn's last message, whole.
	LastAssistantMessage string `json:"last_assistant_message"`
}

// detail renders error_details as one line: a JSON string is unquoted, any
// other shape is kept as the JSON it arrived as.
func (in hookInput) detail() string {
	raw := strings.TrimSpace(string(in.ErrorDetails))
	if raw == "" || raw == "null" {
		return ""
	}
	var s string
	if json.Unmarshal(in.ErrorDetails, &s) == nil {
		raw = s
	}
	raw = strings.Join(strings.Fields(raw), " ")
	if len(raw) > 300 {
		raw = raw[:300] + "…"
	}
	return raw
}

// pendingTasks is how many of the background tasks the session is waiting on:
// work that ends and wakes it — a shell, the Monitor tool (listed as a shell
// with its command), a background agent.
//
// A standing watch is not one. Measured on claude 2.1.299, an artifact the
// session published or was asked to watch is listed for the rest of the
// session as {"type":"monitor","status":"running","description":"live updates
// for artifact …"}, with no command and no end. It wakes the session only when
// somebody comments or republishes, which is a person's move like any prompt.
// Counted, it held a dispatcher that had said it was done at "waiting on 1
// background task" for good: the row stayed running, so it offered no "mark
// shipped", and the tracker, which waits for the turn to end, never marked it
// done either.
//
// An entry that does not parse is counted, as every entry was before.
func (in hookInput) pendingTasks() int {
	n := 0
	for _, raw := range in.BackgroundTasks {
		var t struct {
			Type    string `json:"type"`
			Command string `json:"command"`
		}
		if json.Unmarshal(raw, &t) == nil && t.Type == "monitor" && t.Command == "" {
			continue
		}
		n++
	}
	return n
}

func Run(args []string) int {
	event := "unknown"
	if len(args) > 0 {
		event = args[0]
	}
	raw, _ := io.ReadAll(os.Stdin)
	var in hookInput
	_ = json.Unmarshal(raw, &in)
	event = eventFor(event, in)

	dispatcherID := os.Getenv("CLAUDE_DISPATCHER_ID")
	if event != "PostToolUse" { // PostToolUse is too chatty for the log
		state.AppendEvent(state.Event{
			Event:        event,
			DispatcherID: dispatcherID,
			SessionID:    in.SessionID,
			Cwd:          in.Cwd,
			Reason:       in.Error, // StopFailure's category; empty for the rest
		})
	}

	// A fan-out fires subagent events from parallel agents, so two hookcmds
	// routinely race the same record; unserialised, the loser's whole-record
	// save wins and the winner's event is gone. The lock is best-effort — a
	// lock that cannot be taken must never stall the session.
	release := state.Lock()
	defer release()

	d := resolve(dispatcherID, event, in)
	if d == nil {
		return 0
	}
	changed := apply(d, event, in)
	if event == "Stop" || event == "SessionEnd" {
		changed = refreshCommits(d) || changed
	}
	if changed {
		_ = state.Save(d)
	}
	return 0
}

// eventFor is the event an invocation reports: the name its hook was installed
// under, except that a SessionStart a compaction fired is state.EventCompact.
//
// Claude Code runs the SessionStart hooks after every compaction, with source
// "compact", and that includes the one it does on its own while a session sits
// idle — claude 2.1.333 summarises an idle conversation before its prompt cache
// expires, about an hour after the turn ended ("Compacted while idle, before
// the prompt cache expired"). Read as a session starting, that hour-old wait
// became "working · session started" and its question was wiped: measured on
// expo-sdk-58-ios27, a Stop at 13:10 ended on "May I restart Colima on
// ci-runner-2 once its current job finishes?", and a SessionStart at 14:05
// took the row off "want you" while the session sat at its empty prompt. Five
// dispatchers on the table that afternoon read "session started" for the same
// reason, every one of them waiting on the human.
//
// Nothing has started. The session id, the transcript, the turn and its
// background agents all carry on, so the only honest reading of a compaction
// is no reading at all: whatever the record said before it is still true.
// Renamed here, before anything is logged or applied, every reader sees the
// difference — the state machine and the cwd binding stop treating it as a
// start, and the event log says what happened.
func eventFor(arg string, in hookInput) string {
	if arg == "SessionStart" && in.Source == "compact" {
		return state.EventCompact
	}
	return arg
}

// refreshCommits records the SHAs produced on the feature branch since
// launch. Provenance ("this dispatch made these commits") is the attribution
// signal — no trailers or markers in the repo's public history.
func refreshCommits(d *state.Dispatch) bool {
	if d.BaseSHA == "" || d.Branch == "" {
		return false
	}
	out, err := exec.Command("git", "-C", d.RepoPath, "rev-list",
		d.BaseSHA+"..refs/heads/"+d.Branch).Output()
	if err != nil {
		return false
	}
	shas := strings.Fields(string(out))
	if slices.Equal(shas, d.Commits) {
		return false
	}
	d.Commits = shas
	return true
}

func resolve(dispatcherID, event string, in hookInput) *state.Dispatch {
	all := state.LoadAll()
	if dispatcherID != "" {
		for _, d := range all {
			if d.ID == dispatcherID {
				return d
			}
		}
	}
	if in.SessionID != "" {
		for _, d := range all {
			if d.SessionID == in.SessionID {
				return d
			}
		}
	}
	// A freshly launched dispatch has no session id yet; bind the first
	// SessionStart arriving from its worktree (or repo, for records from
	// before per-dispatch worktrees). Records are sorted newest-first within
	// a status, so the most recent launch wins. A compaction is never a
	// session's first word, so it binds nothing (eventFor renames it).
	if event == "SessionStart" && in.Cwd != "" {
		for _, d := range all {
			if d.Status != state.StatusLaunching {
				continue
			}
			if d.WorktreePath != "" && samePath(d.WorktreePath, in.Cwd) {
				return d
			}
			if d.WorktreePath == "" && samePath(d.RepoPath, in.Cwd) {
				return d
			}
		}
	}
	return nil
}

// reopensDone names the events that outrank "done means live": a human's new
// prompt, and a dialog going up however it is reported.
//
// internal/track flips a record to done the moment its PR merges, and a
// dispatcher told to open and merge its own PR and keep working routinely
// merges mid-run — so "done" can land on a session that is still going. When
// that happened, this guard used to swallow everything the session said
// afterwards, including the permission prompt it was stuck on: the record
// froze at done, and since the triage table only admits blocked/needs/review/
// working rows, a live dispatcher waiting on an approval vanished from the
// cockpit entirely, which then showed the empty-fleet dispatch form.
//
// A permission prompt, a question and a human's new prompt are proof the
// session is not finished, and all three mean it wants something — and anything
// that wants something belongs on the table. Every other event (a Stop, an idle
// prompt, a session ending) is what a shipped feature looks like and still
// cannot downgrade done. track re-flips it once the turn ends; see
// track.midWork.
//
// The question belongs here for the reason the permission prompt does, and
// leaving it out was indefensible once they were spelt side by side: a shipped
// dispatcher that stops to ask permission comes back onto the table, and one
// that stops to ask a question would have frozen at done and stayed invisible
// — a menu nobody could see, which is the whole defect this event was added to
// fix, surviving in the one state where it still bit.
func reopensDone(event string) bool {
	return event == "Notification:permission_prompt" ||
		event == "PermissionRequest" ||
		event == "PreToolUse:AskUserQuestion" ||
		event == "UserPromptSubmit"
}

// apply mutates the dispatch for the event; it reports whether anything
// changed and a save is warranted.
func apply(d *state.Dispatch, event string, in hookInput) bool {
	// The fan-out annotation is bookkeeping, not status, so it applies even
	// where the guard below holds a done record still — the same way
	// refreshCommits keeps attributing commits to a shipped record.
	changed := applyFanOut(d, event, in)
	if d.Status == state.StatusDone && !reopensDone(event) {
		return changed // done means live; only proof of life downgrades it
	}
	// A run that handed its work on ended inside its own session, and that
	// session carries on: the tool that ran the handoff completes, the turn
	// ends, and later claude idles at its prompt. Each of those would put the
	// record back on the table as waiting on the human — the very stop the
	// handoff exists to spare them — so it is held the way done is, and only
	// a new turn or a dialog reopens it.
	if d.HandedOff() && !reopensDone(event) {
		return changed
	}
	wasWaiting := d.Waiting()
	statusChanged := applyStatus(d, event, in)
	return stampWait(d, event, wasWaiting) || statusChanged || changed
}

// stampWait keeps WaitingSince: set the moment a session stops to wait on
// someone, and cleared while it works. Every Stop and StopFailure is a new wait
// even from needs-input — a turn that ended again has said something new —
// while the idle prompt that trails a stop a minute later is the same wait.
//
// The steward's note outlives the work between two waits — Note() hides it
// while the session works — because the next wait may be the same one asked
// again: a dispatcher watching CI ends a turn on every tick, closing each on
// the same question, and a note cleared by the tick woke the steward to write
// it again (72 times on one record in one night). So a new wait that closes on
// the question the note was about keeps it, re-stamped to this wait; any other
// clears it. The answer does not carry: a reply that was typed and then asked
// again did not settle anything, and the steward should look.
func stampWait(d *state.Dispatch, event string, wasWaiting bool) bool {
	switch {
	case !d.Waiting():
		if d.WaitingSince == nil && d.Answer == "" {
			return false
		}
		d.WaitingSince = nil
		d.Answer, d.AnsweredAt = "", nil
		return true
	case !wasWaiting || event == "Stop" || event == "StopFailure":
		now := time.Now()
		d.WaitingSince = &now
		carryNote(d, now)
		return true
	}
	return false
}

// carryNote keeps the steward's note on a new wait that asks what it was
// written about, and drops it from any other.
func carryNote(d *state.Dispatch, now time.Time) {
	if d.StewardNote == "" {
		return
	}
	if q := ask.Of(d.Said); q != "" && q == d.NotedAsk {
		d.StewardNoteAt = &now
		return
	}
	d.StewardNote, d.StewardNoteAt, d.NotedAsk = "", nil, ""
}

// applyFanOut keeps the Subagents annotation current. Every path a session
// can end a turn — or end — settles the fan-out, because a subagent cannot
// outlive the turn (unless it is a background task) and cannot outlive the
// session at all; an entry left claiming to run would be a ghost in
// miniature, a row saying "3 live" forever with nothing behind it. The two
// non-hook ways a session dies (a cockpit kill, a tmux taken down with the
// machine) sweep at their own retirement sites: cockpit killCmd and
// dispatch.ReconcileSessions.
func applyFanOut(d *state.Dispatch, event string, in hookInput) bool {
	switch event {
	case "SubagentStart":
		return d.SubagentStarted(in.AgentID, in.AgentType, time.Now())
	case "SubagentStop":
		return d.SubagentStopped(in.AgentID, in.AgentType, time.Now())
	case "SessionStart":
		// A new session starts with no fan-out: no subagent survives the
		// session that spun it out. A compaction is not one (eventFor) and
		// arrives as state.EventCompact, so a background agent running across
		// it stays on the record.
		if len(d.Subagents) == 0 {
			return false
		}
		d.Subagents = nil
		return true
	case "UserPromptSubmit":
		// Each turn tells its own fan-out story: the finished subagents of
		// the last turn go, background ones still running carry over.
		return d.DropStoppedSubagents()
	case "Stop":
		if in.pendingTasks() > 0 {
			return false // background agents legitimately outlive the turn
		}
		// The turn is over and nothing is in flight, so a subagent still
		// marked live is a SubagentStop that never arrived, not a subagent
		// still running.
		return d.SweepSubagents(time.Now())
	case "SessionEnd":
		// Background tasks do not survive their session either: whatever the
		// last Stop said, the process everything ran in is gone.
		return d.SweepSubagents(time.Now())
	}
	return false
}

// applyStatus is the status state machine; it reports whether the record
// changed. The fan-out never appears here — what a session does with its
// subagents changes nothing about whether it is working or waiting.
func applyStatus(d *state.Dispatch, event string, in hookInput) bool {
	switch event {
	case "SessionStart":
		d.Failure = nil // a new session has not failed at anything yet
		d.Said = ""
		if in.SessionID != "" {
			d.SessionID = in.SessionID
		}
		if in.TranscriptPath != "" {
			d.TranscriptPath = in.TranscriptPath
		}
		d.Status = state.StatusWorking
		d.StatusReason = "session started"
		d.WaitingOnTasks = false
		d.Menus = nil
	case state.EventCompact:
		// The conversation summarised in place (eventFor). A wait is still the
		// same wait, with the same question in Said; a turn in progress is still
		// in progress. Spelt out rather than left to the default, because this
		// is the SessionStart that used to reset all of it.
		return false
	case "UserPromptSubmit":
		d.Status = state.StatusWorking
		d.StatusReason = "processing your prompt"
		d.WaitingOnTasks = false
		d.Said = ""     // whatever it last asked has just been answered
		d.DropMenus("") // the session took a prompt, so nothing of its own is up
		// A prompt reaching the session answers the question it was parked on:
		// the park said "I cannot answer that right now", and someone just did.
		// No other event clears the shelf — a Stop, an idle prompt or a session
		// dying with the machine are all things a parked dispatcher is allowed
		// to do while it waits.
		d.ParkedReason, d.ParkedAt = "", nil
	case "PreToolUse:AskUserQuestion", "PermissionRequest":
		// A dialog going up, recorded with whose it is (state.Menu); the
		// blocked status follows from it below.
		//
		// The question was the one wait no hook reported at all. A session that
		// asks through the question tool has not ended its turn, so no Stop
		// fires; it is not idle at the prompt, so no idle notification fires;
		// and on the claude it was measured on, no permission prompt fired
		// either. The only hooks arriving under a four-option menu were its
		// background agent's SubagentStops, every 32 seconds, which read as a
		// session working away — "0 want you" over a question with the human's
		// name on it. PermissionRequest is the precise report of every dialog,
		// a question included, and the only one that says whose a subagent's
		// permission prompt is; the PreToolUse stays for installs that have not
		// re-run init.
		//
		// Blocked rather than needs-input, and for the reason blocked exists:
		// a menu is not a sentence you can reply to. `r` types a line at the
		// prompt, and the prompt is not what has the keyboard — the answer is
		// a keypress in the pane, so the row has to send the human in.
		tool := in.ToolName
		if event == "PreToolUse:AskUserQuestion" {
			tool = state.QuestionTool
		}
		d.OpenMenu(in.AgentID, tool, time.Now())
		d.Status = state.StatusBlocked // set here as well: this may be reopening a done record
		if in.AgentID == "" {
			d.WaitingOnTasks = false // the session itself is on the menu, not idle
		}
	case "PostToolUse":
		// A tool completing closes what it proves answered — its own agent's
		// dialog, never another agent's (state.SettleMenus). It used to clear
		// any block: a session sat on a question while its background agent
		// ran 29 tools in five minutes, the first of which put the row back to
		// working for the hour the question stood.
		if len(d.Menus) == 0 {
			// A block with no dialog on record — one from before Menus — is
			// cleared the way every block was.
			if d.Status != state.StatusBlocked {
				return false
			}
			d.Status = state.StatusWorking
			d.StatusReason = "permission approved, working"
			break
		}
		asked := d.MenuAsks()
		if !d.SettleMenus(in.AgentID, in.ToolName) {
			return false
		}
		if len(d.Menus) > 0 {
			break // another dialog is still up
		}
		d.Status = state.StatusWorking
		d.StatusReason = "permission approved, working"
		if asked {
			d.StatusReason = "question answered, working"
		}
	case "SubagentStop":
		// A subagent that ended takes its dialogs with it — the end of one it
		// was refused, since a refusal fires no hook of its own.
		if in.AgentID == "" || !d.DropMenus(in.AgentID) {
			return false
		}
		if len(d.Menus) == 0 && d.Status == state.StatusBlocked {
			d.Status = state.StatusWorking
			d.StatusReason = "permission settled, working"
		}
	case "Stop":
		// A turn that completed is the proof whatever last failed is past it,
		// and the only thing that resets the retry count.
		d.Failure = nil
		d.SetSaid(in.LastAssistantMessage)
		pending := in.pendingTasks()
		d.WaitingOnTasks = pending > 0
		d.DropMenus("") // a turn that ended is past any dialog of its own
		if pending == 0 {
			// Nothing in flight, so no subagent is either: a dialog still
			// open under one is a SubagentStop that never arrived — the case
			// the subagent sweep exists for — and kept, it held the row at
			// blocked until the session ended.
			d.Menus = nil
		}
		// Background work is not a human wait — until the message asks
		// something, and then both are true and only one of them needs a
		// human. This branch used to be taken on the task count alone, so a
		// turn that ended on a question with an agent still running read as
		// working and never reached the table.
		//
		// The ask is read off d.Said rather than the payload so that the
		// status and the cockpit's SIGNAL cannot disagree: cqAsk is this same
		// ask.Of over this same field, so a wait claimed here is a question
		// the row can quote.
		//
		// WaitingOnTasks stays set either way. It is true, and the idle prompt
		// that trails a stop defers to it; what changes is that it no longer
		// decides the status on its own.
		if d.WaitingOnTasks && ask.Of(d.Said) == "" {
			d.Status = state.StatusWorking
			d.StatusReason = fmt.Sprintf("waiting on %d background %s",
				pending, plural(pending, "task"))
			break
		}
		d.Status = state.StatusNeedsInput
		d.StatusReason = state.ReasonTurnComplete
		if d.WaitingOnTasks {
			// Both facts, so the row does not look like it has forgotten the
			// background work it is also still waiting on.
			d.StatusReason += fmt.Sprintf(" · %d background %s still running",
				pending, plural(pending, "task"))
		}
	case "StopFailure":
		// Fired instead of Stop, so it is the only word the session gets out:
		// without it the record went on saying "working". The retry count
		// carries over from an earlier failure in the same stretch — the retry
		// that led here is exactly what it is counting.
		f := &state.Failure{Error: in.Error, Detail: in.detail(), At: time.Now()}
		if f.Error == "" {
			f.Error = "unknown"
		}
		if d.Failure != nil {
			f.Retries, f.RetriedAt = d.Failure.Retries, d.Failure.RetriedAt
		}
		d.Failure = f
		d.SetSaid(in.LastAssistantMessage)
		d.WaitingOnTasks = false
		d.DropMenus("")
		d.Status = state.StatusNeedsInput
		d.StatusReason = "stopped on an API error: " + strings.ReplaceAll(f.Error, "_", " ")
	case "Notification:idle_prompt":
		if d.WaitingOnTasks {
			return false // paused on background work, not on the human
		}
		if len(d.Menus) > 0 {
			return false // a dialog is up, and it is the better account of the wait
		}
		if d.Failure != nil && d.Status == state.StatusNeedsInput {
			// The idle prompt a failed turn leaves behind a minute later. It
			// is the same stop, and the failure is the better account of it.
			return false
		}
		d.Status = state.StatusNeedsInput
		d.StatusReason = "waiting for your next prompt"
	case "Notification:permission_prompt":
		// Says neither whose dialog it is nor what for, and trails the hook
		// that did by about six seconds — claude 2.1.296 sends one after every
		// question too, so taking it at its word re-worded each of them as a
		// permission prompt. Only a dialog nothing else reported is news.
		if len(d.Menus) > 0 {
			return false
		}
		d.OpenMenu("", "", time.Now())
		d.Status = state.StatusBlocked
	case "SessionEnd":
		d.Failure = nil // nothing left to retry
		d.Menus = nil
		d.Stop(state.StatusExited, "session ended", time.Now())
	default:
		return false
	}
	// A dialog on screen outranks whatever else the event said: a session can
	// end its turn, or take a prompt, while a subagent's permission prompt is
	// still waiting, and that prompt is the human's either way.
	if len(d.Menus) > 0 && d.Status != state.StatusDone && d.Status != state.StatusExited {
		d.Status = state.StatusBlocked
		d.StatusReason = "waiting on a permission approval"
		if d.MenuAsks() {
			d.StatusReason = state.ReasonQuestion
		}
	}
	return true
}

func plural(n int, word string) string {
	if n == 1 {
		return word
	}
	return word + "s"
}

func samePath(a, b string) bool {
	if filepath.Clean(a) == filepath.Clean(b) {
		return true
	}
	ra, errA := filepath.EvalSymlinks(a)
	rb, errB := filepath.EvalSymlinks(b)
	return errA == nil && errB == nil && ra == rb
}
