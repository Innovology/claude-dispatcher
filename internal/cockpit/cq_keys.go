package cockpit

// cq_keys.go is the triage lens's whole interaction: the cursor over the fleet
// table, the filter, and the acts that answer the row under it.
//
// The table itself is never stored. fleet.go rebuilds it from the real records
// on every poll and every state-file change, so anything the model kept would
// be stale within seconds. What the model does own is what the human did to it:
// which row they are on, the order they left it in, what they have already
// acted on, what they are filtering by, and what they are typing.

import (
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"claude-dispatcher/internal/keymap"
)

// cqUndoEntry is the last row ctrl+z can put back. It restores the table row
// only: the act's command has already run, so ctrl+z un-hides a dispatcher, it
// does not un-kill a session or un-merge a PR.
type cqUndoEntry struct{ id, label string }

// ---- derived state ----------------------------------------------------------

// cqPromptOn reports whether the dispatch form owns the keyboard — either
// because `d` opened it, or because nothing is in flight and there is nothing
// else to do.
func (m model) cqPromptOn() bool {
	return m.cqFlash == "" && m.cqFormOn()
}

// cqFormOn is whether the dispatch form is the screen — because `d` opened it,
// or because there is nothing in flight to show instead.
//
// The history table is exempt: with nothing in flight the form would otherwise
// cover it and own the keyboard, so the one screen that exists to reach
// finished dispatchers could never be worked once the fleet emptied — which is
// exactly when the human goes looking for it.
func (m model) cqFormOn() bool {
	if m.fleetFilter() == fleetHistory {
		return false
	}
	return m.cqDispatch || len(m.fleetAll()) == 0
}

// fleetSync keeps the cursor on the row it was on.
//
// This is a correctness requirement the design does not have: it never reloads,
// while this cockpit rebuilds the fleet on every 5s poll and every fsnotify
// event, and a rank that changed under a cursor held by index alone would move
// the selection under the reader's hands — straight onto a row `x` would kill.
// The id is authoritative; the index is only the fallback for a row that has
// genuinely left the table.
func (m model) fleetSync() model {
	rows := m.fleetRows()
	if len(rows) == 0 {
		m.fleetCursor, m.fleetSelID = 0, ""
		return m
	}
	for i, r := range rows {
		if m.fleetSelID != "" && r.id == m.fleetSelID {
			m.fleetCursor = i
			return m
		}
	}
	m.fleetCursor = clampCursor(m.fleetCursor, len(rows))
	m.fleetSelID = rows[m.fleetCursor].id
	return m
}

// fleetTo moves the cursor to an absolute row and re-keys it to that row's id.
func (m model) fleetTo(i int) model {
	rows := m.fleetRows()
	if len(rows) == 0 {
		m.fleetCursor, m.fleetSelID = 0, ""
		return m
	}
	m.fleetCursor = clampCursor(i, len(rows))
	m.fleetSelID = rows[m.fleetCursor].id
	return m
}

// fleetSetFilter switches what the table shows and starts again at the top: the
// first row of a narrowed table is the most urgent thing in it, which is the
// reason for narrowing.
func (m model) fleetSetFilter(f string) model {
	m.cqFilter = f
	m.fleetSelID = ""
	return m.fleetTo(0)
}

// fleetNextFilter is the cycle `f` walks, wrapping back to "all".
func fleetNextFilter(cur string) string {
	for i, f := range fleetFilters {
		if f == cur {
			return fleetFilters[(i+1)%len(fleetFilters)]
		}
	}
	return fleetFilters[0]
}

// cqReconcile folds a fresh snapshot into what the human did to the last one:
// the order they left it in, the rows they have acted on, the endings they have
// dismissed, and the one row ctrl+z can still put back.
//
// Each of those is held only until the record catches up with the act, and the
// snapshot is how they find out. What none of them may be keyed on any more is
// the id LEAVING the fleet, which is what this used to test: a finished
// dispatcher keeps a row for good now — held, then history — so an id that was
// hidden on the strength of "until the record catches up" stayed hidden for the
// rest of the session, missing from the triage table and from history alike,
// and came back unread on the next cockpit start. A row that has reached a
// finished kind IS the record having caught up.
func (m model) cqReconcile() model {
	kind := make(map[string]string, len(fleet))
	for _, r := range fleet {
		kind[r.id] = r.kind
	}
	// Still on the live table, so an act fired on it may not have landed yet.
	pending := func(id string) bool {
		switch kind[id] {
		case "queue", "run", "parked":
			return true
		}
		return false
	}
	order := make([]string, 0, len(m.cqOrder))
	for _, id := range m.cqOrder {
		if kind[id] != "" {
			order = append(order, id)
		}
	}
	m.cqOrder = order
	for id := range m.cqSuppressed {
		if !pending(id) {
			delete(m.cqSuppressed, id)
		}
	}
	// A dismissal the collector has read is the collector's fact now; anything
	// else means the record no longer says what the entry claims — a resume
	// clears the ending, and the row is live again.
	for id := range m.fleetDismissed {
		if kind[id] != "done" {
			delete(m.fleetDismissed, id)
		}
	}
	// Undo un-hides a row, so there is nothing for it to do once the row is not
	// hidden — see the ctrl+z handler in keys.go.
	if m.cqUndo != nil && !m.cqSuppressed[m.cqUndo.id] {
		m.cqUndo = nil
	}
	// A mark is for R, and R resumes; a row that can no longer be resumed —
	// brought back some other way, or gone — has nothing left to mark.
	return m.manyPrune()
}

// ---- acting -----------------------------------------------------------------

// cqRun runs the act behind a key. The table offers only acts with a real
// command behind them (see cqActs), so anything unrecognised here is a display
// row and does nothing.
func (m model) cqRun(r fleetRow, a cqAct) (model, tea.Cmd) {
	// A note is not a record, so none of the record-keyed commands below can be
	// fired on one. The only act it offers is dismissing a launch that failed,
	// and dismissing it is forgetting the note — there is nothing on disk that
	// could bring it back, which is why it carries no undo (see failPending).
	if isPendingID(r.id) {
		if a.k == "x" {
			return m.dropPending(r.feature).fleetSync(), nil
		}
		return m, nil
	}
	switch a.k {
	case "⏎":
		// On a history row ⏎ means resume: there is no live session to attach
		// to, and the record is addressed by id because a feature name can
		// belong to several finished dispatchers. A parked row can be either —
		// its session survives a park but not a reboot — and cqActs already
		// decided which from the record, so the act's own verb is the answer.
		if cqResumesOn(r, a) {
			return m.startResume(r.id, r.feature, "")
		}
		return m.attach(r.feature)
	case "p":
		// Only the parked row's unpark reaches here: the queue rows' park act
		// carries no ok, so the act loop never fires it — updateFloorQueue
		// opens the reason input instead.
		return m, unparkCmd(r.id)
	case "o":
		return m, openPRCmd(r.repo, r.ref)
	case "l":
		return m.openStartOutput(r)
	case "y":
		// On a review row y means "merge it", which is a real squash-merge on
		// the forge; everywhere else it only marks the record done.
		if r.ask == "review" {
			return m, shipCmd(r.feature)
		}
		return m, markDoneCmd(r.feature)
	case "x":
		// On a held row x dismisses rather than kills: the session is already
		// over, and what the key takes off the table is the row, by id, because
		// a feature name can belong to several finished dispatchers.
		if r.kind == "done" {
			return m, dismissCmd(r.id)
		}
		return m, killCmd([]string{r.feature})
	}
	return m, nil
}

// cqStartFlash holds an act's confirmation on screen for cqFlashLinger.
//
// The command fires now, not when the flash expires: a tick can be superseded
// or dropped, and an action the human has been told ran must never turn out not
// to have. The real notice from actionMsg lands after the flash and replaces
// it, including failures like "merge failed: …".
func (m model) cqStartFlash(r fleetRow, a cqAct) (model, tea.Cmd) {
	m.cqFlashSeq++
	seq := m.cqFlashSeq
	m.cqFlash, m.cqFlashKeep, m.cqFlashID = a.ok, a.keep, r.id
	mm, run := m.cqRun(r, a)
	return mm, tea.Batch(run, tea.Tick(cqFlashLinger, func(time.Time) tea.Msg {
		return cqFlashMsg{seq: seq}
	}))
}

// cqFlashDone ends the confirmation: unless the act keeps the row, it leaves
// the table, the handled count goes up and ctrl+z can put it back. It clears by
// id, never by position, so a refresh that reordered the table mid-flash cannot
// clear the wrong row.
func (m model) cqFlashDone() (model, tea.Cmd) {
	id, keep := m.cqFlashID, m.cqFlashKeep
	label := m.cqFlash
	m.cqFlash, m.cqFlashKeep, m.cqFlashID = "", false, ""
	m.cqFlashSeq++ // retire the generation; any late tick is now stale
	if keep {
		return m, nil
	}
	m.cqOrder = cqWithout(m.cqOrder, id)
	m.cqSuppressed[id] = true
	m.cqCleared++
	m.cqUndo = &cqUndoEntry{id: id, label: label}
	// The row under the cursor has just gone; re-key onto whatever slid up into
	// its place rather than following the departed id.
	m.fleetSelID = ""
	return m.fleetSync(), nil
}

func cqWithout(ids []string, drop string) []string {
	out := ids[:0:0]
	for _, id := range ids {
		if id != drop {
			out = append(out, id)
		}
	}
	return out
}

// ---- the key state machine ---------------------------------------------------

// isLensDigit reports whether k selects one of the lenses.
func isLensDigit(k string) bool { return len(k) == 1 && k[0] >= '1' && k[0] <= '6' }

// updateFloorQueue is the triage lens's whole key surface. handled is false only
// for the keys allowed to leave this screen (the lens digits, ':', ctrl+z, '?',
// 'q'), which handleKey then routes as usual; nothing else escapes, because the
// v2 list keys (F, D, tab, M) went with the list. Some came back with a
// meaning of their own: space marks a finished row, r replies, t is the
// stewards, p parks, and / is the session finder.
func (m model) updateFloorQueue(k string) (model, tea.Cmd, bool) {
	// A flash is a promise that something happened. Nothing gets through it —
	// including undo, which would otherwise race the cqUndo the flash is about
	// to record.
	if m.cqFlash != "" {
		return m, nil, true
	}
	// Undo leaves ahead of the prompt check, unlike the letters below it: a
	// chord cannot be typed into a sentence, so there is no half-written
	// dispatch for it to steal a keystroke from. `u` had to wait its turn.
	if k == "ctrl+z" {
		return m, nil, false
	}

	if m.cqPromptOn() {
		// An untouched form is not a trap: with nothing typed, the navigation
		// keys still reach their handlers. The moment there is a filter or a
		// sentence they are letters again — `w` belongs in a sentence more often
		// than it means "running".
		//
		// `d` is in that set because it is the key that OPENS this form, and the
		// footer advertises it. Swallowing it typed a letter into the repo
		// filter instead: press d twice, or press it at all with nothing in
		// flight (where the form is already up), and the repo list silently
		// narrowed to the repos containing "d" while nothing appeared to happen.
		// Falling through re-opens the form, which on an untouched one is a no-op.
		// `h` joins that set for the same reason `d` is in it: it is the key that
		// leaves this form for the history table, and swallowing it would type an
		// "h" into the repo filter instead — with nothing in flight, the form is
		// always up, so `h` would be unreachable exactly when history is the only
		// thing left to look at.
		//
		// "Untouched" means at rest (dxAtRest), not merely "nothing typed": a repo
		// picked with the arrows and enter is a choice, and the title typed after
		// it may well start with one of these keys.
		//
		// And `d` and `h` stay keys only on the form that stands in for an empty
		// table. A form the human opened with `d` is a text field they asked
		// for, with the caret in WHERE: there both are letters, and esc is the
		// way out. Reported as "I can't really type design-system" — every repo
		// starting with d or h was unreachable by typing, and the d vanished
		// without a trace. The digits and `:` still leave an untouched form of
		// either kind; a repo whose name starts with one is a filter typed
		// from its second character.
		// The finder's key is in the same set, for the same reason: with nothing
		// in flight, history and your own sessions are exactly what is left to
		// find, and a slash is not how a repo name starts.
		navKey := isLensDigit(k) || k == ":" ||
			(!m.cqDispatch && (k == "d" || k == "h" || m.keys.Resolve(keymap.Fleet, k) == "/"))
		if !m.dxAtRest() || !navKey {
			mm, cmd := m.dxKey(k)
			return mm, cmd, true
		}
	}

	// Resolved here rather than above, because the dispatch form is text entry:
	// a key the human is typing into the prompt is not an action, and rebinding
	// must not change which letters you can type.
	k = m.keys.Resolve(keymap.Fleet, k)

	switch k {
	case "j", "down":
		return m.fleetTo(m.fleetCursor + 1), nil, true
	case "k", "up":
		return m.fleetTo(m.fleetCursor - 1), nil, true
	case "g":
		return m.fleetTo(0), nil, true
	case "G":
		return m.fleetTo(len(m.fleetRows()) - 1), nil, true
	case "f":
		return m.fleetSetFilter(fleetNextFilter(m.fleetFilter())), nil, true
	case "/":
		// The session finder (find.go). On the live table it searches every
		// session, not just the rows on show; on history it searches history,
		// which is what the human went there to find.
		in := findInAll
		if m.fleetFilter() == fleetHistory {
			in = findInHistory
		}
		return m.findStart(in), nil, true
	case "h":
		// A toggle, not a step in the cycle: history is where you go to fetch one
		// thing back, and the way out of it is the key that got you in. It closes
		// the dispatch form on the way, which is what was covering the table.
		if m.fleetFilter() == fleetHistory {
			return m.fleetSetFilter(fleetFilters[0]), nil, true
		}
		return m.dxReset().fleetSetFilter(fleetHistory), nil, true
	case "t":
		// The stewards: the picker opens on the selected row's product, where
		// that product's steward is jumped into, reopened or started.
		mm, cmd := m.stewardPickOpenFor(m.stewardPickProduct())
		return mm, cmd, true
	case "d":
		// Dispatching leaves history behind: the form is drawn over the fleet,
		// never over the history table, so opening it there would set a form up
		// that nothing renders.
		if m.fleetFilter() == fleetHistory {
			m = m.fleetSetFilter(fleetFilters[0])
		}
		return m.dxOpen(""), accountsCmd(m.cfg), true
	case "space":
		// Marks are for R (resumemany.go), and like it they are about the
		// table rather than one row's act: R reads them wherever they are,
		// here or in history.
		return m.fleetMark(), nil, true
	case "R":
		return m.manyOpenFor(), nil, true
	case "esc":
		return m.fleetUnmarkAll(), nil, true
	}

	if r, ok := m.fleetSel(); ok {
		// Park wants a reason before anything is written, so the key opens the
		// input rather than firing a command — a flash is a promise the act
		// already ran, and nothing has yet. Only a queue row can be parked:
		// parking answers "it asked me something I cannot answer right now",
		// and a running dispatcher has not asked anything.
		// Reply opens its line the same way: nothing is typed into the
		// session until enter. The row's lead rides along so the input shows
		// the question being answered.
		if k == "r" && replyable(r) {
			m.replyOpen, m.replyText = true, ""
			m.replyAt = &replyTarget{id: r.id, feature: r.feature, ask: r.why}
			return m, nil, true
		}
		// The account picker, for a dispatcher whose turn is over — the
		// swap ends its claude, so it is offered nowhere that would lose one.
		if k == "a" && r.swap {
			mm, cmd := m.swapOpenFor(r)
			return mm, cmd, true
		}
		if k == "p" && r.kind == "queue" {
			m.parkOpen, m.parkText = true, ""
			m.parkAt = &parkTarget{id: r.id, feature: r.feature}
			return m, nil, true
		}
		// Skip sends a row to the back so the next thing comes up under the
		// cursor; it is queue rotation, not work. A running dispatcher is not
		// asking for anything, so there is nothing to skip past.
		if k == "s" && r.kind == "queue" {
			// The order is seeded from the table as displayed — unfiltered, so a
			// narrowed view cannot silently reorder the rows it is hiding.
			all := m.fleetAll()
			ids := make([]string, 0, len(all))
			for _, x := range all {
				if x.id != r.id {
					ids = append(ids, x.id)
				}
			}
			m.cqOrder = append(ids, r.id)
			m.fleetSelID = ""
			return m.fleetSync(), nil, true
		}
		for _, a := range r.acts {
			if a.ok == "" || !cqActKeyMatches(a.k, k) {
				continue
			}
			// An act that asks first holds the row and the act as they were
			// when the key landed: the table is rebuilt under the bar while it
			// waits, and the answer is about the row the question named.
			if a.confirm != "" {
				m.confirm = &confirmState{kind: "act", label: a.confirm, row: r, act: a}
				return m, nil, true
			}
			mm, cmd := m.cqStartFlash(r, a)
			return mm, cmd, true
		}
	}

	// Only navigation leaves this screen. ',', '+', 'tab' and every v2 list key
	// are swallowed: the palette is the way to settings and to a repo-first
	// dispatch, and the form is the way to a new one.
	if isLensDigit(k) || k == ":" || k == "?" || k == "q" {
		return m, nil, false
	}
	return m, nil, true
}

// cqActKeyMatches maps a terminal key onto an act's key. The design writes the
// attach act as ⏎, which arrives as "enter".
func cqActKeyMatches(actKey, k string) bool {
	return actKey == k || (actKey == "⏎" && k == "enter")
}
