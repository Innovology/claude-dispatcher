package cockpit

import (
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"claude-dispatcher/internal/appearance"
	"claude-dispatcher/internal/config"
	dispatchpkg "claude-dispatcher/internal/dispatch"
	"claude-dispatcher/internal/keymap"
	"claude-dispatcher/internal/steward"
	"claude-dispatcher/internal/version"
)

// lensOrder is the 1..6 lens bar, in order. Digit keys select by index.
//
// "product" is deliberately absent: it is still a legal m.lens value, but in v4
// the single-product view is a panel inside the products lens, opened with
// enter and closed with esc, so it has no digit of its own.
var lensOrder = []string{"floor", "products", "backlog", "usage", "decisions", "velocity"}

// shipFxState animates a feature merging and sliding off the floor list.
type shipFxState struct {
	feature, repo string
	frame         int
}

// confirmState is a pending y/n confirmation. kind drives doConfirm; the JS
// stored a closure, but a value-receiver model cannot, so we switch on kind.
type confirmState struct {
	label         string
	kind          string                 // "kill" | "ship" | "tidy" | "act" | "steward-end"
	feature, repo string                 // a steward-end's steward id rides in feature
	features      []string               // kill targets (marked set, or the one selected)
	tidy          []dispatchpkg.TidyItem // the plan a tidy confirms
	row           fleetRow               // the triage row an "act" was asked on
	act           cqAct                  // and the act it runs once confirmed
}

// model is the whole cockpit. Every lens reads and writes these fields; each
// lens owns the subset named after it (product* for the product lens, etc.).
type model struct {
	width, height int

	// live-data plumbing (nil cfg → stay on demo seed data)
	cfg          *config.Config
	stateCh      chan struct{}
	loading      bool
	settings     *settingsState
	dispatchForm *dispatchForm

	// The snapshot loader's queue. loadSeq numbers the loads this cockpit has
	// started, loadApplied is the newest one that reached the screen, loadBusy
	// and loadStarted are the one in flight, and loadNext is what was asked for
	// while it was out. See load.go — a load lands seconds after it was asked
	// for, and without this the last one to return won, whatever it knew.
	loadSeq     int
	loadApplied int
	loadBusy    bool
	loadStarted time.Time
	loadNext    loadKind

	// boot is the opening screen, non-nil only while the first load is running
	// (and for a beat after it lands). It is a pointer because the loader's
	// progress has to survive Bubble Tea copying the model on every message.
	// bootCh is the loader's side of that conversation.
	boot   *bootState
	bootCh chan bootUpdate

	// key is the untouched message for the key being handled. Routing is by
	// name (handleKey takes a string), but text input must come from the
	// message itself — see typedText in keys.go.
	key tea.KeyMsg

	lens          string
	productCursor int

	paletteOpen   bool
	paletteText   string
	paletteCursor int

	notice string

	// upgradeTo is the newest published release tag when this build is behind
	// it, "" when up to date, unknown, or running unstamped.
	upgradeTo string

	// upgradeChecking is a U-triggered lookup in flight. It keeps a second press
	// from opening a second network call while the first is still out — the
	// notice already says we are looking.
	upgradeChecking bool

	// upgrade is the package manager running behind the cockpit, and — once it
	// has finished — the exec waiting for a moment that takes nothing away. A
	// pointer, because the goroutine reading the command's output writes to it
	// while Bubble Tea copies the model around it. See upgrade.go.
	upgrade *upgradeRun

	shipCursor    int
	historyCursor int
	resumeOpen    bool
	resumeText    string
	// resumeAt is what the resume overlay is about. It is set when the overlay
	// opens, because the overlay outlives the cursor that opened it: the panel
	// keeps refreshing underneath, and a target re-read from the cursor could
	// resume a different dispatcher than the one the human is reading about.
	resumeAt *resumeTarget

	// The park-reason input over the triage lens. parkAt is the row it is
	// about, captured when it opened — see parkTarget.
	parkOpen bool
	parkText string
	parkAt   *parkTarget
	// The reply input over the triage lens (reply.go): one line typed into a
	// waiting dispatcher's session without attaching to it.
	replyOpen bool
	replyText string
	replyAt   *replyTarget
	// The account picker over the triage lens (swap.go): move a dispatcher
	// onto another subscription and resume its conversation there.
	swapOpen   bool
	swapAt     *swapTarget
	swapCursor int
	// The steward picker over the triage lens (steward.go): every product's
	// stewards, to jump into, reopen or start.
	stewardPickOpen   bool
	stewardPickCursor int
	// stewardPickRulings is each product's standing rulings, read when the
	// picker opens rather than on every frame it is drawn.
	stewardPickRulings map[string][]steward.Ruling

	backlogCursor int
	picked        map[string]bool
	srcFilter     string
	// The backlog's view (backlog_order.go): the product it is narrowed to (""
	// for every product), the order it is read in while browsing and while a
	// search is up, and blSelID, the ticket the cursor is on — held by id so a
	// re-sort, a filter or a load leaves the cursor where it was.
	blProduct  string
	blOrder    blOrder
	blHitOrder blOrder
	blSelID    string
	// The backlog's `/` search (blsearch.go): the query, "" when none is up,
	// its line having the keyboard, and what it found.
	blQuery  string
	blTyping bool
	blFound  *blFound

	shipFx     *shipFxState
	justLanded string

	pane string

	// ---- products lens: the assignment editor --------------------------------
	// clMap is the working copy of repo→product; "" means unassigned. It is
	// seeded from the config and written back on every change, so the file
	// stays the source of truth.
	clOpen    bool
	clPane    string // "repos" | "products"
	clRepo    int
	clProd    int
	clMarked  map[string]bool
	clNaming  bool
	clNewName string
	clMap     map[string]string
	// clExpanded is which repo rows have been unfolded with `p` to show where
	// they live. Keyed by repo name, and it survives the cursor moving off the
	// row: unfolding two repos to compare where they sit is the point of it.
	clExpanded map[string]bool
	// clFoldRow is the unfolded repo whose checkouts have the keyboard ("" when
	// none), and clFoldIdx the checkout under the cursor inside it. The fold
	// takes j/k/enter while it is focused, the way the naming prompt takes the
	// letters: choosing which checkout a repo works in is a different question
	// from which repo you are on, and one set of arrow keys cannot mean both.
	clFoldRow string
	clFoldIdx int

	// keys is the resolved keymap: the defaults with `[keys]` applied. nil means
	// the defaults, so every caller can use it without a guard.
	keys *keymap.Map

	// ---- `/` search ----------------------------------------------------------
	// searchOpen is the query line having the keyboard; searchText survives it
	// being committed, because the highlights and the jump keys stay live after
	// you stop typing. searchAt is which hit the cursor is on, -1 before the
	// first jump.
	searchOpen bool
	searchText string
	searchAt   int
	// findOpen is the session finder's bar being up (`/` on triage, find.go);
	// findText is its query and findSel the key of the hit the selection is
	// on, "" meaning the first. findIn is the list it was opened on, which is
	// what it searches (findInAll, findInHistory).
	findOpen bool
	findText string
	findSel  string
	findIn   string
	// sessionCursor is the Y tab: which session of the human's own is under
	// the cursor.
	sessionCursor int
	// sessionMarked is which of the human's own sessions are ticked for
	// adoption, keyed by socket/name — the whole address, because the same
	// name on two servers is two sessions. adoptOpenInput/adoptText/adoptAt
	// are the naming input a single adoption opens (see adopt.go).
	sessionMarked  map[string]bool
	adoptOpenInput bool
	adoptText      string
	adoptAt        *ownSession
	// clKeying is the Linear token entry: which product it is for, and what has
	// been typed. The product is held by name rather than by cursor index
	// because the list can be re-sorted under it by a save.
	clKeying  bool
	clKeyFor  string
	clKeyText string
	// clSockOpen is the same for a repo's tmux server: which repo it is for,
	// and what has been typed. Held by name rather than by cursor index for the
	// same reason — a save re-sorts the list under it.
	clSockOpen bool
	clSockFor  string
	clSockText string

	decRepo   int
	decCursor int
	// The decisions lens's `/` search (decsearch.go). decQuery is the query, ""
	// when none is up, and decTyping its line having the keyboard; decFound is
	// what it found across every repo, best first, and decAt the hit the
	// cursor is on.
	decQuery  string
	decTyping bool
	decFound  *decFound
	decAt     int

	rightTab     string
	reviewCursor int
	reviewOpen   bool

	helpOpen bool

	confirm *confirmState
	// tidyReading is a tidy's plan being read in the background (see tidy.go).
	tidyReading bool
	undo        string
	undoSeq     int

	// install is how this build got onto the machine, and so what would upgrade
	// it — see version.Detect.
	install version.Install

	// away says the human is inside a dispatcher session this cockpit handed
	// them to and has not come back from yet. It is only ever set when the
	// handover exits on the way OUT rather than on the way back — see attach —
	// and it is what earns the return trip a full recheck rather than a redraw.
	away bool

	// relaunch says the cockpit is quitting only to come back as the build it
	// just installed. Run reads it after the program returns — the terminal has
	// to be handed back before we exec, or the new process inherits an alt
	// screen and raw mode it did not set up. See relaunch().
	relaunch bool

	// ---- triage lens: the command queue -------------------------------------
	// The queue itself is derived from the records on every read (cq.go), so the
	// model holds only what the user did to it: the order they left it in, what
	// they have already acted on, and what they are typing.
	cqOrder      []string        // item ids, front first; `s` rotates, new asks land at the back
	cqSuppressed map[string]bool // acted on, hidden until the record catches up with the act
	cqCleared    int             // "N things handled" this session
	// fleetDismissed is the finished dispatchers this human has taken off the
	// table whose snapshot has not caught up yet: the record on disk is what a
	// dismissal IS, and this is only the screen agreeing with it now instead of
	// in a load's time. Every entry is retired by the snapshot that reads it
	// back — see fleetNow and cqReconcile.
	fleetDismissed map[string]bool
	// resuming is the records a resume has been fired for and not yet come
	// back from (startResume): a second ⏎ on one of them starts nothing.
	resuming map[string]bool
	// fleetMarked is the finished dispatchers `space` has marked for R, by
	// record id, and manyFailed is why one would not come back the last time
	// R tried — kept on its row, because the footer has one line and a batch
	// can fail several ways (resumemany.go).
	fleetMarked map[string]bool
	manyFailed  map[string]string
	// The resume-several input over the triage lens: the dispatchers R is
	// about, held from the moment it opened, and the line to say to each.
	manyOpen bool
	manyText string
	manyAt   []manyTarget
	// manyRun is the batch under way, nil when none is; manySeq numbers them.
	manyRun *manyRun
	manySeq int

	cqFlash     string // an act's confirmation, held on screen for cqFlashLinger
	cqFlashKeep bool   // the flashing act did not clear the item (attach)
	cqFlashID   string // the item it was fired on — flashes clear by id, never by position
	cqFlashSeq  int    // generation guard: only the newest flash's tick may fire

	cqDispatch bool // the dispatch form is up over a fleet that is not empty

	// The table's cursor. fleetSelID is the id of the row it is on: the fleet is
	// rebuilt on every poll, so an index alone would move the selection under
	// the reader's hands whenever a rank changed (see fleetSync).
	cqFilter    string // "" (all) | "wants you" | "running" | "history"
	fleetCursor int
	fleetSelID  string

	cqUndo *cqUndoEntry // the last cleared row, restorable with ctrl+z

	// pending is what this cockpit has asked for and not yet seen a record for.
	// It is the only view state that is not derived from the records, and it has
	// to be: for the seconds a launch takes there are no records to derive from.
	// See pending.go.
	pending []pendingDispatch

	// ---- triage lens: the structured dispatch form -------------------------
	// The floor's freeform draft became five fields: where it lands, what it is
	// called, what it does, when it is done, and how much it may do without
	// asking. See dispatchx.go — cqDispatch is what says the form is open.
	dxField  dxFieldID         // which line owns the keyboard
	dxCaret  dxCaret           // where the caret stands in that line's text; see dxcaret.go
	dxFilter string            // WHERE: repo filter (runes from the key message)
	dxRepo   int               // cursor into dxRows(); clamped on read, reset by filtering
	dxTitle  string            // TITLE: the feature name, and the branch
	dxWhat   string            // WHAT: the work — the prompt's body, wrapped as it is typed
	dxGoal   string            // DONE WHEN: completion condition, optional
	dxRoot   string            // ROOT: the branch to cut from; blank is the repo's default
	dxPrefix *string           // PREFIX: this dispatch's override of the branch prefix; nil is settings' default
	dxMode   dispatchpkg.Mode  // MODE: auto / manual / plan — the session's permission mode
	dxModel  dispatchpkg.Model // MODEL: default, or a claude alias — what the session runs
	dxFanOut bool              // FAN OUT: may the session spread across agents when the task splits
	// dxBranching is BRANCH: whether it cuts a branch of its own, or is a
	// conversation across the product with none (dispatch/branching.go).
	dxBranching dispatchpkg.Branching
	// ACCOUNT: the Claude subscription it runs under, by name ("default" is
	// the human's own login). See accounts.go.
	dxAccount string
	// accounts is what the account probe found when a dispatch form last
	// opened: who each account is and how much of its limits is left.
	accounts []acctInfo

	// ---- theme ------------------------------------------------------------------
	// themeMode is config's `theme`, normalised: "system" or a theme's name.
	// themeSystem is the newest answer about the light/dark switch from either
	// reporter, and themeOS the OS's own last answer, kept apart so a poll only
	// counts when the OS has actually moved. See theme.go.
	themeMode   string
	themeSystem appearance.Appearance
	themeOS     appearance.Appearance
	// themeTerm says stdout is a terminal we may send mode sequences to;
	// themeNoOS that this machine has nothing to ask; themePolling that an OS
	// read is scheduled, so a second loop is never started beside it.
	themeTerm    bool
	themeNoOS    bool
	themePolling bool
	// themeFile is the file the human named as their switch (config's
	// appearance_file, ~ already expanded), asked before the OS and instead of
	// it when it answers. themeQuiet counts answers that were not answers in a
	// row, which is what slows the poll down to themePollQuiet.
	themeFile  string
	themeQuiet int
}

func newModel() model {
	return model{
		lens:           "floor",
		pane:           "list",
		rightTab:       "overview",
		srcFilter:      "all",
		picked:         map[string]bool{},
		clPane:         "repos",
		clMarked:       map[string]bool{},
		clMap:          map[string]string{},
		clExpanded:     map[string]bool{},
		cqSuppressed:   map[string]bool{},
		fleetDismissed: map[string]bool{},
		resuming:       map[string]bool{},
		sessionMarked:  map[string]bool{},
		// How this build was installed cannot change while it runs, so it is
		// read once here rather than from the footer, which redraws on every
		// frame. Holding it on the model is also what lets a test drive the
		// brew/nix/unknown cases without being installed that way.
		install: version.Detect(),
		// The default dispatch is unattended. Without this the form opens on
		// the zero value, which is not a mode at all — and the launch it made
		// would open a session asking about every step, which is not the
		// product's default posture.
		dxMode: dispatchpkg.DefaultMode,
		// Same reasoning for the model: the zero value is not a choice, and the
		// default — no --model at all — is the only answer that cannot be wrong
		// on a machine we have not asked yet.
		dxModel: dispatchpkg.DefaultModel,
		// Following the switch is the default posture; Run asks the switch
		// (initTheme) before the first frame. Until something answers, system
		// draws the design as it was drawn.
		themeMode: themeSystem,
	}
}

// ---- responsive fit tiers ---------------------------------------------------

type fitTier struct {
	showDetail, showSummary bool
	dec, vel                int
	cols                    string
}

var (
	fitWide     = fitTier{showDetail: true, showSummary: true, dec: 3, vel: 7, cols: "≥170 cols"}
	fitStandard = fitTier{showDetail: true, showSummary: true, dec: 2, vel: 5, cols: "110–170 cols"}
	fitNarrow   = fitTier{showDetail: false, showSummary: false, dec: 1, vel: 4, cols: "<110 cols"}
)

// fit picks the tier for the current terminal width.
func (m model) fit() fitTier {
	switch {
	case m.width >= 170:
		return fitWide
	case m.width >= 110:
		return fitStandard
	default:
		return fitNarrow
	}
}

// ---- animation messages -----------------------------------------------------

type (
	shipTickMsg  struct{}
	landClearMsg struct{}
	undoClearMsg struct{ seq int }
	// cqFlashMsg ends an act's on-screen confirmation. seq identifies the flash
	// it was scheduled for, so a superseded tick cannot clear a newer one.
	cqFlashMsg struct{ seq int }
)

func (m model) Init() tea.Cmd {
	// The upgrade check is about the binary, not the portfolio, so it runs even
	// on demo data — a config-less cockpit is still a real build.
	if m.cfg == nil {
		return tea.Batch(upgradeCheckCmd(), m.themeFollowCmds()) // no config — run on demo seed data
	}
	// The first load is the one with a screen watching it: it reports each
	// stage as it runs, and the model subscribes for those reports and ticks
	// the animation. Every later load takes the plain path.
	// ageTick rides with the poll rather than with the demo path above: it keeps
	// the printed ages of real dispatchers honest, and a cockpit with no config
	// has none to age.
	//
	// Init cannot change the model, so the sequence number this first load
	// carries is the one Run reserved for it (see Run, and load.go): the loader
	// is already marked in flight, and every request that arrives while it runs
	// queues behind it rather than racing it.
	load := loadSnapshotCmd(m.cfg, m.loadSeq)
	cmds := []tea.Cmd{trackRefreshCmd(m.cfg), waitState(m.stateCh), refreshTick(), ageTick(), upgradeCheckCmd(), m.themeFollowCmds()}
	if m.boot != nil {
		load = bootLoadCmd(m.cfg, m.bootCh, m.loadSeq)
		cmds = append(cmds, waitBoot(m.bootCh), bootTick())
	}
	return tea.Batch(append([]tea.Cmd{load}, cmds...)...)
}

func (m model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		return m, nil

	case snapshotMsg:
		// Book the load in first: it decides whether this snapshot is still
		// worth publishing, and starts whatever was asked for while it was out.
		mm, fresh, queued := m.loadLanded(snapshot(msg))
		m = mm
		m.loading = false
		// The load the opening screen was narrating is over: settle the
		// sequence and start the countdown that hands the terminal over. This
		// happens whether or not the snapshot is published — the screen is
		// narrating the load, and the load has finished either way.
		var boot tea.Cmd
		if m.boot != nil {
			boot = m.boot.finish()
		}
		if !fresh {
			// A load that started before one already on screen and finished
			// after it. Publishing would put the older fleet back — which is
			// how a dispatch that had just appeared disappeared again.
			return m, tea.Batch(boot, queued)
		}
		applySnapshot(snapshot(msg))
		m = m.noteQuota().decSearchRefresh().blSearchRefresh()
		// The fleet is rebuilt from the fresh records; fold the user's ordering
		// and cleared set back onto it before anything renders, then re-key the
		// cursor onto the row it was on — a rank that changed in this refresh
		// would otherwise move the selection under the reader's hands.
		//
		// The pending notes are retired first, because retiring one can hand the
		// cursor over to the row that replaced it, and fleetSync is what acts on
		// that. They are judged against when this load read the records, not
		// against when it landed. See prunePending.
		return m.prunePending(msg.recordsAt).cqReconcile().fleetSync(), tea.Batch(boot, queued, colorCmd())

	case bootProgressMsg:
		// Re-arming only while the screen is up is what stops a skipped boot
		// leaving a goroutine parked on a channel nobody will read again.
		if m.boot == nil {
			return m, nil
		}
		m.boot.apply(bootUpdate(msg))
		return m, waitBoot(m.bootCh)

	case bootTickMsg:
		if m.boot == nil {
			return m, nil
		}
		m.boot.frame++
		return m, bootTick()

	case bootDoneMsg:
		m.boot = nil
		return m, nil

	case stateChangedMsg:
		// The watcher fires on every record write, which on a busy fleet is
		// several a second; requestLoad collapses them into one reload behind
		// whatever is already running. Re-arming the watch is not conditional on
		// that — a coalesced event must still leave someone listening.
		mm, load := m.requestLoad(loadPlain)
		return mm, tea.Batch(load, waitState(m.stateCh))

	case refreshTickMsg:
		// Re-checked on the poll so a cockpit left open for days still notices
		// a release; the version package's own cache decides when that costs a
		// network call.
		return m, tea.Batch(trackRefreshCmd(m.cfg), refreshTick(), upgradeCheckCmd())

	case ageTickMsg:
		// Deliberately the emptiest arm in this switch. The model is returned
		// exactly as it arrived: the tick's only effect is that returning at all
		// gets View called again, and View reads the clock. Anything else done
		// here would be work happening once a second.
		return m, ageTick()

	case upgradeMsg:
		m.upgradeChecking = false
		switch {
		case msg.latest == "":
			// No answer came back. Nothing is learned, so nothing already known
			// is thrown away — but a human who asked is told we could not look,
			// rather than left reading a corner that says nothing.
			if msg.forced {
				m.notice = "could not reach GitHub — the check will retry"
			}
		case version.IsOutdated(msg.latest):
			m.upgradeTo = msg.latest
			if msg.forced {
				// They pressed U to upgrade, not to be told an upgrade exists.
				m.notice = ""
				return m.startUpgrade()
			}
		default:
			// A checked answer that is not ahead of us retires any older offer:
			// the nag must not outlive the release that raised it.
			m.upgradeTo = ""
			if msg.forced {
				m.notice = version.Display() + " is the latest"
			}
		}
		return m, nil

	case upgradeRanMsg:
		if msg.err != nil {
			// The package manager's output is no longer on screen — it went to
			// the bar's caption — so the notice carries its own last word rather
			// than pointing at a scrollback that does not have it.
			m.notice = upgradeFailed(m.install, msg.err, msg.detail)
			m.upgrade = nil
			return m, nil
		}
		// The binary on disk is now the new one, but this process is still the
		// old one — a running program cannot become a different program. Quit
		// and let Run exec what was just installed, which keeps the human in the
		// same terminal rather than making them start the cockpit again.
		if m.upgrade != nil {
			m.upgrade.settle()
		}
		if m.inputPending() {
			// Not while they are typing. The run stays on the model saying so,
			// and the tick — which arrives whoever has the keyboard — execs at
			// the first moment there is nothing to lose.
			return m, upgradeTick()
		}
		m.relaunch = true
		return m, tea.Quit

	case upgradeTickMsg:
		if m.upgrade == nil {
			return m, nil // the run failed, and its tick retires with it
		}
		m.upgrade.frame++
		if m.upgrade.settled() && !m.inputPending() {
			m.relaunch = true
			return m, tea.Quit
		}
		return m, upgradeTick()

	case trackedMsg:
		if msg.notice != "" {
			m.notice = msg.notice
		}
		return m.requestLoad(loadPlain)

	case actionMsg:
		m.notice = msg.notice
		return m.requestLoad(loadPlain)

	case dismissedMsg:
		// The record on disk is the dismissal; this is the table saying so at
		// once rather than in a load's time — see fleetNow. It is set here, on
		// the way back from the write, and never on the way in: a flash is a
		// promise that the act already ran, and a row moved for a write that
		// then failed would be the screen making that promise on its own.
		m.notice = msg.notice
		m.fleetDismissed[msg.id] = true
		// The cursor stays where it is and the next row comes up under it, the
		// way parking leaves it: dismissing is putting the thing down, and a
		// stack of finished rows is cleared with one key.
		m.fleetSelID = ""
		mm, load := m.fleetSync().requestLoad(loadPlain)
		return mm, load

	case accountsMsg:
		m.accounts = msg.infos
		return m, nil

	case launchedMsg:
		// A launch is the one action whose row was on screen before the action
		// finished, so its outcome has a placeholder to answer to. A failure
		// turns the row into the report of it — a launch can fail before
		// dispatch.Launch writes anything, so the row is then the only account
		// of the dispatch there is, and taking it away (which is what this used
		// to do) left a one-line notice against a table that looked untouched.
		// A success keeps the row and marks it launched; the snapshot this
		// queues is what hands over to the record.
		m.notice = msg.notice
		if msg.failed {
			m = m.failPending(msg.feature, msg.reason)
		} else {
			m = m.settlePending(msg.feature)
		}
		mm, load := m.fleetSync().requestLoad(loadPlain)
		if msg.failed {
			return mm, load
		}
		// A session that never reports in writes nothing, so nothing would
		// reload to show it stalled before the next poll, a minute away. One
		// load just past the threshold is what turns its row (LaunchStalled).
		stall := tea.Tick(dispatchpkg.LaunchStallAfter+2*time.Second, func(time.Time) tea.Msg { return launchStallCheckMsg{} })
		return mm, tea.Batch(load, stall)

	case launchStallCheckMsg:
		mm, load := m.requestLoad(loadPlain)
		return mm, load

	case resumedMsg:
		delete(m.resuming, msg.id)
		// The resumed session is the thing the human asked for, so they land in
		// it — the same handover "jump in" does.
		if mm, cmd := m.attachSession(msg.session, msg.env); cmd != nil {
			mm.notice = msg.notice
			return mm, cmd
		}
		// Nothing to hand over: report what the resume did (never attachSession's
		// own "no live session", which would describe the handover instead of the
		// resume) and pick the record's new state up on the next load.
		m.notice = msg.notice
		return m.requestLoad(loadPlain)

	case manyResultMsg:
		mm, cmd := m.onManyResult(msg)
		return mm, cmd

	case manyDoneMsg:
		mm, cmd := m.onManyDone(msg)
		return mm, cmd

	case stewardOpenedMsg:
		mm, cmd := m.onStewardOpened(msg)
		return mm, cmd

	case tidyPlannedMsg:
		mm, cmd := m.onTidyPlanned(msg)
		return mm, cmd

	case configEditedMsg:
		mm, cmd := m.onConfigEdited(msg)
		return mm, cmd

	case dxEditedMsg:
		mm, cmd := m.onDxEdited(msg)
		return mm, cmd

	case attachReturnedMsg:
		m.notice = ""
		if msg.err != nil {
			// The handover never happened, so nobody went anywhere and there is
			// no return trip to wait for.
			m.notice = "attach failed: " + msg.err.Error()
			m.away = false
		}
		// A tmux client attached in this terminal turns the theme reports off
		// again as it leaves, and the switch may have flipped while it had the
		// screen — ask for both again.
		follow := m.themeFollowTerm()
		if m.cfg == nil {
			return m, follow
		}
		// A handover that exits on the way out has not returned anyone yet:
		// rechecking here would read the world at the instant the human left and
		// then have nothing to say when they actually come back, which is the
		// staleness this is meant to end. Wait for focus. Everywhere else this
		// message IS the return, so recheck now.
		kind := loadRecheck
		if m.away {
			kind = loadPlain
		}
		mm, load := m.requestLoad(kind)
		return mm, tea.Batch(load, follow)

	case themeOSMsg:
		return m.onThemeOS(msg)

	case tea.FocusMsg:
		// Only a jump-in earns a recheck; focus on its own must not. A full
		// forge re-read every time the human alt-tabs back to the terminal is
		// how the gh quota gets burned (see internal/gh/cache.go), and a cockpit
		// that never left has nothing to catch up on.
		if !m.away {
			return m, nil
		}
		m.away = false
		return m.requestLoad(loadRecheck)

	case cqFlashMsg:
		// A stale timer must not clear a newer item — same guard as undoSeq.
		if m.cqFlash == "" || msg.seq != m.cqFlashSeq {
			return m, nil
		}
		// cqFlashDone re-syncs the cursor itself: the row it just cleared has
		// gone, so the selection has to move rather than follow the departed id.
		mm, cmd := m.cqFlashDone()
		return mm, cmd

	case shipTickMsg:
		return m.advanceShip()

	case landClearMsg:
		m.justLanded = ""
		return m, nil

	case undoClearMsg:
		if msg.seq == m.undoSeq {
			m.undo = ""
		}
		return m, nil

	case tea.KeyMsg:
		// "PRESS ANY KEY" means any key. The load keeps running underneath —
		// skipping is leaving the screen, not cancelling the work — so the
		// cockpit comes up on its own loading state and fills in when the
		// snapshot lands. Ctrl-C is the one key that still means quit.
		if m.boot != nil {
			if msg.String() == "ctrl+c" {
				return m, tea.Quit
			}
			m.boot = nil
			return m, nil
		}
		// Ctrl-L: force a full clear + repaint, the universal "redraw" key —
		// handy after a tmux attach or any terminal noise garbles the screen.
		if msg.String() == "ctrl+l" {
			return m, tea.ClearScreen
		}
		m.key = msg
		return m.handleKey(msg.String())
	}
	// The terminal saying its light/dark switch moved. It arrives as a message
	// Bubble Tea has no type for, so it is matched here rather than by a case.
	if a, ok := termThemeReport(msg); ok {
		m.themeSystem = a
		m.applyTheme()
	}
	return m, nil
}

// ---- confirm / undo / ship --------------------------------------------------

func (m model) doConfirm() (model, tea.Cmd) {
	c := m.confirm
	m.confirm = nil
	if c == nil {
		return m, nil
	}
	switch c.kind {
	case "kill":
		feats := c.features
		if len(feats) == 0 {
			feats = []string{c.feature}
		}
		mm, undo := m.offerUndo(c.label)
		return mm, tea.Batch(killCmd(feats), undo)
	case "ship":
		x := dispatch{feature: c.feature, repo: c.repo}
		mm, tick := m.startShip(x)
		mm2, undo := mm.offerUndo("ship " + c.feature)
		return mm2, tea.Batch(tick, shipCmd(c.feature), undo)
	case "tidy":
		// No undo offered: the folders are going, and an "undone" flash over a
		// deletion already running would be the screen lying.
		m.notice = "tidying…"
		return m, tidyRunCmd(c.tidy)
	case "steward-end":
		m.stewardPickOpen = false
		return m, stewardEndCmd(c.feature)
	case "act":
		// A triage act that asked first runs exactly as it would have without
		// asking: the flash, then the row leaves with ctrl+z able to bring it
		// back.
		return m.cqStartFlash(c.row, c.act)
	}
	return m, nil
}

func (m model) offerUndo(label string) (model, tea.Cmd) {
	m.undoSeq++
	m.undo = label
	seq := m.undoSeq
	return m, tea.Tick(undoLinger, func(time.Time) tea.Msg { return undoClearMsg{seq: seq} })
}
