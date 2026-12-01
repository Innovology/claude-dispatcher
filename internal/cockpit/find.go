package cockpit

// find.go is `/` on the triage lens: a search bar in the middle of the screen
// that finds a session by name and opens it.
//
// The triage table is ranked by what needs you, which is the right order for
// working it and the wrong one for finding a particular dispatcher: the one you
// want is wherever its status put it, or in history, or not on this table at
// all because it is a session you started yourself. j/k to it is a walk, and
// `h` then j/k is a longer one. A name is how a person remembers a session, so
// the finder is a name search over every session the cockpit can open:
//
//   - the live table, in its own order (most urgent first);
//   - history, newest first;
//   - the sessions of your own in the product's repos (ADR 0015).
//
// The order is the tie-break. fzf ranks by score and then by length, and only
// then by position, so a live dispatcher wins a tie against a finished one of
// the same name.
//
// The bar sits in the middle of the screen over the lens, and the hits open
// downwards from it, at most findMax of them — the noice.nvim shape the
// feature was asked for in. It is drawn over the table rather than instead of
// it: the table is the context, and the bar is a question asked of it.
//
// Opened on a history list it is a search of history, and nothing else: the
// finished dispatchers, newest first, so with nothing typed the bar is the top
// of the list it was opened over. Listing the live table first there put five
// dispatchers that were not in history between the human and the one they had
// gone to history to find. On triage's history table that is every finished
// dispatcher; on the product panel's history tab it is that product's, all of
// them, the older ones the tab cuts at historyMax included, and enter does
// what enter does on the tab: the resume line.
//
// Enter does what enter does on that row — the very act the row offers, run
// through the same path (cqStartFlash), so attach, resume and "start again"
// are not re-implemented here and cannot drift from the table. The cursor is
// left on the row, and the table filtered so it can show it, so coming back
// from the session lands where you went in. A session of your own is jumped
// into, as enter on the product panel's sessions tab does.

import (
	"sort"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"

	"claude-dispatcher/internal/fuzzy"
	"claude-dispatcher/internal/supervisor"
)

// findMax is how many hits the bar opens to. It is a short list on purpose:
// the finder is for the one session you can name, and a long one would be the
// table again, in a worse order.
const findMax = 5

// Where the finder was opened, which decides what it searches.
const (
	// findInAll is every session the cockpit can open: `/` on the live table,
	// on the form that stands in for an empty one, and the palette's find.
	findInAll = ""
	// findInHistory is the history table's own rows: `/` with triage's
	// history filter on.
	findInHistory = "history"
	// findInPanel is the product panel's history tab: that product's finished
	// dispatchers, all of them, including the older ones the tab cuts.
	findInPanel = "panel"
)

// findItem is one session the finder can open.
type findItem struct {
	// key holds the cursor across a re-rank or a reload: "d:"+id for a
	// dispatcher, "s:"+socket+"/"+name for a session of your own, because the
	// same name on two servers is two sessions.
	key string
	// name and where are what is matched and drawn: the feature (or session
	// name) and the repo it is in.
	name, where string

	// row is the dispatcher's table row, own the session of your own and hist
	// the product panel's history row; only the one the item is is set.
	row    fleetRow
	isOwn  bool
	own    ownSession
	isHist bool
	hist   historyItem
	status string
}

// text is what the matcher sees: the name, then the repo, because both are how
// a session is referred to — "the fzf one", "the one in player-app".
func (it findItem) text() string {
	if it.where == "" {
		return it.name
	}
	return it.name + " " + it.where
}

// findHit is an item that matched, with where it matched split onto the two
// halves the row draws them in.
type findHit struct {
	item          findItem
	litName, litW map[int]bool
}

// findItems is every session the finder can open from where it was opened, in
// tie-break order.
func (m model) findItems() []findItem {
	var out []findItem
	if m.findIn == findInPanel {
		for _, h := range productPast[m.productFocusName()] {
			out = append(out, findItem{
				key: "h:" + h.id, name: h.feature, where: h.repo,
				isHist: true, hist: h, status: h.ended + " · " + strings.TrimSuffix(h.at, " ago"),
			})
		}
		return out
	}
	if m.findIn == findInHistory {
		for _, r := range m.fleetPast() {
			it := fleetFindItem(r)
			// Every row here is history, so saying so says nothing: how it
			// ended (deployed, merged, stopped) is the row's own signal.
			it.status = r.signal
			if it.status == "" {
				it.status = "finished"
			}
			if !r.moved.IsZero() {
				it.status += " · " + cqAge(r.moved)
			}
			out = append(out, it)
		}
		return out
	}
	for _, r := range m.fleetAll() {
		// A placeholder is a dispatch that has no record yet, or a launch that
		// never made one: there is no session behind it to open.
		if isPendingID(r.id) {
			continue
		}
		out = append(out, fleetFindItem(r))
	}
	for _, r := range m.fleetPast() {
		out = append(out, fleetFindItem(r))
	}
	for _, s := range ownSessionsAll() {
		out = append(out, findItem{
			key: "s:" + s.socket + "/" + s.name, name: s.name, where: s.repo,
			isOwn: true, own: s, status: "your session",
		})
	}
	return out
}

// fleetFindItem is a dispatcher as the finder lists it. The status is the
// table's own reading, shortened to what fits beside a name.
func fleetFindItem(r fleetRow) findItem {
	status := r.signal
	switch r.kind {
	case "run":
		status = "running"
	case "parked":
		status = "parked"
	case "done":
		status = "finished"
	case "past":
		status = "history"
		if !r.moved.IsZero() {
			status += " · " + cqAge(r.moved)
		}
	}
	if status == "" {
		status = "waiting on you"
	}
	return findItem{key: "d:" + r.id, name: r.feature, where: r.repo, row: r, status: status}
}

// ownSessionsAll is every session of your own, product by product in the
// portfolio's order and the unassigned bucket last — the order the products
// lens lists them in, so the same session is found in the same place.
func ownSessionsAll() []ownSession {
	seen := map[string]bool{}
	var keys []string
	for _, p := range products {
		if !seen[p.name] {
			seen[p.name] = true
			keys = append(keys, p.name)
		}
	}
	var rest []string
	for p := range ownSessions {
		if !seen[p] && p != clUnassigned {
			rest = append(rest, p)
		}
	}
	sort.Strings(rest)
	keys = append(keys, rest...)
	if !seen[clUnassigned] {
		keys = append(keys, clUnassigned)
	}
	var out []ownSession
	for _, p := range keys {
		out = append(out, ownSessions[p]...)
	}
	return out
}

// findHits is what the bar shows: with nothing typed, the first findMax
// sessions in their own order — the top of the table, which is where a session
// you are about to open usually is — and with a query, fzf's best findMax.
// matched is how many matched at all and of is how many there are, for the
// count beside the query; with nothing typed every session matches.
func (m model) findHits() (hits []findHit, matched, of int) {
	items := m.findItems()
	if strings.TrimSpace(m.findText) == "" {
		for i := 0; i < len(items) && i < findMax; i++ {
			hits = append(hits, findHit{item: items[i]})
		}
		return hits, len(items), len(items)
	}
	texts := make([]string, len(items))
	for i, it := range items {
		texts[i] = it.text()
	}
	ranked := fuzzy.Rank(m.findText, texts)
	for i := 0; i < len(ranked) && i < findMax; i++ {
		it := items[ranked[i].Index]
		hits = append(hits, splitFindHit(it, ranked[i].Pos))
	}
	return hits, len(ranked), len(items)
}

// splitFindHit puts each matched position on the half of the row it is drawn
// in. The matcher saw "<name> <where>", so a position past the name and its
// space is a position in the repo, offset by both.
func splitFindHit(it findItem, pos []int) findHit {
	h := findHit{item: it, litName: map[int]bool{}, litW: map[int]bool{}}
	n := len([]rune(it.name))
	for _, p := range pos {
		switch {
		case p < n:
			h.litName[p] = true
		case p > n:
			h.litW[p-n-1] = true
		}
	}
	return h
}

// findCursor is which hit the selection is on, held by the item's key so a
// reload that re-ranks the list under it does not move it; a key that has left
// the list falls back to the top.
func (m model) findCursor(hits []findHit) int {
	for i, h := range hits {
		if h.item.key == m.findSel {
			return i
		}
	}
	return 0
}

// findStart opens the bar, empty, with the selection on the first session, to
// search what in names (findInAll, findInHistory).
func (m model) findStart(in string) model {
	m.findOpen, m.findText, m.findSel, m.findIn = true, "", "", in
	return m
}

// findClose puts the bar away and forgets the query: the next `/` is a new
// question, and a stale query would answer it before it was asked.
func (m model) findClose() model {
	m.findOpen, m.findText, m.findSel, m.findIn = false, "", "", findInAll
	return m
}

// updateFind is the whole of the bar's keyboard. It owns every key while it is
// up, because every letter is text: the triage keys beneath — x kills, y ships
// — must never be reachable from a query.
//
// The motion keys are fzf's and the arrows: up/down, ctrl+p/ctrl+n and
// ctrl+k/ctrl+j. They are not the keymap's, for the same reason a query's
// letters are not: rebinding must not change what can be typed into it.
func (m model) updateFind(k string) (model, tea.Cmd) {
	hits, _, _ := m.findHits()
	at := m.findCursor(hits)
	switch k {
	case "esc":
		return m.findClose(), nil
	case "enter":
		if len(hits) == 0 {
			// Nothing to open. The bar says "no match" already, and closing it
			// would throw away the query the human is about to correct.
			return m, nil
		}
		return m.findOpenItem(hits[at].item)
	case "up", "ctrl+p", "ctrl+k":
		if at > 0 {
			m.findSel = hits[at-1].item.key
		}
		return m, nil
	case "down", "ctrl+n", "ctrl+j":
		if at < len(hits)-1 {
			m.findSel = hits[at+1].item.key
		}
		return m, nil
	}
	if q, ok := editQuery(m.findText, k, m.key); ok {
		if q != m.findText {
			// A new query is a new ranking, and the best of it is what the
			// selection belongs on.
			m.findText, m.findSel = q, ""
		}
	}
	return m, nil
}

// findOpenItem opens what the bar has selected.
func (m model) findOpenItem(it findItem) (model, tea.Cmd) {
	m = m.findClose()
	if it.isOwn {
		return m.attachSession(supervisor.Session{Name: it.own.name, Socket: it.own.socket}, it.own.env)
	}
	if it.isHist {
		// What enter does on the panel's history tab: the cursor onto the row
		// and the resume line up for it. A dispatcher older than the tab
		// shows has no row to put the cursor on, and the line is all of what
		// enter does there anyway — it carries its own target.
		for i, h := range m.historyFlat() {
			if h.id == it.hist.id {
				m.historyCursor = i
				break
			}
		}
		m.resumeOpen, m.resumeText, m.resumeAt = true, "", historyTarget(it.hist)
		return m, nil
	}
	r := it.row
	// The act fires on the triage table, whose flash is what says it ran; from
	// any other lens (the palette's `find`) the screen goes there first, as a
	// digit would take it.
	if m.lens != "floor" {
		m = m.switchLens("floor")
	}
	// A form opened with d and left as it opened (the palette is reachable
	// from it only then) is not work in progress: it goes, so the table it
	// covers — and the row about to flash on it — is what the human sees. The
	// form that stands in for an empty table needs nothing: the only rows it
	// can be covering are history's, and the history filter takes it down.
	if m.cqDispatch && m.dxAtRest() {
		m = m.dxReset()
	}
	// Narrow the table to somewhere the row is: history for a finished one,
	// everything for a live one the current filter hides.
	shown := false
	for _, x := range m.fleetRows() {
		if x.id == r.id {
			shown = true
			break
		}
	}
	if !shown {
		want := fleetFilters[0]
		if r.kind == "past" {
			want = fleetHistory
		}
		m = m.fleetSetFilter(want)
	}
	m.fleetSelID = r.id
	m = m.fleetSync()
	for _, a := range r.acts {
		if !cqActKeyMatches(a.k, "enter") || a.ok == "" {
			continue
		}
		if a.confirm != "" {
			m.confirm = &confirmState{kind: "act", label: a.confirm, row: r, act: a}
			return m, nil
		}
		return m.cqStartFlash(r, a)
	}
	// Every row the finder lists offers ⏎ today; one that stops offering it
	// is still found, and the cursor is left on it rather than nothing said.
	m.notice = "\"" + r.feature + "\" has nothing to open · the cursor is on it"
	return m, nil
}

// findVerb is what enter does to the selected hit, for the footer.
func (m model) findVerb(hits []findHit) string {
	if len(hits) == 0 {
		return ""
	}
	it := hits[m.findCursor(hits)].item
	if it.isOwn {
		return "jump in"
	}
	if it.isHist {
		// The tab's own words for what its enter does (productHistoryBody).
		if it.hist.session == "" {
			return "dispatch it again"
		}
		return "resume"
	}
	for _, a := range it.row.acts {
		if cqActKeyMatches(a.k, "enter") {
			return a.d
		}
	}
	return ""
}

// findFooter is the footer while the bar is up: the keys a query answers to.
func (m model) findFooter() string {
	hits, _, _ := m.findHits()
	parts := []string{"type to match", "↑/↓ choose"}
	if v := m.findVerb(hits); v != "" {
		parts = append(parts, "⏎ "+v)
	}
	return strings.Join(append(parts, "ctrl+u clears", "esc closes"), " · ")
}

// ---- drawing ----------------------------------------------------------------

// findBoxWidth is the bar's width in a terminal w wide: three fifths of it,
// within bounds that keep a name readable and stop a wide screen from turning
// the bar into a second table.
func findBoxWidth(w int) int {
	bw := w * 3 / 5
	bw = maxi(bw, 52)
	bw = mini(bw, 110)
	return maxi(mini(bw, w-2*pad), mini(20, w))
}

// findBox is the bar and its hits as lines, boxW wide: a rounded box whose
// bottom edge moves down as hits arrive, so it reads as one bar opening.
func (m model) findBox(boxW, maxRows int) []string {
	cw := maxi(1, boxW-4) // inside the border and one column of air each side
	hits, matched, of := m.findHits()
	// A terminal too short for every hit draws the ones around the selection,
	// so the row marked is always the one enter opens.
	at := m.findCursor(hits)
	if maxRows = maxi(0, maxRows); len(hits) > maxRows {
		from := maxi(0, at-maxRows+1)
		hits, at = hits[from:from+maxRows], at-from
	}
	border := func(s string) string { return fg(cDim, s) }
	side := func(s string) string { return border("│") + " " + s + " " + border("│") }

	title := " find a session "
	if m.findIn != findInAll {
		title = " find in history "
	}
	top := border("╭─") + fg(cMid, title) +
		border(strings.Repeat("─", maxi(0, boxW-3-dispWidth(title)))+"╮")

	// fzf's count: how many match out of how many there are. With nothing
	// typed that is just the number of sessions there are to find.
	var count string
	switch {
	case of == 0 && m.findIn != findInAll:
		count = "nothing finished yet"
	case of == 0:
		count = "no sessions yet"
	case strings.TrimSpace(m.findText) == "":
		count = itoa(of)
	case matched == 0:
		count = "no match"
	default:
		count = itoa(matched) + "/" + itoa(of)
	}
	prompt := fg(cSearchHit, "/") + " "
	qw := maxi(1, cw-dispWidth(prompt)-dispWidth(count)-2)
	query := fg(cWhite, tailFit(m.findText, qw-1)) + fg(cWhite, "▏")
	gap := maxi(1, cw-dispWidth(prompt)-dispWidth(query)-dispWidth(count))
	lines := []string{top, side(prompt + query + strings.Repeat(" ", gap) + fg(cFaint, count))}

	if len(hits) == 0 {
		return append(lines, border("╰"+strings.Repeat("─", maxi(0, boxW-2))+"╯"))
	}
	lines = append(lines, border("├"+strings.Repeat("─", maxi(0, boxW-2))+"┤"))
	whereW := mini(22, cw/4)
	statusW := mini(18, cw/4)
	for i, h := range hits {
		bg, marker, nameHex := cTransparent, " ", cFg
		if i == at {
			bg, marker, nameHex = cSel, "▸", cWhite
		}
		glyph, glyphHex := "", cFaint
		statusHex := cFaint
		if !h.item.isOwn {
			rank := h.item.row.rank
			if h.item.isHist {
				rank = fleetPastRank // a panel row is history's, and has no rank of its own
			}
			glyph = fleetGlyph(rank)
			glyphHex = fleetRankColor(rank)
			statusHex = glyphHex
		}
		lines = append(lines, side(row(cw, bg,
			c(marker, 2, cMid),
			c(glyph, 2, glyphHex),
			flexc(h.item.name, nameHex).highlight(h.litName, cSearchHit),
			c(" ", 1, ""),
			c(h.item.where, whereW, cDim).highlight(h.litW, cSearchHit),
			c(" ", 1, ""),
			c(h.item.status, statusW, statusHex),
		)))
	}
	return append(lines, border("╰"+strings.Repeat("─", maxi(0, boxW-2))+"╯"))
}

// findOverlay draws the bar over body, a block w wide and h tall.
//
// The bar is placed for the list it could grow to, not the one it has: its
// row is fixed while the hits come and go beneath it, so typing never moves
// the line being typed on. It sits in the middle of the screen, raised only as
// far as the full list needs to fit.
func (m model) findOverlay(body string, w, h int) string {
	boxW := findBoxWidth(w)
	if boxW < 8 || h < 3 {
		return body
	}
	full := 4 + findMax // top edge, query, rule, the hits, bottom edge
	top := maxi(0, mini((h-3)/2, h-full))
	box := m.findBox(boxW, maxi(0, h-top-4))
	left := maxi(0, (w-boxW)/2)

	lines := strings.Split(body, "\n")
	for len(lines) < h {
		lines = append(lines, "")
	}
	for i, b := range box {
		at := top + i
		if at >= len(lines) {
			break
		}
		lines[at] = overlayLine(lines[at], b, left, boxW, w)
	}
	return strings.Join(lines, "\n")
}

// overlayLine sets pop into base at column left, pop being popW wide, keeping
// what base has either side of it and the colours it had there.
//
// The escape sequences either side survive the cut (ansi keeps them while it
// drops the text), and a reset each side of the popup keeps its colours and the
// table's from running into one another. A wide character straddling either
// edge is dropped by the cut rather than split, and the gap it leaves is filled
// with a space so the popup does not move.
func overlayLine(base, pop string, left, popW, w int) string {
	lhs := ansi.Truncate(base, left, "")
	if d := dispWidth(lhs); d < left {
		lhs += strings.Repeat(" ", left-d)
	}
	rhs := ansi.TruncateLeft(base, left+popW, "")
	if want := dispWidth(base) - left - popW; dispWidth(rhs) > want {
		// The cut keeps a wide character that starts under the popup's last
		// column, which would push everything after it one column right.
		rhs = " " + ansi.TruncateLeft(base, left+popW+1, "")
	}
	out := lhs + "\x1b[0m" + pop + "\x1b[0m" + rhs
	if dispWidth(out) > w {
		out = ansi.Truncate(out, w, "")
	}
	return out
}
