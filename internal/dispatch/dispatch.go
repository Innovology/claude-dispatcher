// Package dispatch launches a dispatcher: a feature branch materialised in a
// dedicated git worktree, plus an interactive claude session inside a
// dedicated tmux session — or, for a dispatch that cuts no branch, a session
// over a product's own checkouts, in a folder of its own (branchless.go).
package dispatch

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"claude-dispatcher/internal/account"
	"claude-dispatcher/internal/cause"
	"claude-dispatcher/internal/config"
	"claude-dispatcher/internal/gcroot"
	"claude-dispatcher/internal/repos"
	"claude-dispatcher/internal/state"
	"claude-dispatcher/internal/supervisor"
)

var slugRe = regexp.MustCompile(`[^a-z0-9]+`)

// Slugify turns a feature name into a branch/session-safe slug.
func Slugify(feature string) string {
	s := slugRe.ReplaceAllString(strings.ToLower(feature), "-")
	return capSlug(strings.Trim(s, "-"))
}

// SlugWords is how many words a slug keeps. The slug names three things at
// once — the branch, the worktree directory and the tmux session — so an
// uncapped one produced `feature/several-improvements-here-use-the-claude-
// design-mcp-https-api-anthropic-com` and a 96-character session name, because
// whatever was typed as the feature name went in whole.
//
// Five words is enough to tell two features apart at a glance and short enough
// to type. The full name still lives on the record and is what every screen
// shows; only the slug is abbreviated.
const SlugWords = 5

// slugMaxLen bounds the result even when five words are each very long, so a
// path component stays comfortably inside what every filesystem accepts.
const slugMaxLen = 60

// capSlug keeps at most SlugWords words and slugMaxLen characters, never
// splitting a word unless a single word exceeds the limit on its own.
func capSlug(s string) string {
	if s == "" {
		return ""
	}
	words := strings.Split(s, "-")
	if len(words) > SlugWords {
		words = words[:SlugWords]
	}
	out := strings.Join(words, "-")
	for len(out) > slugMaxLen && len(words) > 1 {
		words = words[:len(words)-1]
		out = strings.Join(words, "-")
	}
	if len(out) > slugMaxLen {
		out = strings.Trim(out[:slugMaxLen], "-")
	}
	return out
}

// Launch materialises feature/<slug> in its own git worktree under the state
// dir, records the dispatch, and starts claude with the prompt inside tmux
// session disp-<slug>. Per-dispatch worktrees keep concurrent dispatches —
// and the human — from fighting over the repo's single checkout. The
// CLAUDE_DISPATCHER_ID environment variable is the join key that lets the
// lifecycle hook attribute events back to this record.
//
// mode is the permission mode the session opens in and model is the model it
// runs; both go on the record as well as on the command line, because Resume
// has to reopen the session the way it was dispatched and the transcript does
// not carry either. fanOut is the third form choice, and it travels in the
// prompt rather than as a flag (see fanout.go): when set, the prompt gains the
// ultracode sentence before anything records or runs it, so the record's
// Prompt is the prompt the session actually received.
//
// root is where the feature branch is cut from (see root.go): a branch the
// human named on the form, or RootDefault for the repo's [root_branches] entry,
// else its default branch as the remote sees it. Unlike the other three it is not carried to Resume — a branch
// is cut once, and a resumed dispatcher goes back to the branch it has.
//
// acct is the Claude subscription the session runs under (internal/account):
// its config directory goes on the command line as CLAUDE_CONFIG_DIR and on
// the record, because Resume has to reopen the session under the same login —
// its transcript is in that directory. An account that would leave the session
// sitting unattended (no login, no hooks, never opened) is refused here, by
// name, before anything is created.
func Launch(r repos.Repo, feature, prompt string, mode Mode, model Model, root Root, fanOut bool, acct account.Account) (d *state.Dispatch, err error) {
	// The audit, opened before anything is created and closed on every way out.
	// A launch that fails here fails before state.Save, so without this the
	// whole event is a notice in a footer that the next keypress replaces —
	// which is why every different failure looked like the same one thing:
	// the dispatcher disappeared.
	audit(state.Event{Event: state.EventDispatchAsked, Feature: feature, Repo: r.Name})
	defer func() {
		switch {
		case err != nil:
			// The audit keeps everything the command printed, under its cause:
			// the record and the screen have room for the one line, and this is
			// where the rest is read when the line is not enough.
			audit(state.Event{Event: state.EventDispatchFailed, Feature: feature, Repo: r.Name,
				Reason: cause.Full(err), DispatcherID: idOf(d)})
		case d != nil:
			audit(state.Event{Event: state.EventDispatchLaunched, Feature: feature, Repo: r.Name,
				DispatcherID: d.ID, Cwd: d.WorktreePath})
		}
	}()

	slug, err := preflight(feature, prompt, acct)
	if err != nil {
		return nil, err
	}
	branch := branchFor(r, slug)
	worktree := worktreePath(r, slug)
	// A conversation that took this work's branch is live in this worktree
	// under a slug of its own, which preflight cannot see.
	if live := liveIn(r.Name, branch, worktree, ""); live != nil {
		return nil, heldErr(live, branch)
	}
	root = root.Normalize()
	cutFrom, err := ensureWorktreeFrom(r.Path, worktree, branch, root, r.RootBranch)
	if err != nil {
		return nil, err
	}
	// A fresh worktree is a folder Claude Code has never seen, and it blocks on
	// its trust prompt before reading the prompt we launched it with. Inherit
	// the repo's own trust decision so an unattended session can actually start.
	trusted := InheritTrustFor(acct.Env(), r.Path, worktree)

	baseSHA := ""
	if out, err := exec.Command("git", "-C", worktree, "rev-parse", "HEAD").Output(); err == nil {
		baseSHA = strings.TrimSpace(string(out))
	}

	mode = mode.Normalize()
	model = model.Normalize()
	// Where it may hand work on to (handoff.go), the working contract for the
	// mode, then FAN OUT's sentence: how far to take it, then how widely. See
	// contract.go.
	prompt = withFanOut(withContract(withHandoff(prompt, r), mode, BranchNew), fanOut)
	// Trailing newlines are dropped here rather than by the shell, so the two
	// platforms send the same bytes and the record says exactly what the
	// session was given: `$(cat …)` strips them and PowerShell's ReadAllText
	// does not.
	prompt = strings.TrimRight(prompt, "\n")
	d = &state.Dispatch{
		ID:           state.NewID(),
		Feature:      feature,
		Slug:         slug,
		RepoPath:     r.Path,
		RepoName:     r.Name,
		Product:      r.Product,
		Branch:       branch,
		Root:         cutFrom,
		WorktreePath: worktree,
		BaseSHA:      baseSHA,
		Prompt:       prompt,
		Goal:         GoalOf(prompt),
		Mode:         string(mode),
		Model:        string(model),
		FanOut:       fanOut,
		TmuxSocket:   r.Socket,
		EnvCommand:   repos.EnvIn(r.Env, r.Path, worktree, r.GCRoots),
		PaneShell:    r.Shell,
		Color:        r.Color,
		Account:      accountName(acct),
		ConfigDir:    acct.Env(),
		TmuxSession:  uniqueName(supervisor.Session{Name: "disp-" + slug, Socket: r.Socket}),
		Status:       state.StatusLaunching,
		StatusReason: launchReason(trusted),
		CreatedAt:    time.Now(),
	}
	if err := state.Save(d); err != nil {
		return nil, err
	}
	// A launch keeps a dev shell as a GC root (repos.EnvIn), so it is also
	// where the roots of checkouts that have gone are let go of (ADR 0042): a
	// worktree removed by hand, by the human's own tooling or before roots
	// were kept leaves one holding a shell nothing will open again.
	sweepRoots(r.GCRoots)
	return d, start(d, prompt, worktree, mode, model)
}

// preflight is what every launch refuses before anything is created, and the
// slug the feature's name produces: an empty slug, a prompt past the ceiling,
// an account that would leave the session sitting there, a name already live.
func preflight(feature, prompt string, acct account.Account) (string, error) {
	slug := Slugify(feature)
	if slug == "" {
		return "", fmt.Errorf("feature name %q produces an empty slug", feature)
	}
	if n := len(prompt); n > MaxPromptBytes {
		// Refused up front and by name, because the alternative is a session
		// that starts and never gets its prompt: the shell would fail the exec
		// with E2BIG, no hook would ever fire for it, and the record would sit
		// at launching until a sweep retired it hours later.
		return "", fmt.Errorf("the prompt is %d bytes and the limit is %d — put the detail in a file in the repo and point the prompt at it",
			n, MaxPromptBytes)
	}
	if problems := account.Problems(acct, probeAccount(acct)); len(problems) > 0 {
		return "", fmt.Errorf("the %s account cannot run a dispatch: %s", acct.Name, strings.Join(problems, "; "))
	}
	if live := liveDispatch(slug); live != nil {
		where := live.RepoName
		if where == "" {
			where = live.Product
		}
		return "", fmt.Errorf("%q is already live in %s (session %s) — kill it, or dispatch under a different feature name",
			live.Feature, where, live.TmuxSession)
	}
	return slug, nil
}

// start writes the prompt and starts the session for a record already saved,
// in dir. The prompt goes to disk and the session reads it there: it is the
// transport, and it is also the only copy the session itself can be pointed
// back at. A failure is recorded on the record (failLaunch), never lost.
func start(d *state.Dispatch, prompt, dir string, mode Mode, model Model) error {
	promptPath, err := state.WritePrompt(d.ID, prompt)
	if err != nil {
		return failLaunch(d, fmt.Errorf("could not write the prompt file: %w", err))
	}
	// launchCommand is OS-specific (/bin/sh on Unix, cmd.exe on Windows); it keeps
	// the session's window open after claude exits so it stays available for
	// inspection instead of vanishing.
	cmd := launchCommand(d.ID, promptPath, d.PaneShell, mode, model, d.ConfigDir, d.AddDirs...)
	if err := newSession(SessionOf(d), dir, cmd, d.EnvCommand); err != nil {
		return failLaunch(d, err)
	}
	markSessionStarted(d, time.Now())
	return nil
}

// markSessionStarted stamps SessionStartedAt on the record as it stands on disk,
// under the hook lock. Launch saved its record before the session existed, and
// by the time new-session returns a hook may already have written it — a fast
// SessionStart can land first — so saving Launch's own copy would put
// "launching" back over whatever the session had said. Reloaded under the lock,
// the stamp joins the record the hooks left and changes nothing else.
func markSessionStarted(d *state.Dispatch, at time.Time) {
	d.SessionStartedAt = &at
	release := state.Lock()
	defer release()
	for _, cur := range state.LoadAll() {
		if cur.ID != d.ID {
			continue
		}
		if cur.SessionStartedAt == nil {
			cur.SessionStartedAt = &at
			_ = state.Save(cur)
		}
		return
	}
}

// branchFor is the branch this dispatch cuts: the repo's prefix and the
// feature's slug.
//
// The default stays `feature/<slug>` — every dispatch works on a feature
// branch, including in repos that ship from main, and the prefix is what says
// at a glance that a branch is one. A repo may name a different one, or none
// at all (config's `branch_prefix`), which is for the layout where a checkout
// is a folder named after its branch: there a prefix makes every dispatch a
// folder whose name is not its branch, and dropping it makes a dispatch
// indistinguishable from a worktree cut by hand, which is the point.
//
// A nil prefix is the default rather than an empty one, so a Repo value nobody
// configured cuts `feature/…` as it always did.
func branchFor(r repos.Repo, slug string) string {
	if r.BranchPrefix == nil {
		return config.DefaultBranchPrefix + slug
	}
	return *r.BranchPrefix + slug
}

// PrefixProblem is why prefix cannot start a branch name, or "" when it can.
//
// These are git's rules for a ref (git check-ref-format --branch) applied to
// the prefix with a slug after it: a slug is [a-z0-9-] and never empty, so
// anything a slug can follow is a prefix git will take. It is asked where the
// human is still looking — both forms and the settings screen — because a
// prefix git refuses is otherwise a launch that fails after the form is gone;
// one that gets past them anyway (a hand-edited config) is refused by git at
// the launch, on the failed row (ADR 0009).
func PrefixProblem(prefix string) string {
	if prefix == "" {
		return ""
	}
	ref := prefix + "x"
	switch {
	case strings.HasPrefix(ref, "-"):
		return "a branch cannot start with -"
	case strings.HasPrefix(ref, "/"):
		return "a branch cannot start with /"
	case strings.Contains(ref, "//"):
		return "a branch cannot hold //"
	case strings.Contains(ref, ".."):
		return "a branch cannot hold .."
	case strings.Contains(ref, "@{"):
		return "a branch cannot hold @{"
	}
	for _, r := range ref {
		switch {
		case r == ' ':
			return "a branch cannot hold a space"
		case r < 0x20 || r == 0x7f:
			return "a branch cannot hold a control character"
		case strings.ContainsRune(`~^:?*[\`, r):
			return "a branch cannot hold " + string(r)
		}
	}
	for _, part := range strings.Split(ref, "/") {
		if strings.HasPrefix(part, ".") {
			return "no part of a branch can start with ."
		}
		if strings.HasSuffix(part, ".lock") {
			return "no part of a branch can end with .lock"
		}
	}
	return ""
}

// worktreePath is where this dispatch's own checkout is cut.
//
// The default is the state directory, keyed by repo and feature, which keeps
// this tool's bookkeeping inside this tool's own folder. A repo whose layout
// has a place to join (config's `worktrees = "project"`, resolved in
// repos.worktreeLayoutFor) gets its dispatch checkout beside the repo's other
// ones instead, named for the feature exactly as the human's own are, because
// a checkout git lists as a worktree of this repository and that is nowhere
// near it is a checkout nobody will find.
//
// There is no repo component there: a project folder IS the repo, so
// `<project>/<repo>/<slug>` would be a directory named after the repository
// inside the repository, and beside a clone the folder already starts with
// the clone's name (`app-<slug>`), because that is how the others read.
func worktreePath(r repos.Repo, slug string) string {
	if r.WorktreeRoot != "" {
		return filepath.Join(r.WorktreeRoot, r.WorktreePrefix+slug)
	}
	return filepath.Join(state.WorktreesDir(), r.Name, slug)
}

// MaxPromptBytes is the largest prompt a dispatch will carry.
//
// The prompt reaches claude as one argument, and a single argument is capped by
// the kernel: Linux's MAX_ARG_STRLEN is 128KB (32 pages) and Windows caps a
// whole command line at 32767 characters. This sits under both with room for
// the rest of the command, so the refusal is ours — said plainly, at the moment
// of asking — rather than an exec failing inside a session nobody is watching.
//
// It is not a limit on how much work a dispatch can be given: 100KB of prompt
// is around 25,000 words, and anything approaching it belongs in a file in the
// repo that the prompt names.
const MaxPromptBytes = 100 * 1024

// failLaunch records a session that never started on the record that was
// already written, and returns the error to report. The record is kept rather
// than deleted: it is the evidence, and the cockpit's history is where a human
// goes looking for a dispatch that did not appear on the table.
//
// The reason carries the supervisor's own words. "tmux launch failed" was what
// this said for every one of them, which turned "command too long" — the whole
// diagnosis, handed to us by tmux — into four words that diagnose nothing.
// The words are the cause (internal/cause), and the rest of what was printed
// is kept beside the record (keepStartOutput).
func failLaunch(d *state.Dispatch, err error) error {
	d.Stop(state.StatusExited, "did not start: "+firstLine(err.Error()), time.Now())
	keepStartOutput(d, err)
	_ = state.Save(d)
	return err
}

// keepStartOutput puts what a session start that failed printed on disk and
// names the file on d, for the caller to save. The reason a row shows is one
// line of it; the line names the failure, and when the failure is a nix build
// the rest — the builder's log, the URL it tried, the `nix log` to run — is
// what fixing it takes. An error with nothing past its line keeps nothing, and
// clears what an earlier failure kept, because that was about a start that is
// not the one that just failed.
func keepStartOutput(d *state.Dispatch, err error) {
	d.StartOutput = ""
	if full := cause.Full(err); full != err.Error() {
		if path, werr := state.WriteOutput(d.ID, full); werr == nil {
			d.StartOutput = path
		}
	}
}

// firstLine keeps a status reason to one line; a supervisor's error can carry
// several and the table has room for one.
func firstLine(s string) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return strings.TrimSpace(s[:i])
	}
	return strings.TrimSpace(s)
}

// SessionOf is where d's session can be reached. The name alone stopped being
// an address when a repo could name a socket of its own: asking the wrong
// server about a session gets a confident "no such session", so the pair is
// read off the record together everywhere it is used.
func SessionOf(d *state.Dispatch) supervisor.Session {
	if d == nil {
		return supervisor.Session{}
	}
	return supervisor.Session{Name: d.TmuxSession, Socket: d.TmuxSocket}
}

// probeAccount is the seam Launch asks who an account is through. The default
// account is never asked: account.Problems has nothing to say about it, and
// a launch on it must not wait on a subprocess it has no use for.
var probeAccount = func(a account.Account) account.Auth {
	if a.IsDefault() {
		return account.Auth{}
	}
	return account.Probe(a)
}

// accountName is what the record calls a's account: "" for the default, so a
// record from before accounts existed and one launched on the default since
// say the same thing, which they are.
func accountName(a account.Account) string {
	if a.IsDefault() {
		return ""
	}
	return a.Name
}

// idOf is a dispatch's id, or "" when the launch failed before there was one.
func idOf(d *state.Dispatch) string {
	if d == nil {
		return ""
	}
	return d.ID
}

// audit is the seam the dispatch audit is written through, so tests can watch
// it without a state directory. It never fails a launch: state.AppendEvent
// swallows its own errors for the same reason the hook path does.
var audit = state.AppendEvent

// liveDispatch returns a dispatch of the same slug whose session is still
// running, or nil.
//
// The feature name is the key throughout: the worktree path is
// worktrees/<repo>/<slug>, and the cockpit maps a feature name to one record.
// So a second concurrent dispatch of a name already in flight would put two
// claude sessions in a single checkout — the exact collision per-dispatch
// worktrees exist to prevent — and shadow one record with the other in the
// cockpit. Re-dispatching a feature whose session has ended is still fine, and
// deliberately reuses the worktree left behind.
//
// The session, not the record's status, is the test: a record can be left stale
// by a crash, but what is actually running is ground truth.
//
// It takes three facts, and each rules out a different way of being wrong.
//
// The record's status is the hooks' own account of whether this dispatcher is
// still going: a done or exited one has finished, and re-dispatching its name
// is the case per-dispatch worktrees explicitly allow. Reading the session
// alone refused every feature that had ever completed, because launchCommand
// ends by exec'ing a shell on purpose (exitShell) and the session outlives its
// claude by design — and on a real machine the claude itself often outlives the work too,
// sitting at its prompt for days after the PR merged.
//
// The live session is what catches a record the hooks could not correct: a
// SIGKILL or a machine restart leaves one claiming "working" for ever, and a
// status alone would then refuse a name whose dispatcher is long gone.
//
// SessionIdle is the third, for the session that outlived its claude, and its
// "unknown" is neither: a backend that cannot see into a session (the Windows
// console one) keeps the conservative answer rather than letting a guess put
// two claudes in one checkout.
func liveDispatch(slug string) *state.Dispatch {
	return liveWhere(func(d *state.Dispatch) bool { return d.Slug == slug })
}

// liveIn is a live dispatcher — by liveDispatch's three facts — other than the
// record except, that holds branch of repo, or works in the checkout at path.
// The slug is not enough once a conversation can take a branch (TakeBranch):
// its slug is the conversation's, its branch and checkout are the work's, so a
// conversation that took "spike" and a dispatch of "spike" share a worktree
// with no slug in common, whichever came first.
func liveIn(repo, branch, path, except string) *state.Dispatch {
	return liveWhere(func(d *state.Dispatch) bool {
		return d.ID != except && holds(d, repo, branch, path)
	})
}

// holds says whether d holds branch of repo, or works in the checkout at path.
func holds(d *state.Dispatch, repo, branch, path string) bool {
	if branch != "" && d.Branch == branch && d.RepoName == repo {
		return true
	}
	return path != "" && workDir(d) != "" && samePath(workDir(d), path)
}

// liveBeside is what refuses a resume of d: a live dispatcher other than d on
// d's branch or in d's checkout, where either of the two may remove that
// checkout.
//
// Two sessions on one branch are two sessions. The harm in sharing is the one
// this tool causes: x or tidy on one record taking away a checkout it cut
// while the other works in it (#89's review). A checkout neither may remove
// (RemovableCheckout) is the human's, whether the checkout an adopted session
// runs in or a branch's own worktree a conversation entered, and theirs to
// share. Reported after a reboot: two orchestrators adopted in player-app's
// main checkout, on main, had run side by side for days, and ⏎ on the second
// one back said "kill it first", ending one conversation to reopen the other.
func liveBeside(d *state.Dispatch) *state.Dispatch {
	removable := d.RemovableCheckout() != ""
	return liveWhere(func(o *state.Dispatch) bool {
		return o.ID != d.ID && holds(o, d.RepoName, d.Branch, workDir(d)) &&
			(removable || o.RemovableCheckout() != "")
	})
}

// workDir is the checkout a record's session works in: the one a conversation
// took, else its own worktree. A conversation that has taken nothing works in
// no checkout — its folder holds only its brief.
func workDir(d *state.Dispatch) string {
	switch {
	case d.Checkout != "":
		return d.Checkout
	case d.Branchless:
		return ""
	}
	return d.WorktreePath
}

func liveWhere(match func(*state.Dispatch) bool) *state.Dispatch {
	for _, d := range state.LoadAll() {
		if d.TmuxSession == "" || !unfinished(d.Status) || !match(d) {
			continue
		}
		if !sessionAlive(SessionOf(d)) {
			continue
		}
		if idle, known := sessionIdle(SessionOf(d)); known && idle {
			continue // claude has ended; what is left is the shell it dropped to
		}
		return d
	}
	return nil
}

// heldErr is the refusal for a checkout or branch a live dispatcher has.
func heldErr(live *state.Dispatch, what string) error {
	return fmt.Errorf("%s is %q's, which is live (session %s) — two sessions in one checkout is what a worktree per dispatch prevents; name the work differently, or reply to that dispatcher",
		what, live.Feature, live.TmuxSession)
}

// unfinished names the statuses a dispatcher can still be working under. It is
// the hooks' half of "live": everything a session reports while it is going,
// and neither of the two it never reports for itself (done is the tracker's
// word, exited is the end).
func unfinished(s state.Status) bool {
	switch s {
	case state.StatusLaunching, state.StatusWorking, state.StatusNeedsInput, state.StatusBlocked:
		return true
	}
	return false
}

// sessionAlive, sessionList and supervisorReady are seams: tests swap them
// rather than stand up real sessions.
var (
	sessionAlive    = supervisor.HasSession
	sessionList     = supervisor.SessionList
	supervisorReady = supervisor.Available
)

// socketsOf is every server the given records live on, each once.
func socketsOf(ds []*state.Dispatch) []string {
	seen := map[string]bool{}
	var out []string
	for _, d := range ds {
		if d.TmuxSession == "" || seen[d.TmuxSocket] {
			continue
		}
		seen[d.TmuxSocket] = true
		out = append(out, d.TmuxSocket)
	}
	return out
}

// ReconcileSessions re-derives status from the one fact the lifecycle hook
// cannot report — whether the session behind a record still exists — and marks
// every stray record exited. It returns how many it retired, and how many
// records still have a session of their own; the second figure is a byproduct
// of the same listing, and the caller that draws it would otherwise ask the
// supervisor the same question twice.
//
// Status normally comes from Claude Code hooks, and they are truth right up to
// the moment a session dies without getting to say so: a SIGKILL, a
// `tmux kill-session` from another terminal, a tmux server that went down with
// the machine. No SessionEnd fires for any of those, so the record goes on
// claiming "working" or "waiting on you" forever and the triage table carries a
// dispatcher that is not there. The live session, not the record's status, is
// ground truth — the same call liveDispatch makes.
//
// Note what does NOT strand a record: claude merely exiting. launchCommand
// drops to a shell so the session survives for inspection, and SessionEnd
// fires on the way out. A missing session means something took it away.
//
// The three statuses swept are a boundary, not caution. Each is reachable only
// through a hook fired from inside the session, so the session provably
// existed and its absence now proves it ended. A launching record has had no
// hook at all, and there is a window — between Launch saving it and NewSession
// returning — where its session does not exist yet and never did; absence
// there proves nothing, so nothing is claimed. Once NewSession has returned the
// record carries SessionStartedAt, and from then on it is evidence again: the
// session existed, and gone before any hook fired means its command never ran.
// That is the one launching record swept, and its reason says so. Likewise a supervisor we cannot
// even reach is not evidence that every session is gone, which is why an
// unavailable backend sweeps nothing rather than retiring the whole fleet.
//
// It reads the whole fleet's liveness from one listing per server, because the cockpit now
// runs it on every load rather than once per jump-in: a probe per record would
// be a subprocess per record on every poll and every state-file change. The
// listing screens; it never convicts on its own. A record it says is missing is
// asked about directly before anything is written, since a listing that failed
// for any reason comes back empty and an empty listing must never be read as
// "the whole fleet died" — the same reason an unreachable supervisor sweeps
// nothing. The extra probe costs one subprocess per record about to be retired,
// and a retired record is skipped on every pass after this one.
func ReconcileSessions(ds []*state.Dispatch) (retired, live int) {
	if !supervisorReady() {
		return 0, 0
	}
	// One listing per SERVER the fleet is spread over, not one per record: a
	// repo names its own socket, so the single listing this used to take is now
	// as many as there are servers in play — bounded by repos, not by
	// dispatches, and still nothing like a probe apiece.
	//
	// Each with when it was made, because a name is not a session: a session
	// that took the name after the record took hold of its own is somebody
	// else's (state.Dispatch.HoldsSessionBorn), and a record reading it as its
	// own would claim "working" over a human's new session for good.
	listed := make(map[supervisor.Session]time.Time)
	for _, sock := range socketsOf(ds) {
		for _, s := range sessionList(sock) {
			listed[supervisor.Session{Name: s.Name, Socket: sock}] = s.Created
		}
	}
	for _, d := range ds {
		if d.TmuxSession == "" {
			continue
		}
		born, named := listed[SessionOf(d)]
		if named && d.HoldsSessionBorn(born) {
			live++
			continue
		}
		reason := "its " + supervisor.Backend() + " session is gone"
		if named {
			reason += " — a newer session has its name"
		}
		switch d.Status {
		case state.StatusWorking, state.StatusNeedsInput, state.StatusBlocked:
		case state.StatusLaunching:
			// No hook has fired, so absence proves nothing — unless the supervisor
			// already said the session existed. Then it is a launch that died
			// before claude ran: a pane whose command could not start, which no
			// hook will ever report, and whose row would otherwise say "starting"
			// for as long as the record exists.
			if d.SessionStartedAt == nil {
				continue
			}
			reason = "its " + supervisor.Backend() + " session ended before claude reported in"
		default:
			continue
		}
		// The probe is for a listing that came back without the name, which may
		// be a listing that failed. One that named it, younger than the record's
		// hold, answered: the session this record held is gone, and asking the
		// name again would only find the newer one.
		if !named && sessionAlive(SessionOf(d)) {
			live++
			continue
		}
		d.Stop(state.StatusExited, reason, time.Now())
		// The session died without a SessionEnd, so its fan-out died without
		// SubagentStops: settle the annotation here, where the death is
		// proven, or the history row claims live subagents forever.
		d.SweepSubagents(time.Now())
		if state.Save(d) == nil {
			retired++
		}
	}
	return retired, live
}

// ensureWorktree adds a worktree for the branch at path, creating the branch
// from root when it doesn't exist yet (see root.go), and reusing a worktree
// left behind by an earlier dispatch of the same feature.
//
// It reports the ref the branch was actually cut from, short — "origin/main" —
// or "" when there was nothing to cut because the branch already existed. That
// is a fact worth carrying out of here: a dispatcher forking the wrong branch
// is invisible from anywhere else, which is how a dead one went unnoticed until
// a launch finally failed on it.
func ensureWorktree(repoPath, path, branch string, root Root) (string, error) {
	return ensureWorktreeFrom(repoPath, path, branch, root, "")
}

// cutByUs reports whether the checkout at path is one this cockpit made: under
// its own worktrees folder, where nothing else puts one, or named by a record
// that owns its worktree (an adopted record's folder is the human's).
func cutByUs(path string) bool {
	if within(state.WorktreesDir(), path) {
		return true
	}
	for _, d := range state.LoadAll() {
		if p := d.RemovableCheckout(); p != "" && samePath(p, path) {
			return true
		}
	}
	return false
}

// sameRepo reports whether two checkouts share one repository — one git
// common dir, which every worktree of a clone points at.
func sameRepo(a, b string) bool {
	common := func(dir string) string {
		out, err := exec.Command("git", "-C", dir, "rev-parse", "--path-format=absolute", "--git-common-dir").Output()
		if err != nil {
			return ""
		}
		return resolved(strings.TrimSpace(string(out)))
	}
	ca := common(a)
	return ca != "" && ca == common(b)
}

func within(dir, path string) bool {
	rel, err := filepath.Rel(resolved(dir), resolved(path))
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

func samePath(a, b string) bool { return resolved(a) == resolved(b) }

// resolved is p with every symlink in it resolved, so that two spellings of
// one place compare equal. A path that does not exist yet — a worktree about to
// be cut, a folder about to be made — is resolved through the deepest part of
// it that does exist, with the rest put back on. Falling back to p as written
// made within(existing, not-yet-existing) false whenever the two crossed a
// symlink, which on macOS is every temp and state path (/var is /private/var):
// a checkout inside a folder the session was given stopped counting as
// covered, and our own worktrees folder was not made before claude was given it.
func resolved(p string) string {
	p = filepath.Clean(p)
	if r, err := filepath.EvalSymlinks(p); err == nil {
		return r
	}
	var rest []string
	for dir := p; ; {
		parent := filepath.Dir(dir)
		if parent == dir {
			return p
		}
		rest = append([]string{filepath.Base(dir)}, rest...)
		if r, err := filepath.EvalSymlinks(parent); err == nil {
			return filepath.Join(append([]string{r}, rest...)...)
		}
		dir = parent
	}
}

// ensureWorktreeFrom is ensureWorktree for a repo with a root branch of its own
// (config's [root_branches]): the branch a new feature is cut from when root
// is the default. It is used only to cut — a feature branch that already exists
// is reused as it is, exactly as with no root branch configured.
func ensureWorktreeFrom(repoPath, path, branch string, root Root, repoRoot string) (string, error) {
	if out, err := exec.Command("git", "-C", path, "rev-parse", "--abbrev-ref", "HEAD").Output(); err == nil {
		on := strings.TrimSpace(string(out))
		if on == branch {
			// Beside the human's checkouts a folder on the right branch proves
			// nothing about whose it is: theirs are named the way ours are, so
			// dispatching "login" would take over their own app-login, and a
			// later x or tidy would remove it with everything git ignores in it.
			// Only a checkout one of our records cut is ours to reuse.
			if !cutByUs(path) {
				return "", fmt.Errorf("%s is already a checkout on %s that no dispatch cut — it looks like one of your own; name the feature differently",
					path, branch)
			}
			// Nor is a checkout of another repository, which two clones that
			// share a name would otherwise hand each other: the session would
			// work in one repo while its record named the other.
			if !sameRepo(path, repoPath) {
				return "", fmt.Errorf("%s is a checkout of another repository on %s — two repos share this one's name; name the feature differently",
					path, branch)
			}
			return "", reusedRootErr(branch, root)
		}
		// Names what it is on, because this reaches a human now (the failed row
		// carries it verbatim) and "is not a worktree on feature/x" leaves them
		// nothing to do about it. The usual cause is the last session of this
		// feature renaming its own branch — two worktrees in the reporter's own
		// fleet sit on fix/… branches their dispatchers moved them to — and the
		// worktree is kept rather than reset, because it may hold work nobody
		// has pushed. Since dispatches can be cut beside the human's own
		// checkouts, named the way theirs are, the folder may also simply be one
		// of theirs, so the refusal says that too and never suggests removing it.
		return "", fmt.Errorf("%s is already a checkout, on %s rather than %s — an earlier session of this feature moved it, or it is one of your own; name the feature differently or switch it back",
			path, on, branch)
	}
	// Recover bookkeeping for worktree dirs deleted behind git's back.
	_ = exec.Command("git", "-C", repoPath, "worktree", "prune").Run()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return "", err
	}
	from := ""
	branchExists := exec.Command("git", "-C", repoPath, "rev-parse", "--verify", "--quiet", "refs/heads/"+branch).Run() == nil
	if branchExists {
		if err := reusedRootErr(branch, root); err != nil {
			return "", err
		}
	} else {
		// Created as its own step so the base is explicit. --no-track because
		// the base is normally a remote-tracking ref, and inheriting it as
		// upstream would make a later plain `git push` refuse: push.default
		// simple rejects a branch whose upstream carries a different name.
		base, err := baseRefFrom(repoPath, root, repoRoot)
		if err != nil {
			return "", err
		}
		if out, err := exec.Command("git", "-C", repoPath, "branch", "--no-track", branch, base).CombinedOutput(); err != nil {
			return "", cause.Failed("git branch "+branch+" from "+base, out, err)
		}
		from = shortRef(base)
	}
	if out, err := exec.Command("git", "-C", repoPath, "worktree", "add", path, branch).CombinedOutput(); err != nil {
		// git says what it is doing before it says why it could not — "Preparing
		// worktree (checking out …)", then the fatal line — so the line kept is
		// found, not taken first (internal/cause).
		return "", cause.Failed("git worktree add "+branch, out, err)
	}
	return from, nil
}

// reusedRootErr refuses a dispatch that names a root branch for a feature
// branch that already exists.
//
// Re-dispatching a finished feature reuses the branch and the worktree it left
// behind, and that is wanted: it is how a dispatcher is sent back to work it
// already did. But a branch that exists is not going to be re-cut from
// anywhere, so a root chosen on the form would be read, agreed with, and
// quietly dropped — the human watching a dispatch start on a base they did not
// pick and were never told about. Nothing is said when the root is the default,
// because then nothing was asked for.
func reusedRootErr(branch string, root Root) error {
	if root.IsDefault() {
		return nil
	}
	return fmt.Errorf("%s already exists, so it cannot be cut from %s — dispatch under a different feature name, or leave the root branch on %s to carry on where it left off",
		branch, root.Normalize(), RootDefault)
}

// stateRoots is the state directory's own folder for dev shells, gc_roots'
// default. A seam, so that no test sweeps the human's own.
var stateRoots = state.GCRootsDir

// sweepRoots lets go of the roots of checkouts that have gone, under roots and
// under the state directory's own folder (ADR 0042). A record keeps the
// profile it was launched with, so a gc_roots changed after dispatches were
// made leaves their roots where they were kept, and a sweep of only the folder
// configured now would never reach them again.
func sweepRoots(roots string) {
	gcroot.Sweep(roots)
	if own := stateRoots(); own != "" && !samePath(own, roots) {
		gcroot.Sweep(own)
	}
}

// CleanupWorktree removes a dispatch's worktree when git deems it safe (no
// modified or untracked files); a dirty worktree is kept for inspection so
// killing a dispatcher never discards unshipped work.
//
// Clean is not the whole of safe. A detached HEAD holding commits no branch,
// tag or remote-tracking ref contains is the only copy of them, and `git
// worktree remove` does not ask about that: it takes the HEAD with the folder.
// So that worktree is kept too, by the rule the disk reclaim already applies
// (unreachableHead) — a branch outlives its worktree, a detached HEAD does not.
//
// It reports whether the worktree is gone, not whether this call removed it:
// an absent path (never had a worktree, or already cleaned up) is "gone", so
// callers can report "kept" on false without special-casing.
//
// Once it is gone, the dev shell env kept for it as a GC root goes too (ADR
// 0042): the shell is now one nothing will open again, and the human's next
// garbage collection should be able to have it. A kept worktree keeps its root.
func CleanupWorktree(repoPath, worktreePath, env string) bool {
	if !removeWorktree(repoPath, worktreePath) {
		return false
	}
	gcroot.Forget(env)
	return true
}

// removeWorktree is CleanupWorktree's git half: the worktree removed if git
// will remove it, reporting whether it is gone.
func removeWorktree(repoPath, worktreePath string) bool {
	if worktreePath == "" {
		return true
	}
	if _, err := os.Stat(worktreePath); os.IsNotExist(err) {
		return true
	}
	if unreachableHead(worktreePath) != "" {
		return false
	}
	_ = exec.Command("git", "-C", repoPath, "worktree", "remove", worktreePath).Run()
	_, err := os.Stat(worktreePath)
	return os.IsNotExist(err)
}

// launchReason is a new record's reason. A worktree that could not be marked
// trusted is a session that will stop on claude's trust prompt before it reads
// the prompt it was sent, and saying so at the launch is what lets the row name
// that prompt when the session goes quiet (LaunchStalled) instead of guessing.
func launchReason(trusted bool) string {
	if trusted {
		return ""
	}
	return state.ReasonUntrustedLaunch
}
