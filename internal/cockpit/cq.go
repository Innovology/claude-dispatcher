package cockpit

// cq.go is the triage lens's derive layer: the small, testable functions that
// turn one real dispatch record — plus the transcript tail, the diff and the
// forge reads collectFloor already paid for — into the facts a fleet row
// carries. fleet.go assembles the rows and ranks them; fleet_view.go draws
// them.
//
// The discipline here is the whole point of the file. Every function below
// either quotes something the user's own tooling produced or says nothing at
// all: a clause whose source is unavailable is dropped rather than filled in,
// and a signal nothing measures (what a blocked dispatcher wants permission
// FOR, whether a run is converging, what "done" means for a dispatch) is named
// in a comment as absent rather than approximated.

import (
	"bufio"
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode"

	dispatchpkg "claude-dispatcher/internal/dispatch"
	"claude-dispatcher/internal/gh"
	"claude-dispatcher/internal/state"
)

// cqAct is one offered action. keep means acting does not clear the row —
// attach hands the terminal over and comes back to the same ask. An act with an
// empty ok is not actionable on its own; skip is table rotation, not work.
// confirm, when set, is the question the key puts on the confirm bar first;
// the act runs only on y or enter there.
type cqAct struct {
	k       string
	d       string
	ok      string
	keep    bool
	confirm string
}

// ---- what it is working towards ----------------------------------------------

// cqGoal is what the dispatcher is trying to achieve, and what that text
// actually is.
//
// There is no completion criterion on a dispatch record: the dispatch form's
// "DONE WHEN" field is folded into the prompt and not persisted separately, so
// nothing here can honestly be labelled a goal. The prompt is the nearest real
// thing, and it is a different claim — a brief, not a definition of done — so
// it is labelled "prompt" and never dressed up as one. When state.Dispatch
// grows a Goal field this becomes `if rec.Goal != "" { return rec.Goal, "goal" }`
// ahead of the prompt.
func cqGoal(rec *state.Dispatch) (text, label string) {
	if p := cqFirstSentence(rec.Prompt); p != "" {
		return p, "prompt"
	}
	return "", "goal"
}

// cqFirstSentence is the opening sentence of a prompt, so a paragraph-long
// brief still fits one line. It quotes, never paraphrases.
func cqFirstSentence(s string) string {
	s = strings.TrimSpace(strings.ReplaceAll(s, "\n", " "))
	if s == "" {
		return ""
	}
	if i := strings.IndexAny(s, ".!?"); i > 0 {
		s = s[:i+1]
	}
	return strings.Join(strings.Fields(s), " ")
}

// cqPhase infers which segment of plan → act → observe → ship the dispatcher is
// in. "" lights nothing, which is the honest answer for a session we have read
// nothing from.
//
// Claude Code has no phase state machine and no hook that reports one, so this
// is our inference from the last tool the transcript shows — with one exception
// that is not an inference at all: an open PR means the work has left the
// dispatcher and is waiting on the forge, which is what "ship" names.
//
// The known limit: transcript.Tail keeps a tool's name and not its input, so
// "observe" fires for every Bash call — running the suite, `git status` and
// `mkdir` alike. It means "ran a shell command", not "checked its work".
func cqPhase(tail []string, rec *state.Dispatch) string {
	if rec.PRNumber > 0 && rec.PRState == "OPEN" && rec.DeployedAt == nil {
		return "ship"
	}
	for i := len(tail) - 1; i >= 0; i-- {
		if !strings.HasPrefix(tail[i], "⚙ ") {
			continue
		}
		switch strings.TrimPrefix(tail[i], "⚙ ") {
		case "Edit", "Write", "NotebookEdit":
			return "act"
		case "Bash", "BashOutput":
			return "observe"
		case "Read", "Grep", "Glob", "WebFetch", "WebSearch", "TodoWrite", "Task":
			return "plan"
		}
		// An unrecognised tool is a tool we cannot place. Light nothing rather
		// than file it under the nearest guess.
		return ""
	}
	return ""
}

// cqShortModel trims a raw model id down to something a status line can carry:
// "claude-opus-5-20260401" → "opus-5". An empty id stays empty — the caller
// drops the clause rather than printing a placeholder.
func cqShortModel(id string) string {
	m := strings.ToLower(strings.TrimSpace(id))
	m = strings.TrimPrefix(m, "claude-")
	// Drop a trailing 8-digit date stamp, which is noise in a status line.
	if i := strings.LastIndex(m, "-"); i > 0 && len(m)-i == 9 && cqAllDigits(m[i+1:]) {
		m = m[:i]
	}
	return m
}

func cqAllDigits(s string) bool {
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return len(s) > 0
}

// ---- what it wants ------------------------------------------------------------

// cqKind classifies what the dispatcher is asking for. The reasons matched here
// are exactly the strings hookcmd.apply writes; anything else falls through to
// the honest "it stopped".
func cqKind(rec *state.Dispatch, st string) string {
	if st == "blocked" {
		// All three waits are blocked, so the reason is the only thing that
		// tells them apart — and they are told apart only to be worded
		// differently: see cqMenu for everything they share.
		if dispatchpkg.LaunchStalled(rec, time.Now()) {
			return "startup"
		}
		if rec.StatusReason == state.ReasonQuestion {
			return "question"
		}
		return "permission"
	}
	if st == "review" {
		return "review"
	}
	if rec.Failure != nil {
		return "api-error"
	}
	switch {
	case strings.HasPrefix(rec.StatusReason, state.ReasonTurnComplete):
		// A prefix, not the whole string: a turn that ended on a question with
		// background work still running carries that too, and it is still a
		// finished turn.
		return "turn-done"
	case rec.StatusReason == "waiting for your next prompt":
		return "idle"
	}
	return "needs"
}

// cqMenu reports whether the ask is a menu: a permission prompt or a question.
// The answer to either is a keypress inside the pane, not a line of text, so
// the two behave identically everywhere it matters — first in the table, amber,
// no reply key, "mark shipped" only after asking, `enter` to attach — and
// differ only in what they say. Every site that used to compare against
// "permission" alone asks this instead, so the one way to split them by
// accident is to edit this function, which is the point of it.
func cqMenu(kind string) bool {
	return kind == "permission" || kind == "question" || kind == "startup"
}

func cqWant(kind string) string {
	switch kind {
	case "startup":
		return "answer its startup prompt"
	case "permission":
		return "approve a permission"
	case "question":
		// Short, like its siblings: SIGNAL is the flex column and gets cut
		// first on a narrow terminal. Where to answer it is the detail lead's
		// to say, and the record's own reason says it there in full.
		return "answer a question"
	case "review":
		return "approve a merge"
	case "turn-done":
		return "it finished a turn"
	case "idle":
		return "it is waiting on you"
	case "api-error":
		return "stopped on an API error"
	}
	return "it stopped"
}

// cqRef names the thing you would look at: the PR when there is one, else the
// branch it is working on — or, for a dispatcher that cut none, that it has
// none, since an empty cell reads as a launch that died before branching.
func cqRef(forge string, rec *state.Dispatch) string {
	if rec.PRNumber > 0 {
		return prID(forge, rec.PRNumber)
	}
	if rec.Branch == "" && rec.Branchless {
		return "no branch"
	}
	return rec.Branch
}

// cqRepoOf is a row's repo cell: the repo the dispatcher works in, or for a
// conversation about a whole product, which names no repo, what it spans. The
// product cell beside it already says which product.
func cqRepoOf(rec *state.Dispatch) string {
	if rec.WholeProduct() {
		return "all repos"
	}
	return rec.RepoName
}

// cqPlaceOf is where a dispatcher is, for a sentence: the repo, or for a
// conversation about a whole product, which names none, "all of <product>" —
// the notices that read the repo said "attaching to  session…" for one.
func cqPlaceOf(rec *state.Dispatch) string {
	if rec.WholeProduct() {
		return "all of " + rec.Product
	}
	return rec.RepoName
}

// cqToneOf picks the row's tone from real signals only. Age is deliberately not
// an input: there is no evidence a thirty-minute wait is worse than a
// five-minute one, and any threshold would be invented.
func cqToneOf(st string, checks gh.Checks, review gh.Review, clash *cqClash) string {
	switch {
	case checks.Failing > 0:
		return "red"
	case review.ChangesRequested > 0:
		return "red"
	case clash != nil:
		return "red"
	case st == "blocked":
		// Stopped, and unable to recover on its own.
		return "amber"
	}
	return "normal"
}

// cqLeadOf is the one sentence saying what the dispatcher wants. For a finished
// turn the truest answer is the last thing it actually said, used verbatim — if
// it asked a question, the lead reads as a question.
//
// The ask comes first when the hook handed over the whole message (rec.Said):
// the transcript preview holds each block's first line, which is the turn's
// headline, and the question it closed on is the sentence the human needs.
func cqLeadOf(s *snapshot, rec *state.Dispatch, kind string) string {
	if kind == "api-error" {
		return cqFailLead(rec)
	}
	if kind == "startup" {
		// Named only when the launch recorded why: a worktree it could not
		// mark trusted is a session on its trust prompt. Otherwise the silence
		// is the whole of the evidence, and the lead says only that. A
		// conversation has no worktree; what it could not mark trusted is a
		// folder it was given, and claude asks about that one by adding it.
		if rec.StatusReason == state.ReasonUntrustedLaunch {
			if rec.Branchless {
				return "Claude Code is asking whether to add a folder this conversation was given. Attach and answer it."
			}
			return "Claude Code is asking whether to trust this worktree. Attach and answer it."
		}
		return "Claude has said nothing since its session started — it is most likely on a startup prompt, such as trusting the folder. Attach to answer it."
	}
	// A menu's wait is mid-turn, so rec.Said is the last thing it said on some
	// earlier turn: stale, and never the menu that is on the screen now.
	if !cqMenu(kind) {
		if ask := cqAsk(rec.Said); ask != "" {
			return ask
		}
		if said := s.saidBy[rec.Feature]; said != "" {
			return said
		}
	}
	if sr := cqSentence(rec.StatusReason); sr != "" {
		return sr
	}
	// Reached only by a record whose reason is empty, which is why these say
	// so little: there is nothing left to read.
	switch kind {
	case "question":
		return "It asked you a question. Answer it in the session."
	case "permission":
		return "It is blocked and waiting on you."
	}
	return "It stopped and is waiting on you."
}

// cqWhy is the sentence the detail panel leads with.
//
// On a red row the second-order fact is the better answer, because it is the
// reason the row is red: another dispatcher editing the same file, or a
// workflow that failed on this branch. Everywhere else the truest answer is
// what the dispatcher itself last said, which is what cqLeadOf returns.
func cqWhy(s *snapshot, rec *state.Dispatch, kind, tone string, clash *cqClash) string {
	if tone == "red" {
		if note := cqClashNote(rec, clash); note != "" {
			return note
		}
	}
	return cqLeadOf(s, rec, kind)
}

// cqClashNote is the second-order fact behind a red row, and is often empty.
// Only two things have a real source: another dispatcher editing the same file,
// and a workflow run that failed on this branch. The design's own note is an
// editorial reading of the diff ("graceWindow still returns a flat 7 days"),
// which nothing here can produce — these two facts are what we actually have.
//
// What a blocked dispatcher is asking permission FOR is not available and must
// not be guessed: hookcmd discards the Notification message body (it keeps only
// session id, transcript path, cwd, event name and background tasks), and the
// permission prompt fires before PostToolUse, so neither the record nor the
// transcript knows which tool or path is pending.
func cqClashNote(rec *state.Dispatch, clash *cqClash) string {
	if clash != nil {
		line := "Touches " + clash.path + ", also being edited by \"" + clash.by + "\""
		if clash.others > 0 {
			line += " and " + cqPlural(clash.others, "other dispatcher", "other dispatchers")
		}
		return line + "."
	}
	// Warm in gh's memo cache from floorRuns in this same load.
	for _, r := range gh.RunsForBranch(rec.RepoPath, rec.Branch) {
		if strings.EqualFold(r.Status, "completed") && r.Conclusion == "failure" {
			// gh.Run carries no run id or number, so the workflow name is the
			// only handle there is.
			return "Workflow \"" + r.Name + "\" failed " + floorAge(r.CreatedAt) + " ago."
		}
	}
	return ""
}

// cqShipAct is y's "mark shipped": the human's word that the feature is live.
//
// It is an override, so it is offered whatever the session is doing. It used
// to be offered only once the turn had ended, which made it unreachable
// exactly when it was needed: a session the record still had as working — the
// robustness dispatcher, held there by an artifact watch after it had said it
// was done — could not be marked, and the tracker, which waits for the turn to
// end, could not mark it either. Where the session has not ended its turn the
// key asks first, because the session carries on after its row has gone.
//
// A branchless dispatcher has nothing to ship — its answer is the conversation
// — so the same key is "mark done": the human's word that the conversation is
// over, in a word that claims nothing went live.
func cqShipAct(rec *state.Dispatch) cqAct {
	word := "shipped"
	if rec.Conversation() {
		word = "done"
	}
	a := cqAct{k: "y", d: "mark " + word, ok: "\"" + rec.Feature + "\" marked " + word}
	switch rec.Status {
	case state.StatusWorking:
		a.confirm = "mark \"" + rec.Feature + "\" " + word + " while its session is still working?"
	case state.StatusBlocked:
		a.confirm = "mark \"" + rec.Feature + "\" " + word + " while its session waits on a prompt?"
	case state.StatusLaunching:
		a.confirm = "mark \"" + rec.Feature + "\" " + word + " while its session is still starting?"
	}
	return a
}

// cqCanMarkDone reports whether y is offered at all. A dispatcher that wrote
// nothing cannot honestly be marked shipped — "done means live", and there is
// nothing to be live — but one that cut no branch was never going to write
// anything, and saying it is done is the only ending it has.
func cqCanMarkDone(rec *state.Dispatch) bool { return len(rec.Commits) > 0 || rec.Conversation() }

// cqKillAct is x on a live row: kill for a dispatcher this cockpit started,
// release for a session it adopted, which was the human's before the record
// and is theirs again after it (killCmd).
func cqKillAct(rec *state.Dispatch) cqAct {
	if rec.Adopted() {
		return cqAct{k: "x", d: "release", ok: "released \"" + rec.Feature + "\" — its session is yours again"}
	}
	return cqAct{k: "x", d: "kill", ok: "killed \"" + rec.Feature + "\""}
}

// cqActs offers only acts wired to a real action today.
//
// Deliberately absent, and not to be added without the action behind them:
// y approve / n deny (nothing in this repo answers a Claude Code permission
// prompt — v2's n only set a notice and denied nothing), o open pr (nothing
// opens a URL), R retry (no rerun action, and gh.Run carries no id to target),
// and F follow (nothing here tails a session without attaching to it).
// Attaching is the honest answer to all of them: it hands you the session where
// the prompt actually is. r reply is the exception, and a deliberate reversal:
// it was left off because this screen's one text affordance was the dispatch
// form, and the cost was measured — most answers are one line, and every one
// was a jump-in (reply.go).
func cqActs(rec *state.Dispatch, kind string) []cqAct {
	// A finished dispatcher has no session to attach to and nothing left to
	// approve or kill. What it has is a transcript, so ⏎ resumes it — and the
	// act keeps its row, because until the resumed session reports in, the
	// record it was fired on is still a finished one.
	// A held row is the same finished dispatcher one keystroke earlier, so it
	// offers the same acts plus the one that ends the holding. x is that key —
	// the same key that takes a failed launch's note off the table, and the
	// same meaning: this row has been read. It is not a kill (there is nothing
	// left to kill) and it keeps the row until the record comes back saying so,
	// because the dismissal is written to disk, not to the screen.
	if kind == "past" || kind == "done" {
		acts := []cqAct{
			{k: "⏎", d: "resume", ok: "resuming \"" + rec.Feature + "\"…", keep: true},
		}
		// A launch that died before claude ran has no conversation, so ⏎
		// launches it again (dispatch.Resume) — and says that, rather than
		// offering a resume it cannot perform.
		if dispatchpkg.NeverStarted(rec) {
			acts[0] = cqAct{k: "⏎", d: "start again", ok: "starting \"" + rec.Feature + "\" again…", keep: true}
		}
		// The lead says why its session would not start in one line; this is
		// the rest of what was printed, for when the line is not enough to fix
		// it. Offered only where there is more than the line (StartOutput).
		if rec.StartOutput != "" {
			acts = append(acts, cqAct{k: "l", d: "full error",
				ok: "opening what \"" + rec.Feature + "\" printed…", keep: true})
		}
		if rec.PRNumber > 0 {
			// No forge is threaded in here, so the flash names the feature rather
			// than a "#123" that would be wrong on azure devops. The row's REF
			// cell already carries the id in the right notation (cqRef).
			acts = append(acts, cqAct{k: "o", d: "open pr",
				ok: "opening the pull request for \"" + rec.Feature + "\"…", keep: true})
		}
		if kind == "done" {
			acts = append(acts, cqAct{k: "x", d: "dismiss",
				ok: "dismissed \"" + rec.Feature + "\"", keep: true})
		}
		return acts
	}
	// A parked dispatcher's session may be long gone — a reboot takes tmux
	// with it and the shelf survives — so ⏎ resumes when the record says
	// exited and attaches otherwise; cqRun tells the two apart by the act's
	// own verb. p takes it back up. Unparking is not undo: it puts the ask
	// back on the live table, where the collector re-ranks it like any other.
	if kind == "parked" {
		acts := []cqAct{}
		if rec.Status == state.StatusExited {
			acts = append(acts,
				cqAct{k: "⏎", d: "resume", ok: "resuming \"" + rec.Feature + "\"…", keep: true})
		} else {
			acts = append(acts,
				cqAct{k: "⏎", d: "attach", ok: "attaching to " + cqPlaceOf(rec) + " session…", keep: true})
		}
		acts = append(acts, cqAct{k: "p", d: "unpark",
			ok: "\"" + rec.Feature + "\" back on the fleet", keep: true})
		if cqCanMarkDone(rec) {
			acts = append(acts, cqShipAct(rec))
		}
		if rec.Status != state.StatusExited {
			acts = append(acts, cqKillAct(rec))
		}
		return acts
	}
	acts := []cqAct{
		{k: "⏎", d: "attach", ok: "attaching to " + cqPlaceOf(rec) + " session…", keep: true},
	}
	// A running dispatcher is not asking for anything, so there is nothing to
	// answer and nothing to skip past: it can be watched, stopped, or declared
	// shipped by the human who knows it is.
	if kind == "running" {
		if cqCanMarkDone(rec) {
			acts = append(acts, cqShipAct(rec))
		}
		return append(acts, cqKillAct(rec))
	}
	// Marking a dispatcher shipped that produced nothing would be a lie about
	// "done means live", so the act only appears once there are commits. The key
	// is y, not d: on this screen d always opens the dispatch form, and an act
	// the footer advertises but the key handler never reaches is worse than none.
	switch {
	case kind == "review":
		// The PR is open and the ask IS the merge, so y squash-merges it for
		// real (shipCmd) rather than just marking the record done.
		acts = append(acts, cqAct{k: "y", d: "approve merge",
			ok: "merging #" + itoa(rec.PRNumber) + " into " + rec.RepoName})
	case cqCanMarkDone(rec):
		acts = append(acts, cqShipAct(rec))
	}
	acts = append(acts,
		cqKillAct(rec))
	if !cqMenu(kind) {
		// No ok, like park: the key opens the reply line, and nothing is typed
		// into the session until enter. Not on a permission prompt or a
		// question, which are menus — typed characters would pick their
		// options rather than answer them.
		acts = append(acts, cqAct{k: "r", d: "reply"})
	}
	acts = append(acts,
		// Park and skip carry no ok on purpose: neither is an act that has
		// happened by the time the key lands. Skip is table rotation; park
		// opens the reason input, and nothing is parked until the reason is
		// entered — both are handled by the key machine, not cqRun.
		cqAct{k: "p", d: "park"},
		cqAct{k: "s", d: "skip"})
	return acts
}

// ---- collisions ---------------------------------------------------------------------

// cqTouch is one in-flight record's set of edited paths within a repo.
type cqTouch struct {
	feature string
	paths   map[string]bool
}

// cqClash is a file two or more in-flight dispatchers are editing at once.
type cqClash struct {
	path   string
	by     string
	others int
}

// cqTouchedPaths indexes, per repo, which in-flight dispatcher is editing which
// files. The path sets come from collectFloor's numstat, so this costs no git.
func cqTouchedPaths(ctx *collectCtx, s *snapshot) map[string][]cqTouch {
	out := map[string][]cqTouch{}
	for _, rec := range ctx.records {
		switch rec.Status {
		case state.StatusWorking, state.StatusLaunching,
			state.StatusBlocked, state.StatusNeedsInput:
		default:
			continue
		}
		files := s.diffsBy[rec.Feature].files
		if len(files) == 0 {
			continue
		}
		paths := make(map[string]bool, len(files))
		for _, f := range files {
			paths[f.path] = true
		}
		out[rec.RepoName] = append(out[rec.RepoName], cqTouch{feature: rec.Feature, paths: paths})
	}
	return out
}

// cqCollision reports the first path this record shares with another in-flight
// dispatcher in the same repo, or nil. Paths and features are scanned in sorted
// order so the sentence does not shuffle between two identical snapshots.
func cqCollision(touched map[string][]cqTouch, rec *state.Dispatch) *cqClash {
	var mine map[string]bool
	for _, t := range touched[rec.RepoName] {
		if t.feature == rec.Feature {
			mine = t.paths
			break
		}
	}
	if len(mine) == 0 {
		return nil
	}
	paths := make([]string, 0, len(mine))
	for p := range mine {
		paths = append(paths, p)
	}
	sort.Strings(paths)

	for _, p := range paths {
		var by []string
		for _, t := range touched[rec.RepoName] {
			if t.feature != rec.Feature && t.paths[p] {
				by = append(by, t.feature)
			}
		}
		if len(by) == 0 {
			continue
		}
		sort.Strings(by)
		return &cqClash{path: p, by: by[0], others: len(by) - 1}
	}
	return nil
}

// ---- passes -----------------------------------------------------------------------

// cqPassCounts tallies the prompts submitted to each dispatcher from the
// lifecycle event log, keyed by dispatcher id.
//
// This counts turns, not "repair rounds": nothing records how many times a
// dispatcher went back to fix its own work, so the view must not claim it does.
// It is why the column is headed TURN and not the design's P. A dispatcher
// launched without CLAUDE_DISPATCHER_ID has no attributed events and counts
// zero, which the view renders by leaving the cell empty.
//
// The log is append-only and grows without bound, so the parse is memoised on
// the file's size and mtime: a poll that finds nothing new re-reads nothing.
func cqPassCounts() map[string]int {
	path := filepath.Join(state.Dir(), "events.jsonl")
	fi, err := os.Stat(path)
	if err != nil {
		return nil
	}
	key := itoa(int(fi.Size())) + ":" + itoa(int(fi.ModTime().UnixNano()))

	passMu.Lock()
	defer passMu.Unlock()
	if key == passKey {
		return passCache
	}
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer func() { _ = f.Close() }()

	counts := map[string]int{}
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	for sc.Scan() {
		row := strings.TrimSpace(sc.Text())
		if row == "" || row[0] != '{' {
			continue
		}
		var ev state.Event
		if json.Unmarshal([]byte(row), &ev) != nil || ev.DispatcherID == "" {
			continue
		}
		if ev.Event == "UserPromptSubmit" {
			counts[ev.DispatcherID]++
		}
	}
	passKey, passCache = key, counts
	return counts
}

var (
	passMu    sync.Mutex
	passKey   string
	passCache map[string]int
)

// ---- running dispatchers -------------------------------------------------------------

// cqShipDetail says where a running dispatcher's PR stands. It is the SIGNAL
// cell's fact and never an escalation: the row it feeds exists because the hook
// state machine says the session is still working — often verifying the very
// change it just pushed — so an open green PR here is not evidence that anyone
// is being waited on. The moment the session actually stops with that PR open,
// hookcmd flips the record to needs-input, floorState reads "review", and the
// dispatcher moves to the queue half of the table; that row, not this one, is
// the merge ask.
//
// The design's other trigger, thrash, needs a check result sampled twice over
// time; gh.Checks is a point sample, so no trend is claimed and no arrow is
// drawn. A row with no PR has no detail rather than a filler one.
func cqShipDetail(forge string, rec *state.Dispatch) string {
	if rec.PRNumber > 0 && rec.PRState == "MERGED" {
		return "merged, deploying"
	}
	if rec.PRNumber == 0 || rec.PRState != "OPEN" || forge != "gh" {
		return ""
	}
	c := gh.PRChecksFor(rec.RepoPath, rec.PRNumber)
	switch {
	case c.Total == 0:
		return "pr open, no checks"
	case c.Failing > 0:
		return "ci · " + itoa(c.Failing) + " of " + itoa(c.Total) + " red"
	case c.Running > 0:
		return "ci · " + itoa(c.Passed) + " of " + itoa(c.Total) + " green"
	}
	return "green, unmerged"
}

// cqFanSignal is the fan-out's SIGNAL clause: how many subagents the session
// is running right now, shaped like the ci clause it sits beside. Live only —
// the cell reports what is happening, and the finished count is the meta
// line's fact (cqAgentsLine). Silence, not "0 live", when there is none.
func cqFanSignal(live int) string {
	if live <= 0 {
		return ""
	}
	return "fan-out · " + itoa(live) + " live"
}

// cqJoin glues signal clauses with the cell's separator, dropping the empty
// ones so a missing fact costs no punctuation.
func cqJoin(parts ...string) string {
	kept := parts[:0]
	for _, p := range parts {
		if p != "" {
			kept = append(kept, p)
		}
	}
	return strings.Join(kept, " · ")
}

// cqAgentsLine is the detail panel's subagent clause: the fan-out this turn,
// counted. While any run it leads with them; once they are all home it says
// what the turn used. A row with no fan-out says nothing — most dispatchers
// never spread, and "0 subagents" would be noise on every one of them.
func cqAgentsLine(r fleetRow) string {
	live, done := len(r.subLive), len(r.subDone)
	switch {
	case live > 0 && done > 0:
		return itoa(live) + " " + cqPluralAgents(live) + " live, " + itoa(done) + " done"
	case live > 0:
		return itoa(live) + " " + cqPluralAgents(live) + " live"
	case done > 0:
		return "fanned out " + itoa(done) + " " + cqPluralAgents(done)
	}
	return ""
}

func cqPluralAgents(n int) string {
	if n == 1 {
		return "subagent"
	}
	return "subagents"
}

// cqAgentsDetail is the fan-out by name for the detail panel: which agent
// types are out and which came home, e.g. "Explore ×2, Plan live ·
// code-reviewer ×3 done". Types are counted in first-seen order — the order
// the session spun them out.
func cqAgentsDetail(r fleetRow) string {
	return cqJoin(cqAgentsGroup(r.subLive, "live"), cqAgentsGroup(r.subDone, "done"))
}

// cqAgentsGroup folds a name list into "a ×2, b <state>".
func cqAgentsGroup(names []string, state string) string {
	if len(names) == 0 {
		return ""
	}
	order := make([]string, 0, len(names))
	count := map[string]int{}
	for _, n := range names {
		if count[n] == 0 {
			order = append(order, n)
		}
		count[n]++
	}
	for i, n := range order {
		if count[n] > 1 {
			order[i] = n + " ×" + itoa(count[n])
		}
	}
	return strings.Join(order, ", ") + " " + state
}

// cqLastWrite is when a session last emitted anything, taken from its
// transcript's mtime.
//
// UpdatedAt is not a substitute and must not be used alone here: it only moves
// when hookcmd.apply saves, and PostToolUse does not save unless it is clearing
// a block — so a dispatcher that has been editing files for ten minutes has an
// UpdatedAt ten minutes old, and showing that under an age column would answer a
// different question. The transcript file, which Claude Code appends to as the
// session emits, is the one honest liveness signal. Stat it, never parse it:
// the JSONL format is internal and version-unstable.
func cqLastWrite(path string) time.Time {
	if path == "" {
		return time.Time{}
	}
	fi, err := os.Stat(path)
	if err != nil {
		return time.Time{}
	}
	return fi.ModTime()
}

// ---- small helpers -------------------------------------------------------------------

// cqAge is floorAge with a seconds branch. The AGE column's whole point is
// sub-minute freshness, and floorAge collapses everything under a minute to
// "now" — which would render as "now" on every healthy row.
func cqAge(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	d := time.Since(t)
	if d < 0 {
		d = 0
	}
	switch {
	case d < time.Minute:
		return itoa(int(d/time.Second)) + "s"
	case d < time.Hour:
		return itoa(int(d/time.Minute)) + "m"
	case d < 24*time.Hour:
		return itoa(int(d/time.Hour)) + "h"
	default:
		return itoa(int(d/(24*time.Hour))) + "d"
	}
}

func cqPlural(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return itoa(n) + " " + many
}

// cqSentence renders a status reason as a sentence. Capitalising and closing a
// string the hook already wrote is a display transform, not new content.
func cqSentence(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	r := []rune(s)
	r[0] = unicode.ToUpper(r[0])
	switch r[len(r)-1] {
	case '.', '!', '?', ':', '…':
		return string(r)
	}
	return string(r) + "."
}
