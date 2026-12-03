package cockpit

// dispatchx.go is the triage lens's structured dispatch form — the `dx` form.
//
// It replaces the freeform draft (`cqDraft`) that used to sit under "what
// should we build?". A draft answered only half the question: it said what to
// build and then handed off to a three-step overlay to say where. The form asks
// the things a dispatch actually needs, on one screen:
//
//	WHERE      which repo it lands in — filtered, not scrolled through
//	TITLE      what it is called: the feature name, and the branch
//	WHAT       the work itself, wrapped over as many rows as it takes
//	DONE WHEN  the completion condition, optional
//	BRANCH     its own branch, or none — a conversation across the product
//	ROOT       the branch it is cut from — blank for the repo's default
//	PREFIX     what the branch name starts with — settings' default, editable
//	MODE       auto, manual or plan — what it may do without asking
//	MODEL      default, or an alias the installed claude advertises
//	ACCOUNT    which Claude subscription it runs under, with what each has left
//	FAN OUT    whether it may spread across agents when the task splits
//
// TITLE and WHAT used to be one field, and the branch was named from it. That
// asked one line to be two things at once: a name short enough to live in
// `feature/…`, a worktree path and a tmux session, and a brief long enough to
// dispatch on. What happened in practice is that the brief went into DONE WHEN
// — the only field with room — and the completion condition was lost. Naming
// and describing are separate now, and only TITLE reaches the branch.
//
// MODE was AUTO, a two-position switch with nothing behind it: the launch
// command was claude with a prompt and no flags, so "unattended" was a sentence
// in the prompt and the session still opened in whatever mode the human's own
// Claude Code defaults to — and stopped on its first permission prompt with
// nobody watching. It reaches the process now, as --permission-mode (see
// dispatch/mode.go), which is also what lets it offer plan mode: plan is not
// something a sentence can ask for.
//
// ROOT is a typed field rather than a switch because its choices belong to the
// repo, not to the product: these repos carry 170-odd branches each, and a
// switch cycles. Blank is the default and means "the repo's default branch, as
// origin sees it", resolved at launch rather than filled in here — the local
// answer to that question is a cache written at clone time, and trusting it is
// what had dispatches forking branches that had been dead for months (see
// dispatch/root.go). A name that is not a branch in the picked repo is refused
// here, with the nearest branches named, rather than at the launch: by then the
// form is gone and so is everything typed into it.
//
// PREFIX opens on the default the settings screen keeps (config's
// branch_prefix) and is changed here for one dispatch only: a convention is
// the default, and a branch that wants another one — a `fix/` among the
// `feature/`s, or a bare name beside the project — is the exception typed at
// the moment it comes up. It is filled in rather than blank-means-default, as
// ROOT is, because here blank is itself an answer (no prefix) and the default
// is a value the human can see. Both preview lines read it, so the branch the
// form shows is the branch the launch cuts; they printed `feature/` whatever
// the config said until it was.
//
// MODEL reaches the process the same way MODE does — as a launch flag
// (--model, see dispatch/model.go) — and its offer comes from the claude
// actually installed, because a model name we invented is a session erroring
// with nobody watching. FAN OUT is the other kind of switch: Claude Code's
// opt-in for multi-agent work is the keyword "ultracode" in the prompt, not a
// flag, so on it becomes one closing sentence (dispatch/fanout.go) and off it
// changes nothing.
//
// BRANCH is the one switch that changes what a dispatch IS. Its own branch is
// the default and everything above describes it. None is a conversation: no
// branch, no worktree, a session that reads every repo in the picked repo's
// product and starts on the picked one (dispatch/branchless.go). The product
// as a whole is picked on WHERE, on a row of its own that follows each product's
// repos, and is branchless by construction — a product has no one repo to cut
// a branch in. With no branch, ROOT and PREFIX shape nothing, so the field walk
// passes over them and their hints say why.
//
// DONE WHEN is still honest about its reach in the other direction: no
// supervisor watches it, so it is a sentence in the prompt and the copy
// promises nothing more (see dxPrompt).
//
// Everything on screen comes from the same real collector data the products
// lens reads (clRepos → reposByProduct). Before the first snapshot lands the
// repo list falls back to a plain discovery scan, and renders the counts it has
// no source for as blank and "—" rather than as zeroes.

import (
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	tea "github.com/charmbracelet/bubbletea"

	"claude-dispatcher/internal/account"
	dispatchpkg "claude-dispatcher/internal/dispatch"
	"claude-dispatcher/internal/repos"
)

// ---- the five fields ---------------------------------------------------------

// dxFieldID names the line that owns the keyboard. The order is the tab order
// and the enter order, so it is also the order the fields are read in.
type dxFieldID int

const (
	dxWhereF dxFieldID = iota
	dxTitleF
	dxWhatF
	dxGoalF
	dxBranchF
	dxRootF
	dxPrefixF
	dxModeF
	dxModelF
	dxAccountF
	dxFanoutF
	dxFieldCount
)

// dxRepoRow is one candidate repo: what it belongs to, how much is already in
// flight there, and how long since anyone touched it.
//
// A whole row is the product itself rather than a repo in it: repo is empty,
// and repos says how many it spans.
type dxRepoRow struct {
	repo, product, last string
	out                 int
	whole               bool
	repos               int
}

// dxUnassigned is what a repo in no product is called *in this form*. It is a
// display and filter value only — typing "unass" narrows to them — and is never
// written anywhere. cluster.go's clUnassigned is the same word for the same
// reason; this one exists because the form maps "" to it before filtering.
const dxUnassigned = clUnassigned

// ---- form state --------------------------------------------------------------

// dxReset closes the form and returns every field to its opening value. It is
// one function because four call sites (esc, submit, `d`, leaving the lens)
// must agree on what "closed" means.
func (m model) dxReset() model {
	m.cqDispatch = false
	m.dxField, m.dxRepo, m.dxCaret = dxWhereF, 0, dxCaret{}
	m.dxFilter, m.dxTitle, m.dxWhat, m.dxGoal = "", "", "", ""
	m.dxRoot = ""
	m.dxPrefix = nil
	m.dxMode = dispatchpkg.DefaultMode
	m.dxModel, m.dxFanOut = dispatchpkg.DefaultModel, false
	m.dxAccount = account.Default
	m.dxBranching = dispatchpkg.DefaultBranching
	return m
}

// dxOpen opens the form over whatever is on screen, optionally pre-filtered so
// a caller that already knows the repo or product does not make the human type
// it again.
func (m model) dxOpen(filter string) model {
	m = m.dxReset()
	m.cqDispatch = true
	m.dxFilter = filter
	return m
}

// dxTouched reports whether anything has been typed into the five text fields.
// It is what decides whether a navigation key is navigation or text: an
// untouched form is not a trap, so 1–6, ':', 'd' and 'h' still leave it, but the
// moment there is a filter or a sentence they are letters again. dxMode,
// dxModel, dxFanOut and dxField deliberately do not count — cycling a switch or
// tabbing about is not typing, and must not strand the human on this screen.
// PREFIX opens filled, so it counts only once it differs from what it opened on.
func (m model) dxTouched() bool {
	return m.dxFilter != "" || m.dxTitle != "" || m.dxWhat != "" || m.dxGoal != "" || m.dxRoot != "" ||
		(m.dxPrefix != nil && *m.dxPrefix != m.cfg.EffectiveBranchPrefix())
}

// dxAtRest reports whether the form is exactly as it opened: focus on WHERE,
// the repo cursor on the first row, nothing typed. Only then do 1–6 and ':'
// leave it — and 'd' and 'h', on the form that stands in for an empty table.
//
// dxTouched alone was the test, and it cannot see a choice made without typing.
// Arrow down to a repo and press enter, and every text field is still empty,
// so the form read as untouched and the first letter of the title went to the
// key it stands for: a title starting with "d" re-opened the form on WHERE and
// dropped the pick, one starting with "h" left for history, "2fa…" switched
// lens. Leaving WHERE, or moving along its list, is choosing, and from then on
// the form owns every key; esc is still the way out.
func (m model) dxAtRest() bool {
	return m.dxField == dxWhereF && m.dxRepo == 0 && !m.dxTouched()
}

// ---- the repo list -----------------------------------------------------------

// dxAllRepos is every repo the form could dispatch into, unfiltered — the
// denominator dxRepoCount reports against.
//
// The snapshot is the source. Before the first one lands (or with no collector
// at all) it falls back to a discovery scan so the form is usable immediately,
// but a scan knows nothing about in-flight dispatches or commit ages: those
// come back as 0 and "—" and render as blank and an em dash. An invented "0
// out" would be a claim about a repo nobody has looked at.
func (m model) dxAllRepos() []dxRepoRow {
	rows := m.clRepos()
	out := make([]dxRepoRow, 0, len(rows))
	for _, r := range rows {
		out = append(out, dxRepoRow{repo: r.name, product: dxProduct(r.product), out: r.out, last: r.last})
	}
	if len(out) == 0 && m.cfg != nil {
		for _, r := range repos.Discover(m.cfg) {
			out = append(out, dxRepoRow{repo: r.Name, product: dxProduct(r.Product), last: "—"})
		}
	}
	out = dxWithProducts(out)
	dxSort(out)
	return out
}

// dxWithProducts adds a row for each product that spans more than one repo:
// the product as a whole, for a conversation about all of it. A product of one
// repo is that repo, and the repos in no product have no product to talk about.
func dxWithProducts(rows []dxRepoRow) []dxRepoRow {
	count, out := map[string]int{}, map[string]int{}
	var order []string
	for _, r := range rows {
		if r.product == dxUnassigned {
			continue
		}
		if count[r.product] == 0 {
			order = append(order, r.product)
		}
		count[r.product]++
		out[r.product] += r.out
	}
	for _, p := range order {
		if count[p] > 1 {
			rows = append(rows, dxRepoRow{product: p, whole: true, repos: count[p], out: out[p]})
		}
	}
	return rows
}

// dxProduct is the product a row is filed and filtered under.
func dxProduct(p string) string {
	if p == "" {
		return dxUnassigned
	}
	return p
}

// dxSort puts the named products first, alphabetically, and the unassigned
// last. That is the opposite of clRepos's order, on purpose: the assignment
// editor leads with the unassigned because they are the work, while this form
// leads with the products you actually ship.
func dxSort(rows []dxRepoRow) {
	sort.SliceStable(rows, func(i, j int) bool {
		ai, aj := rows[i].product == dxUnassigned, rows[j].product == dxUnassigned
		if ai != aj {
			return aj
		}
		if rows[i].product != rows[j].product {
			return rows[i].product < rows[j].product
		}
		if rows[i].whole != rows[j].whole {
			// The product follows its own repos: an untouched form sits on the
			// first row, and that must stay a repo, cutting a branch.
			return rows[j].whole
		}
		return rows[i].repo < rows[j].repo
	})
}

// dxRows are the repos matching the filter. A repo matches on its own name or
// on its product, so "checkout" and "payments" both narrow to the same handful.
func (m model) dxRows() []dxRepoRow {
	return dxMatch(m.dxAllRepos(), m.dxFilter)
}

// dxMatch narrows all to the rows the filter names, for a caller that also
// needs the unfiltered list and should not read the snapshot twice for it.
func dxMatch(all []dxRepoRow, filter string) []dxRepoRow {
	q := strings.ToLower(strings.TrimSpace(filter))
	if q == "" {
		return all
	}
	out := make([]dxRepoRow, 0, len(all))
	for _, r := range all {
		if strings.Contains(strings.ToLower(r.repo), q) || strings.Contains(strings.ToLower(r.product), q) {
			out = append(out, r)
		}
	}
	return out
}

// dxPicked is the row under the cursor, false when the filter matches nothing.
// The cursor is clamped on read rather than on write: the list is derived from
// a snapshot that can change under it between keystrokes.
func (m model) dxPicked() (dxRepoRow, bool) {
	rows := m.dxRows()
	if len(rows) == 0 {
		return dxRepoRow{}, false
	}
	return rows[clampCursor(m.dxRepo, len(rows))], true
}

// ---- the branch --------------------------------------------------------------

// dxBranchWords caps how many slug words the branch preview keeps.
//
// It tracks dispatch.SlugWords deliberately: the preview is only true if Launch
// applies the same cap, and Launch's slug also names the worktree directory and
// the tmux session. It used to be 0 — an uncapped, truthful-but-unusable branch
// — because capping here alone would have mislabelled three things at once.
// Launch caps now, so this can.
const dxBranchWords = dispatchpkg.SlugWords

// dxSlugWords slugifies s and keeps at most max slug words.
//
// It must stay identical to what dispatch.Launch does to the feature name, or
// the branch this form promises is not the branch that appears — and the same
// slug also names the worktree directory and the tmux session, so a drift here
// mislabels three things at once. Launch currently slugifies without a cap; the
// integrator either gives internal/dispatch the same capped call or sets
// dxBranchWords to 0, and nothing in between is honest.
func dxSlugWords(s string, max int) string {
	slug := dispatchpkg.Slugify(s)
	if max <= 0 || slug == "" {
		return slug
	}
	parts := strings.Split(slug, "-")
	if len(parts) > max {
		parts = parts[:max]
	}
	return strings.Join(parts, "-")
}

// featureNameMax is how long a feature's name may be, in characters, on both
// dispatch forms. The `+` overlay's textinput stops taking characters there;
// the dx form refuses at submit and says so under TITLE (dxTitleLong), because
// the overrun it sees is a paste, and a paste cut silently at 80 characters
// reads as a title that happens to stop mid-word.
//
// The name is not the branch — the slug is capped at dispatch.SlugWords — but
// it is what the record is filed under and what every screen and the history
// list print, and a brief pasted into TITLE by mistake would otherwise be
// filed as a 3,000-character name.
const featureNameMax = 80

// dxTitleLong reports whether TITLE has run past a name's length, and by how
// many characters it now stands.
func (m model) dxTitleLong() (int, bool) {
	n := utf8.RuneCountInString(strings.TrimSpace(m.dxTitle))
	return n, n > featureNameMax
}

// dxBranch is the branch TITLE will produce. "untitled" is display-only: submit
// refuses a title that slugs to nothing long before Launch could see it.
//
// With no branch it says so: the slug still names the session and the
// conversation's folder, but no branch is ever made of it.
func (m model) dxBranch() string {
	if m.dxNoBranch() {
		return "no branch"
	}
	slug := dxSlugWords(m.dxTitle, dxBranchWords)
	if slug == "" {
		slug = "untitled"
	}
	return strings.TrimSpace(m.dxPrefixText()) + slug
}

// dxPrefixText is PREFIX as it reads: this dispatch's override where one was
// typed, settings' default where none was. The default is read rather than
// copied in when the form opens, so a form nobody touched never disagrees
// with the config — and never counts as typed into (dxTouched).
func (m model) dxPrefixText() string {
	if m.dxPrefix != nil {
		return *m.dxPrefix
	}
	return m.cfg.EffectiveBranchPrefix()
}

// dxSetPrefix records an edit to PREFIX as this dispatch's override.
func (m model) dxSetPrefix(p string) model {
	m.dxPrefix = &p
	return m
}

// ---- what the dispatcher is actually told -------------------------------------

// dxDispatch turns the form into the two strings a launch needs: the name the
// dispatch is filed under, and the prompt the dispatcher actually receives.
//
// They must never be the same string, and they no longer even come from the
// same field: the name is TITLE, and the prompt opens with TITLE and then
// carries WHAT whole. A name has to be short, because the slug it makes also
// names the branch, the worktree directory and the tmux session; a brief has to
// be whole, because it is the only description of the work that ever reaches
// the session.
//
// This seam was cut when both readings came off WHAT alone. Submitting named
// the feature from the capped slug and then composed the prompt from that *same
// capped value*, so a cap meant to bound three filesystem-facing names silently
// truncated the brief as well: everything past the fifth word was discarded at
// the form, before the record was written and before claude was started, and
// the sentence had no other copy. Real records still carry the prompt
// "dispatching immediate look up when", which stops mid-clause on the word the
// condition was about to follow.
//
// Splitting that field into TITLE and WHAT removes the collision at its source.
// The two returns stay: a caller that reconstructs the brief from the feature
// name is precisely the bug, and one function returning both is what stops the
// next one from trying.
func dxDispatch(title, what, goal string) (feature, prompt string) {
	title, what = strings.TrimSpace(title), strings.TrimSpace(what)
	return dxFeatureName(title), dxPrompt(title, what, goal)
}

// dxPrompt composes the prompt. what is the sentence as it was typed, in full:
// the feature name is an abbreviation of it, and abbreviating a brief is not the
// same thing as abbreviating a name.
//
// DONE WHEN has no plumbing behind it — nothing watches a dispatcher to see
// whether its condition came true — so it is an instruction, and this is the
// only place it exists. Keep the copy inside what a prompt can promise.
//
// MODE's sentence is not added here any more: the working contract for the
// mode is composed at Launch (dispatch.Contract), so the + overlay and the
// backlog's launches carry it too — this form was the only way in that did.
//
// TITLE leads, on its own line, because it is the name the branch, the worktree
// and every screen file this work under: the session should know what it is
// building before it reads the brief. WHAT follows as the body.
func dxPrompt(title, what, goal string) string {
	lines := []string{title}
	if what != "" {
		lines = append(lines, "", what)
	}
	if s := dispatchpkg.GoalSentence(goal); s != "" {
		lines = append(lines, "", s)
	}
	return strings.Join(lines, "\n")
}

// ---- keys ---------------------------------------------------------------------

// dxKey is the form's editor, and the whole key surface while it is open.
//
// Text comes from the key message's runes via typedTextFor, never from the
// key's name: bubbletea coalesces a fast burst or a paste into ONE message
// carrying every rune, and rebuilding from the name would keep only the first
// (or the brackets a paste is reported inside).
//
// The branch order is load-bearing. MODE is tested before backspace and before
// text, so on that line space cycles rather than typing a character; and the
// text branch is last, so nothing typeable can shadow a navigation key.
func (m model) dxKey(k string) (model, tea.Cmd) {
	rows := m.dxRows()
	field := m.dxField
	// A caret put in another field is that field's, and this one's is at its
	// end: leaving a field and coming back puts the caret where typing resumes.
	if m.dxCaret.field != field {
		m.dxCaret = dxCaret{field: field}
	}

	switch k {
	case "esc":
		return m.dxReset(), nil

	case "ctrl+d", "ctrl+enter":
		// The design fires on ctrl+⏎, which a terminal cannot report: ctrl+m
		// arrives as a plain enter outside the kitty protocol. ctrl+d is this
		// cockpit's existing "submit from anywhere" (the dispatch overlay's
		// prompt takes it too), and it is the key the footer advertises.
		// "ctrl+enter" is accepted in case bubbletea ever does report it.
		return m.dxSubmit()

	case "ctrl+g":
		// Claude Code's own key for "write this prompt in my editor"
		// (dxeditor.go). On a field that is a few words it does nothing.
		if dxEditable(field) {
			return m.dxOpenEditor(field)
		}
		return m, nil

	case "tab":
		m.dxField = m.dxWalk(field, 1, true)
		return m, nil

	case "shift+tab":
		m.dxField = m.dxWalk(field, -1, true)
		return m, nil

	case "enter":
		if field == dxFanoutF {
			return m.dxSubmit()
		}
		m.dxField = m.dxWalk(field, 1, false)
		return m, nil

	case "down":
		if field == dxWhereF {
			m.dxRepo = mini(m.dxRepo+1, maxi(len(rows)-1, 0))
			return m, nil
		}
		m.dxField = m.dxWalk(field, 1, false)
		return m, nil

	case "up":
		if field == dxWhereF {
			m.dxRepo = maxi(m.dxRepo-1, 0)
			return m, nil
		}
		m.dxField = m.dxWalk(field, -1, false)
		return m, nil
	}

	// MODE, MODEL, ACCOUNT and FAN OUT are switches, not fields: space walks the
	// positions, left/right steer within the line, and nothing else on them
	// types. These have to sit above the text branch, because typedText turns
	// a space into " ".
	//
	// `a` survives on MODE from when that line was AUTO and had two positions;
	// it is still the letter the field is reached for, and cycling is what it
	// now does. left/right are here because a switch is a list, and a list you
	// can only walk one way makes the far choice that many keypresses. The vim
	// pair is deliberately not bound: `h` leaves this lens from an untouched
	// form, and one key that navigates on an empty form and edits on a filled
	// one is the kind of thing nobody remembers under pressure.
	if field == dxModeF {
		switch k {
		case " ", "space", "a", "right":
			m.dxMode = dispatchpkg.Next(m.dxMode.Normalize())
		case "left":
			m.dxMode = dispatchpkg.Prev(m.dxMode.Normalize())
		}
		return m, nil
	}
	if field == dxModelF {
		switch k {
		case " ", "space", "right":
			m.dxModel = dispatchpkg.NextModel(m.dxModel.Normalize())
		case "left":
			m.dxModel = dispatchpkg.PrevModel(m.dxModel.Normalize())
		}
		return m, nil
	}
	if field == dxAccountF {
		names := m.accountNames()
		i := m.dxAccountSel()
		switch k {
		case " ", "space", "right":
			m.dxAccount = names[(i+1)%len(names)]
		case "left":
			m.dxAccount = names[(i+len(names)-1)%len(names)]
		}
		return m, nil
	}
	if field == dxFanoutF {
		switch k {
		case " ", "space", "left", "right":
			// Two positions: every direction is the other one.
			m.dxFanOut = !m.dxFanOut
		}
		return m, nil
	}
	if field == dxBranchF {
		switch k {
		case " ", "space", "left", "right":
			if row, ok := m.dxPicked(); ok && row.whole {
				// Not a refusal of the switch so much as a fact about the row:
				// there is no one repo here to cut a branch in.
				m.notice = "a whole product has no one repo to cut a branch in — pick a repo for that"
				return m, nil
			}
			if m.dxBranching.None() {
				m.dxBranching = dispatchpkg.BranchNew
			} else {
				m.dxBranching = dispatchpkg.BranchNone
			}
		}
		return m, nil
	}

	// The caret's keys (dxcaret.go): backspace and delete a character, ctrl+w
	// the word before the caret, ctrl+u everything before it and ctrl+k
	// everything after, and the arrows, home and end to move. ctrl+u with the
	// caret at the end clears the field — the way out of one field without
	// leaving the form, since esc takes the repo pick, the root, the mode and
	// every other field with it, and backspace one character at a time is no
	// way out of a paste.
	if mm, ok := m.dxCaretKey(field, k); ok {
		return mm, nil
	}

	// Text goes in at the caret. WHAT is the one field here that holds a
	// paragraph, so a pasted brief keeps its line breaks; every other field is
	// one line, and a paste into it is folded onto that line (typedTextFor).
	typed := typedTextFor
	if field == dxWhatF {
		typed = typedBlockFor
	}
	if s, ok := typed(m.key, k); ok {
		m = m.dxEdit(field, func(h, t string) (string, string) { return h + s, t })
	}
	// Everything else is swallowed: the form owns the keyboard, and a stray
	// key must not act on the queue behind it.
	return m, nil
}

// dxSkips reports whether a field has nothing to say for this dispatch. With
// no branch, ROOT and PREFIX shape nothing, and a walk that stopped on them
// would be two keypresses spent on lines that do nothing.
func (m model) dxSkips(f dxFieldID) bool {
	return m.dxNoBranch() && (f == dxRootF || f == dxPrefixF)
}

// dxWalk is the field walk: delta fields on from f, passing over any field
// with nothing to say. wrap is tab's walk, round the end; otherwise it stops at
// WHERE and FAN OUT, as enter and the arrows always have.
func (m model) dxWalk(f dxFieldID, delta int, wrap bool) dxFieldID {
	at := f
	for i := 0; i < int(dxFieldCount); i++ {
		n := int(at) + delta
		switch {
		case wrap:
			n = (n + int(dxFieldCount)) % int(dxFieldCount)
		case n < int(dxWhereF) || n > int(dxFanoutF):
			return f
		}
		at = dxFieldID(n)
		if !m.dxSkips(at) {
			return at
		}
	}
	return f
}

// dxNoBranch reports whether this dispatch cuts no branch: BRANCH says none,
// or the row picked is a whole product, which has no one repo to cut one in.
func (m model) dxNoBranch() bool {
	if row, ok := m.dxPicked(); ok && row.whole {
		return true
	}
	return m.dxBranching.None()
}

// dxSubmit validates and hands off. It never closes the form on a failure: what
// the human typed is the only copy of it, and a form that vanished with the
// sentence in it would be the worst possible answer to "you forgot a field".
func (m model) dxSubmit() (model, tea.Cmd) {
	row, ok := m.dxPicked()
	if !ok {
		m.notice = "nothing matches — widen the filter"
		return m, nil
	}
	goal := strings.TrimSpace(m.dxGoal)
	mode := m.dxMode.Normalize()
	mdl := m.dxModel.Normalize()
	root := dispatchpkg.Root(m.dxRoot).Normalize()
	fanOut := m.dxFanOut
	acct := m.acctNormalize(m.dxAccount)
	feature, prompt := dxDispatch(m.dxTitle, m.dxWhat, goal)
	if feature == "" {
		// Empty *or* unslugabble: a title of nothing but punctuation passes a
		// plain "is it blank" test and then fails inside Launch, where the human
		// is no longer looking at the form.
		m.dxField, m.notice = dxTitleF, "name it — the branch is named from the title"
		return m, nil
	}
	// Asked before WHAT is: a title this long is almost always the brief, typed
	// or pasted into the wrong field, and "say what it should do" would send the
	// human to an empty WHAT without saying where their brief went.
	if n, long := m.dxTitleLong(); long {
		m.dxField = dxTitleF
		m.notice = "a title is a few words, this one is " + itoa(n) + " characters — " +
			"the brief goes in WHAT · ctrl+u clears the title"
		return m, nil
	}
	if strings.TrimSpace(m.dxWhat) == "" {
		m.dxField = dxWhatF
		m.notice = "say what it should do — the title alone is not a brief"
		return m, nil
	}
	if m.dxNoBranch() {
		return m.dxSubmitBranchless(row, feature, prompt, goal, mode, mdl, fanOut, acct)
	}
	// Caught here rather than at the launch: a root that is not a branch is a
	// typo nine times in ten, and the launch would refuse it after this form —
	// and the sentence in it — had gone.
	if bad := m.dxRootProblem(row.repo, root); bad != "" {
		m.dxField, m.notice = dxRootF, bad
		return m, nil
	}
	prefix := strings.TrimSpace(m.dxPrefixText())
	if bad := dispatchpkg.PrefixProblem(prefix); bad != "" {
		m.dxField, m.notice = dxPrefixF, "prefix: "+bad
		return m, nil
	}
	branch := m.dxBranch()

	m = m.dxReset()
	// Present tense: nothing has launched yet. launchCmd's actionMsg replaces
	// this line with what actually happened, including "launch failed: …".
	notice := "dispatching · " + row.repo + " · " + branch
	if goal != "" {
		notice += " · runs until: " + goal
	} else {
		notice += dxUngoaledNotice(mode)
	}
	// The mode is always named, not only when it is the interesting one: it now
	// configures the session rather than describing it, and a launch flag the
	// notice stayed quiet about would be a setting the human never saw applied.
	// The model is named only when one was chosen — "default" is the absence of
	// a flag, and naming a model we did not pass would be a fabricated fact.
	notice += " · " + string(mode)
	if mdl != dispatchpkg.DefaultModel {
		notice += " · " + string(mdl)
	}
	// Same rule as the model: named only when it was chosen. The default names
	// no branch until the launch has asked origin which one it is.
	if !root.IsDefault() {
		notice += " · from " + string(root)
	}
	if acct != account.Default {
		notice += " · on " + acct
	}
	if fanOut {
		notice += " · fans out"
	}
	m.notice = notice
	// The row goes on the table now, not when the launch comes back. The form is
	// closing over the table it was drawn on top of, and without this the human
	// watches their dispatch land on an unchanged screen — or, with nothing else
	// in flight, on a blank form, because that is what this lens shows when the
	// table is empty. fleetSync re-keys the cursor over the row that just moved
	// down; on an empty table it lands the cursor on the new row itself.
	m = m.markPending(m.pendingFor(row.repo, feature, prompt)).fleetSync()
	return m, dxLaunch(m.cfg, row.repo, feature, prompt, mode, mdl, root, &prefix, fanOut, acct)
}

// dxSubmitBranchless hands off a dispatch that cuts no branch: a conversation
// that starts on row's repo, or one about row's whole product. ROOT and PREFIX
// are not read — they shape a branch, and there is none — so a root that would
// be refused for a branch dispatch does not stop this one.
func (m model) dxSubmitBranchless(row dxRepoRow, feature, prompt, goal string, mode dispatchpkg.Mode,
	mdl dispatchpkg.Model, fanOut bool, acct string) (model, tea.Cmd) {
	product, repo := "", row.repo
	if row.whole {
		product, repo = row.product, ""
	}
	m = m.dxReset()
	notice := "dispatching · " + dxScopeLabel(row) + " · no branch"
	if goal != "" {
		notice += " · runs until: " + goal
	} else {
		notice += " · answers in the conversation"
	}
	notice += " · " + string(mode)
	if mdl != dispatchpkg.DefaultModel {
		notice += " · " + string(mdl)
	}
	if acct != account.Default {
		notice += " · on " + acct
	}
	if fanOut {
		notice += " · fans out"
	}
	m.notice = notice
	m = m.markPending(m.pendingBranchless(row.product, repo, feature, prompt)).fleetSync()
	return m, launchBranchless(m.cfg, product, repo, feature, prompt, mode, mdl, fanOut, acct)
}

// dxScopeLabel is what a branchless dispatch spans, as the form says it: the
// repo it starts on and the product it reaches, or all of a product.
func dxScopeLabel(row dxRepoRow) string {
	switch {
	case row.whole:
		return "all of " + row.product
	case row.product == dxUnassigned:
		return row.repo
	}
	return row.repo + " across " + row.product
}

// dxLaunch is the launch dxSubmit hands off to — see launchDispatch, which the
// `+` overlay hands off to as well.
var dxLaunch = launchDispatch

// ---- view strings -------------------------------------------------------------

// dxRepoCount sits at the right of the WHERE line: how much of the portfolio
// the filter is showing.
//
// It counts repos: a whole-product row is a way to dispatch, not one more repo.
func (m model) dxRepoCount() string {
	repoRows := func(rows []dxRepoRow) int {
		n := 0
		for _, r := range rows {
			if !r.whole {
				n++
			}
		}
		return n
	}
	n, all := repoRows(m.dxRows()), repoRows(m.dxAllRepos())
	if n == all {
		return itoa(n) + " repos · type to filter"
	}
	return itoa(n) + " of " + itoa(all)
}

// dxRepoNone replaces the list when the filter matches nothing, and says which
// key undoes that.
func (m model) dxRepoNone() string {
	if len(m.dxRows()) == 0 {
		return "nothing matches — backspace to widen"
	}
	return ""
}

// dxTitleHint turns into the branch preview as soon as there is something to
// preview — the one place the human sees the name their history is filed under.
//
// Past a name's length it stops previewing and says so, as it happens rather
// than at submit: the branch would be five words cut from a paragraph, and the
// line is the one place on the form that sees TITLE growing into a brief.
func (m model) dxTitleHint() string {
	if n, long := m.dxTitleLong(); long {
		return itoa(n) + " characters — longer than a title (" + itoa(featureNameMax) +
			"), the brief goes in WHAT · ctrl+u clears"
	}
	if m.dxNoBranch() {
		return "no branch · a few words name the conversation and its session"
	}
	if strings.TrimSpace(m.dxTitle) != "" {
		return "branch " + m.dxBranch()
	}
	return "a few words · names the branch, the worktree and the session"
}

// dxWhatHint says what WHAT is for, and — while it has the keyboard — that
// enter leaves the field. A box that grows as you type invites enter as a
// newline, and this form has no newline: enter is the field walk everywhere
// else on the screen, and it stays that here.
func (m model) dxWhatHint() string {
	if m.dxField == dxWhatF {
		return "wraps as you type · ctrl+g opens it in your editor · enter moves on · ctrl+d dispatches"
	}
	if strings.TrimSpace(m.dxWhat) != "" {
		return "the brief the session opens with"
	}
	return "the work itself — as long as it needs to be"
}

// dxUngoaledNotice is the launch notice's clause for a dispatch with no DONE
// WHEN — the same distinction dxGoalHint draws, in the notice's shorter words.
func dxUngoaledNotice(mode dispatchpkg.Mode) string {
	if mode.Normalize() == dispatchpkg.ModeAuto {
		return " · runs to an open pr"
	}
	return " · one pass, then waits"
}

// dxGoalHint says what leaving DONE WHEN empty costs, which depends on the
// mode: auto's contract takes the brief through to an open PR and stops only
// for a call that is the human's (dispatch.Contract); manual and plan stop
// after one pass by design.
func (m model) dxGoalHint() string {
	if strings.TrimSpace(m.dxGoal) != "" {
		return "it keeps working until this is true"
	}
	if m.dxNoBranch() {
		return "optional · leave empty and it answers in the conversation, then waits for you"
	}
	if m.dxMode.Normalize() == dispatchpkg.ModeAuto {
		return "optional · leave empty and it works to an open PR, stopping only for your call"
	}
	return "optional · leave empty and it does one pass, then waits for you"
}

// dxRootHint says what ROOT does and what leaving it blank means. Blank is the
// answer for nearly every dispatch, so the hint names the default rather than
// asking for a branch.
func (m model) dxRootHint() string {
	if m.dxNoBranch() {
		return "no branch, so nothing is cut — it reads each repo's own checkout as it is"
	}
	root := dispatchpkg.Root(m.dxRoot).Normalize()
	if !root.IsDefault() {
		return "cut from " + string(root) + " instead of the default branch"
	}
	if rb := m.dxRepoRoot(); rb != "" {
		return "optional · blank cuts from " + rb + ", this repo's root branch (config)"
	}
	return "optional · blank cuts from the repo's default branch, as origin sees it"
}

// dxRepoRoot is the picked repo's own root branch (config's [root_branches]),
// which a blank ROOT cuts from, or "" when it has none or nothing is picked.
func (m model) dxRepoRoot() string {
	row, ok := m.dxPicked()
	if !ok {
		return ""
	}
	return m.cfg.RootBranchFor(row.repo)
}

// dxPrefixNote sits at the right of PREFIX: whether this is the default or a
// change for this one dispatch, and what git would refuse in it. The branch it
// makes is TITLE's hint and the summary's, so it is not repeated here.
func (m model) dxPrefixNote() string {
	if m.dxNoBranch() {
		return "no branch, so no prefix"
	}
	p, def := strings.TrimSpace(m.dxPrefixText()), m.cfg.EffectiveBranchPrefix()
	if bad := dispatchpkg.PrefixProblem(p); bad != "" {
		return bad
	}
	if p == def {
		if p == "" {
			// Otherwise the line is a blank field beside "the default", which
			// reads as a value that failed to load rather than as "none".
			return "none, the default · settings changes it for every dispatch"
		}
		return "the default · settings changes it for every dispatch"
	}
	if def == "" {
		def = "none"
	}
	if p == "" {
		return "none, for this dispatch · the default is " + def
	}
	return "this dispatch only · the default is " + def
}

// dxRootProblem is ROOT's validation: the sentence to show when the typed
// branch is not one this repo has, and "" when there is nothing to say.
//
// "Nothing to say" covers the case where we cannot check — a repo the scan has
// not turned up yet has no path to read branches from, and a form that refused
// a branch on the strength of a list it could not read would be worse than one
// that let the launch answer. The launch checks too, and refuses out loud.
func (m model) dxRootProblem(repoName string, root dispatchpkg.Root) string {
	if root.IsDefault() {
		return ""
	}
	r, ok := discoveredRepo(repoName)
	if !ok {
		return ""
	}
	branches := dispatchpkg.RootBranches(r.Path)
	if len(branches) == 0 {
		return ""
	}
	want := strings.ToLower(string(root))
	var near []string
	for _, b := range branches {
		if b.Name == string(root) {
			return ""
		}
		if len(near) < 3 && dxRootNear(strings.ToLower(b.Name), want) {
			near = append(near, b.Name)
		}
	}
	if len(near) > 0 {
		return "no branch " + string(root) + " in " + repoName + " — did you mean " + strings.Join(near, ", ") + "?"
	}
	return "no branch " + string(root) + " in " + repoName + " — clear it to cut from the default branch"
}

// dxRootNear reports whether branch is close enough to what was typed to be
// worth naming as a "did you mean".
//
// Substring either way catches the half-typed name and the extra segment. The
// edit distance catches what a substring test cannot see at all — the mistyped
// one, which is the case this exists for: "realese/24" shares only two
// characters with "release/24" before it diverges, so no prefix or containment
// rule finds it, and two edits do.
func dxRootNear(branch, want string) bool {
	if strings.Contains(branch, want) || strings.Contains(want, branch) {
		return true
	}
	return dxEditDistance(branch, want) <= dxRootTypos
}

// dxRootTypos is how many edits still counts as "did you mean". Two catches a
// transposition, a doubled letter and a dropped one; past that the suggestions
// stop being about what was typed.
const dxRootTypos = 2

// dxEditDistance is Levenshtein distance, capped: anything past dxRootTypos is
// reported as dxRootTypos+1, since the caller only ever compares against the
// threshold and a branch list is walked in full on every submit.
func dxEditDistance(a, b string) int {
	over := dxRootTypos + 1
	if d := len(a) - len(b); d > dxRootTypos || d < -dxRootTypos {
		return over
	}
	// One row of the matrix, rolled forward.
	prev := make([]int, len(b)+1)
	cur := make([]int, len(b)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(a); i++ {
		cur[0] = i
		best := cur[0]
		for j := 1; j <= len(b); j++ {
			cost := 1
			if a[i-1] == b[j-1] {
				cost = 0
			}
			cur[j] = mini(mini(cur[j-1]+1, prev[j]+1), prev[j-1]+cost)
			best = mini(best, cur[j])
		}
		if best > dxRootTypos {
			// Every path through this row is already too far; nothing later can
			// bring it back under the threshold.
			return over
		}
		prev, cur = cur, prev
	}
	return mini(prev[len(b)], over)
}

// dxModeGap separates the positions on a switch line.
const dxModeGap = "  "

// dxSwitchValue is a switch: every position drawn, with a caret on the chosen
// one.
//
// They are drawn together rather than as a single word because a two-position
// switch could say "on" and be understood as "off is the other one", while a
// wider one showing only its current value hides most of the offer behind a
// key nobody knows to press.
//
// The caret is what marks the selection; the colour only reinforces it. Colour
// alone is not a marker here — the positions read identically without it — so
// a terminal with no colour, or an eye that cannot separate green from grey,
// would have no way to tell which one is armed.
func dxSwitchValue(words []string, sel int) string {
	parts := make([]string, 0, len(words))
	for i, w := range words {
		if i == sel {
			parts = append(parts, fg(cGreen, "▸"+w))
			continue
		}
		parts = append(parts, fg(cFaint, " "+w))
	}
	return strings.Join(parts, dxModeGap)
}

// dxSwitchWidth is what dxSwitchValue occupies on screen — the words, their
// carets and the gaps, without the colour escapes dispWidth would have to see
// through.
func dxSwitchWidth(words []string) int {
	w := 0
	for i, word := range words {
		if i > 0 {
			w += dispWidth(dxModeGap)
		}
		w += dispWidth("▸" + word)
	}
	return w
}

// dxModeWords are MODE's positions, in the offer order the switch cycles in.
func dxModeWords() []string {
	out := make([]string, 0, len(dispatchpkg.Modes()))
	for _, k := range dispatchpkg.Modes() {
		out = append(out, string(k))
	}
	return out
}

// dxModeSel is the position the caret sits on.
func (m model) dxModeSel() int {
	cur := m.dxMode.Normalize()
	for i, k := range dispatchpkg.Modes() {
		if k == cur {
			return i
		}
	}
	return 0
}

// dxModeHint describes what the chosen mode actually does to the session, and
// — this being a switch on a line rather than a list — which key moves it.
func (m model) dxModeHint() string { return m.dxMode.Hint() + " · space cycles" }

// dxModelWords are MODEL's positions: the default, then whatever aliases the
// installed claude advertises (see dispatch/model.go). On a machine whose help
// we cannot read this is one word, and the switch is honest about having
// nothing else to offer.
func dxModelWords() []string {
	out := make([]string, 0, len(dispatchpkg.Models()))
	for _, k := range dispatchpkg.Models() {
		out = append(out, string(k))
	}
	return out
}

func (m model) dxModelSel() int {
	cur := m.dxModel.Normalize()
	for i, k := range dispatchpkg.Models() {
		if k == cur {
			return i
		}
	}
	return 0
}

func (m model) dxModelHint() string { return m.dxModel.Hint() + " · space cycles" }

// dxAccountWords are ACCOUNT's positions: each account by name, with the
// least of its two limits' percentage left beside it where a status line has
// reported one — the figure the choice is made on, on the line it is made.
func (m model) dxAccountWords() []string {
	now := time.Now()
	names := m.accountNames()
	out := make([]string, len(names))
	for i, n := range names {
		out[i] = n
		if pct := m.acctPct(n, now); pct != "" {
			out[i] += " " + pct
		}
	}
	return out
}

func (m model) dxAccountSel() int {
	cur := m.acctNormalize(m.dxAccount)
	for i, n := range m.accountNames() {
		if n == cur {
			return i
		}
	}
	return 0
}

// dxAccountHint is the chosen account in full: who it is, both windows and
// the age of the reading — or what would stop it running a dispatch.
func (m model) dxAccountHint() string {
	return m.acctDetail(m.acctNormalize(m.dxAccount), time.Now()) + " · space cycles"
}

// dxBranchOptions are BRANCH's two positions, in dispatch.Branchings' order.
func dxBranchOptions() []string { return []string{"own branch", "no branch"} }

func (m model) dxBranchSel() int {
	if m.dxNoBranch() {
		return 1
	}
	return 0
}

// dxBranchHint says what the chosen position makes of this dispatch: its own
// branch, or a conversation, and for a conversation what it can reach.
func (m model) dxBranchHint() string {
	row, ok := m.dxPicked()
	switch {
	case ok && row.whole:
		return "a conversation across all " + itoa(row.repos) + " repos of " + row.product + " · no branch to cut"
	case !m.dxNoBranch():
		return "cuts its own branch, for work that ends in a pull request · space flips"
	case ok && row.product != dxUnassigned:
		return "a conversation that starts on " + row.repo + " and reaches all of " + row.product + " · space flips"
	}
	return "a conversation about this repo, with no branch · space flips"
}

// dxFanoutWords are FAN OUT's two positions. "solo" rather than "off" because
// the switch is about who does the work, and the off state is a working state,
// not an absence.
func dxFanoutWords() []string { return []string{"solo", "fan out"} }

func (m model) dxFanoutSel() int {
	if m.dxFanOut {
		return 1
	}
	return 0
}

// dxFanoutHint says what the chosen position actually does: on adds the
// ultracode sentence to the prompt (see dispatch/fanout.go), off adds nothing.
func (m model) dxFanoutHint() string {
	if m.dxFanOut {
		return "may spread across multiple agents where the task splits · space flips"
	}
	return "one session does all the work itself · space flips"
}

// dxSummary is the whole form in one line: where it lands, what it will be
// called, whether it needs you, and — only when they were chosen — what it
// runs on and whether it may fan out.
//
// The model appears only when one was picked: "default" passes no --model, so
// the session runs whatever the user's Claude Code default is, and naming a
// model we did not choose would be a fabricated fact on the most-read line of
// the screen.
func (m model) dxSummary() string {
	row, ok := m.dxPicked()
	if !ok {
		return "pick a repo to dispatch into"
	}
	s := row.repo + " · " + m.dxBranch() + " · " + m.dxMode.Summary()
	switch root := dispatchpkg.Root(m.dxRoot).Normalize(); {
	case m.dxNoBranch():
		// Where it reaches, in place of where it is cut from.
		s = dxScopeLabel(row) + " · no branch · " + m.dxMode.Summary()
	case !root.IsDefault():
		s += " · from " + string(root)
	case m.dxRepoRoot() != "":
		s += " · from " + m.dxRepoRoot()
	}
	if mdl := m.dxModel.Normalize(); mdl != dispatchpkg.DefaultModel {
		s += " · " + string(mdl)
	}
	if acct := m.acctNormalize(m.dxAccount); acct != account.Default {
		s += " · on " + acct
	}
	if m.dxFanOut {
		s += " · fans out"
	}
	return s
}

// dxFooterHelp is the chrome row while the form is open. It advertises only
// keys that exist here: ctrl+d and not the design's ctrl+⏎, and the exits only
// while they are still exits.
func (m model) dxFooterHelp() string {
	if !m.dxAtRest() {
		// ctrl+g only where it does something: WHAT and DONE WHEN.
		if dxEditable(m.dxField) {
			return "enter next field · tab moves · ctrl+g editor · ctrl+u clears · ctrl+d dispatch · esc cancel"
		}
		return "enter next field · tab moves · ctrl+u clears · ctrl+d dispatch · esc cancel"
	}
	if !m.cqDispatch {
		// The form standing in for an empty table, where h is still the way to
		// history (cq_keys.go).
		return "dispatch · enter next field · tab moves · h history · 1…6 sections"
	}
	return "dispatch · enter next field · tab moves · esc cancel · 1…6 sections"
}

// ---- view ---------------------------------------------------------------------

const (
	dxLabelW  = 11 // the design's 11ch label column
	dxGapW    = 2  // the design's 2ch flex gap
	dxIndent  = 13 // the repo list's padding-left: label column + gap
	dxNarrowW = 60 // below this the list gives the indent back to the repo name

	// dxWhatMax is how tall WHAT may grow. Past six rows the form stops being a
	// form and the repo list has nowhere left to be; the text keeps going, and
	// the box scrolls to hold the end — the part being typed.
	dxWhatMax = 6
	// dxListFloor is how many repo rows WHAT may never take. A hidden repo is a
	// repo that cannot be picked, and unlike the text it cannot be typed back
	// into view.
	dxListFloor = 3
)

// dxView is the dispatch prompt pane: the lead, the five fields, and the line
// that says what is getting on without you. cqViewEmpty renders it.
//
// Same row discipline as the rest of the triage lens (see cq_view.go): fixed
// spacers carrying a shed order, one flex gap, and one block — the repo list —
// that shrinks before any spacer does, because whitespace is only the shape of
// the pane while a hidden repo is a repo the human cannot pick.
func (m model) dxView(w, h int) string {
	inner := cqInner(w)

	head := []cqRow{
		cqGap(3), cqGap(4),
		cqFixed(flG(fg(cDim, truncate(m.cqPromptLead(), inner)))),
		cqGap(1), cqGap(2),
		cqFixed(m.dxFieldRow(inner, "WHERE", dxWhereF, m.dxRepoCount())),
	}

	// The gap under TITLE is order 10: the last spacer to go, because the two
	// fields either side of it are the two the human types into, and a title
	// touching its brief reads as one run-on sentence.
	aboveWhat := []cqRow{
		cqGap(5),
		cqFixed(m.dxFieldRow(inner, "TITLE", dxTitleF, "")),
		cqFixed(dxHintRow(inner, m.dxTitleHint())),
		cqGap(10),
	}
	belowWhat := []cqRow{
		cqFixed(dxHintRow(inner, m.dxWhatHint())),
		cqGap(7),
		cqFixed(m.dxFieldRow(inner, "DONE WHEN", dxGoalF, "")),
		cqFixed(dxHintRow(inner, m.dxGoalHint())),
		cqGap(8),
		cqFixed(dxSwitchRow(inner, m.dxField == dxBranchF, "BRANCH", dxBranchOptions(), m.dxBranchSel(), m.dxBranchHint())),
		cqFixed(m.dxFieldRow(inner, "ROOT", dxRootF, "")),
		cqFixed(dxHintRow(inner, m.dxRootHint())),
		cqFixed(m.dxFieldRow(inner, "PREFIX", dxPrefixF, m.dxPrefixNote())),
		cqFixed(dxSwitchRow(inner, m.dxField == dxModeF, "MODE", dxModeWords(), m.dxModeSel(), m.dxModeHint())),
		cqFixed(dxSwitchRow(inner, m.dxField == dxModelF, "MODEL", dxModelWords(), m.dxModelSel(), m.dxModelHint())),
		cqFixed(dxSwitchRow(inner, m.dxField == dxAccountF, "ACCOUNT", m.dxAccountWords(), m.dxAccountSel(), m.dxAccountHint())),
		cqFixed(dxSwitchRow(inner, m.dxField == dxFanoutF, "FAN OUT", dxFanoutWords(), m.dxFanoutSel(), m.dxFanoutHint())),
		cqGap(6),
		cqFixed(dxHintRow(inner, m.dxSummary())),
	}

	tail := []cqRow{
		cqFixed(flG(fg(cFaint, truncate(cqUnattendedLine(), maxi(1, inner))))),
		cqGap(9),
	}

	// WHAT takes the rows its text needs out of the height nothing else has
	// claimed — never more than dxWhatMax, and never the repo list's floor. The
	// floor is only worth reserving where there is something to stand on it:
	// with two repos matching it is two rows, and with none it is the single
	// line that says so.
	floor := mini(dxListFloor, maxi(1, len(m.dxRows())))
	fixed := len(head) + len(aboveWhat) + len(belowWhat) + len(tail)
	whatRows := m.dxWhatRows(inner, mini(dxWhatMax, maxi(1, h-fixed-floor)))

	body := make([]cqRow, 0, len(aboveWhat)+len(whatRows)+len(belowWhat))
	body = append(body, aboveWhat...)
	for _, ln := range whatRows {
		body = append(body, cqFixed(ln))
	}
	body = append(body, belowWhat...)

	// The list takes what is left after everything that must be on screen, and
	// never more rows than it has repos to show.
	list := m.dxRepoLines(inner, maxi(0, h-len(head)-len(body)-len(tail)))

	rows := make([]cqRow, 0, len(head)+len(list)+len(body)+len(tail)+1)
	rows = append(rows, head...)
	for _, ln := range list {
		rows = append(rows, cqFixed(ln))
	}
	rows = append(rows, body...)
	rows = append(rows, cqFill())
	rows = append(rows, tail...)
	return cqRender(rows, h)
}

// dxFieldRow is one labelled input line: LABEL, the typed value, the caret, and
// (on WHERE only) a right-aligned count.
func (m model) dxFieldRow(inner int, label string, f dxFieldID, right string) string {
	active := m.dxField == f
	lbl := fg(dxLabelColor(active), padTo(truncate(label, dxLabelW), dxLabelW, alignLeft))
	room := inner - dxLabelW - dxGapW
	if right != "" {
		room -= dispWidth(right) + dxGapW
	}
	head, tail := m.dxSplit(f)
	// ROOT and PREFIX shape a branch, and show blank with no branch: a prefix
	// printed beside "no branch, so no prefix" reads as one that will be used.
	// What was typed is kept, and comes back if BRANCH goes back to its own.
	if m.dxSkips(f) {
		head, tail = "", ""
	}
	left := lbl + blank(dxGapW) + dxValue(head, tail, active, room)
	if right == "" {
		return flG(left)
	}
	return flG(flSpread(left, fg(cFaint, right), inner))
}

// dxHintRow is a line in the value column: the hints under WHAT and DONE WHEN,
// and the summary.
func dxHintRow(inner int, s string) string {
	if s == "" {
		return flG("")
	}
	return flG(blank(dxIndent) + fg(cFaint, truncate(s, maxi(1, inner-dxIndent))))
}

// dxSwitchRow is one switch line — MODE, MODEL or FAN OUT: the positions with
// the chosen one lit, then what it means. It has no caret: there is nothing to
// type into it, and a caret would say otherwise.
//
// The value is drawn here from its words, because it arrives coloured and its
// width has to come from the words themselves — the colour escapes are not
// columns, and budgeting the hint against them would leave the line short.
func dxSwitchRow(inner int, active bool, label string, words []string, sel int, hint string) string {
	lbl := fg(dxLabelColor(active), padTo(label, dxLabelW, alignLeft))
	room := maxi(1, inner-dxLabelW-dxGapW-dxSwitchWidth(words)-dxGapW)
	return flG(lbl + blank(dxGapW) + dxSwitchValue(words, sel) + blank(dxGapW) + fg(cFaint, truncate(hint, room)))
}

// dxLabelColor lifts the label of the field that owns the keyboard, which is
// the only cue the form gives about where a keystroke will land.
func dxLabelColor(active bool) string {
	if active {
		return cWhite
	}
	return cFaint
}

// dxValue is a field's text with the block caret in it: head is the text
// before the caret, tail the text from it on.
//
// The caret is steady. The design blinks it, but the cockpit has no blink tick
// and adding one would cost a full redraw twice a second for a cursor the
// terminal already draws. At the end of the text it is a block of its own; in
// the middle it is the character it stands on, drawn in reverse.
//
// When the value outgrows its room the caret stays on screen: what follows it
// is given up to half the room, and what comes before it the rest, so with the
// caret at the end the line scrolls left as it always has, and moved back into
// a long title the text slides past a caret that stays put mid-field. The
// window is worked out from the caret every frame rather than remembered, so
// nothing else has to keep it in step. An inactive field shows its end and
// keeps the caret's column as a space, so the fields stay in line.
//
// The value is drawn through oneLine even though typing already folds it: this
// row is budgeted as one row, and a value set any other way (a pre-filled
// filter, a later caller) must not be able to draw as several.
func dxValue(head, tail string, active bool, room int) string {
	if room < 1 {
		return ""
	}
	head, tail = oneLine(head), oneLine(tail)
	if !active {
		return fg(cFg, tailFit(head+tail, room-1)) + " "
	}
	under, rest := " ", ""
	if tail != "" {
		under = firstCluster(tail)
		rest = tail[len(under):]
	}
	avail := room - dispWidth(under)
	if avail < 0 {
		return paint(cSurface, cFg, " ")
	}
	want := mini(dispWidth(rest), avail/2)
	before := tailFit(head, avail-want)
	after := headFit(rest, avail-dispWidth(before))
	return fg(cFg, before) + paint(cSurface, cFg, under) + fg(cFg, after)
}

// dxWhatRows is WHAT: the label, then the typed text wrapped down the value
// column for at most max rows. Continuation rows line up under the first one,
// so the block reads as one paragraph in the column the other fields use.
func (m model) dxWhatRows(inner, max int) []string {
	active := m.dxField == dxWhatF
	lbl := fg(dxLabelColor(active), padTo("WHAT", dxLabelW, alignLeft))
	vals := dxWrapValue(m.dxWhat, active, inner-dxLabelW-dxGapW, max)
	if len(vals) == 0 {
		return []string{flG(lbl)}
	}
	rows := make([]string, 0, len(vals))
	for i, v := range vals {
		if i == 0 {
			rows = append(rows, flG(lbl+blank(dxGapW)+v))
			continue
		}
		rows = append(rows, flG(blank(dxIndent)+v))
	}
	return rows
}

// dxWrapValue is WHAT's text laid out down the value column with the block
// caret after it.
//
// It wraps where the other fields scroll (dxValue), because WHAT is the one
// field that holds a paragraph: scrolling it left would leave the human typing
// a brief through a letterbox, able to see only the last few words of what they
// wrote. When the text outgrows max rows the top goes rather than the bottom —
// the caret is where the work is.
func dxWrapValue(s string, active bool, room, max int) []string {
	if room < 2 || max < 1 {
		return nil
	}
	// Trailing spaces are the caret's, not the wrapper's: strings.Fields eats
	// them, and then pressing space would not move the caret.
	body := strings.TrimRight(s, " ")
	tail := s[len(body):]
	if len(tail) > room-1 {
		tail = tail[:room-1]
	}
	lines := dxWrap(body, room)
	// The caret needs a cell of its own. When the last line has no room left for
	// it, it starts the next one rather than hanging outside the column.
	if dispWidth(lines[len(lines)-1])+len(tail)+1 > room {
		lines = append(lines, "")
	}
	lines[len(lines)-1] += tail
	if len(lines) > max {
		lines = lines[len(lines)-max:]
	}

	out := make([]string, len(lines))
	for i, ln := range lines {
		out[i] = fg(cFg, ln)
	}
	// An inactive field keeps the caret's column as a space, so the fields stay
	// in line whichever one owns the keyboard.
	if active {
		out[len(out)-1] += paint(cSurface, cFg, " ")
	} else {
		out[len(out)-1] += " "
	}
	return out
}

// dxWrap greedily word-wraps s to w columns, always returning at least one
// line. A single word too long for the column is broken rather than allowed to
// overhang: this is a text field, and text that runs outside its column would
// paint over the pane beside it.
func dxWrap(s string, w int) []string {
	if w < 1 {
		return []string{""}
	}
	var lines []string
	cur := ""
	for _, word := range strings.Fields(s) {
		for dispWidth(word) > w {
			if cur != "" {
				lines, cur = append(lines, cur), ""
			}
			head := dxCut(word, w)
			lines = append(lines, head)
			word = word[len(head):]
		}
		switch {
		case cur == "":
			cur = word
		case dispWidth(cur)+1+dispWidth(word) <= w:
			cur += " " + word
		default:
			lines, cur = append(lines, cur), word
		}
	}
	if cur != "" || len(lines) == 0 {
		lines = append(lines, cur)
	}
	return lines
}

// dxCut is the first w columns of s, cut on a rune boundary. Unlike
// truncate it adds no ellipsis: the rest of the word is about to be printed on
// the next line.
func dxCut(s string, w int) string {
	out := ""
	for _, r := range s {
		if dispWidth(out+string(r)) > w {
			break
		}
		out += string(r)
	}
	if out == "" {
		// A single rune wider than the column: emit it anyway, or the caller
		// loops forever on a word it can never shorten.
		for _, r := range s {
			return string(r)
		}
	}
	return out
}

// dxRepoLines is the filtered repo list, windowed so the cursor stays on
// screen. room is the height it may use; with none it renders nothing, which is
// honest on a very short terminal — the count on the WHERE line still says how
// many repos matched.
func (m model) dxRepoLines(inner, room int) []string {
	if room < 1 {
		return nil
	}
	all := m.dxAllRepos()
	rows := dxMatch(all, m.dxFilter)
	if len(rows) == 0 {
		return []string{dxHintRow(inner, m.dxRepoNone())}
	}
	prodW := dxProductWidth(dxRepoWidth(inner), all)
	sel := clampCursor(m.dxRepo, len(rows))
	start, end := window(sel, len(rows), room)
	out := make([]string, 0, end-start)
	for i := start; i < end; i++ {
		out = append(out, dxRepoLine(inner, prodW, rows[i], i == sel))
	}
	return out
}

// dxProductMin is the design's PRODUCT cell, kept as the floor so a list of
// short product names is laid out exactly as it was.
const dxProductMin = 14

// The widths at which the repo list's optional cells appear: the product, the
// in-flight count and the commit age. dxRepoLine sheds them on these and
// dxProductWidth reserves room for them on the same ones, so the two cannot
// disagree about what else is on the row.
const (
	dxShowProductW = 44
	dxShowOutW     = 40
	dxShowLastW    = 56
)

// dxRepoWidth is the width a repo row is drawn in, after the indent the list
// gives back to the names on a narrow pane.
func dxRepoWidth(inner int) int {
	indent := dxIndent
	if inner < dxNarrowW {
		indent = pad
	}
	return maxi(1, inner-indent)
}

// dxProductWidth is the PRODUCT cell for a repo row width cells wide: as wide
// as the longest product name, so far as the row has room for it.
//
// It was a fixed 14, which cut "EQUESTRIAN PASSPORT" to "EQUESTRIAN PAS…" on a
// terminal with sixty columns standing empty to its right. Room is what the
// row has left once its other cells are placed and the longest repo name is
// whole, because the repo name is the thing being picked: the product only
// grows into width the names do not need, and on a pane too narrow for both it
// keeps the old 14 and is clipped there as it always was. The widest names are
// taken across every candidate, not the rows the filter leaves or the window
// shows, so the columns stand still while the human types and scrolls.
func dxProductWidth(width int, rows []dxRepoRow) int {
	prodWant, repoWant := 0, 0
	for _, r := range rows {
		prodWant = maxi(prodWant, dispWidth(r.product))
		repoWant = maxi(repoWant, dispWidth(dxRowName(r)))
	}
	if prodWant <= dxProductMin {
		return dxProductMin
	}
	// The mark and its gap, then the gap after the product itself.
	others := 2 + dxGapW + dxGapW
	if width >= dxShowOutW {
		others += dxGapW + 9
	}
	if width >= dxShowLastW {
		others += dxGapW + 10
	}
	return maxi(dxProductMin, mini(prodWant, width-others-repoWant))
}

// dxRowName is what a row prints in its name cell: the repo, or for a product
// picked whole, what it spans and what it is not. dxProductWidth measures the
// same string, so the product never grows over a whole-product label.
func dxRowName(r dxRepoRow) string {
	if r.whole {
		return "all " + itoa(r.repos) + " repos · no branch"
	}
	return r.repo
}

// dxRepoLine is one candidate repo, its product drawn prodW wide.
//
// Same one-flex-column discipline as the other lists (see cqRestRow): every
// proportional column is a fixed cell and exactly one column flexes, so the row
// stays column-exact. The columns shed right to left as the pane narrows —
// commit age first, then the in-flight count — because the repo name is the
// thing being picked and the product is what it is scanned by.
func dxRepoLine(inner, prodW int, r dxRepoRow, on bool) string {
	indent := dxIndent
	if inner < dxNarrowW {
		indent = pad
	}
	width := dxRepoWidth(inner)

	bg, mark, nameHex := cTransparent, " ", cMid
	if on {
		bg, mark, nameHex = cSel, "▸", cWhite
	}
	// The count is blank rather than "0 out" when nothing is running there, and
	// blank again when the pre-snapshot fallback simply does not know.
	out := ""
	if r.out > 0 {
		out = itoa(r.out) + " out"
	}

	segs := []seg{c(mark, 2, cMid), c("", dxGapW, "")}
	if width >= dxShowProductW {
		segs = append(segs, c(truncate(r.product, prodW), prodW, cFaint), c("", dxGapW, ""))
	}
	segs = append(segs, flexc(dxRowName(r), nameHex))
	if width >= dxShowOutW {
		segs = append(segs, c("", dxGapW, ""), cr(out, 9, cFaint))
	}
	if width >= dxShowLastW {
		segs = append(segs, c("", dxGapW, ""), cr(r.last, 10, cFaint))
	}
	return flG(blank(indent) + row(width, bg, segs...))
}

// dxFeatureName is the name the dispatch is filed under: the title, as typed.
// It is empty when the title cannot become a branch at all, which is what
// dxSubmit refuses on.
//
// It used to read WHAT back through the slug — a 75-word name, a 91-character
// slug and a 96-character tmux session were what a pasted paragraph produced
// otherwise — and that round-trip is what made the name and the brief one
// string, which is the whole of the truncation dxDispatch describes. A title is
// already short, and Slugify caps the slug at dispatch.SlugWords, so the name
// is kept as it was written: the words the human chose, not the words that
// survived being turned into a path.
func dxFeatureName(title string) string {
	title = strings.TrimSpace(title)
	if dispatchpkg.Slugify(title) == "" {
		return ""
	}
	return title
}
