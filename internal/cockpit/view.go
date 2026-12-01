package cockpit

import (
	"strings"
	"time"

	"github.com/charmbracelet/lipgloss"
)

const pad = 2 // left/right page gutter, in columns (the design's 24px)

// footerByLens is the footer of a lens whose keys the keymap does not own. The
// ones it does are built from it (footerFromKeys).
var footerByLens = map[string]string{
	"usage": "budget by window, model and product · 6 velocity · 1 triage",
	// v4 moved the product view off the digits, so the clause that named one is
	// gone rather than renumbered: 3 is the backlog now.
	"velocity": "velocity is what reached production, not what you set in motion · 1 triage",
}

func (m model) View() string {
	if m.width == 0 || m.height == 0 {
		return "loading…"
	}
	// The opening screen owns the whole terminal: no lens bar, no footer. The
	// cockpit's chrome names keys that do nothing until the data is here.
	if m.boot != nil {
		return m.viewBoot(m.width, m.height)
	}
	header := m.headerView()
	bars := m.barsView()
	footer := m.footerView()
	bodyH := m.bodyHeight()

	body, isOverlay := m.overlayView(m.width, bodyH)
	if !isOverlay {
		body = m.lensBody(m.width, bodyH)
	}
	body = padBlockTo(body, bodyH)
	// The finder floats over the lens rather than replacing it (find.go).
	if m.findOpen {
		body = m.findOverlay(body, m.width, bodyH)
	}

	parts := []string{header, body}
	if bars != "" {
		parts = append(parts, bars)
	}
	parts = append(parts, footer)
	return strings.Join(parts, "\n")
}

// bodyHeight is the height a lens is rendered into: the terminal less the
// chrome. It is a method rather than a local in View because a key handler
// sometimes has to size what the view is about to lay out — the triage lens's
// scroll panes clamp against it (see cqScrollMax).
func (m model) bodyHeight() int {
	used := lipgloss.Height(m.headerView()) + lipgloss.Height(m.footerView())
	if bars := m.barsView(); bars != "" {
		used += lipgloss.Height(bars)
	}
	return maxi(1, m.height-used)
}

// headerView is the top lens bar plus, on wide-enough terminals, the summary.
func (m model) headerView() string {
	dq := func(n string) string { return fg(cFaint, n+" ") }
	lensLabel := func(id, label string) string {
		c := cDim
		if m.lens == id {
			c = cWhite
		}
		return fg(c, label)
	}
	// The product view lost its digit in v4: it is a panel inside lens 2, so it
	// hangs off the "products" entry as a suffix rather than owning an entry of
	// its own. "products" itself goes dim while the panel is open — the white
	// word is the one naming what is on screen.
	products2 := dq("2") + lensLabel("products", "products")
	if m.lens == "product" && len(products) > 0 {
		products2 += fg(cWhite, " · "+products[clampCursor(m.productCursor, len(products))].name)
	}

	left := strings.Join([]string{
		fg(cMid, "⚡ dispatch"),
		dq("1") + lensLabel("floor", "triage"),
		products2,
		dq("3") + lensLabel("backlog", "backlog"),
		dq("4") + lensLabel("usage", "usage"),
		dq("5") + lensLabel("decisions", "decisions"),
		dq("6") + lensLabel("velocity", "velocity"),
	}, "  ")

	fitv := m.fit()
	if !fitv.showSummary {
		return gutter(left, pad)
	}
	// The design hardcodes this strip ("27 out · 5 products · 57 repos",
	// "week 65%", "21:56") because it is a static mock. Every figure here is
	// counted or omitted instead: a header that states a number the user cannot
	// act on is worse than a header that says nothing.
	parts := []string{fg(cDim, m.portfolioLine())}
	if s := m.loadState(); s != "" {
		parts = append(parts, fg(cAmber, s))
	}
	if w := weekWindow(); w != nil {
		fig := itoa(w.used) + "%"
		if !w.measured {
			fig = "≈" + fig
		}
		clause := fg(cFaint, "week ") + fg(usageBandColor(w.pace), fig)
		// Only a reported window knows when it resets; the estimate's week is
		// trailing and has no such day.
		if !w.resets.IsZero() {
			clause += fg(cFaint, " · resets "+strings.ToLower(w.resets.Local().Format("Mon")))
		}
		parts = append(parts, clause)
	}
	parts = append(parts, fg(cFaint, fitv.cols+" · "+nowHHMM()))

	return spread(left, strings.Join(parts, "   "), m.width)
}

func (m model) footerView() string {
	inner := m.width - 2*pad
	left := fg(cDim, m.footerHelp())
	notice := noticeLine(m.notice)
	if m.undo != "" {
		notice += "  ·  ctrl+z to undo"
	}
	// A notice that does not fit beside the help takes a line of its own,
	// above it, and the body gives up that row for as long as it stands.
	// spread alone keeps the help and throws the notice away, and on a
	// laptop-width terminal that was every failure this cockpit reported — gone
	// without a trace while a wider screen showed it. Giving the notice the
	// help's room instead is no better: a notice stands until the next one
	// replaces it, so the keys were hidden for as long, and a failed launch's
	// row lost the very key that reads its error.
	above, right := "", ""
	if notice != "" {
		if dispWidth(left)+2+dispWidth(notice) <= inner {
			right = fg(cAmber, notice)
		} else {
			above = strings.Repeat(" ", pad) + fg(cAmber, truncate(notice, inner))
		}
	}

	// The build version shares the bottom-right corner with the notice. They
	// compete for the same space, so the version yields first — a notice is
	// about what just happened, the version is ambient — and yields in stages,
	// shedding the upgrade command before the version number itself.
	for _, v := range m.versionForms() {
		cand := v
		if right != "" {
			cand = right + fg(cFaint, "  ·  ") + v
		}
		if dispWidth(left)+2+dispWidth(cand) <= inner {
			right = cand
			break
		}
	}
	line := spread(left, right, m.width)
	if above != "" {
		return above + "\n" + line
	}
	return line
}

// noticeLine is a notice as the footer can hold it: one line. A notice that
// carries a command's output — a failed resume once held all of what nix
// develop printed — would otherwise make the footer as tall as that output and
// push the body off the top of the screen. Its lines are run together rather
// than cut to the first, because the first line of a command's output is
// rarely the one that says what went wrong.
func noticeLine(s string) string {
	if !strings.ContainsAny(s, "\r\n") {
		return s
	}
	var parts []string
	for _, ln := range strings.FieldsFunc(s, func(r rune) bool { return r == '\n' || r == '\r' }) {
		if ln = strings.TrimSpace(ln); ln != "" {
			parts = append(parts, ln)
		}
	}
	return strings.Join(parts, " ")
}

func (m model) footerHelp() string {
	// The finder has the keyboard over any lens it is opened on.
	if m.findOpen {
		return m.findFooter()
	}
	// The triage lens's keys change with its mode, so it writes its own.
	if m.lens == "floor" {
		return m.cqFooterHelp()
	}
	if m.adoptOpenInput {
		return "type the name · enter adopts it · esc cancels"
	}
	if m.lens == "products" && m.clOpen {
		if m.clNaming {
			return "type the name · enter creates it · esc cancels"
		}
		return strings.Join([]string{
			m.pairHint("editor.down", "editor.up", "move"), m.keyHint("editor.pane", "pane"),
			m.keyHint("editor.mark", "mark"), m.keyHint("editor.move", "assign"),
			m.keyHint("editor.unassign", "unassign"), m.keyHint("editor.reset", "start over"),
			m.keyHint("products.new", "new"), m.keyHint("editor.close", "done"),
		}, " · ")
	}
	if h, ok := m.footerFromKeys(m.lens); ok {
		return h
	}
	if m.lens == "decisions" {
		return m.decFooter()
	}
	if h, ok := footerByLens[m.lens]; ok {
		return h
	}
	return "1 triage"
}

// decFooter is the decisions lens's footer, which changes with its search. The
// keys the keymap owns are read from it; the ones only this lens has, and the
// ones a query being typed answers to, are its own.
func (m model) decFooter() string {
	switch {
	case m.decTyping:
		return "type to search · ↑/↓ move · enter keeps it · ctrl+u clears · esc cancels"
	case m.decSearching():
		return strings.Join([]string{m.pairHint("list.down", "list.up", "matches"), "→ body",
			"o open in editor", m.keyHint("search.open", "edit"), "esc go to it"}, " · ")
	}
	return strings.Join([]string{m.pairHint("list.down", "list.up", "decisions"), "[ ] group", "J/K repo",
		"→ body", "o open in editor", m.keyHint("search.open", "search")}, " · ")
}

// footerFromKeys is the footer of a lens whose keys the keymap owns, built from
// it rather than written beside it: a footer naming a key that has been
// rebound is the same lie a hand-written help sheet would be.
func (m model) footerFromKeys(lens string) (string, bool) {
	var parts []string
	switch lens {
	case "products":
		parts = []string{m.pairHint("products.down", "products.up", "move"),
			m.keyHint("products.open", "opens the product panel"), m.keyHint("products.assign", "assign"),
			m.keyHint("products.new", "new product"), m.keyHint("palette", "palette")}
	case "product":
		// The design also offers J/K scroll and q close. Neither is wired — the
		// panel does not scroll, and q is quit everywhere — so neither is offered.
		parts = []string{m.keyHint("panel.overview", "overview"), m.keyHint("panel.review", "review"),
			m.keyHint("panel.team", "team"), m.keyHint("panel.shipped", "shipped"),
			m.keyHint("panel.history", "history"), m.keyHint("panel.sessions", "your sessions"),
			"esc close", "1 triage"}
		if m.rightTab == "history" {
			parts = append([]string{m.keyHint("search.open", "find")}, parts...)
		}
	case "backlog":
		// What to do with a ticket. The keys that change what the table shows
		// are on the table pane's own line (blPaneHelp).
		if m.blTyping {
			return "type to search · ↑/↓ move · enter keeps the matches · ctrl+u clears · esc cancels", true
		}
		parts = []string{m.pairHint("list.down", "list.up", "move"), m.keyHint("list.pick", "pick"),
			m.keyHint("list.open", "dispatch"), m.keyHint("list.dispatch", "dispatch picked"),
			m.keyHint("search.open", "search")}
		if m.blSearching() {
			parts = append(parts, "esc clears the search")
		}
		parts = append(parts, "1 triage")
	default:
		return "", false
	}
	return strings.Join(parts, " · "), true
}

// keyHint is "<key> <what>" for an action, with the key it answers to now.
func (m model) keyHint(action, what string) string {
	return prettyKey(m.keys.KeyFor(action)) + " " + what
}

// pairHint is keyHint for a list's down/up pair: "j/k move".
func (m model) pairHint(down, up, what string) string {
	return prettyKey(m.keys.KeyFor(down)) + "/" + prettyKey(m.keys.KeyFor(up)) + " " + what
}

// barsView renders the bars that sit above the footer: the upgrade running
// behind the cockpit, and the confirm.
//
// The upgrade goes above the confirm, not below it: the confirm is the line
// holding the keyboard, so it stays nearest the footer that names its keys.
// Both render over an overlay as well as over a lens — an upgrade running while
// the dispatch form is open is exactly the case the bar exists for, and a bar
// that vanished when a form opened would read as an upgrade that had stopped.
func (m model) barsView() string {
	var lines []string
	if m.upgrade != nil {
		lines = append(lines, m.upgradeBar())
	}
	if m.confirm != nil {
		left := fg(cAmber, "confirm") + "  " + fg(cWhite, m.confirm.label)
		right := fg(cWhite, "y") + fg(cDim, " do it · ") + fg(cWhite, "n") + fg(cDim, " cancel")
		lines = append(lines, spread(left, right, m.width))
	}
	return strings.Join(lines, "\n")
}

func (m model) lensBody(w, h int) string {
	switch m.lens {
	case "floor":
		return m.viewCQ(w, h)
	// One body for both: "product" is the products lens with its panel open, so
	// viewProducts renders the table and decides what sits beside it.
	case "products", "product":
		return m.viewProducts(w, h)
	case "backlog":
		return m.viewBacklog(w, h)
	case "usage":
		return m.viewUsage(w, h)
	case "decisions":
		return m.viewDecisions(w, h)
	case "velocity":
		return m.viewVelocity(w, h)
	}
	return ""
}

// overlayView returns the active full-screen modal, if any.
func (m model) overlayView(w, h int) (string, bool) {
	switch {
	case m.settings != nil:
		return m.viewSettings(w, h), true
	case m.dispatchForm != nil:
		return m.viewDispatchForm(w, h), true
	case m.helpOpen:
		return m.viewHelp(w, h), true
	case m.reviewOpen:
		return m.viewReview(w, h), true
	case m.resumeOpen:
		return m.viewResume(w, h), true
	case m.parkOpen:
		return m.viewPark(w, h), true
	case m.replyOpen:
		return m.viewReply(w, h), true
	case m.manyOpen:
		return m.viewMany(w, h), true
	case m.swapOpen:
		return m.viewSwap(w, h), true
	case m.stewardPickOpen:
		return m.viewStewardPick(w, h), true
	case m.adoptOpenInput && m.adoptAt != nil:
		return m.viewAdopt(w, h), true
	case m.paletteOpen:
		return m.viewPalette(w, h), true
	}
	return "", false
}

// spread places left and right on one line width w, with the page gutter on
// both edges and the gap between them filled. Both sides are already
// colour-rendered strings; it truncates the right side, then the left, to fit.
func spread(left, right string, w int) string {
	inner := w - 2*pad
	if inner < 1 {
		inner = w
	}
	lw, rw := dispWidth(left), dispWidth(right)
	if lw+1+rw > inner {
		// Not enough room for both — drop the right side, clip the left.
		return strings.Repeat(" ", pad) + truncateAnsi(left, inner)
	}
	gap := inner - lw - rw
	return strings.Repeat(" ", pad) + left + strings.Repeat(" ", gap) + right + strings.Repeat(" ", pad)
}

// loadState says a rebuild is happening, and "" when none is.
//
// Loads are deliberately one at a time and requests coalesce (see load.go), so
// a change the human just made is not applied when they made it: it is applied
// when the load already out comes back, and a load is 4.5s warm and a minute
// cold on a real portfolio. Nothing said so. Edit your scan roots while a poll
// is in flight and the screen goes on showing the old repositories for as long
// as that takes, with "settings saved" in the footer and no way to tell a
// rescan that is coming from one that never started — which is the reason the
// reported symptom was "they didn't show up", and why the first thing that
// looked like it worked was navigating away and back.
//
// It is not a progress bar: the stages are not counted here and a figure we
// cannot measure is the fabricated number this cockpit refuses everywhere else.
// It says which of the two states it is in and nothing more.
func (m model) loadState() string {
	switch {
	case m.loadBusy && m.loadNext != loadNone:
		return "rescanning · another queued"
	case m.loadBusy:
		return "rescanning"
	}
	return ""
}

// portfolioLine is the header's "N out · M products · R repos" summary, counted
// from what is actually loaded. Clauses whose count is zero are dropped rather
// than printed, so an empty portfolio reads as empty instead of as zeroes.
func (m model) portfolioLine() string {
	out := 0
	for _, x := range dispatches {
		if x.state != "live" && x.state != "closed" {
			out++
		}
	}
	var parts []string
	if out > 0 {
		parts = append(parts, itoa(out)+" out")
	}
	// "unassigned" is the bucket collectProducts folds every unmapped repo into,
	// not a product. Counting it made a portfolio with nothing grouped claim
	// "1 product" — the one reading a user is most likely to check against, on
	// the install where it is least likely to be true.
	prods := 0
	for _, p := range products {
		if p.name != clUnassigned {
			prods++
		}
	}
	if prods > 0 {
		parts = append(parts, itoa(prods)+" "+plural(prods, "product", "products"))
	}
	if n := m.repoCount(); n > 0 {
		parts = append(parts, itoa(n)+" "+plural(n, "repo", "repos"))
	}
	if len(parts) == 0 {
		return "nothing dispatched yet"
	}
	return strings.Join(parts, " · ")
}

// weekWindow returns the weekly usage window, or nil when usage has not been
// measured yet — the header then omits the clause entirely.
func weekWindow() *usageWindow {
	for i := range usageWindows {
		if strings.Contains(strings.ToLower(usageWindows[i].label), "week") {
			return &usageWindows[i]
		}
	}
	return nil
}

// usageBandColor colours the weekly figure by pace: over budget is amber, well
// over is red.
func usageBandColor(pace float64) string {
	switch {
	case pace >= 1.5:
		return cRed
	case pace >= 1.0:
		return cAmber
	}
	return cMid
}

// nowHHMM is the wall clock in the header.
func nowHHMM() string { return time.Now().Format("15:04") }

// plural picks the singular or plural form for n.
func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}
