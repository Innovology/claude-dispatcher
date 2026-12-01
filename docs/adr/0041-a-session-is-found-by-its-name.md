# A session is found by its name

## Status

Accepted (2026-12-01)

## Context

The triage table is ranked by what needs you. That is the right order for
working the fleet and the wrong one for reaching a particular dispatcher: the
one you have in mind is wherever its status put it this poll, or in history
behind `h`, or not on the table at all because it is a session you started
yourself and it lives on the product panel's `Y` tab (ADR 0015). Getting to it
was a walk with `j`/`k`, sometimes two walks and a lens change. A person
remembers a session by its name, and the cockpit had no way to ask for one by
name.

It was asked for as *"use the '/' keymap (subject to change in the settings to a
different key) to open the interactive fzf powered search in the cockpit. a
centrally positioned search bar (akin to noice nvim plugin) it should expand
from the bar towards the bottom of the screen and show the list of at most 5
best fitting sessions. via the arrow keys i could navigate the suggestions and
pressing 'enter' would open up that session"*.

Two things already existed to build on. `/` was the search key on every lens
but triage, one action id (`search.open`) across scopes so that one `[keys]`
line moves all of it, and triage had given `/` up when the v2 list went. And
fzf's own matcher was already linked in (`internal/fuzzy`), so a query ranks
the way it does in the human's terminal.

## Decision

**`/` on triage opens a session finder.** It is `search.open` bound in the
fleet scope, not an action of its own: `/` is "search" to the person pressing it
on every lens, and `"search.open" = "ctrl+f"` in `[keys]` moves the finder with
the rest. It opens from the history table too (below), and from the dispatch
form that stands in for an empty fleet — with nothing in flight, history and
your own sessions are exactly what is left to find, and a slash is not how a
repo name starts. On a form the human opened with `d`, `/` is a character, as
`d` and `h` are there. The palette's `find` opens it from any other lens, where
`/` already searches that lens.

**On a history list it finds in that history.** There are two: triage's `h`
table, and the product panel's `H` tab, one product's finished dispatchers.
Opened from the first, the finder at first searched everything as it does from
the live table, so with nothing typed its five hits were live dispatchers — not
in history, and between the human and the finished one they had gone there to
find. So the finder remembers where it was opened, and on a history list it is
a search of that list alone: newest first, titled "find in history", each hit
saying how it ended rather than that it is history. The panel's tab is where it
matters most: the tab keeps a product's 40 newest finished dispatchers
(`historyMax`) and counts the rest, so the older ones were on no screen at all.
The finder there searches all of them — the collector keeps the whole list
(`productPast`) beside the tab's share — and enter does what enter does on the
tab: the cursor onto the row where the tab draws one, and the resume line for it
either way. `search.open` is bound in the panel scope too, and only the history
tab answers it.

**It searches every session the cockpit can open**: the live table in its own
order (most urgent first), then history (newest first), then the sessions of
your own, product by product. A placeholder for a dispatch with no record is
left out, because there is nothing behind it to open. Each is matched as
"name repo" — the feature or session name, then the repo — because both are how
a session is referred to, and a match in either half is lit where it is drawn.
The order is the tie-break: fzf ranks by score, then length, then position, so a
live dispatcher wins a tie against a finished one of the same name. With nothing
typed the bar lists the first five in that order, which is the top of the table.

**The bar is drawn over the lens, not instead of it.** It is a rounded box in
the middle of the screen with the query on its one line and the count beside it
(fzf's "matched/of"); the hits open downwards from it, at most five, the box's
bottom edge moving down as they arrive. It is placed for the list it *could*
grow to, so the line being typed on never moves as hits come and go. It is
composited into the body line by line, keeping what is either side of it and
the colours it had there; a wide character straddling either edge becomes a
space rather than shifting the rest of its line. Every other overlay in the
cockpit replaces the body. This one does not, because the table is the context
the question is asked of.

**It owns the keyboard while it is up.** Every letter is the query's — the
triage keys beneath it kill and ship — and the motion keys are fzf's and the
arrows (up/down, ctrl+p/ctrl+n, ctrl+k/ctrl+j), which are not the keymap's for
the same reason a query's letters are not: rebinding must not change what can be
typed. The selection is held by the session's key, so a reload that re-ranks the
list under it does not move it; a new query puts it on the best hit. Enter with
nothing matching keeps the bar and the query, since the human is about to
correct it; esc closes the bar and forgets the query, so the next `/` is a new
question.

**Enter does what enter does on that row.** For a dispatcher the finder runs
the row's own ⏎ act through `cqStartFlash` — attach on a live one, resume on a
finished one, "start again" on a launch that never ran — so none of it is
re-implemented here, and the flash on the table is what says it ran. First the
table is filtered to somewhere the row is (history for a finished one,
everything for a live one the filter hides) and the cursor is put on it, so
coming back from the session lands where you went in. From another lens the
screen goes to triage first, the way a digit takes it. A session of your own is
jumped into, as enter on the `Y` tab does.

## Consequences

- `?` lists the finder under "search" rather than "work the fleet". The sheet
  has no scroll, and at 44 rows the fleet's column was already full: one more
  line there pushed the products lens's keys off the bottom.
- The finder reads `fleetAll`, `fleetPast` and the sessions of your own on every
  key and every frame it is up, and ranks a few hundred short strings. That is
  well under a millisecond; nothing is cached, so nothing can go stale.
- The lens-switch reset a digit did is now `switchLens`, shared with the
  finder's way back to triage.
- A snapshot carries each product's whole past as well as the tab's 40. The
  collector already built every row to count what it cut; keeping them is one
  slice per product, and the tab still draws only its share, so the frame cost
  `historyMax` exists to bound is unchanged.
- From a history list the live table and your own sessions are not found; `h`
  back to the fleet, or the palette's `find`, searches everything.
