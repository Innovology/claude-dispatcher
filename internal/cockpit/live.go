package cockpit

// live.go is the real-data layer. The lenses render package-level data vars
// (dispatches, products, reviews, backlogTickets, …) that start as the design's
// demo seed. The refresh loop (refresh.go) rebuilds a snapshot from the real
// backends — dispatch records, git, gh, Linear, Azure, transcripts — and
// applySnapshot swaps it into those vars on the UI goroutine, so no lens needs
// to change. A feature→record map rides along for the real actions (actions.go).
//
// Each collector (collect_*.go) fills its slice of the shared snapshot. A
// collector that cannot reach its source leaves its field nil; applySnapshot
// treats nil as "no fresh data — keep what's showing", and an empty-but-non-nil
// slice as "collected, genuinely nothing", so a lens shows an honest empty state.

import (
	"os/exec"
	"strings"
	"sync"
	"time"

	"claude-dispatcher/internal/config"
	dispatchpkg "claude-dispatcher/internal/dispatch"
	"claude-dispatcher/internal/effort"
	"claude-dispatcher/internal/gh"
	"claude-dispatcher/internal/repos"
	"claude-dispatcher/internal/state"
	"claude-dispatcher/internal/steward"
	"claude-dispatcher/internal/supervisor"
)

// snapshot is a full rebuild of every reassignable data var, plus the record
// map the actions need. Field types mirror the package vars exactly.
type snapshot struct {
	dispatches []dispatch
	saidBy     map[string]string
	tailLines  map[string][]string
	diffsBy    map[string]struct {
		files []diffFile
		hunk  []hunkLine
	}
	// effortBy is the hand-coding estimate per feature, from the same numstat
	// diffsBy holds. It never reaches a package var: triage carries the figure
	// on its rows and velocity totals it into its own strings, both inside the
	// load that produced it, so there is no third copy to go stale.
	effortBy map[string]effort.Estimate

	fleet        []fleetRow
	cqLastOutput time.Time
	// stewards is every product steward and what it is now (steward.go).
	stewards []stewardRow
	// stewardQuestions is how many questions each product's steward has saved
	// for the human and they have not answered.
	stewardQuestions map[string]int

	products       []product
	reposByProduct map[string][]repoRef
	productOrder   []string
	productNote    map[string]string
	staleRepos     []staleRepo
	working        []workingItem
	productStats   map[string]productStat

	backlogTickets []ticket
	// backlogCut names the sources whose read came back full, so the backlog can
	// say there may be more than it shows — "github stops at 1000".
	backlogCut []string

	// discovered is the scanned repo list, carried so the view layer can reach a
	// repo's path without re-walking the disk.
	discovered []repos.Repo

	reviews         map[string][]reviewItem
	team            map[string][]teamRow
	teamVerdict     map[string]string
	shipped         map[string][]shippedDay
	productHistory  map[string][]historyItem
	productPast     map[string][]historyItem
	historyOlder    map[string]int
	productVelocity map[string][]velTile
	// ownSessions are the sessions on this machine that no record claims —
	// the ones the human started themselves — filed under the product whose
	// repo each is working in.
	ownSessions map[string][]ownSession

	decisions         map[string][]decision
	decisionRepoOrder []string
	decisionProduct   map[string]string // repo → product, for the left column's groups
	decisionNone      int               // repos read that had no decisions
	decisionIndex     *decIndex         // the same decisions, cut up for `/`

	usageWindows    []usageWindow
	usageModels     []usageModel
	usageProjection string
	usageAdvice     []usageAdviceItem

	doraOrg         []doraMetric
	doraFactory     []doraMetric
	doraSplit       []splitPart
	doraWeeks       []doraWeek
	outputWeeks     []outWeek
	outputHead      string
	outputUnit      string
	outputDelta     string
	outputSpark     string
	outputCoded     string
	outputCodedNote string
	notVelocity     []notVelocityRow

	// seq is the load that produced this snapshot, from the cockpit's own
	// counter (see load.go). It is what lets a late snapshot be recognised as
	// late: loads run off the UI goroutine and a slow one must never overwrite
	// the table a newer one has already published.
	//
	// recordsAt is when that load read the dispatch records. It is the only
	// honest answer to "does this snapshot know about the dispatch I just
	// made?" — a load that started before the record was written can land long
	// after it and still know nothing about it. See prunePending.
	seq       int
	recordsAt time.Time

	// records maps a view dispatch's feature to its live record, so an action
	// on the selected row reaches the real tmux session / branch / PR.
	records map[string]*state.Dispatch
	// recordsByID is EVERY record, finished ones included, keyed by its own id.
	//
	// records cannot serve the history rows: it is keyed by feature, so a
	// re-dispatch of a name shadows the earlier record under the same key, and
	// it only holds what the floor shows — a dispatcher that ended without
	// shipping is not on the floor at all. An act on a finished session
	// therefore addresses its record by id, which is unique and permanent.
	recordsByID map[string]*state.Dispatch
	// dataMode is "live" once a real load has run, "" while still on seed.
	dataMode string
}

// collectCtx is the shared input every collector reads from.
type collectCtx struct {
	cfg     *config.Config
	records []*state.Dispatch
	repos   []repos.Repo

	// forges memoises forge(repoPath) for the life of one load. Every record
	// asks for its repo's forge — collectFloor, collectFleet and the history
	// rows all do — and a machine with fifty records in a handful of repos would
	// otherwise pay fifty `git remote get-url` calls per refresh for a handful
	// of distinct answers. Guarded because collectFloor resolves records
	// concurrently (forEach).
	forgeMu sync.Mutex
	forges  map[string]string
}

// productFor maps a record onto a product key, folding anything unmapped into
// "unassigned". It is the ONE rule the whole cockpit groups records by — triage
// and the products lens both call it, so the two can never disagree about where
// a dispatch belongs.
//
// The config decides, not the record. rec.Product is a copy of this same lookup
// taken when the dispatch went out (dispatch.go), so the moment the human
// reassigns a repo the two disagree — and the record is the one that is out of
// date. Preferring it meant an assignment landed on the products lens (which
// reads the config) while every dispatch of that repo stayed where it was on
// triage, or fell out into "unassigned" when the product it named had since been
// renamed away. The config is what the human just edited; it wins, and a repo it
// maps to nothing is unassigned because that is what unassigning it means.
//
// The record is still the fallback when there is no config to ask at all — with
// nothing loaded, what the dispatch was launched under is the only thing known.
//
// It reads the config rather than the package's productOrder/reposByProduct
// vars on purpose. Collectors run at once and applySnapshot only publishes
// their results at the end, so on the first load those vars are still empty:
// every dispatch resolved to "—", matched no product group, and the floor came
// up empty while work was in flight. A collector must derive from its ctx, not
// from the state a later collector will produce.
func (c *collectCtx) productFor(rec *state.Dispatch) string {
	// A conversation about a whole product has no repo for the config to map,
	// and is filed under the product it was dispatched over.
	if rec.WholeProduct() && rec.Product != "" {
		return rec.Product
	}
	if c.cfg == nil {
		if rec.Product == "" {
			return "unassigned"
		}
		return rec.Product
	}
	if p := c.cfg.ProductFor(rec.RepoName); p != "" {
		return p
	}
	return "unassigned"
}

// senderOf is the name of the dispatcher that sent rec out — a conversation
// turned orchestrator — or its id when that record is no longer on the store,
// or "" for a dispatch a human made.
func (c *collectCtx) senderOf(rec *state.Dispatch) string {
	if rec.DispatchedBy == "" {
		return ""
	}
	for _, d := range c.records {
		if d.ID == rec.DispatchedBy {
			return d.Feature
		}
	}
	return rec.DispatchedBy
}

// forge reports the forge a repo path belongs to: "ado" for Azure DevOps
// remotes, else "gh". Detection is by the origin remote URL, and the answer is
// memoised per load (see collectCtx.forges).
func (c *collectCtx) forge(repoPath string) string {
	c.forgeMu.Lock()
	if f, ok := c.forges[repoPath]; ok {
		c.forgeMu.Unlock()
		return f
	}
	c.forgeMu.Unlock()

	f := readForge(repoPath)

	c.forgeMu.Lock()
	if c.forges == nil {
		c.forges = map[string]string{}
	}
	c.forges[repoPath] = f
	c.forgeMu.Unlock()
	return f
}

func readForge(repoPath string) string {
	out, err := exec.Command("git", "-C", repoPath, "remote", "get-url", "origin").Output()
	if err != nil {
		return "gh"
	}
	url := strings.ToLower(strings.TrimSpace(string(out)))
	if strings.Contains(url, "dev.azure.com") || strings.Contains(url, "visualstudio.com") {
		return "ado"
	}
	return "gh"
}

// reconcileSessions is the stray-session sweep, as a seam: the rule about what
// a missing session proves belongs to internal/dispatch, and a test swaps this
// to assert that the load runs it at all without standing up a tmux server.
var reconcileSessions = dispatchpkg.ReconcileSessions

// loadSnapshot assembles a full snapshot from the real backends. Each collector
// fills its own fields; collectors live in collect_*.go.
func loadSnapshot(cfg *config.Config) snapshot { return loadSnapshotReporting(cfg, nil) }

// loadSnapshotReporting is loadSnapshot with the opening screen watching. Every
// stage announces what it is about to do and then what it found, so the boot
// sequence is a description of this function rather than a decoration over it.
// A nil report is the ordinary refresh: no screen, no reporting, same work.
func loadSnapshotReporting(cfg *config.Config, r bootReport) snapshot {
	r.begin(bootSupervisor, "looking for "+supervisor.Backend()+"…")
	if supervisor.Available() {
		r.done(bootSupervisor, supervisor.Backend(), false)
	} else {
		// Without the supervisor there is nothing to attach to or kill; the
		// cockpit still opens, so this is a warning and not an exit.
		r.done(bootSupervisor, supervisor.Backend()+" not found", true)
	}

	r.begin(bootRecords, "reading "+state.DispatchesDir()+"…")
	records := state.LoadAll()
	// Stamped at the read, not at the return: this load takes seconds (minutes,
	// on a cold portfolio) and everything it says about the fleet is a claim
	// about the directory as it was at THIS instant, not as it is when the
	// snapshot lands. The cockpit compares it against the launches it is
	// waiting on — see prunePending.
	recordsAt := time.Now()
	r.done(bootRecords, countOf(len(records), "dispatch", "dispatches"), false)

	r.begin(bootSessions, "asking "+supervisor.Backend()+" what is still running…")
	// Asking is also answering: the sweep runs here, on every load, so a record
	// whose session died without getting a SessionEnd out stops claiming to be
	// working the moment the cockpit next looks. See ReconcileSessions for what
	// counts as evidence, and the "a ghost can only be cleared by attaching to
	// it" decision in CLAUDE.md for why this cannot be left to the jump-in.
	// The sweep writes to the records in this slice, so every collector below
	// reads the corrected status rather than the one on disk when it was read.
	retired, live := reconcileSessions(records)
	sessionsFound := countOf(live, "session", "sessions") + " live of " + itoa(len(records))
	if retired > 0 {
		sessionsFound += " · " + countOf(retired, "ghost", "ghosts") + " retired"
	}
	// The same question asked of every server on the machine rather than only
	// of the records: a human who keeps a server per project has sessions here
	// this cockpit never started, and they are work in these repos too. Found
	// in this stage because this is the stage that asks the supervisor what is
	// running; which repo each belongs to needs the scan below, so the
	// attribution waits for it.
	unclaimed := unclaimedSessions(records)
	if len(unclaimed) > 0 {
		sessionsFound += " · " + countOf(len(unclaimed), "session", "sessions") + " of your own"
	}
	// The stewards are not records either, so the sweep does not see them; one
	// probe per product with a current steward, in the same stage, for the
	// same reason.
	stewards := collectStewards()
	stewardQs := collectStewardQuestions(cfg)
	for _, s := range stewards {
		if s.state == steward.Live {
			sessionsFound += " · " + s.product + " steward live"
		}
	}
	r.done(bootSessions, sessionsFound, false)

	roots := cfg.ExpandedRoots()
	r.begin(bootRepos, "scanning "+countOf(len(roots), "root", "roots")+"…")
	found := repos.Discover(cfg)
	// No repos with roots configured means the roots point somewhere without
	// any: an empty cockpit whose cause is worth naming here rather than
	// leaving the human to infer it from six empty lenses.
	r.done(bootRepos, countOf(len(found), "repo", "repos"), len(found) == 0)

	r.begin(bootForge, "checking the github cli…")
	// A spent quota has to be named here, because every downstream lens hides
	// it perfectly: gh refuses, each collector degrades to no signal, and the
	// screen fills with "—" and empty check columns that read as facts about
	// the repositories instead of a fact about us being locked out.
	switch until, throttled := gh.Throttled(); {
	case !gh.Available():
		r.done(bootForge, "gh not found — no pr or check signals", true)
	case throttled:
		r.done(bootForge, "github api quota spent — retrying in "+gh.ThrottledFor(until), true)
	default:
		r.done(bootForge, "github cli", false)
	}

	ctx := &collectCtx{cfg: cfg, records: records, repos: found}
	var s snapshot
	s.dataMode = "live"
	s.recordsAt = recordsAt
	s.stewards = stewards
	s.stewardQuestions = stewardQs
	s.discovered = ctx.repos
	s.ownSessions = sessionsByProduct(ctx.repos, unclaimed)
	s.recordsByID = make(map[string]*state.Dispatch, len(ctx.records))
	for _, rec := range ctx.records {
		s.recordsByID[rec.ID] = rec
	}

	// The collectors run at once, because nearly all of a load is waiting —
	// on GitHub, at 0.3s a round trip and over a second a search, and on the
	// week's transcripts — and none of them waits on another except where it
	// reads what another wrote. Measured on a 27-repo portfolio they summed to
	// about eleven seconds one after another, and the load now costs its
	// slowest chain instead. Each writes only its own fields of s, and the only
	// reads across them are velocity's, of the products and the effort figures,
	// which wait on the two stages that write those. The opening screen shows
	// the stages running side by side, each timed from its own start.
	var wg sync.WaitGroup
	stage := func(fn func()) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			fn()
		}()
	}
	floorDone, productsDone := make(chan struct{}), make(chan struct{})

	stage(func() {
		defer close(floorDone)
		r.begin(bootDispatchers, "reading transcripts, diffs and prs…")
		collectFloor(ctx, &s)
		// collectFleet must follow collectFloor: it reads the forge, diff and
		// transcript work that load already did rather than paying for it twice.
		collectFleet(ctx, &s)
		r.done(bootDispatchers, countOf(len(s.dispatches), "dispatcher", "dispatchers")+" in flight", false)
	})
	stage(func() {
		defer close(productsDone)
		r.begin(bootProducts, "grouping repos by product…")
		collectProducts(ctx, &s)
		r.done(bootProducts, countOf(namedProducts(s.products), "product", "products"), false)
	})
	stage(func() {
		r.begin(bootBacklog, "fetching assigned issues…")
		collectBacklog(ctx, &s)
		r.done(bootBacklog, countOf(len(s.backlogTickets), "ticket", "tickets"), false)
	})
	stage(func() {
		r.begin(bootDecisions, "reading every repo's markdown for decisions…")
		collectDecisions(ctx, &s)
		r.done(bootDecisions, countOf(countDecisions(s.decisions), "record", "records")+
			" in "+countOf(len(s.decisionRepoOrder), "repo", "repos"), false)
	})
	stage(func() {
		r.begin(bootUsage, "totalling this week's tokens…")
		collectUsage(ctx, &s)
		r.done(bootUsage, countOf(len(s.usageModels), "model", "models")+" this week", false)
	})
	stage(func() {
		r.begin(bootStale, "looking for repos nothing is working on…")
		collectStale(ctx, &s)
		r.done(bootStale, countOf(len(s.staleRepos), "repo", "repos")+" gone quiet", false)
	})
	stage(func() {
		// Velocity reads the products and the effort figures, so it starts when
		// both are written.
		<-floorDone
		<-productsDone
		r.begin(bootVelocity, "measuring what reached production…")
		collectVelocity(ctx, &s)
		// Deploys, not len(doraWeeks): the week series is a fixed six-week window
		// the collector always emits, so its length would report "6 weeks of
		// history" on a portfolio that has never shipped anything.
		r.done(bootVelocity, countOf(countDeploys(s.doraWeeks), "deploy", "deploys")+" in 6 weeks", false)
	})
	wg.Wait()

	return s
}

// The count of live sessions used to be read here, by a listing of its own, for
// the opening screen alone. ReconcileSessions returns it now: it takes the same
// listing for the sweep, and two callers asking the supervisor the same
// question in the same load is one subprocess for nothing. Nothing else about
// what the cockpit treats as live has moved — the sweep still only touches the
// three statuses a hook proved a session behind, because a session can outlive
// the work in it, and the work can outlive a session the human killed by hand.

// namedProducts counts real products, excluding the bucket every unmapped repo
// is folded into — the same distinction the header's portfolio line makes.
func namedProducts(ps []product) int {
	n := 0
	for _, p := range ps {
		if p.name != clUnassigned {
			n++
		}
	}
	return n
}

// countDecisions totals the records found across every repo that has any.
func countDecisions(byRepo map[string][]decision) int {
	n := 0
	for _, ds := range byRepo {
		n += len(ds)
	}
	return n
}

// countDeploys totals what reached production across the measured window.
func countDeploys(weeks []doraWeek) int {
	n := 0
	for _, w := range weeks {
		n += w.deploys
	}
	return n
}

// countOf renders "0 repos" / "1 repo" / "57 repos" — the boot sequence's only
// figure format, so a zero reads as a counted zero and not as a blank.
func countOf(n int, one, many string) string {
	return itoa(n) + " " + plural(n, one, many)
}

// applySnapshot swaps freshly collected data into the package vars. It runs on
// the UI goroutine (from Update), so the reassignments race with nothing. A nil
// field means the collector had no fresh data, so the current value is kept.
func applySnapshot(s snapshot) {
	if s.dispatches != nil {
		dispatches = s.dispatches
	}
	if s.saidBy != nil {
		saidBy = s.saidBy
	}
	if s.tailLines != nil {
		tailLines = s.tailLines
	}
	if s.diffsBy != nil {
		diffsBy = s.diffsBy
	}
	if s.fleet != nil {
		fleet = s.fleet
	}
	// Unconditionally, unlike every other field: the zero time means no running
	// session has a readable transcript, which is an observation the view must
	// show, and a stale instant left in place would be a lie about liveness.
	cqLastOutput = s.cqLastOutput
	// Unconditionally too: no stewards is an answer, and a list left in place
	// would keep a steward on the headline after it was ended.
	stewardsNow = s.stewards
	stewardQuestionsNow = s.stewardQuestions
	if s.products != nil {
		products = s.products
	}
	if s.reposByProduct != nil {
		reposByProduct = s.reposByProduct
	}
	if s.ownSessions != nil {
		ownSessions = s.ownSessions
	}
	if s.productOrder != nil {
		productOrder = s.productOrder
	}
	if s.productNote != nil {
		productNote = s.productNote
	}
	if s.staleRepos != nil {
		staleRepos = s.staleRepos
	}
	if s.working != nil {
		working = s.working
	}
	if s.productStats != nil {
		productStats = s.productStats
	}
	if s.backlogTickets != nil {
		backlogTickets, backlogCut = s.backlogTickets, s.backlogCut
	}
	if s.discovered != nil {
		lastDiscovered = s.discovered
	}
	if s.reviews != nil {
		reviews = s.reviews
	}
	if s.team != nil {
		team = s.team
	}
	if s.teamVerdict != nil {
		teamVerdict = s.teamVerdict
	}
	if s.shipped != nil {
		shipped = s.shipped
	}
	if s.productVelocity != nil {
		productVelocity = s.productVelocity
	}
	if s.decisions != nil {
		decisions = s.decisions
		decisionNone = s.decisionNone
		decisionIndex = s.decisionIndex
	}
	if s.decisionRepoOrder != nil {
		decisionRepoOrder = s.decisionRepoOrder
	}
	if s.decisionProduct != nil {
		decisionProduct = s.decisionProduct
	}
	if s.usageWindows != nil {
		usageWindows = s.usageWindows
	}
	if s.usageModels != nil {
		usageModels = s.usageModels
	}
	if s.usageProjection != "" {
		usageProjection = s.usageProjection
	}
	if s.usageAdvice != nil {
		usageAdvice = s.usageAdvice
	}
	if s.doraOrg != nil {
		doraOrg = s.doraOrg
	}
	if s.doraFactory != nil {
		doraFactory = s.doraFactory
	}
	if s.doraSplit != nil {
		doraSplit = s.doraSplit
	}
	if s.doraWeeks != nil {
		doraWeeks = s.doraWeeks
	}
	if s.outputWeeks != nil {
		outputWeeks = s.outputWeeks
	}
	if s.outputHead != "" {
		outputHeadline = s.outputHead
	}
	if s.outputUnit != "" {
		outputUnit = s.outputUnit
	}
	if s.outputDelta != "" {
		outputDelta = s.outputDelta
	}
	if s.outputSpark != "" {
		outputSpark = s.outputSpark
	}
	// Unconditionally, like cqLastOutput: "" means nothing reached production
	// in the window, which is an observation the lens must show. Keeping the
	// last figure would price work that has not happened. The note moves with
	// the figure so the estimate can never be drawn without its model.
	outputCoded, outputCodedNote = s.outputCoded, s.outputCodedNote
	if s.notVelocity != nil {
		notVelocity = s.notVelocity
	}
	if s.records != nil {
		liveRecords = s.records
	}
	if s.recordsByID != nil {
		liveByID = s.recordsByID
	}
	if s.productHistory != nil {
		productHistory = s.productHistory
	}
	if s.productPast != nil {
		productPast = s.productPast
	}
	if s.historyOlder != nil {
		historyOlder = s.historyOlder
	}
}

// liveRecords maps the selected view dispatch's feature to its real record. It
// is empty until the first live load; actions fall back gracefully when a
// feature has no record (e.g. while still showing seed data).
var liveRecords = map[string]*state.Dispatch{}

// liveByID is every record, finished ones included, keyed by its own id — the
// map the history rows and the resume overlay act through.
var liveByID = map[string]*state.Dispatch{}

// recordFor returns the live record backing feature, or nil.
func recordFor(feature string) *state.Dispatch { return liveRecords[feature] }

// recordByID returns the record with this id, finished or not, or nil.
func recordByID(id string) *state.Dispatch { return liveByID[id] }
