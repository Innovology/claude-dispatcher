package cockpit

// find_test.go covers `/` on triage, the session finder: what it searches,
// that it owns the keyboard, that enter does what enter does on the row it
// found, and that it is drawn over the table as a bar that opens downwards.

import (
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"

	"claude-dispatcher/internal/config"
	"claude-dispatcher/internal/keymap"
)

// findModel is the triage fixture — three live rows and one finished one —
// plus a session of the human's own, so every kind the finder lists is there.
func findModel(t *testing.T) model {
	t.Helper()
	m := cqModel(t)
	prevOwn, prevProducts := ownSessions, products
	t.Cleanup(func() { ownSessions, products = prevOwn, prevProducts })
	products = []product{{name: "alpha"}, {name: "beta"}}
	ownSessions = map[string][]ownSession{
		"alpha": {{name: "alpha__spike", socket: "find-test-no-such-server", repo: "alpha-api", path: "/src/alpha-api"}},
	}
	return m
}

func findType(m model, q string) model {
	for _, r := range q {
		m = press(m, string(r))
	}
	return m
}

func findNames(m model) []string {
	hits, _, _ := m.findHits()
	out := make([]string, 0, len(hits))
	for _, h := range hits {
		out = append(out, h.item.name)
	}
	return out
}

// `/` opens the bar on triage, and with nothing typed it lists the sessions in
// their own order: the live table first, most urgent first, then history, then
// the sessions of your own.
func TestFindOpensOnTriageInTableOrder(t *testing.T) {
	m := findModel(t)
	m = press(m, "/")
	if !m.findOpen {
		t.Fatal("/ on triage should open the session finder")
	}
	got := strings.Join(findNames(m), ",")
	if got != "one,two,three,four,alpha__spike" {
		t.Errorf("with nothing typed the bar lists %s, want the table's order then history then your own", got)
	}
}

// Every letter is the query's. The triage keys beneath kill and ship, and a
// finder that let `x` through would kill the row under the cursor mid-query.
func TestFindOwnsTheKeyboard(t *testing.T) {
	m := findModel(t)
	m = press(m, "/")
	for _, k := range []string{"x", "y", "s", "t", "q", "1", "?", ":", "h", "d"} {
		m = press(m, k)
	}
	if m.findText != "xystq1?:hd" {
		t.Fatalf("query = %q, want every key typed into it", m.findText)
	}
	if m.cqFlash != "" || m.lens != "floor" || m.helpOpen || m.paletteOpen || m.cqDispatch {
		t.Errorf("a key typed into the finder reached the screen beneath it: flash %q, lens %q", m.cqFlash, m.lens)
	}
	if got := fleetFeatures(m); got != "one,two,three" {
		t.Errorf("the table changed under the finder: %s", got)
	}
}

// The ranking is fzf's, over the name and the repo, and at most findMax hits
// are shown however many match.
func TestFindRanksByNameAndRepo(t *testing.T) {
	m := findModel(t)
	m = press(m, "/")
	m = findType(m, "four")
	if got := findNames(m); len(got) == 0 || got[0] != "four" {
		t.Errorf("\"four\" should find the finished dispatcher first, got %v", got)
	}
	m = press(m, "ctrl+u")
	m = findType(m, "spike")
	if got := findNames(m); len(got) != 1 || got[0] != "alpha__spike" {
		t.Errorf("a session of your own should be found by its name, got %v", got)
	}
	m = press(m, "ctrl+u")
	m = findType(m, "beta-svc")
	if got := findNames(m); len(got) != 1 || got[0] != "two" {
		t.Errorf("a dispatcher should be found by its repo, got %v", got)
	}

	// Many matches still open to findMax.
	var many []fleetRow
	for i := 0; i < 12; i++ {
		many = append(many, fleetRow{id: "m" + itoa(i), kind: "run", rank: 2, feature: "match " + itoa(i), repo: "r"})
	}
	fleet = many
	m = press(m, "ctrl+u")
	m = findType(m, "match")
	hits, matched, of := m.findHits()
	if len(hits) != findMax || matched != 12 || of != 13 {
		t.Errorf("hits %d of %d matched of %d, want %d shown of 12 matched of 13", len(hits), matched, of, findMax)
	}
}

// A placeholder row is a dispatch with no record behind it — nothing to open —
// so the finder does not list one.
func TestFindSkipsPlaceholders(t *testing.T) {
	m := findModel(t)
	m.pending = []pendingDispatch{{feature: "landing", repo: "alpha-api", since: time.Now()}}
	if !isPendingID(m.fleetAll()[0].id) {
		t.Fatal("fixture: the placeholder should lead the table")
	}
	m = press(m, "/")
	for _, n := range findNames(m) {
		if n == "landing" {
			t.Error("a placeholder has no session to open and must not be listed")
		}
	}
}

// The arrows move the selection, and it stays on the session it is on when a
// reload re-ranks the list beneath it.
func TestFindArrowsMoveAndTheSelectionIsHeldByKey(t *testing.T) {
	m := findModel(t)
	m = press(m, "/")
	m = press(m, "down")
	m = press(m, "down")
	hits, _, _ := m.findHits()
	if got := hits[m.findCursor(hits)].item.name; got != "three" {
		t.Fatalf("two downs should be on the third session, got %q", got)
	}
	m = press(m, "up")
	if got := hits[m.findCursor(hits)].item.name; got != "two" {
		t.Fatalf("up should go back one, got %q", got)
	}
	// ctrl+n / ctrl+p are fzf's own motion and work the same.
	m = press(m, "ctrl+n")
	m = press(m, "ctrl+p")
	if got := hits[m.findCursor(hits)].item.name; got != "two" {
		t.Fatalf("ctrl+n then ctrl+p should come back to two, got %q", got)
	}
	// The top and the bottom hold rather than wrap.
	for range 10 {
		m = press(m, "up")
	}
	hits, _, _ = m.findHits()
	if got := hits[m.findCursor(hits)].item.name; got != "one" {
		t.Errorf("up past the top should stay on the first, got %q", got)
	}
	m = press(m, "down")

	// A reload that puts a new row at the top must not move the selection off
	// the session the human was on.
	fleet = append([]fleetRow{{id: "id-new", kind: "queue", rank: 0, feature: "zero", repo: "alpha-api",
		acts: []cqAct{{k: "⏎", d: "attach", ok: "attaching…", keep: true}}}}, fleet...)
	hits, _, _ = m.findHits()
	if got := hits[m.findCursor(hits)].item.name; got != "two" {
		t.Errorf("a reload moved the selection to %q, want it held on two", got)
	}
	// And typing starts the selection again at the best hit.
	m = findType(m, "thr")
	hits, _, _ = m.findHits()
	if got := hits[m.findCursor(hits)].item.name; got != "three" {
		t.Errorf("a new query should select its best hit, got %q", got)
	}
}

// Enter on a live dispatcher runs the act enter runs on its row — attach — and
// leaves the cursor on it, so coming back lands where you went in.
func TestFindEnterRunsTheRowsOwnAct(t *testing.T) {
	m := findModel(t)
	m = m.fleetSetFilter("wants you") // three is running, so this hides it
	m = press(m, "/")
	m = findType(m, "three")
	next, cmd := m.handleKey("enter")
	m = next.(model)
	if m.findOpen || m.findText != "" {
		t.Error("enter should close the bar and forget the query")
	}
	if cmd == nil {
		t.Fatal("enter should return the act's command")
	}
	if m.cqFlash != "attaching to alpha-web session…" {
		t.Errorf("flash = %q, want the row's own attach act", m.cqFlash)
	}
	if m.fleetFilter() != "all" {
		t.Errorf("filter = %q: a row the filter hid must be put back on the table", m.fleetFilter())
	}
	if r, ok := m.fleetSel(); !ok || r.id != "id-three" {
		t.Errorf("the cursor should be left on the row that was opened, got %q", r.id)
	}
}

// Enter on a finished dispatcher resumes it, on the history table, where the
// row is.
func TestFindEnterOnHistoryResumes(t *testing.T) {
	m := findModel(t)
	m = press(m, "/")
	m = findType(m, "four")
	next, cmd := m.handleKey("enter")
	m = next.(model)
	if cmd == nil || m.cqFlash != "resuming \"four\"…" {
		t.Fatalf("flash = %q, want the row's resume", m.cqFlash)
	}
	if m.fleetFilter() != fleetHistory {
		t.Errorf("filter = %q, want history — the table the row is on", m.fleetFilter())
	}
	if r, ok := m.fleetSel(); !ok || r.id != "id-four" {
		t.Errorf("the cursor should be on the resumed row, got %q", r.id)
	}
}

// On the history table the finder searches history: with nothing typed it is
// the top of that table, a live dispatcher is not in it to be found, and enter
// resumes the hit where it sits. The live rows coming first there put the
// table the human had just left between them and what they went to find.
func TestFindOnHistorySearchesHistory(t *testing.T) {
	m := findModel(t)
	older := fleet[3]
	older.id, older.feature, older.repo, older.signal = "id-five", "five", "beta-svc", "stopped"
	older.acts = []cqAct{{k: "⏎", d: "resume", ok: "resuming \"five\"…", keep: true}}
	older.moved = older.moved.Add(-48 * time.Hour)
	fleet = append(fleet, older)

	m = press(m, "h")
	m = press(m, "/")
	if !m.findOpen {
		t.Fatal("/ on history should open the finder")
	}
	if got := strings.Join(findNames(m), ","); got != "four,five" {
		t.Errorf("with nothing typed the bar lists %s, want history and only history, newest first", got)
	}
	view := ansi.Strip(m.View())
	if !strings.Contains(view, "find in history") {
		t.Error("the bar should say it is searching history")
	}
	if !strings.Contains(view, "merged · 3h") || strings.Contains(view, "history · 3h") {
		t.Error("a history hit should say how it ended, not that it is history")
	}

	m = findType(m, "one")
	if hits, _, _ := m.findHits(); len(hits) != 0 {
		t.Errorf("a live dispatcher was found from history: %v", findNames(m))
	}
	m = press(m, "ctrl+u")
	m = findType(m, "five")
	next, cmd := m.handleKey("enter")
	m = next.(model)
	if cmd == nil || m.cqFlash != "resuming \"five\"…" {
		t.Fatalf("flash = %q, want the row's resume", m.cqFlash)
	}
	if r, ok := m.fleetSel(); !ok || r.id != "id-five" || m.fleetFilter() != fleetHistory {
		t.Errorf("the cursor should be on the resumed row in history, got %q on %q", r.id, m.fleetFilter())
	}

	// Closed, the next / from the live table is a search of everything again.
	m = press(m, "h")
	m = press(m, "/")
	if got := findNames(m); len(got) == 0 || got[0] != "one" {
		t.Errorf("from the live table the finder should list everything, got %v", got)
	}
}

// On the product panel's history tab `/` finds in that product's history: all
// of it, the dispatchers older than the tab draws included, and none of
// another product's. Enter is the tab's own — the resume line — with the
// cursor put on the row where the tab has one.
func TestFindOnThePanelsHistoryTab(t *testing.T) {
	saved := captureVars()
	defer restoreVars(saved)

	// The collector's two lists (TestHistoryIsCappedAndSaysWhatItCut): the
	// whole of each product's past, and the tab's share of it.
	total := historyMax + 3
	var acme []historyItem
	for i := 0; i < total; i++ {
		name := "feature " + itoa(i)
		if i == total-1 {
			name = "ancient import" // past the tab's cut
		}
		acme = append(acme, historyItem{id: "r" + itoa(i), feature: name, repo: "acme-hq",
			at: itoa(i+1) + "h ago", ended: "stopped", session: "sess-" + itoa(i)})
	}
	beta := []historyItem{{id: "other", feature: "elsewhere", repo: "beta-svc", at: "1h ago", ended: "merged", session: "sess-other"}}
	products = []product{{name: "beta"}, {name: "acme"}}
	productPast = map[string][]historyItem{"acme": acme, "beta": beta}
	productHistory = map[string][]historyItem{"acme": acme[:historyMax], "beta": beta}

	m := newModel()
	m.width, m.height = 160, 50
	m.lens, m.rightTab, m.productCursor = "product", "overview", 1
	if m = press(m, "/"); m.findOpen {
		t.Fatal("/ opened the finder on the overview tab; it belongs to the history tab")
	}
	m = press(m, "H")
	if !strings.Contains(ansi.Strip(m.View()), "/ find") {
		t.Error("the history tab's footer should offer / find")
	}
	m = press(m, "/")
	if !m.findOpen || m.findIn != findInPanel {
		t.Fatalf("/ on the history tab should open the finder over it: open %v, in %q", m.findOpen, m.findIn)
	}
	if got := strings.Join(findNames(m), ","); got != "feature 0,feature 1,feature 2,feature 3,feature 4" {
		t.Errorf("with nothing typed the bar lists %s, want the top of the tab", got)
	}
	view := ansi.Strip(m.View())
	if !strings.Contains(view, "find in history") || !strings.Contains(view, "⏎ resume") {
		t.Error("the bar should say it searches history, and the footer that enter resumes")
	}
	if _, _, of := m.findHits(); of != total {
		t.Errorf("the finder searches %d, want all %d of this product's, the cut ones too", of, total)
	}

	m = findType(m, "elsewhere")
	if hits, _, _ := m.findHits(); len(hits) != 0 {
		t.Error("another product's dispatcher was found from this one's history")
	}

	// Older than the tab draws: no row for the cursor, and the line opens on it.
	m = press(m, "ctrl+u")
	m = findType(m, "ancient")
	m = press(m, "enter")
	if m.findOpen || !m.resumeOpen || m.resumeAt == nil || m.resumeAt.feature != "ancient import" {
		t.Fatalf("enter should put the resume line up for the hit: find %v, resume %v %+v", m.findOpen, m.resumeOpen, m.resumeAt)
	}
	if m.lens != "product" || m.historyCursor != 0 {
		t.Errorf("enter should stay on the panel with the cursor where it was: lens %q, cursor %d", m.lens, m.historyCursor)
	}
	m = press(m, "esc")

	// On the tab: the cursor goes to it.
	m = press(m, "/")
	m = findType(m, "feature 12")
	m = press(m, "enter")
	if !m.resumeOpen || m.resumeAt.feature != "feature 12" || m.historyCursor != 12 {
		t.Errorf("enter should open the line on the row under the cursor: %+v, cursor %d", m.resumeAt, m.historyCursor)
	}
}

// Enter on a session of your own jumps in. There is no server for it in a
// test, so the attach says so — which is the attach having been asked.
func TestFindEnterOnYourOwnSessionJumpsIn(t *testing.T) {
	m := findModel(t)
	m = press(m, "/")
	m = findType(m, "spike")
	if v := m.findVerb(func() []findHit { h, _, _ := m.findHits(); return h }()); v != "jump in" {
		t.Errorf("footer verb = %q, want jump in", v)
	}
	m = press(m, "enter")
	if m.findOpen {
		t.Error("enter should close the bar")
	}
	if m.notice != "no live session to attach to" {
		t.Errorf("notice = %q, want the attach to have been tried", m.notice)
	}
	if m.cqFlash != "" {
		t.Error("a session of your own is not a row: nothing on the table should flash")
	}
}

// With nothing matching, enter keeps the bar and the query: the human is about
// to correct it. esc closes it and forgets it.
func TestFindEnterWithNoMatchKeepsTheQuery(t *testing.T) {
	m := findModel(t)
	m = press(m, "/")
	m = findType(m, "zzzz")
	m = press(m, "enter")
	if !m.findOpen || m.findText != "zzzz" {
		t.Fatalf("enter with no match closed the bar or lost the query: open %v, %q", m.findOpen, m.findText)
	}
	if !strings.Contains(ansi.Strip(m.View()), "no match") {
		t.Error("the bar should say there is no match")
	}
	m = press(m, "esc")
	if m.findOpen || m.findText != "" {
		t.Error("esc should close the bar and forget the query")
	}
	if m = press(m, "/"); m.findText != "" {
		t.Error("the next / is a new question")
	}
}

// With nothing in flight the dispatch form stands in for the table, and `/`
// still opens the finder — history and your own sessions are what is left to
// find. On a form the human opened with `d`, `/` is a character.
func TestFindFromTheStandInFormButNotFromAnOpenedOne(t *testing.T) {
	m := findModel(t)
	fleet = []fleetRow{fleet[3]} // only the finished one
	if !m.cqFormOn() {
		t.Fatal("fixture: with nothing in flight the form should stand in")
	}
	m = press(m, "/")
	if !m.findOpen {
		t.Fatal("/ on the stand-in form should open the finder")
	}
	m = findType(m, "four")
	m = press(m, "enter")
	if m.fleetFilter() != fleetHistory || m.cqFlash == "" {
		t.Errorf("enter should resume on history: filter %q, flash %q", m.fleetFilter(), m.cqFlash)
	}

	m = findModel(t)
	m = press(m, "d")
	m = press(m, "/")
	if m.findOpen {
		t.Error("on a form opened with d, / is text")
	}
	if m.dxFilter != "/" {
		t.Errorf("the slash should have gone into the repo filter, got %q", m.dxFilter)
	}
}

// The finder is search.open on triage, so it moves with the rest of `/` when
// that is rebound.
func TestFindFollowsTheSearchRebind(t *testing.T) {
	m := keymapFixture(t, map[string]string{"search.open": "ctrl+f"})
	installFleetFixture(t)
	m.width, m.height = 130, 40
	m = press(m, "/")
	if m.findOpen {
		t.Fatal("/ should not open the finder once search.open has left it")
	}
	m = press(m, "ctrl+f")
	if !m.findOpen {
		t.Fatal("ctrl+f should open the finder once search.open is bound to it")
	}
	if !strings.Contains(m.findFooter(), "esc closes") {
		t.Error("the footer should name the finder's keys while it is up")
	}
	m = press(m, "esc")
	if !strings.Contains(m.cqFooterHelp(), "ctrl+f find") {
		t.Errorf("the triage footer should name the finder's key as bound: %q", m.cqFooterHelp())
	}
}

// The palette opens the finder from any lens, and enter on a dispatcher there
// takes the screen to triage, where its act runs.
func TestFindFromThePaletteOnAnotherLens(t *testing.T) {
	m := findModel(t)
	m.cfg = &config.Config{Products: map[string][]string{}}
	m = press(m, "2")
	m = press(m, ":")
	m = findType(m, "find")
	m = press(m, "enter")
	if !m.findOpen || m.lens != "products" {
		t.Fatalf("the palette's find should open the bar over this lens: open %v, lens %q", m.findOpen, m.lens)
	}
	m = findType(m, "one")
	m = press(m, "enter")
	if m.lens != "floor" {
		t.Errorf("lens = %q, want triage — where the act runs and shows", m.lens)
	}
	if m.cqFlash == "" {
		t.Error("the row's act should have run")
	}
}

// The bar is drawn over the table, not instead of it: the table's rows above it
// are still there, the screen is no taller or wider, and the line being typed
// on does not move as the hits come and go beneath it.
func TestFindIsDrawnOverTheTable(t *testing.T) {
	for _, w := range smokeWidths {
		m := findModel(t)
		m.width, m.height = w, 36
		m = press(m, "/")
		out := m.View()
		renderClean(t, m, "finder @"+itoa(w))
		plain := ansi.Strip(out)
		lines := strings.Split(plain, "\n")
		for i, ln := range lines {
			if d := dispWidth(ln); d > w {
				t.Fatalf("@%d line %d is %d wide: %q", w, i, d, ln)
			}
		}
		if !strings.Contains(plain, "find a session") {
			t.Fatalf("@%d the bar is not drawn", w)
		}
		if !strings.Contains(plain, "approve a permission") {
			t.Errorf("@%d the table under the bar should still be drawn", w)
		}
		queryLine := func(s string) int {
			for i, ln := range strings.Split(s, "\n") {
				if strings.Contains(ln, "│ / ") {
					return i
				}
			}
			return -1
		}
		before := queryLine(plain)
		m = findType(m, "zzzz") // no hits: the box is only the bar
		after := queryLine(ansi.Strip(m.View()))
		if before < 0 || before != after {
			t.Errorf("@%d the query line moved from %d to %d as the hits changed", w, before, after)
		}
		renderClean(t, m, "finder, no hits @"+itoa(w))
	}
}

// Tiny terminals still render without overflowing.
func TestFindRendersOnATinyTerminal(t *testing.T) {
	for _, sz := range [][2]int{{30, 10}, {12, 6}, {80, 8}} {
		m := findModel(t)
		m.width, m.height = sz[0], sz[1]
		m = press(m, "/")
		renderClean(t, m, "tiny finder")
	}
}

// When the screen is too short for every hit, the ones drawn are the ones
// around the selection: the row marked is the row enter opens.
func TestFindShortScreenKeepsTheSelectionDrawn(t *testing.T) {
	m := findModel(t)
	m = press(m, "/")
	for range 4 {
		m = press(m, "down") // onto the fifth: alpha__spike
	}
	box := ansi.Strip(strings.Join(m.findBox(60, 2), "\n"))
	if !strings.Contains(box, "▸   alpha__spike") {
		t.Errorf("the selected hit should be drawn, marked, in a two-row box:\n%s", box)
	}
	if strings.Contains(box, "one") {
		t.Errorf("a two-row box should draw the hits around the selection, not the top:\n%s", box)
	}
}

// A line drawn over another keeps what is either side of it, colours and all,
// and is exactly as wide as the line it replaced.
func TestOverlayLineKeepsBothSides(t *testing.T) {
	base := fg(cRed, "abcdefghij") + fg(cGreen, "klmnopqrst")
	out := overlayLine(base, "XXXX", 8, 4, 20)
	if got := ansi.Strip(out); got != "abcdefghXXXXmnopqrst" {
		t.Errorf("overlay = %q", got)
	}
	if !strings.Contains(out, "\x1b[") {
		t.Error("the colours either side should survive")
	}
	// A wide character straddling either edge leaves a space, not a shift:
	// everything else stays in its column.
	for _, tc := range []struct {
		base string
		left int
		want string
	}{
		{"aaaaaaa界bbbb", 8, "aaaaaaa XXbbb"}, // 界 across the left edge
		{"aaaaa界bbbbbb", 4, "aaaaXX bbbbbb"}, // 界 across the right edge
	} {
		out = overlayLine(tc.base, "XX", tc.left, 2, dispWidth(tc.base))
		if got := ansi.Strip(out); got != tc.want {
			t.Errorf("overlay over %q = %q, want %q", tc.base, got, tc.want)
		}
	}
}

// The help sheet lists the finder under search, with the key it answers to.
func TestFindIsOnTheHelpSheet(t *testing.T) {
	m := newModel()
	var found bool
	for _, b := range m.keys.Bindings() {
		if b.Action == "search.open" && b.Scope == keymap.Fleet {
			found = strings.Contains(b.Help, "find a session")
		}
	}
	if !found {
		t.Fatal("search.open should be bound on triage with the finder's help line")
	}
	for _, sec := range m.helpSections() {
		for _, r := range sec.keys {
			if strings.Contains(r.d, "find a session") {
				return
			}
		}
	}
	t.Error("the help sheet does not list the finder")
}
