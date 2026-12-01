// Package keymap is the one place that decides what a key means.
//
// Every action the cockpit offers has a stable id and a default key, and
// `[keys]` in config.toml rebinds any of them. Two rules make that safe to have
// at all:
//
//   - The help sheet is BUILT from this table, so `?` cannot describe a binding
//     the cockpit does not have. A hand-written key sheet beside a remappable
//     keymap is a lie waiting for its first rebind.
//   - A key bound to two actions in one scope is refused at load, with both
//     actions named, and so is a screen's key that a global one already holds.
//     Silently letting the last one win would make a typo in a config file
//     present as a key that stopped working.
//
// Scope is what lets `n` be "new product" on the products lens and "next match"
// while a search is up: keys are resolved against the screen that has the
// keyboard, not globally. Resolution translates a pressed key into the action's
// DEFAULT key, so the cockpit's own switches go on reading `case "n":` — the
// defaults are the canonical spelling of an action, and rebinding changes which
// physical key arrives at it, not what the code is about.
package keymap

import (
	"fmt"
	"sort"
	"strings"
	"sync"
)

// Scope is the screen a binding belongs to. A key means whatever the scope with
// the keyboard says it means.
type Scope string

const (
	// Global is resolved before any lens: these keys work everywhere.
	Global Scope = "global"
	// Fleet is the triage lens (1).
	Fleet Scope = "fleet"
	// Products is the portfolio table (2).
	Products Scope = "products"
	// Editor is the assignment editor, `a` on the products lens.
	Editor Scope = "editor"
	// Fold is an unfolded repo row inside the editor, while it has the keyboard.
	Fold Scope = "fold"
	// Panel is the product panel, enter on a product: its tabs, and what the
	// rows of the sessions tab do.
	Panel Scope = "panel"
	// Settings is the settings screen, `,`.
	Settings Scope = "settings"
	// Search is live only while a query is up. It is resolved before the lens
	// beneath it, which is how `n` can step to the next match on a screen where
	// `n` otherwise makes a product — two meanings that never apply at once.
	Search Scope = "search"
	// List is the remaining lenses: backlog, usage, decisions, velocity.
	List Scope = "list"
	// Backlog is the backlog lens's own keys — its order, its filters, and
	// moving through a table that can be hundreds of tickets long. It is
	// resolved after List, on the same screen, so the two may not share a key.
	Backlog Scope = "backlog"
)

// layered says which scopes are resolved one after the other on one screen.
// A key in both would be taken by whichever is asked first and never reach the
// other, which is a collision even though the scopes differ.
var layered = map[Scope]Scope{Backlog: List}

// Binding is one action: what it is called, where it applies, the key it ships
// with, and the sentence `?` prints for it.
type Binding struct {
	Action string
	Scope  Scope
	Key    string
	Help   string
	// Fixed marks a binding that may not be rebound. Only ctrl+c is: nothing may
	// trap the process, so the key that always quits cannot be configured away.
	Fixed bool
	// Section groups bindings under a heading on the help sheet. Bindings with
	// no section are still bound, just not printed (motion keys the sheet
	// describes once).
	Section string
}

// Defaults is every action the cockpit has. It is the single source for what a
// key does, what `?` says, and what `[keys]` may name.
var Defaults = []Binding{
	// ---- global -------------------------------------------------------------
	{Action: "quit.now", Scope: Global, Key: "ctrl+c", Fixed: true,
		Help: "quit · never rebindable, nothing may trap the process", Section: "anywhere"},
	{Action: "quit", Scope: Global, Key: "q", Help: "quit", Section: "anywhere"},
	{Action: "help", Scope: Global, Key: "?", Help: "this help", Section: "anywhere"},
	{Action: "palette", Scope: Global, Key: ":", Help: "command palette", Section: "anywhere"},
	{Action: "settings", Scope: Global, Key: ",", Help: "settings", Section: "anywhere"},
	{Action: "dispatch.new", Scope: Global, Key: "+", Help: "new dispatch, repo first", Section: "anywhere"},
	{Action: "upgrade", Scope: Global, Key: "U",
		Help: "upgrade to the published build — behind the cockpit, in place", Section: "anywhere"},
	{Action: "undo", Scope: Global, Key: "ctrl+z", Help: "put back the last thing you cleared", Section: "anywhere"},
	{Action: "redraw", Scope: Global, Key: "ctrl+l", Help: "redraw a garbled screen", Section: "anywhere"},

	// ---- the fleet ----------------------------------------------------------
	{Action: "fleet.down", Scope: Fleet, Key: "j", Help: "move the cursor — the panel and the key hints follow it", Section: "work the fleet"},
	{Action: "fleet.up", Scope: Fleet, Key: "k"},
	{Action: "fleet.first", Scope: Fleet, Key: "g", Help: "first row · last row", Section: "work the fleet"},
	{Action: "fleet.last", Scope: Fleet, Key: "G"},
	{Action: "fleet.filter", Scope: Fleet, Key: "f", Help: "filter: all → wants you → running → history", Section: "work the fleet"},
	{Action: "fleet.attach", Scope: Fleet, Key: "enter", Help: "attach the session", Section: "work the fleet"},
	{Action: "fleet.reply", Scope: Fleet, Key: "r", Help: "reply · type one line into a waiting session, no jump-in", Section: "work the fleet"},
	{Action: "fleet.approve", Scope: Fleet, Key: "y", Help: "approve the merge, or mark it shipped once it has commits", Section: "work the fleet"},
	{Action: "fleet.kill", Scope: Fleet, Key: "x", Help: "kill it · the branch and any dirty worktree survive", Section: "work the fleet"},
	{Action: "fleet.skip", Scope: Fleet, Key: "s", Help: "skip · send it to the back, it comes round again", Section: "work the fleet"},
	{Action: "fleet.park", Scope: Fleet, Key: "p", Help: "park it · say why, it waits below the fleet · again unparks", Section: "work the fleet"},
	{Action: "fleet.account", Scope: Fleet, Key: "a", Help: "switch account · move it to another subscription and resume the same conversation there", Section: "work the fleet"},
	{Action: "fleet.dispatch", Scope: Fleet, Key: "d", Help: "dispatch · pick a repo, say what it does", Section: "work the fleet"},
	{Action: "fleet.steward", Scope: Fleet, Key: "t", Help: "stewards · jump into a product's steward, reopen an older one, or start a new one", Section: "work the fleet"},
	{Action: "fleet.history", Scope: Fleet, Key: "h", Help: "history · every dispatcher that has ended and left the table, newest worked first", Section: "what has finished"},
	{Action: "fleet.openpr", Scope: Fleet, Key: "o", Help: "open its pull request", Section: "what has finished"},
	{Action: "fleet.output", Scope: Fleet, Key: "l", Help: "everything a session that would not start printed · in your editor, at the error", Section: "what has finished"},
	{Action: "fleet.mark", Scope: Fleet, Key: "space", Help: "mark a dispatcher whose session is over · R resumes every marked one", Section: "what has finished"},
	{Action: "fleet.resume", Scope: Fleet, Key: "R", Help: "resume the marked ones, or this one, without jumping in · one line said to each, if you type one", Section: "what has finished"},
	{Action: "fleet.unmark", Scope: Fleet, Key: "esc", Help: "clear the marks", Section: "what has finished"},

	// ---- products lens ------------------------------------------------------
	{Action: "products.down", Scope: Products, Key: "j"},
	{Action: "products.up", Scope: Products, Key: "k"},
	{Action: "products.open", Scope: Products, Key: "enter", Help: "open the product panel beside the table", Section: "products · lens 2"},
	{Action: "products.assign", Scope: Products, Key: "a", Help: "assign repos to products", Section: "products · lens 2"},
	{Action: "products.new", Scope: Products, Key: "n", Help: "new product — names it and moves the marked repos in", Section: "products · lens 2"},

	// ---- assignment editor --------------------------------------------------
	{Action: "editor.down", Scope: Editor, Key: "j"},
	{Action: "editor.up", Scope: Editor, Key: "k"},
	{Action: "editor.close", Scope: Editor, Key: "esc"},
	{Action: "editor.pane", Scope: Editor, Key: "tab", Help: "between the repo list and the products", Section: "products · lens 2"},
	{Action: "editor.mark", Scope: Editor, Key: "space", Help: "mark a repo · enter moves every marked one", Section: "products · lens 2"},
	{Action: "editor.move", Scope: Editor, Key: "enter"},
	// The same action as on the lens behind it, deliberately sharing its id:
	// "new product" is one thing to the person pressing it, and two ids would
	// mean rebinding it moved half of it — measured, `n` went on making products
	// in the editor after being rebound on the products lens.
	{Action: "products.new", Scope: Editor, Key: "n"},
	{Action: "editor.linear", Scope: Editor, Key: "l", Help: "the Linear token this product's backlog is read with", Section: "products · lens 2"},
	{Action: "editor.unassign", Scope: Editor, Key: "u", Help: "take repos back out of a product · ctrl+u starts over", Section: "products · lens 2"},
	{Action: "editor.reset", Scope: Editor, Key: "ctrl+u"},
	{Action: "editor.where", Scope: Editor, Key: "p", Help: "unfold a repo · where it lives, and its every checkout", Section: "products · lens 2"},
	{Action: "editor.server", Scope: Editor, Key: "s", Help: "the tmux server a repo's sessions live on · its own name by default", Section: "products · lens 2"},

	// ---- inside an unfolded row ---------------------------------------------
	{Action: "fold.down", Scope: Fold, Key: "j", Help: "in the fold: pick the checkout this repo works in", Section: "products · lens 2"},
	{Action: "fold.up", Scope: Fold, Key: "k"},
	{Action: "fold.pick", Scope: Fold, Key: "enter", Help: "in the fold: set it · again on the pinned one clears it", Section: "products · lens 2"},
	{Action: "fold.leave", Scope: Fold, Key: "esc"},

	// ---- the product panel --------------------------------------------------
	// The sheet prints the tabs as one row, from panel.overview (helpKeyLabel).
	{Action: "panel.overview", Scope: Panel, Key: "O", Help: "in the product panel: overview · review · team · shipped · history · your sessions", Section: "products · lens 2"},
	{Action: "panel.review", Scope: Panel, Key: "R"},
	{Action: "panel.team", Scope: Panel, Key: "T"},
	{Action: "panel.shipped", Scope: Panel, Key: "S"},
	{Action: "panel.history", Scope: Panel, Key: "H"},
	{Action: "panel.sessions", Scope: Panel, Key: "Y"},
	{Action: "sessions.mark", Scope: Panel, Key: "space", Help: "in your sessions: mark one · A adopts every marked one", Section: "products · lens 2"},
	{Action: "sessions.adopt", Scope: Panel, Key: "A", Help: "in your sessions: adopt it · the session keeps running and starts reporting", Section: "products · lens 2"},

	// ---- settings -----------------------------------------------------------
	{Action: "settings.edit", Scope: Settings, Key: "e", Help: "in settings: open config.toml in your editor, for everything settings does not show", Section: "anywhere"},

	// ---- search -------------------------------------------------------------
	// On triage, and on the product panel's history tab, the same key opens the
	// session finder: one id, because `/` is "search" to the person pressing it
	// on every lens, so one rebind moves it everywhere.
	{Action: "search.open", Scope: Fleet, Key: "/", Help: "on triage: find a session by name · on a history list, a finished one · ⏎ opens it", Section: "search"},
	{Action: "search.open", Scope: Panel, Key: "/"},
	{Action: "search.open", Scope: Products, Key: "/", Help: "search · fzf matching, live, in place", Section: "search"},
	{Action: "search.open", Scope: Editor, Key: "/"},
	{Action: "search.open", Scope: List, Key: "/", Help: "search · decisions by number, title or what they say · the backlog by #number, title or body", Section: "the other lenses"},
	{Action: "search.next", Scope: Search, Key: "n", Help: "jump to the next match", Section: "search"},
	{Action: "search.prev", Scope: Search, Key: "ctrl+n", Help: "jump to the previous match", Section: "search"},
	{Action: "search.clear", Scope: Search, Key: "esc", Help: "clear the search", Section: "search"},

	// ---- the other lenses ---------------------------------------------------
	{Action: "list.down", Scope: List, Key: "j", Help: "up and down the list", Section: "the other lenses"},
	{Action: "list.up", Scope: List, Key: "k"},
	{Action: "list.open", Scope: List, Key: "enter", Help: "open what is selected", Section: "the other lenses"},
	{Action: "list.pick", Scope: List, Key: "space", Help: "pick a backlog ticket", Section: "the other lenses"},
	{Action: "list.dispatch", Scope: List, Key: "ctrl+d", Help: "dispatch every picked ticket", Section: "the other lenses"},

	// ---- the backlog --------------------------------------------------------
	{Action: "backlog.order", Scope: Backlog, Key: "o", Help: "order: priority → newest filed → stalest → label → repo", Section: "the backlog · lens 3"},
	{Action: "backlog.reverse", Scope: Backlog, Key: "O", Help: "turn the order round", Section: "the backlog · lens 3"},
	{Action: "backlog.product", Scope: Backlog, Key: "p", Help: "one product at a time · every product again", Section: "the backlog · lens 3"},
	{Action: "backlog.source", Scope: Backlog, Key: "s", Help: "one source at a time: github → linear → azure boards", Section: "the backlog · lens 3"},
	{Action: "backlog.first", Scope: Backlog, Key: "g", Help: "first ticket · last ticket", Section: "the backlog · lens 3"},
	{Action: "backlog.last", Scope: Backlog, Key: "G"},
	{Action: "backlog.page.down", Scope: Backlog, Key: "pgdown", Help: "a screen down · a screen up", Section: "the backlog · lens 3"},
	{Action: "backlog.page.up", Scope: Backlog, Key: "pgup"},
}

// Map is a resolved keymap: the defaults with the user's overrides applied.
type Map struct {
	bindings []Binding
	// byKey is (scope, pressed key) → the action's DEFAULT key, which is what
	// the cockpit's switches are written against.
	byKey map[Scope]map[string]string
	// canonical is (scope, default key) → true, so a key whose action has been
	// rebound away can be swallowed rather than firing the action it used to.
	canonical map[Scope]map[string]bool
}

// New resolves Defaults against the overrides in `[keys]` (action id → key).
//
// An override naming an unknown action, or rebinding a fixed one, is an error
// rather than a shrug: the human wrote it expecting it to do something, and the
// only feedback a silent drop gives is a key that does nothing.
func New(overrides map[string]string) (*Map, error) {
	m := &Map{
		byKey:     map[Scope]map[string]string{},
		canonical: map[Scope]map[string]bool{},
	}
	m.bindings = append(m.bindings, Defaults...)

	known := map[string]bool{}
	for _, b := range m.bindings {
		known[b.Action] = true
	}
	var bad []string
	for action, key := range overrides {
		if !known[action] {
			bad = append(bad, fmt.Sprintf("%q is not an action this cockpit has", action))
			continue
		}
		if key = strings.TrimSpace(key); key == "" {
			bad = append(bad, fmt.Sprintf("%q is bound to nothing — remove the line to keep the default", action))
			continue
		}
		for i := range m.bindings {
			if m.bindings[i].Action != action {
				continue
			}
			if m.bindings[i].Fixed {
				bad = append(bad, fmt.Sprintf("%q cannot be rebound", action))
				break
			}
			m.bindings[i].Key = key
		}
	}
	sort.Strings(bad)
	if len(bad) > 0 {
		return nil, fmt.Errorf("%s", strings.Join(bad, "; "))
	}

	// One key, one action, per scope. Checked after every override is applied,
	// because a collision is usually between a rebind and a default that was
	// fine until it arrived.
	taken := map[Scope]map[string]string{}
	var clashes []string
	for _, b := range m.bindings {
		if taken[b.Scope] == nil {
			taken[b.Scope] = map[string]string{}
		}
		if prev, dup := taken[b.Scope][b.Key]; dup && prev != b.Action {
			clashes = append(clashes, fmt.Sprintf("%q is bound to both %q and %q in %s", b.Key, prev, b.Action, b.Scope))
			continue
		}
		taken[b.Scope][b.Key] = b.Action
	}
	// A lens is asked before the global keys are, so a lens binding that reuses
	// a global key does not share it — it takes it, everywhere that lens is up.
	// Bind `U` to a fleet action and the upgrade key is gone from the triage
	// lens and nowhere says why.
	for _, b := range m.bindings {
		if b.Scope == Global {
			continue
		}
		if owner, taken := taken[Global][b.Key]; taken {
			clashes = append(clashes, fmt.Sprintf("%q is %q everywhere, so %q in %s could never run", b.Key, owner, b.Action, b.Scope))
		}
		if under, ok := layered[b.Scope]; ok {
			if owner, taken := taken[under][b.Key]; taken {
				clashes = append(clashes, fmt.Sprintf("%q is %q in %s, so %q in %s could never run", b.Key, owner, under, b.Action, b.Scope))
			}
		}
	}
	if len(clashes) > 0 {
		sort.Strings(clashes)
		return nil, fmt.Errorf("%s", strings.Join(clashes, "; "))
	}

	for _, b := range m.bindings {
		if m.byKey[b.Scope] == nil {
			m.byKey[b.Scope] = map[string]string{}
			m.canonical[b.Scope] = map[string]bool{}
		}
		m.byKey[b.Scope][b.Key] = defaultKeyOf(b.Action)
		m.canonical[b.Scope][defaultKeyOf(b.Action)] = true
	}
	return m, nil
}

// defaultMap is the keymap with no overrides, built once, for a nil *Map.
var defaultMap = sync.OnceValue(func() *Map {
	m, err := New(nil)
	if err != nil {
		panic("keymap: the defaults do not resolve: " + err.Error())
	}
	return m
})

func defaultKeyOf(action string) string {
	for _, d := range Defaults {
		if d.Action == action {
			return d.Key
		}
	}
	return ""
}

// Resolve translates a pressed key into the canonical key the cockpit's own
// switch for that scope is written against.
//
// Three outcomes, and the third is the one that makes rebinding correct rather
// than merely possible:
//
//   - the key is bound in this scope → the bound action's default key;
//   - the key is bound to nothing here → itself, so text entry and the keys
//     this package does not own still arrive;
//   - the key is the DEFAULT of an action that has since been rebound away →
//     "", swallowed. Passing it through would leave the old key working
//     alongside the new one, which is not what rebinding means.
func (m *Map) Resolve(scope Scope, pressed string) string {
	if m == nil {
		// No map is the defaults, as it is for KeyFor and Bindings.
		m = defaultMap()
	}
	// The table spells the space bar "space", and Bubble Tea delivers it as
	// " ". Looked up under its name, so a binding to space is reached by the
	// key itself; unbound, it passes through as it came, for text entry.
	name := pressed
	if pressed == " " {
		name = "space"
	}
	if canon, ok := m.byKey[scope][name]; ok {
		return canon
	}
	if m.canonical[scope][name] {
		return ""
	}
	return pressed
}

// ResolveLayered is Resolve for a screen whose scopes are layered (see
// layered): every scope is asked about the key as it was PRESSED, a scope that
// binds it decides, and only a key none of them binds can be swallowed as the
// default of an action rebound away.
//
// Resolving one scope's answer in the next instead hands the second a key the
// human never pressed. With list.down on x and backlog.product on j, x became
// j in the list scope and then the product filter in the backlog's. And
// binding has to beat swallowing across the stack: with list.down on x, the j
// it left is swallowed in the list scope, and backlog.first rebound onto that j
// could otherwise never run. New refuses a key bound in two layered scopes, so
// at most one of them binds any key and the order they are given in does not
// matter.
func (m *Map) ResolveLayered(pressed string, scopes ...Scope) string {
	if m == nil {
		m = defaultMap()
	}
	name := pressed
	if pressed == " " {
		name = "space"
	}
	for _, s := range scopes {
		if canon, ok := m.byKey[s][name]; ok {
			return canon
		}
	}
	for _, s := range scopes {
		if m.canonical[s][name] {
			return ""
		}
	}
	return pressed
}

// KeyFor is the key an action currently answers to, for the screens that print
// their own hints.
func (m *Map) KeyFor(action string) string {
	if m == nil {
		return defaultKeyOf(action)
	}
	for _, b := range m.bindings {
		if b.Action == action {
			return b.Key
		}
	}
	return ""
}

// Bindings returns every binding, in declaration order, for the help sheet.
func (m *Map) Bindings() []Binding {
	if m == nil {
		return Defaults
	}
	return m.bindings
}
