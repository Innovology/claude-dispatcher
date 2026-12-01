package cockpit

// seed.go holds the shared view-model types and the cross-lens seed data. Data
// used by a single lens lives in that lens's seed_*.go file; anything two or
// more lenses read lives here so there is exactly one owner.
//
// The data is the design's own representative content. Field names track the
// mock so the mapping stays legible.

import "time"

// ---- shared view-model types ------------------------------------------------

// agent is the main session plus any subagents it spawned.
// state is one of: now | ok | bad | idle (see agentStyle in seed_floor.go).
type agent struct {
	branch, name, model, doing, state, meta string
}

type prRef struct {
	id, title, meta, color, forge string
}

type runRef struct {
	name, state, color, age string
}

// chainStep is one node in the commits→pr→checks→merge→deploy chain.
// state: ok | now | bad | idle (see chainStyle in seed_floor.go).
type chainStep struct {
	label, meta, state string
}

type action struct{ key, label string }

type askBlock struct {
	kicker, headline, evidence string
	actions                    []action
}

// dispatch is one in-flight unit of work on the floor. Mirrors the mock's d().
type dispatch struct {
	feature, repo, product, forge, state, age, branch string
	why, signal                                       string
	urgent                                            bool
	plus, minus, files, commits                       int
	prompt                                            string
	agents                                            []agent
	prs                                               []prRef
	runs                                              []runRef
	chain                                             []chainStep
	ask                                               *askBlock
}

type product struct {
	name, repos, forge      string
	inflight, needs, review int
	live                    int
	spark, lead             string
	// leadDur is what lead formats. The velocity lens ranks products by lead
	// time, and ranking on the formatted string silently puts "48m" above
	// "2d 4h"; the duration is the sortable truth, the string is for the eye.
	leadDur time.Duration
	// commits7d and merged7d are what the repositories say, not what the
	// dispatcher started: commits on each repo's branch and pull requests merged
	// in the last week, whoever did them. A product the human works in directly
	// has no dispatch records and would otherwise read as idle.
	commits7d int
	merged7d  int
	// deploys7d counts successful runs of each repo's deploy workflow — the
	// deployments that actually happened.
	deploys7d int
}

type repoRef struct {
	name, forge string
	out         int
	ci, ciColor string
	// ciTail is the quieter half of the verdict cell — " · 2 red" under a
	// gate's ready count. It is a second field rather than more of ci because a
	// seg carries one colour, and the whole point of the clause is that it
	// reads a shade below the figure it follows. Empty for every cell that is
	// one colour, which is all of them until a repo names a gate.
	ciTail string
	// last is how long since the repo's last commit ("3d", "—" when git could
	// not say). The assignment editor shows it so a repo nobody has touched in
	// months is obvious while you are deciding where it belongs.
	last string
	// path is the checkout the row acts in, and worktrees is every checkout git
	// knows of. One row is one repository however many checkouts it has, so the
	// row alone can no longer say which folders it stands for — `p` in the
	// assignment editor unfolds these.
	path      string
	pinned    bool
	worktrees []repoWorktree
	// socket is the tmux server this repo's sessions live on, and env is what
	// they are launched under so they see this repo's own binaries. Both are
	// resolved answers, not config: socket defaults to the repo's name and env
	// is read off the checkout, so the editor shows what a dispatch would
	// actually do rather than what somebody wrote down.
	socket string
	env    string
}

// repoWorktree is one checkout of a repo, as the assignment editor shows it.
type repoWorktree struct {
	path, branch string
}

type staleRepo struct {
	repo, product string
	days          int
	note          string
}

type workingItem struct {
	feature, repo, product, age string
}

type productStat struct {
	dispatched7d, closed7d, rejected7d, budget int
	pace                                       float64
	note                                       string
}

type command struct{ name, hint string }

// ticket is a backlog item. Owned (as data) by the backlog lens via
// backlogTickets, but the type lives here because the floor lens also renders
// tickets under a selected group header.
type ticket struct {
	id, src, title, product, repo, pri, labels, taken, body, prompt string
	// filed is when the ticket was opened and touched when anything last
	// happened on it, zero where the source does not say. The backlog sorts by
	// either: how long a ticket has waited, and how long nobody has looked.
	filed, touched time.Time
	// tags are its labels alone. labels is the line the detail pane prints,
	// which for Linear and Azure leads with the state — a state is not a label,
	// and sorting by one would sort Linear by "In Progress".
	tags []string
}

// diffFile and hunkLine are the shared shape for the diff and review overlays.
type diffFile struct {
	path        string
	plus, minus int
}

type hunkLine struct{ sign, text string }

// ---- cross-lens seed data ---------------------------------------------------

// productByName returns the product record, or a zero value if not found.
func productByName(name string) product {
	for _, p := range products {
		if p.name == name {
			return p
		}
	}
	return product{name: name}
}

// commands is the : palette. Hints describe what a command does — they never
// quote a count, because a static count is a claim about the user's portfolio
// that nothing keeps true.
var commands = []command{
	{name: "backlog", hint: "open tickets · github, linear, azure boards"},
	{name: "usage", hint: "subscription budget by window, model and product"},
	{name: "velocity", hint: "dora + what actually shipped, tracked over time"},
	{name: "decisions", hint: "every decision written down in your repos, wherever it is"},
	{name: "dispatch", hint: "repo → feature → prompt, or paste a batch"},
	{name: "new dispatch", hint: "open the repo → feature → prompt form"},
	{name: "product", hint: "open the product under the cursor"},
	{name: "upgrade", hint: "install the published build and come straight back"},
	{name: "steward", hint: "look inside the steward's session · t on triage switches it on/off"},
	{name: "stop steward", hint: "switch the steward off"},
	{name: "reply", hint: "answer the selected dispatcher without attaching"},
	{name: "attach", hint: "tmux attach at full fidelity · ctrl+\\ to come back"},
	{name: "find", hint: "find a session by name and open it, from any lens"},
	{name: "merge", hint: "gh pr merge --squash --auto on the selected feature"},
	{name: "pipelines", hint: "runs across github actions + azure pipelines"},
	{name: "ship", hint: "mark shipped manually — done means live"},
	{name: "kill", hint: "end the tmux session and mark exited"},
	{name: "tidy", hint: "remove the worktrees and node_modules finished dispatchers left on disk"},
	{name: "roots", hint: "edit the directories scanned for repos"},
	{name: "settings", hint: "scan roots · Linear key · Azure board · theme · branch prefix"},
	{name: "config", hint: "open config.toml in your editor — everything settings does not show"},
}

// ---- small shared metadata --------------------------------------------------

var sourceMeta = map[string]struct{ label, color string }{
	"lin": {"linear", cViolet},
	"gh":  {"github", cMid},
	"ado": {"boards", cBoards},
}
