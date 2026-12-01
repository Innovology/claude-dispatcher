package cockpit

// cq_derive_test.go covers the triage lens's derivation helpers — the pure
// functions that decide what each row claims and in what order the table puts
// it. They are the difference between an honest screen and a confident wrong
// one, so every branch is pinned here rather than reached incidentally through
// a render test.

import (
	"strings"
	"testing"
	"time"

	dispatchpkg "claude-dispatcher/internal/dispatch"
	"claude-dispatcher/internal/gh"
	"claude-dispatcher/internal/state"
)

func TestCQWantCoversEveryKind(t *testing.T) {
	cases := map[string]string{
		"permission": "approve a permission",
		"question":   "answer a question",
		"review":     "approve a merge",
		"turn-done":  "it finished a turn",
		"idle":       "it is waiting on you",
		"needs":      "it stopped",
		"":           "it stopped",
	}
	for kind, want := range cases {
		if got := cqWant(kind); got != want {
			t.Errorf("cqWant(%q) = %q, want %q", kind, got, want)
		}
	}
}

func TestCQKindFromRecord(t *testing.T) {
	cases := []struct {
		name, st, reason, want string
	}{
		{"blocked is a permission ask", "blocked", "", "permission"},
		{"blocked on a question is a question ask", "blocked", state.ReasonQuestion, "question"},
		{"an open PR is a merge ask", "review", "turn complete — waiting on you", "review"},
		{"finished turn", "needs", "turn complete — waiting on you", "turn-done"},
		// A turn that ended on a question while background work was still
		// running carries both facts, and is still a finished turn — so the
		// lead is matched as a prefix, not whole.
		{"finished turn with background work", "needs",
			state.ReasonTurnComplete + " · 2 background tasks still running", "turn-done"},
		{"idle at the prompt", "needs", "waiting for your next prompt", "idle"},
		{"anything else stopped", "needs", "something odd", "needs"},
	}
	for _, c := range cases {
		if got := cqKind(&state.Dispatch{StatusReason: c.reason}, c.st); got != c.want {
			t.Errorf("%s: cqKind = %q, want %q", c.name, got, c.want)
		}
	}
}

// A question and a permission prompt are two kinds so they can be worded
// differently, and for no other reason: the answer to either is a keypress in
// the pane, so everything the human can DO about them has to stay identical.
// This pins that — same urgency, same tone, same keys, and no reply line on
// either — so that a later edit wording them apart cannot quietly hand one of
// them an `r` that types at a menu, or drop it down the table.
func TestAMenuIsAMenuWhicheverKindItIs(t *testing.T) {
	const (
		perm = "permission"
		ques = "question"
	)
	if !cqMenu(perm) || !cqMenu(ques) {
		t.Fatal("both asks must count as menus; everything below follows from it")
	}

	if cqUrgency(fleetRow{ask: ques}) != cqUrgency(fleetRow{ask: perm}) {
		t.Error("a question must rank with a permission prompt — nothing moves until either is answered")
	}
	if cqUrgency(fleetRow{ask: ques}) >= cqUrgency(fleetRow{ask: "needs"}) {
		t.Error("a question must outrank a finished turn")
	}

	// Tone is taken from the floor state, which is "blocked" for both, so they
	// cannot drift apart — assert the shared answer rather than each kind's.
	if got := cqToneOf("blocked", gh.Checks{}, gh.Review{}, nil); got != "amber" {
		t.Errorf("a blocked row's tone = %q, want amber for both menus", got)
	}

	// The same record, so any difference in the keys is the kind's doing. Five
	// commits, because "mark shipped" appears only once there are some and a
	// menu must ask before it acts either way.
	rec := testRec("one", 5)
	keys := func(kind string) string {
		var ks []string
		for _, a := range cqActs(rec, kind) {
			ks = append(ks, a.k+":"+a.d)
		}
		return strings.Join(ks, " ")
	}
	if keys(ques) != keys(perm) {
		t.Errorf("acts differ: question %q, permission %q", keys(ques), keys(perm))
	}
	if strings.Contains(keys(ques), "r:") {
		t.Errorf("a question offers r reply (%q) — typing at a menu picks its options", keys(ques))
	}
	// Mid-turn, so y is the override and asks before it acts.
	rec.Status = state.StatusBlocked
	for _, a := range cqActs(rec, ques) {
		if a.k == "y" && a.confirm == "" {
			t.Errorf("a question's y (%q) marks it shipped without asking — the session is mid-turn", a.d)
		}
	}
	for _, ask := range []string{perm, ques} {
		if replyable(fleetRow{kind: "queue", ask: ask}) {
			t.Errorf("%s must not open a reply line", ask)
		}
	}

	// And the one thing that must NOT match: what the row says.
	if cqWant(ques) == cqWant(perm) {
		t.Errorf("both menus say %q — the kinds exist to be worded apart", cqWant(ques))
	}
	lead := func(kind, reason string) string {
		return cqLeadOf(&snapshot{saidBy: map[string]string{}},
			&state.Dispatch{StatusReason: reason}, kind)
	}
	// The record's own reason leads where there is one, which is how the
	// detail says where to answer; with none, the fallbacks differ too.
	if got := lead(ques, state.ReasonQuestion); !strings.Contains(got, "question") {
		t.Errorf("question lead = %q, want the reason it was blocked on", got)
	}
	if lead(ques, "") == lead(perm, "") {
		t.Errorf("both menus fall back to %q", lead(ques, ""))
	}
}

func TestCQToneOfPrioritisesFailure(t *testing.T) {
	clash := &cqClash{path: "billing/seats.go", by: "other feature"}
	cases := []struct {
		name  string
		st    string
		ck    gh.Checks
		rv    gh.Review
		clash *cqClash
		want  string
	}{
		{"failing checks", "review", gh.Checks{Failing: 1}, gh.Review{}, nil, "red"},
		{"changes requested", "review", gh.Checks{}, gh.Review{ChangesRequested: 1}, nil, "red"},
		{"a collision", "needs", gh.Checks{}, gh.Review{}, clash, "red"},
		{"blocked", "blocked", gh.Checks{}, gh.Review{}, nil, "amber"},
		{"ordinary ask", "needs", gh.Checks{Passed: 4}, gh.Review{}, nil, "normal"},
	}
	for _, c := range cases {
		if got := cqToneOf(c.st, c.ck, c.rv, c.clash); got != c.want {
			t.Errorf("%s: cqToneOf = %q, want %q", c.name, got, c.want)
		}
	}
}

// The table's order is the whole point of the lens: what wants you sorts above
// what does not, then a permission ask outranks everything, then severity, then
// whoever has waited longest.
func TestFleetSortOrder(t *testing.T) {
	now := time.Now()
	q := func(feature, ask, tone string, waited time.Time) fleetRow {
		return fleetRow{
			id: feature, kind: "queue", ask: ask, tone: tone, waited: waited,
			rank: fleetRank("queue", tone),
		}
	}
	rows := []fleetRow{
		{id: "clean", kind: "run", rank: fleetRank("run", "normal"), moved: now},
		q("normal-new", "needs", "normal", now.Add(-time.Minute)),
		{id: "quiet", kind: "run", rank: fleetRank("run", "normal"), moved: now.Add(-time.Hour)},
		q("red-old", "needs", "red", now.Add(-2*time.Hour)),
		q("permission", "permission", "normal", now),
		q("normal-old", "needs", "normal", now.Add(-3*time.Hour)),
		q("amber", "needs", "amber", now.Add(-time.Minute)),
	}
	fleetSort(rows)

	var order []string
	for _, r := range rows {
		order = append(order, r.id)
	}
	want := []string{"red-old", "permission", "amber", "normal-old", "normal-new", "quiet", "clean"}
	for i := range want {
		if order[i] != want[i] {
			t.Fatalf("fleetSort order = %v, want %v", order, want)
		}
	}
}

// Two identical polls must produce the same table. The cursor is a position in
// this slice, so a pair of rows that swapped between them would move the
// selection under the reader's hands — straight onto a row `x` would kill.
func TestFleetSortIsTotal(t *testing.T) {
	at := time.Now().Add(-time.Hour)
	rows := []fleetRow{
		{id: "c", kind: "queue", ask: "needs", tone: "normal", rank: 1, waited: at},
		{id: "a", kind: "queue", ask: "needs", tone: "normal", rank: 1, waited: at},
		{id: "b", kind: "run", rank: 2, moved: at},
		{id: "d", kind: "run", rank: 2, moved: at},
	}
	rev := []fleetRow{rows[3], rows[2], rows[1], rows[0]}
	fleetSort(rows)
	fleetSort(rev)
	for i := range rows {
		if rows[i].id != rev[i].id {
			t.Fatalf("two orderings of the same rows disagree: %v vs %v", rows, rev)
		}
	}
	if rows[0].id != "a" || rows[1].id != "c" {
		t.Errorf("an exact tie should break on id, got %v", rows)
	}
}

// The glyph legend in the help sheet is written against these ranks. There is
// deliberately no rank between the queue and running: the old ◆ "drifting"
// tier could only ever mark a running session whose green PR nobody had asked
// it to merge — a session that is busy, not waiting on a human. The state it
// meant to name (green PR, session stopped) is a "review" queue row by
// construction, so a running row is never anything louder than rank 2.
func TestFleetRankNamesTheThreeLiveStates(t *testing.T) {
	cases := []struct {
		name, kind, tone string
		want             int
	}{
		{"blocking", "queue", "red", 0},
		{"waiting", "queue", "amber", 1},
		{"running with a green unmerged PR", "run", "normal", 2},
		{"running clean", "run", "normal", 2},
		{"history", "past", "normal", fleetPastRank},
	}
	for _, c := range cases {
		if got := fleetRank(c.kind, c.tone); got != c.want {
			t.Errorf("%s: fleetRank = %d, want %d", c.name, got, c.want)
		}
	}
	// The glyph and its colour are read off the rank, never off the record's
	// status, so the two can never disagree with the legend.
	if fleetGlyph(0) != "●" || fleetGlyph(1) != "○" || fleetGlyph(2) != "·" || fleetGlyph(fleetPastRank) != "·" {
		t.Error("the rank glyphs do not match the help sheet's legend")
	}
	if fleetRankColor(0) != cRed || fleetRankColor(1) != cRed ||
		fleetRankColor(2) != cFaint || fleetRankColor(fleetPastRank) != cFaint {
		t.Error("rank colours: tone picks the glyph, rank picks the colour")
	}
}

func TestCQToneRankAndUrgency(t *testing.T) {
	if cqToneRank("red") >= cqToneRank("amber") || cqToneRank("amber") >= cqToneRank("normal") {
		t.Errorf("tone rank must order red < amber < normal")
	}
	if cqToneRank("nonsense") != cqToneRank("normal") {
		t.Errorf("an unknown tone should rank as normal")
	}
	if cqUrgency(fleetRow{ask: "permission"}) >= cqUrgency(fleetRow{ask: "needs"}) {
		t.Errorf("a permission ask must outrank everything else")
	}
}

func TestCQAgeUnits(t *testing.T) {
	now := time.Now()
	cases := []struct {
		in   time.Time
		want string
	}{
		{time.Time{}, ""},
		{now.Add(-6 * time.Second), "6s"},
		{now.Add(-5 * time.Minute), "5m"},
		{now.Add(-3 * time.Hour), "3h"},
		{now.Add(-2 * 24 * time.Hour), "2d"},
		{now.Add(time.Minute), "0s"}, // a clock skew into the future clamps
	}
	for _, c := range cases {
		if got := cqAge(c.in); got != c.want {
			t.Errorf("cqAge(%v) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestCQLeadColorByTone(t *testing.T) {
	cases := map[string]string{"red": cRed, "amber": cAmber, "normal": cDim, "": cDim}
	for tone, want := range cases {
		if got := cqLeadColor(tone); got != want {
			t.Errorf("cqLeadColor(%q) = %q, want %q", tone, got, want)
		}
	}
}

func TestCQLabelUppercasesAndNamesTheUnmapped(t *testing.T) {
	if got := cqLabel("shop"); got != "SHOP" {
		t.Errorf("cqLabel = %q", got)
	}
	if got := cqLabel(""); got != "OTHER" {
		t.Errorf("an unmapped product should read OTHER, got %q", got)
	}
}

// ---- v3: the chain, the goal, the status strip and the evidence -------------

// The goal row must never present a prompt as a completion criterion: without
// a recorded goal, the label says what the text actually is.
func TestCQGoalLabelsThePromptAsAPrompt(t *testing.T) {
	text, label := cqGoal(&state.Dispatch{Prompt: "Fix the retry window.\nThen add a test."})
	if label != "prompt" {
		t.Errorf("label = %q, want prompt — a brief is not a definition of done", label)
	}
	if text != "Fix the retry window." {
		t.Errorf("goal text = %q, want the prompt's first sentence", text)
	}
	if text, label = cqGoal(&state.Dispatch{}); text != "" || label != "goal" {
		t.Errorf("no prompt = (%q,%q), want an empty goal", text, label)
	}
}

// The turn count is dropped whole — separator included — when the event log has
// nothing attributed to the dispatcher.
func TestCQPassLineOmitsAnUncountedTurn(t *testing.T) {
	if got := cqPassLine(0); got != "" {
		t.Errorf("an uncounted turn = %q, want it omitted", got)
	}
	if got := cqPassLine(3); got != "turn 3" {
		t.Errorf("cqPassLine(3) = %q — it counts prompts, not repair rounds", got)
	}
}

// Context occupancy is real; the window it fills is not knowable from a model
// id, so no percentage is ever printed and an unread transcript says nothing.
func TestCQCtxLineStatesTheCountAndNeverAPercentage(t *testing.T) {
	got := cqCtxLine(fleetRow{ctxKnown: true, ctxTokens: 118_400, model: "opus-5"})
	if got != "118k context · opus-5" {
		t.Errorf("ctx line = %q", got)
	}
	if strings.Contains(got, "%") {
		t.Error("a percentage claims a denominator nobody measured")
	}
	if got := cqCtxLine(fleetRow{ctxTokens: 5000}); got != "" {
		t.Errorf("an unread transcript = %q, want it omitted", got)
	}
}

func TestCQShortModelTrimsTheDateStamp(t *testing.T) {
	if got := cqShortModel("claude-opus-5-20260401"); got != "opus-5" {
		t.Errorf("cqShortModel = %q", got)
	}
	if got := cqShortModel(""); got != "" {
		t.Errorf("an unknown model should stay empty, got %q", got)
	}
}

// A dispatcher we have read nothing from says nothing: the panel's status tail
// drops each clause whole when its source is unavailable, rather than printing
// a zero turn count or a context window nobody measured.
func TestFleetMetaSaysNothingItCannotSource(t *testing.T) {
	if got := fleetMeta(fleetRow{}); got != "" {
		t.Errorf("bare meta = %q, want every clause omitted", got)
	}
	full := fleetMeta(fleetRow{pass: 2, ctxKnown: true, ctxTokens: 9000, model: "opus-5"})
	if full != "turn 2 · 9k context · opus-5" {
		t.Errorf("meta = %q", full)
	}
	for _, never := range []string{"%", "of 200k", "auto"} {
		if strings.Contains(full, never) {
			t.Errorf("meta %q claims %q, which nothing measures", full, never)
		}
	}
}

// The chain is our inference from the last tool used, so it must be able to say
// "we do not know" — an empty phase lights no segment at all.
func TestCQChainLightsOnlyWhatIsKnown(t *testing.T) {
	lit := func(phase string) int {
		n := 0
		for _, sg := range cqChainSegs(phase) {
			if sg.hex == cWhite {
				n++
			}
		}
		return n
	}
	if lit("") != 0 {
		t.Error("an unknown phase must light nothing")
	}
	if lit("act") != 1 {
		t.Error("a known phase lights exactly its own segment")
	}
	if got := cqPhaseWord(""); got != "—" {
		t.Errorf("the STAGE cell for an unknown phase = %q, want a dash", got)
	}
}

// The repo cell drops a product prefix the PRODUCT column two cells to the left
// already said — but only when there is something left afterwards.
func TestFleetRepoStemsOnlyTheProductPrefix(t *testing.T) {
	cases := []struct{ repo, product, want string }{
		{"cortiva-api", "cortiva", "api"},
		{"CORTIVA-api", "cortiva", "api"},
		{"cortiva", "cortiva", "cortiva"},
		{"shop-api", "cortiva", "shop-api"},
		{"api", "", "api"},
	}
	for _, c := range cases {
		if got := fleetRepo(c.repo, c.product); got != c.want {
			t.Errorf("fleetRepo(%q,%q) = %q, want %q", c.repo, c.product, got, c.want)
		}
	}
}

// A session that started and has said nothing since is sitting on a startup
// prompt no hook reports — reported as a row reading "starting session" while
// the pane asked whether to trust the folder. It is a menu like the other two:
// first in the table, amber, enter to attach; only its words are its own.
func TestAStalledLaunchWantsYou(t *testing.T) {
	started := time.Now().Add(-dispatchpkg.LaunchStallAfter - 10*time.Second)
	rec := &state.Dispatch{ID: "s1", Feature: "find-mannequin", Status: state.StatusLaunching, SessionStartedAt: &started}
	if st := floorState(rec); st != "blocked" {
		t.Fatalf("floorState = %q, want blocked", st)
	}
	kind := cqKind(rec, "blocked")
	if kind != "startup" || !cqMenu(kind) {
		t.Fatalf("kind = %q (menu %v), want a startup menu", kind, cqMenu(kind))
	}
	if cqUrgency(fleetRow{ask: kind}) != cqUrgency(fleetRow{ask: "permission"}) {
		t.Error("a stalled launch must rank with the other menus")
	}
	keys := func(kind string) string {
		var ks []string
		for _, a := range cqActs(rec, kind) {
			ks = append(ks, a.k+":"+a.d)
		}
		return strings.Join(ks, " ")
	}
	if keys("startup") != keys("permission") {
		t.Errorf("acts differ: startup %q, permission %q", keys("startup"), keys("permission"))
	}
	if cqWant(kind) == cqWant("permission") {
		t.Error("a startup prompt is worded as a permission")
	}
	s := &snapshot{}
	if lead := cqLeadOf(s, rec, kind); !strings.Contains(lead, "startup prompt") {
		t.Errorf("lead with nothing recorded = %q", lead)
	}
	rec.StatusReason = state.ReasonUntrustedLaunch
	if lead := cqLeadOf(s, rec, kind); !strings.Contains(lead, "trust this worktree") {
		t.Errorf("lead for an untrusted launch = %q", lead)
	}
	// A conversation has no worktree: its dialog is about a folder it was
	// given, and the lead names that one rather than one it does not have.
	talk := *rec
	talk.Branchless = true
	if lead := cqLeadOf(s, &talk, kind); !strings.Contains(lead, "add a folder this conversation was given") {
		t.Errorf("lead for a conversation's untrusted folder = %q", lead)
	}

	fresh := time.Now().Add(-5 * time.Second)
	rec.SessionStartedAt = &fresh
	if st := floorState(rec); st != "working" {
		t.Errorf("a launch inside the threshold reads %q, want working", st)
	}
}

// A row whose launch never ran offers to start it again, not a resume that can
// only refuse — "never recorded a session id — there is nothing to resume" was
// the whole of what ⏎ did there.
func TestANeverStartedRowOffersToStartAgain(t *testing.T) {
	never := &state.Dispatch{Feature: "explore-code", Status: state.StatusExited, StatusReason: "did not start: …"}
	if acts := cqActs(never, "done"); len(acts) == 0 || acts[0].k != "⏎" || acts[0].d != "start again" {
		t.Errorf("acts = %+v", acts)
	}
	ran := &state.Dispatch{Feature: "robustness", Status: state.StatusExited, SessionID: "sess-1"}
	if acts := cqActs(ran, "done"); acts[0].d != "resume" {
		t.Errorf("a dispatcher with a conversation should resume it: %+v", acts[0])
	}
}

// DONE WHEN is on the record now, and it is the one text that is a goal.
func TestCQGoalPrefersTheRecordedGoal(t *testing.T) {
	text, label := cqGoal(&state.Dispatch{Prompt: "Fix the retry window.", Goal: "ci is green"})
	if text != "ci is green" || label != "goal" {
		t.Errorf("goal = (%q,%q), want the recorded DONE WHEN", text, label)
	}
}
