package cockpit

// collect_products.go builds the products area (lens 2 and its panel) from
// real data: the
// portfolio roll-up (one product per config mapping plus a synthetic
// "unassigned"), the per-product repo grid, the review queue (from gh open PRs),
// the shipped history (done records grouped by ship day) and the per-product
// velocity tiles. Team stats have no cheap real source, so they are an honest
// empty state.
//
// Every field is filled non-nil so the lens shows a truthful empty state rather
// than stale seed data. gh is best-effort: when it is unavailable the review
// queue is left nil (seed kept) and CI badges fall back to "—".

import (
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"claude-dispatcher/internal/gh"
	"claude-dispatcher/internal/repos"
	"claude-dispatcher/internal/state"
)

// historyMax bounds how many finished dispatchers one product's history tab
// carries. The tab is a fixed-height column and the list is as long as the
// product's whole past, so it has to stop somewhere; what it drops is counted
// and said out loud rather than left to read as the whole story.
const historyMax = 40

func collectProducts(ctx *collectCtx, s *snapshot) {
	cfg := ctx.cfg
	ghUp := gh.Available()
	now := time.Now()
	weekAgo := now.Add(-7 * 24 * time.Hour)

	// Discovered repos, indexed by directory name for path/forge lookups.
	discByName := map[string]repos.Repo{}
	var unassignedRepos []repos.Repo
	for _, r := range ctx.repos {
		discByName[r.Name] = r
		if r.Product == "" {
			unassignedRepos = append(unassignedRepos, r)
		}
	}

	// Records group by ctx.productFor, the same rule triage uses. This was a
	// second copy of it here, and copies drift: it read the product recorded on
	// the dispatch while the repo grid two blocks down read the config, so one
	// lens could show a repo under the product it had just been assigned to while
	// the count beside it still belonged to the old one.
	recsByProduct := map[string][]*state.Dispatch{}
	openByRepo := map[string]int{}
	recBranch := map[string]bool{}
	recPR := map[string]bool{}
	for _, rec := range ctx.records {
		p := ctx.productFor(rec)
		recsByProduct[p] = append(recsByProduct[p], rec)
		if rec.Status != state.StatusDone && rec.Status != state.StatusExited {
			openByRepo[rec.RepoName]++
		}
		if rec.Branch != "" {
			recBranch[rec.Branch] = true
		}
		if rec.PRNumber > 0 {
			recPR[rec.RepoName+"#"+itoa(rec.PRNumber)] = true
		}
	}

	// Stable product order: sorted config keys, then unassigned if it has any
	// repos or records.
	order := make([]string, 0, len(cfg.Products)+1)
	for p := range cfg.Products {
		order = append(order, p)
	}
	sort.Strings(order)
	if len(unassignedRepos) > 0 || len(recsByProduct["unassigned"]) > 0 {
		order = append(order, "unassigned")
	}

	// repoNamesFor lists a product's repo directory names (sorted, deterministic).
	repoNamesFor := func(p string) []string {
		if p == "unassigned" {
			names := make([]string, 0, len(unassignedRepos))
			for _, r := range unassignedRepos {
				names = append(names, r.Name)
			}
			return names // already sorted: ctx.repos is name-sorted
		}
		names := append([]string(nil), cfg.Products[p]...)
		sort.Strings(names)
		return names
	}

	// repoGH caches per-repo gh work: open PRs, their checks, and the derived
	// CI badge, so reviews and the repo grid share one fetch.
	type repoGHData struct {
		prs    []gh.OpenPR
		checks map[int]gh.Checks
		// gates is what the repo's named gate concluded on each open pull
		// request, one entry per PR that was read — "" for a pull request whose
		// rollup does not carry it. Only collected for a repo that names one.
		gates   []string
		ci      string
		ciTail  string
		ciColor string
	}
	// Which repos have open PRs at all comes from one search rather than one
	// list call per repo; openPRs is empty when the search fails, which reads
	// as "no open PRs" only after gh has actually answered. It decides who is
	// worth asking, and gh.RepoPRs then asks those repos for the detail — the
	// search cannot carry a check rollup, a head branch or a diff size.
	//
	// Merged PRs are a fact about the repository whoever opened them, which is
	// how work done outside the dispatcher still registers.
	openPRs, mergedByRepo := warmProductForge(ctx, discByName, ghUp)

	ghCache := map[string]repoGHData{}
	repoGHFor := func(name string) repoGHData {
		if v, ok := ghCache[name]; ok {
			return v
		}
		v := repoGHData{ci: "—", ciColor: cDim, checks: map[int]gh.Checks{}}
		// The one check this repo calls its verdict, or "" for a repo that
		// names none and keeps the reading of every check at once.
		gate := ""
		if cfg != nil {
			gate = cfg.Gates[name]
		}
		r, ok := discByName[name]
		if ghUp && ok && r.Path != "" && len(openPRs[name]) > 0 {
			// One read per repo brings back every open PR with its rollup and
			// review posture attached. It used to be one request per PR for the
			// checks and another for the review, capped at the newest eight so a
			// busy repo would not cost forty round-trips — a cap that is gone
			// now, because the cost no longer counts pull requests.
			open, asked := gh.RepoPRs(r.Path)
			for num, d := range open {
				v.prs = append(v.prs, d.OpenPR)
				v.checks[num] = d.Checks
				if gate != "" {
					// Read off the rollup this one request already brought
					// back: naming a gate costs no further call.
					v.gates = append(v.gates, d.GateState(gate))
				}
			}
			if !asked {
				// The detail read failed — a heavy rollup query GitHub declined,
				// a repo that has gone unreachable since the search. The search
				// still told us these pull requests are open, and a queue that
				// drops them says the product has nothing waiting, which is a
				// claim. Keep the rows; the checks column goes to "—", which is
				// only the absence it already means.
				v.prs = openPRs[name]
			}
			sort.Slice(v.prs, func(i, j int) bool { return v.prs[i].Number > v.prs[j].Number })
			if gate != "" {
				v.ci, v.ciTail, v.ciColor = prodGateCell(v.gates)
			} else {
				v.ci, v.ciColor = prodCICell(v.checks)
			}
		}
		ghCache[name] = v
		return v
	}

	// Allocate every field non-nil.
	s.products = make([]product, 0, len(order))
	s.productOrder = append([]string(nil), order...)
	s.reposByProduct = map[string][]repoRef{}
	s.productNote = map[string]string{}
	s.productStats = map[string]productStat{}
	s.shipped = map[string][]shippedDay{}
	s.productHistory = map[string][]historyItem{}
	s.productPast = map[string][]historyItem{}
	s.historyOlder = map[string]int{}
	s.productVelocity = map[string][]velTile{}
	s.team = map[string][]teamRow{}
	s.teamVerdict = map[string]string{}
	if ghUp {
		s.reviews = map[string][]reviewItem{}
	}

	for _, p := range order {
		recs := recsByProduct[p]
		names := repoNamesFor(p)

		// ---- counts + velocity series over this product's records ----------
		inflight, needs, review, live := 0, 0, 0, 0
		dispatched7d, closed7d, rejected7d := 0, 0, 0
		var leads []time.Duration
		var waits []time.Duration
		dailyLive := make([]int, 7) // index 6 == today
		type shipEntry struct {
			it shippedItem
			t  time.Time
		}
		shipGroups := map[time.Time][]shipEntry{}
		// Every finished dispatcher in this product, shipped or not — see
		// historyItem for why the ship log cannot stand in for it.
		type histEntry struct {
			it historyItem
			t  time.Time
		}
		var hist []histEntry

		for _, rec := range recs {
			if rec.Status == state.StatusDone || rec.Status == state.StatusExited {
				pr := ""
				if rec.PRNumber > 0 {
					pr = "#" + itoa(rec.PRNumber)
				}
				// When it was last worked, not when its record was last
				// written: UpdatedAt is stamped by every save, including the
				// bookkeeping ones that go on touching a finished record for
				// the rest of its life, so ordering by it puts whatever the
				// last sweep happened to rewrite at the top. See fleetActed.
				acted := fleetActed(rec)
				hist = append(hist, histEntry{
					it: historyItem{
						id:      rec.ID,
						feature: rec.Feature,
						repo:    cqRepoOf(rec),
						pr:      pr,
						at:      prodAge(acted) + " ago",
						ended:   cqEnded(rec),
						session: rec.SessionID,
						prompt:  rec.Prompt,
					},
					t: acted,
				})
			}
			if rec.Status != state.StatusDone && rec.Status != state.StatusExited {
				inflight++
			}
			// What wants the human is what triage says wants them, asked of the
			// same function: blocked, needs input, or stopped on an open PR,
			// and not parked. Counting every open PR instead put a dispatcher
			// still working on its branch, and an exited one whose PR was left
			// open, into WANTS YOU, and a stopped one with an open PR into both
			// counts at once.
			if rec.ParkedAt == nil {
				switch floorState(rec) {
				case "blocked", "needs":
					needs++
					waits = append(waits, now.Sub(prodWaitingSince(rec)))
				case "review":
					review++
					waits = append(waits, now.Sub(prodWaitingSince(rec)))
				}
			}
			if rec.CreatedAt.After(weekAgo) {
				dispatched7d++
			}
			// A dispatcher that handed its work on ended exited, and was not
			// turned down: its work went on in another repo (ADR 0034). Its own
			// pull request being closed unmerged still counts.
			ended := rec.Status == state.StatusExited && len(rec.HandedOffTo) == 0
			if (ended || rec.PRState == "CLOSED") && rec.UpdatedAt.After(weekAgo) {
				rejected7d++
			}

			la, ok := prodLiveAt(rec)
			if !ok || rec.Status != state.StatusDone {
				continue
			}
			if prodSameDay(la, now) {
				live++
			}
			if la.After(weekAgo) {
				closed7d++
				if d := int(prodDay(now).Sub(prodDay(la)) / (24 * time.Hour)); d >= 0 && d < 7 {
					dailyLive[6-d]++
				}
			}
			if d := la.Sub(rec.CreatedAt); d > 0 {
				leads = append(leads, d)
			}
			key := prodDay(la)
			pr := ""
			if rec.PRNumber > 0 {
				pr = "#" + itoa(rec.PRNumber)
			}
			shipGroups[key] = append(shipGroups[key], shipEntry{
				it: shippedItem{
					id:       rec.ID,
					feature:  rec.Feature,
					repo:     cqRepoOf(rec),
					pr:       pr,
					at:       prodAge(la) + " ago",
					session:  rec.SessionID,
					closedBy: rec.StatusReason,
					prompt:   rec.Prompt,
				},
				t: la,
			})
		}

		// ---- product roll-up row -------------------------------------------
		leadStr := "—"
		var leadDur time.Duration
		if med, ok := prodMedian(leads); ok {
			leadStr, leadDur = prodDur(med), med
		}
		// What the repositories themselves say, independent of any dispatch.
		commits7d, merged7d, deploys7d := 0, 0, 0
		for _, name := range names {
			r, ok := discByName[name]
			if !ok {
				continue
			}
			if n, ok := stqCommitsSince(r.Path, 7); ok {
				commits7d += n
			}
			merged7d += len(mergedByRepo[name])
			if ghUp {
				override := ""
				if cfg != nil {
					override = cfg.DeployWorkflows[name]
				}
				deploys7d += gh.DeployStatus(r.Path, override).Successes
			}
		}

		s.products = append(s.products, product{
			name:      p,
			commits7d: commits7d,
			merged7d:  merged7d,
			deploys7d: deploys7d,
			repos:     prodRepoCount(len(names)),
			forge:     prodForge(names, discByName, ctx),
			inflight:  inflight,
			needs:     needs,
			review:    review,
			live:      live,
			spark:     prodSpark(dailyLive),
			lead:      leadStr,
			leadDur:   leadDur,
		})

		// ---- note + stats --------------------------------------------------
		note := prodNote(inflight, needs, review, live)
		s.productNote[p] = note
		s.productStats[p] = productStat{
			dispatched7d: dispatched7d,
			closed7d:     closed7d,
			rejected7d:   rejected7d,
			note:         note,
		}

		// ---- repo grid -----------------------------------------------------
		grid := make([]repoRef, 0, len(names))
		for _, name := range names {
			forge, last, path := "gh", "—", ""
			socket, env := "", ""
			pinned := false
			var wts []repoWorktree
			if r, ok := discByName[name]; ok {
				forge, path, pinned = ctx.forge(r.Path), r.Path, r.Pinned
				socket, env = r.Socket, r.Env
				if d, ok := stqDaysSinceCommit(r.Path); ok {
					last = itoa(d) + "d"
				}
				for _, w := range r.Worktrees {
					wts = append(wts, repoWorktree{path: w.Path, branch: w.Branch})
				}
			}
			g := repoGHFor(name)
			grid = append(grid, repoRef{
				name:      name,
				forge:     forge,
				out:       openByRepo[name],
				ci:        g.ci,
				ciTail:    g.ciTail,
				ciColor:   g.ciColor,
				last:      last,
				path:      path,
				pinned:    pinned,
				worktrees: wts,
				socket:    socket,
				env:       env,
			})
		}
		s.reposByProduct[p] = grid

		// ---- reviews (gh open PRs across the product's repos) --------------
		if ghUp {
			items := []reviewItem{}
			for _, name := range names {
				g := repoGHFor(name)
				for _, pr := range g.prs {
					mine := strings.HasPrefix(pr.HeadRefName, "feature/") &&
						(recBranch[pr.HeadRefName] || recPR[name+"#"+itoa(pr.Number)])
					items = append(items, reviewItem{
						pr:      "#" + itoa(pr.Number),
						title:   pr.Title,
						repo:    name,
						author:  pr.Author,
						waiting: prodWaiting(pr.ReviewDecision, mine),
						age:     prodAge(pr.CreatedAt),
						checks:  prodChecks(g.checks[pr.Number]),
						size:    prodSize(pr.Additions, pr.Deletions),
						mine:    mine,
					})
				}
			}
			s.reviews[p] = items
		}

		// ---- shipped history -----------------------------------------------
		var days []time.Time
		for k := range shipGroups {
			days = append(days, k)
		}
		sort.Slice(days, func(i, j int) bool { return days[i].After(days[j]) })
		shippedDays := []shippedDay{}
		for _, k := range days {
			entries := shipGroups[k]
			sort.Slice(entries, func(i, j int) bool { return entries[i].t.After(entries[j].t) })
			items := make([]shippedItem, 0, len(entries))
			for _, e := range entries {
				items = append(items, e.it)
			}
			shippedDays = append(shippedDays, shippedDay{day: prodDayLabel(k, now), items: items})
		}
		s.shipped[p] = shippedDays

		// ---- history (every finished session, newest first) -----------------
		sort.Slice(hist, func(i, j int) bool {
			if !hist[i].t.Equal(hist[j].t) {
				return hist[i].t.After(hist[j].t)
			}
			return hist[i].it.id < hist[j].it.id
		})
		// Bounded, because the panel is a fixed-height column and this list is as
		// long as the product's whole past — a portfolio a year old would rebuild
		// hundreds of rows on every frame to show a dozen. What is dropped is
		// counted, so the tab can say so instead of stopping without comment.
		// The whole of it is kept beside the tab's share for the finder (`/` on
		// the tab, find.go), which draws five hits however long the past is and
		// is for exactly the dispatcher the tab has cut.
		all := make([]historyItem, 0, len(hist))
		for _, h := range hist {
			all = append(all, h.it)
		}
		items := all[:mini(len(all), historyMax)]
		s.productHistory[p] = items
		s.productPast[p] = all
		s.historyOlder[p] = len(hist) - len(items)

		// ---- velocity tiles ------------------------------------------------
		deploys7 := 0
		for _, n := range dailyLive {
			deploys7 += n
		}
		perDay := float64(deploys7) / 7
		leadTile := velTile{k: "lead time", v: "—", band: "medium"}
		if med, ok := prodMedian(leads); ok {
			leadTile.v, leadTile.band = prodDur(med), prodLeadBand(med)
		}
		waitTile := velTile{k: "waiting on you", v: "—", band: "medium"}
		if med, ok := prodMedian(waits); ok {
			waitTile.v, waitTile.band = prodDur(med), prodWaitBand(med)
		}
		s.productVelocity[p] = []velTile{
			{k: "deploys/day", v: fmt.Sprintf("%.1f", perDay), band: prodDeployBand(perDay), spark: prodSpark(dailyLive)},
			leadTile,
			waitTile,
		}

		// ---- team (honest empty state) -------------------------------------
		s.team[p] = []teamRow{}
		s.teamVerdict[p] = ""
	}
}

// warmProductForge asks the forge everything collectProducts will ask, at once,
// and returns the two searches it needs by value; the per-repo answers land in
// gh's cache, where collectProducts' loops find them.
//
// The stage was 19 seconds on the opening screen of a 27-repo portfolio, and
// measured it was nearly all waiting on gh one call at a time: a deploy lookup
// per repo (14.5s — 1–2s each for the five with a deploy workflow, 0.4s each
// for the 22 asking only to learn they have none), then the open and merged
// searches (2.0s and 1.6s), then each repo with open PRs. None of them depends
// on another except the PR detail, which waits only for the search that says
// which repos have any. So they go together, bounded by forEach, and the stage
// costs its slowest call rather than the sum of them. The requests are the same
// requests: nothing here asks GitHub anything the serial version did not.
func warmProductForge(ctx *collectCtx, discByName map[string]repos.Repo, ghUp bool) (map[string][]gh.OpenPR, map[string][]gh.OpenPR) {
	var openPRs, merged map[string][]gh.OpenPR
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		openPRs, _ = gh.OpenPRs()
		if !ghUp {
			return
		}
		var withOpen []repos.Repo
		for name, prs := range openPRs {
			if r, ok := discByName[name]; ok && r.Path != "" && len(prs) > 0 {
				withOpen = append(withOpen, r)
			}
		}
		forEach(withOpen, func(_ int, r repos.Repo) { gh.RepoPRs(r.Path) })
	}()
	go func() {
		defer wg.Done()
		merged, _ = gh.MergedPRs(7)
	}()
	if ghUp {
		// One per name, as the per-product loop reads them (discByName), with
		// the same override, so every key warmed here is a key read there.
		all := make([]repos.Repo, 0, len(discByName))
		for _, r := range discByName {
			all = append(all, r)
		}
		forEach(all, func(_ int, r repos.Repo) {
			override := ""
			if ctx.cfg != nil {
				override = ctx.cfg.DeployWorkflows[r.Name]
			}
			gh.DeployStatus(r.Path, override)
		})
	}
	wg.Wait()
	return openPRs, merged
}

// ---- helpers (prod-prefixed to avoid collisions) ---------------------------

// prodWaitingSince is when a waiting record started waiting: the stop that
// began it, else its last save. UpdatedAt alone read "waiting on you 0m" for a
// session that had been waiting an hour, because the bookkeeping writes that
// go on touching a record restamp it on every poll.
func prodWaitingSince(rec *state.Dispatch) time.Time {
	if rec.WaitingSince != nil {
		return *rec.WaitingSince
	}
	return rec.UpdatedAt
}

// prodLiveAt returns when a record went live: its deploy time, else the PR
// merge time.
func prodLiveAt(rec *state.Dispatch) (time.Time, bool) {
	if rec.DeployedAt != nil {
		return *rec.DeployedAt, true
	}
	if rec.PRMergedAt != nil {
		return *rec.PRMergedAt, true
	}
	return time.Time{}, false
}

// prodDay truncates t to local midnight.
//
// The conversion to local is load-bearing, not tidiness. Timestamps arrive here
// in two zones — the forge's merge and deploy times are UTC (gh hands them over
// that way), the clock's are local — and Date() reads whichever zone the value
// carries. A UTC midnight and a local midnight are different INSTANTS
// everywhere but Greenwich, so every comparison built on this was between two
// days that could never be equal:
//
//   - prodSameDay(liveAt, now) decides "live today" in the portfolio table.
//     liveAt is always UTC, now is always local, so off UTC the column read 0
//     however much had shipped — 0 for all fourteen products on the portfolio
//     this was found on, against a real 9 and 1.
//   - the same subtraction indexes the 7d sparkline, sliding every bar by the
//     offset and dropping the oldest day off the end of the window.
//   - prodDayLabel groups the shipped tab, so one afternoon's features could
//     land under both "today" and their own date.
//
// A day is the human's day. Normalising here fixes all three at their source.
func prodDay(t time.Time) time.Time {
	t = t.Local()
	y, m, d := t.Date()
	return time.Date(y, m, d, 0, 0, 0, 0, t.Location())
}

func prodSameDay(a, b time.Time) bool { return prodDay(a).Equal(prodDay(b)) }

// prodDayLabel names a ship day: "today", "yesterday", else "mon 3 aug".
func prodDayLabel(day, now time.Time) string {
	switch {
	case prodDay(day).Equal(prodDay(now)):
		return "today"
	case prodDay(day).Equal(prodDay(now).AddDate(0, 0, -1)):
		return "yesterday"
	default:
		return strings.ToLower(day.Format("Mon 2 Jan"))
	}
}

// prodAge renders a short age like "4m", "2h", "3d".
func prodAge(t time.Time) string {
	d := time.Since(t)
	if d < 0 {
		d = 0
	}
	switch {
	case d < time.Hour:
		return itoa(int(d/time.Minute)) + "m"
	case d < 24*time.Hour:
		return itoa(int(d/time.Hour)) + "h"
	default:
		return itoa(int(d/(24*time.Hour))) + "d"
	}
}

// prodDur renders a duration like "48m", "4h 10m", "2d 3h".
func prodDur(d time.Duration) string {
	if d < time.Minute {
		return "0m"
	}
	days := d / (24 * time.Hour)
	hours := (d % (24 * time.Hour)) / time.Hour
	mins := (d % time.Hour) / time.Minute
	switch {
	case days > 0:
		return fmt.Sprintf("%dd %dh", days, hours)
	case hours > 0:
		return fmt.Sprintf("%dh %dm", hours, mins)
	default:
		return fmt.Sprintf("%dm", mins)
	}
}

// prodMedian returns the median of a duration set.
func prodMedian(ds []time.Duration) (time.Duration, bool) {
	if len(ds) == 0 {
		return 0, false
	}
	s := append([]time.Duration(nil), ds...)
	sort.Slice(s, func(i, j int) bool { return s[i] < s[j] })
	return s[len(s)/2], true
}

var prodBars = []rune("▁▂▃▄▅▆▇█")

// prodSpark renders a small bar sparkline from a count series.
func prodSpark(counts []int) string {
	if len(counts) == 0 {
		return ""
	}
	max := 0
	for _, c := range counts {
		if c > max {
			max = c
		}
	}
	var b strings.Builder
	for _, c := range counts {
		idx := 0
		if max > 0 {
			idx = c * (len(prodBars) - 1) / max
		}
		b.WriteRune(prodBars[idx])
	}
	return b.String()
}

// prodRepoCount renders "1 repo" / "N repos".
func prodRepoCount(n int) string {
	if n == 1 {
		return "1 repo"
	}
	return itoa(n) + " repos"
}

// prodForge is the majority forge of a product's discovered repos, rendered as
// "github"/"ado", or "—" when none are discovered.
func prodForge(names []string, disc map[string]repos.Repo, ctx *collectCtx) string {
	nGH, nADO := 0, 0
	for _, name := range names {
		r, ok := disc[name]
		if !ok || r.Path == "" {
			continue
		}
		if ctx.forge(r.Path) == "ado" {
			nADO++
		} else {
			nGH++
		}
	}
	if nGH == 0 && nADO == 0 {
		return "—"
	}
	if nADO > nGH {
		return "ado"
	}
	return "github"
}

// prodNote is a short derived sentence, or "".
func prodNote(inflight, needs, review, live int) string {
	var parts []string
	if inflight > 0 {
		parts = append(parts, itoa(inflight)+" in flight")
	}
	if needs > 0 {
		parts = append(parts, itoa(needs)+" want you")
	}
	if review > 0 {
		parts = append(parts, itoa(review)+" in review")
	}
	if live > 0 {
		parts = append(parts, itoa(live)+" live today")
	}
	return strings.Join(parts, " · ")
}

// prodWaiting names who a PR is waiting on.
func prodWaiting(decision string, mine bool) string {
	switch decision {
	case "APPROVED":
		return "approved"
	case "CHANGES_REQUESTED":
		return "changes"
	case "REVIEW_REQUIRED":
		if mine {
			return "you"
		}
		return "review"
	default:
		if mine {
			return "you"
		}
		return ""
	}
}

// prodCICell is a repo row's CI cell for a repo that names no gate: over every
// open pull request, anything red anywhere makes the repo red, else anything
// running makes it deploying, else anything green makes it green. "—" when
// there is nothing to go on, which means "we could not see".
//
// It is the reading the cell has always had and the default for every repo, so
// it is a function of its own rather than a branch: a repo that opts into a
// gate must not be able to change what a repo that did not says.
func prodCICell(checks map[int]gh.Checks) (text, color string) {
	anyFail, anyRun, anyPass := false, false, false
	for _, c := range checks {
		switch {
		case c.Failing > 0:
			anyFail = true
		case c.Running > 0:
			anyRun = true
		case c.Passed > 0:
			anyPass = true
		}
	}
	switch {
	case anyFail:
		return "✗ failing", cRed
	case anyRun:
		return "● deploying", cBlue
	case anyPass:
		return "✓ green", cGreen
	}
	return "—", cDim
}

// prodGateCell is a repo row's CI cell for a repo that names a gate: what this
// repository wants from the human, not whether anything in it is red.
//
// states is the gate's conclusion on each open pull request that was read. The
// counts are of the gate alone — the lanes under it are noise once an
// aggregator exists (a lane the active profile turned off is skipped by design,
// and a lane that failed is already in the aggregator's own verdict), and
// counting them is what made a repo with a trunk green and a pull request ready
// to merge read "✗ failing".
//
// A pull request whose rollup carries no gate result is counted in NOTHING and
// shown nowhere: the umbrella skips its aggregator on a targeted or dispatch
// run, and no verdict is not a verdict. So a repo whose open pull requests all
// predate the gate reads "—", the same absence the rest of the cockpit means by
// it, rather than inventing a green it has no evidence for.
//
// The lead figure is what is ready, in amber, because that is the one state
// here that is a claim about the HUMAN — a gate that has gone green on an open
// pull request is asking to be merged. Red follows it dim, since a red gate is
// the dispatcher's business and not a thing to be done. With nothing ready, red
// leads on its own and takes the red role: leading with a "0 ready" would be
// amber claiming a human is wanted for nothing.
func prodGateCell(states []string) (text, tail, color string) {
	ready, red := 0, 0
	for _, s := range states {
		switch s {
		case "SUCCESS":
			ready++
		case "FAILURE":
			red++
		}
	}
	switch {
	case ready > 0 && red > 0:
		return itoa(ready) + " ready", " · " + itoa(red) + " red", cAmber
	case ready > 0:
		return itoa(ready) + " ready", "", cAmber
	case red > 0:
		return itoa(red) + " red", "", cRed
	}
	return "—", "", cDim
}

// prodChecks renders a CI checks summary like "✓ 4/4", "● 2/5", "✗ 1/4".
func prodChecks(c gh.Checks) string {
	if c.Total == 0 {
		return "—"
	}
	switch {
	case c.Failing > 0:
		return fmt.Sprintf("✗ %d/%d", c.Failing, c.Total)
	case c.Running > 0:
		return fmt.Sprintf("● %d/%d", c.Passed, c.Total)
	default:
		return fmt.Sprintf("✓ %d/%d", c.Passed, c.Total)
	}
}

// prodSize renders a diff size like "+268 −41" (unicode minus).
func prodSize(add, del int) string {
	return fmt.Sprintf("+%d −%d", add, del)
}

func prodDeployBand(v float64) string {
	switch {
	case v >= 3:
		return "elite"
	case v >= 1:
		return "high"
	case v >= 0.3:
		return "medium"
	default:
		return "low"
	}
}

func prodLeadBand(d time.Duration) string {
	switch {
	case d < 2*time.Hour:
		return "elite"
	case d < 8*time.Hour:
		return "high"
	case d < 24*time.Hour:
		return "medium"
	default:
		return "low"
	}
}

func prodWaitBand(d time.Duration) string {
	switch {
	case d < time.Hour:
		return "elite"
	case d < 4*time.Hour:
		return "high"
	case d < 12*time.Hour:
		return "medium"
	default:
		return "low"
	}
}
