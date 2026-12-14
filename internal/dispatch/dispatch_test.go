//go:build !windows

package dispatch

import (
	"claude-dispatcher/internal/supervisor"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"claude-dispatcher/internal/repos"
	"claude-dispatcher/internal/state"
)

func initRepo(t *testing.T) string {
	t.Helper()
	repo := t.TempDir()
	git := func(args ...string) {
		t.Helper()
		full := append([]string{"-C", repo, "-c", "user.email=t@t", "-c", "user.name=t"}, args...)
		if out, err := exec.Command("git", full...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %s", args, out)
		}
	}
	git("init", "-b", "main")
	git("commit", "--allow-empty", "-m", "base")
	return repo
}

func worktreeBranch(t *testing.T, path string) string {
	t.Helper()
	out, err := exec.Command("git", "-C", path, "rev-parse", "--abbrev-ref", "HEAD").Output()
	if err != nil {
		t.Fatalf("rev-parse in %s: %v", path, err)
	}
	return strings.TrimSpace(string(out))
}

// ourWorktreePath is a checkout path where a dispatch cuts one: under the
// state dir's own worktrees folder, which is the proof a reuse needs.
func ourWorktreePath(t *testing.T, name string) string {
	t.Helper()
	t.Setenv("CLAUDE_DISPATCHER_STATE", t.TempDir())
	return filepath.Join(state.WorktreesDir(), "repo", name)
}

// Beside the human's own checkouts, a folder on the dispatch's branch is not
// proof the folder is ours: theirs are named the way ours are. It is reused
// only when a record of ours cut it, because x and tidy remove what a record
// owns — and with it every file git ignores.
func TestEnsureWorktreeLeavesTheHumansOwnCheckoutAlone(t *testing.T) {
	t.Setenv("CLAUDE_DISPATCHER_STATE", t.TempDir())
	repo := initRepo(t)
	theirs := filepath.Join(t.TempDir(), "app-login")
	gitIn(t, repo, "worktree", "add", "-b", "login", theirs)

	if _, err := ensureWorktree(repo, theirs, "login", DefaultRoot); err == nil || !strings.Contains(err.Error(), "your own") {
		t.Fatalf("the human's own checkout was taken: err = %v", err)
	}
	// An adopted record names the folder too, but it is the human's.
	at := time.Now()
	if err := state.Save(&state.Dispatch{ID: "adopted1", Feature: "login", WorktreePath: theirs, AdoptedAt: &at}); err != nil {
		t.Fatal(err)
	}
	if _, err := ensureWorktree(repo, theirs, "login", DefaultRoot); err == nil {
		t.Fatal("an adopted record's folder was taken as one we cut")
	}
	// One a record of ours cut there is a re-dispatch, and reused.
	if err := state.Save(&state.Dispatch{ID: "ours1", Feature: "login", WorktreePath: theirs}); err != nil {
		t.Fatal(err)
	}
	if _, err := ensureWorktree(repo, theirs, "login", DefaultRoot); err != nil {
		t.Fatalf("a checkout our own record cut was refused: %v", err)
	}
}

// Two clones that share a name share a worktrees folder, so one's checkout
// can sit where the other's dispatch would cut. It is not reused for it.
func TestEnsureWorktreeLeavesAnotherReposCheckoutAlone(t *testing.T) {
	first, second := initRepo(t), initRepo(t)
	wt := ourWorktreePath(t, "x")
	if _, err := ensureWorktree(first, wt, "feature/x", DefaultRoot); err != nil {
		t.Fatal(err)
	}
	if _, err := ensureWorktree(second, wt, "feature/x", DefaultRoot); err == nil || !strings.Contains(err.Error(), "another repository") {
		t.Fatalf("another repo's checkout was reused: err = %v", err)
	}
	if _, err := ensureWorktree(first, wt, "feature/x", DefaultRoot); err != nil {
		t.Errorf("its own repo's re-dispatch was refused: %v", err)
	}
}

func TestEnsureWorktree(t *testing.T) {
	repo := initRepo(t)
	wt := ourWorktreePath(t, "feat")

	if _, err := ensureWorktree(repo, wt, "feature/feat", DefaultRoot); err != nil {
		t.Fatal(err)
	}
	if got := worktreeBranch(t, wt); got != "feature/feat" {
		t.Fatalf("worktree on %q, want feature/feat", got)
	}
	// The repo's own checkout must be untouched.
	if got := worktreeBranch(t, repo); got != "main" {
		t.Fatalf("repo checkout moved to %q", got)
	}
	// Re-dispatch of the same feature reuses the worktree.
	if _, err := ensureWorktree(repo, wt, "feature/feat", DefaultRoot); err != nil {
		t.Fatalf("reuse failed: %v", err)
	}
	// A path occupied by a different branch's worktree is refused.
	if _, err := ensureWorktree(repo, wt, "feature/second", DefaultRoot); err == nil {
		t.Fatal("expected error for occupied path")
	}
	// An existing branch is checked out rather than recreated.
	wt2 := filepath.Join(t.TempDir(), "feat-again")
	if out, err := exec.Command("git", "-C", repo, "worktree", "remove", wt).CombinedOutput(); err != nil {
		t.Fatalf("worktree remove: %s", out)
	}
	if _, err := ensureWorktree(repo, wt2, "feature/feat", DefaultRoot); err != nil {
		t.Fatalf("existing branch: %v", err)
	}
	if got := worktreeBranch(t, wt2); got != "feature/feat" {
		t.Fatalf("worktree on %q, want feature/feat", got)
	}
}

// A dispatch must start from the repo's default branch, never from whatever
// the human happens to have checked out — otherwise it inherits an unrelated
// unmerged feature and carries it into its own PR.
func TestEnsureWorktreeBranchesFromDefaultNotHEAD(t *testing.T) {
	repo := initRepo(t)
	git := func(args ...string) {
		t.Helper()
		full := append([]string{"-C", repo, "-c", "user.email=t@t", "-c", "user.name=t"}, args...)
		if out, err := exec.Command("git", full...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %s", args, out)
		}
	}
	// The human is mid-feature in the repo's own checkout.
	git("checkout", "-b", "feature/human-wip")
	git("commit", "--allow-empty", "-m", "human WIP")

	wt := filepath.Join(t.TempDir(), "feat")
	if _, err := ensureWorktree(repo, wt, "feature/feat", DefaultRoot); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command("git", "-C", wt, "log", "--format=%s", "main..HEAD").Output()
	if err != nil {
		t.Fatalf("log in worktree: %v", err)
	}
	if got := strings.TrimSpace(string(out)); got != "" {
		t.Errorf("dispatch branch carries commits not on main: %q", got)
	}
	// The human's checkout is left exactly where they had it.
	if got := worktreeBranch(t, repo); got != "feature/human-wip" {
		t.Errorf("repo checkout moved to %q", got)
	}
}

// baseRef prefers the remote's view of the default branch, so a local main
// that has fallen behind origin is not used as the base.
func TestBaseRefPrefersRemoteDefault(t *testing.T) {
	repo := initRepo(t)
	// No remote at all: fall back to the local default branch.
	got, err := baseRef(repo, DefaultRoot)
	if err != nil || got != "refs/heads/main" {
		t.Errorf("baseRef with no remote = %q, %v; want refs/heads/main", got, err)
	}
	// With a remote-tracking ref present, prefer it over the local branch.
	if out, err := exec.Command("git", "-C", repo, "update-ref",
		"refs/remotes/origin/main", "refs/heads/main").CombinedOutput(); err != nil {
		t.Fatalf("update-ref: %s", out)
	}
	got, err = baseRef(repo, DefaultRoot)
	if err != nil || got != "refs/remotes/origin/main" {
		t.Errorf("baseRef = %q, %v; want refs/remotes/origin/main", got, err)
	}
}

// A new feature branch must not inherit the base as its upstream: with a
// remote-tracking base, push.default=simple would refuse to push it.
func TestEnsureWorktreeLeavesBranchUntracked(t *testing.T) {
	repo := initRepo(t)
	if out, err := exec.Command("git", "-C", repo, "update-ref",
		"refs/remotes/origin/main", "refs/heads/main").CombinedOutput(); err != nil {
		t.Fatalf("update-ref: %s", out)
	}
	wt := filepath.Join(t.TempDir(), "feat")
	if _, err := ensureWorktree(repo, wt, "feature/feat", DefaultRoot); err != nil {
		t.Fatal(err)
	}
	err := exec.Command("git", "-C", repo, "rev-parse", "--verify", "--quiet",
		"feature/feat@{upstream}").Run()
	if err == nil {
		t.Error("feature branch inherited an upstream from its base")
	}
}

func TestCleanupWorktree(t *testing.T) {
	repo := initRepo(t)
	wt := filepath.Join(t.TempDir(), "feat")
	if _, err := ensureWorktree(repo, wt, "feature/feat", DefaultRoot); err != nil {
		t.Fatal(err)
	}
	// Dirty worktree is kept — killing a dispatcher must not discard work.
	if err := os.WriteFile(filepath.Join(wt, "wip.txt"), []byte("wip"), 0o644); err != nil {
		t.Fatal(err)
	}
	if CleanupWorktree(repo, wt, "") {
		t.Fatal("dirty worktree must not be removed")
	}
	if _, err := os.Stat(wt); err != nil {
		t.Fatal("dirty worktree directory vanished")
	}
	// Clean worktree is removed.
	if err := os.Remove(filepath.Join(wt, "wip.txt")); err != nil {
		t.Fatal(err)
	}
	if !CleanupWorktree(repo, wt, "") {
		t.Fatal("clean worktree should be removed")
	}
	if _, err := os.Stat(wt); !os.IsNotExist(err) {
		t.Fatal("worktree directory still present")
	}
	// "Gone" is the contract, so a second call and a dispatch that never had
	// a worktree both report gone rather than a spurious "kept".
	if !CleanupWorktree(repo, wt, "") {
		t.Error("an already-removed worktree should report gone")
	}
	if !CleanupWorktree(repo, "", "") {
		t.Error("a dispatch with no worktree should report gone")
	}
}

// A clean worktree is not a worktree with nothing in it. Commits made on a
// detached HEAD are held by that HEAD alone, and `git worktree remove` takes
// the HEAD with the folder, so the kill key's cleanup would have dropped them
// where nothing — no branch, no reflog — could bring them back. The disk
// reclaim already keeps such a worktree (unreachableHead); the kill now asks
// the same question.
func TestCleanupWorktreeKeepsCommitsOnlyItsDetachedHeadHolds(t *testing.T) {
	repo := initRepo(t)
	wt := filepath.Join(t.TempDir(), "look")
	gitIn(t, repo, "worktree", "add", "--detach", wt, "main")
	gitIn(t, wt, "commit", "--allow-empty", "-m", "found it")

	if CleanupWorktree(repo, wt, "") {
		t.Fatal("removed a worktree whose detached HEAD is the only thing holding a commit")
	}
	if _, err := os.Stat(wt); err != nil {
		t.Fatal("the worktree went anyway")
	}

	// Once a branch holds the commit the HEAD is no longer its only copy, and
	// the clean worktree goes as any other does.
	gitIn(t, repo, "branch", "keep", gitIn(t, wt, "rev-parse", "HEAD"))
	if !CleanupWorktree(repo, wt, "") {
		t.Error("a clean detached worktree whose commits a branch holds should be removed")
	}

	// And a detached worktree that never committed is the common case: its
	// HEAD is a commit main already has.
	fresh := filepath.Join(t.TempDir(), "fresh")
	gitIn(t, repo, "worktree", "add", "--detach", fresh, "main")
	if !CleanupWorktree(repo, fresh, "") {
		t.Error("a clean detached worktree at a commit main holds should be removed")
	}
}

// Two live dispatches of one feature would share worktrees/<repo>/<slug> —
// two claude sessions in a single checkout, the collision worktrees exist to
// prevent — so the second is refused while the first is still running.
func TestLaunchRefusesDuplicateOfLiveFeature(t *testing.T) {
	t.Setenv("CLAUDE_DISPATCHER_STATE", t.TempDir())
	repo := initRepo(t)

	rec := &state.Dispatch{
		ID: state.NewID(), Feature: "Payment Retry", Slug: "payment-retry",
		RepoPath: repo, RepoName: "acme", Branch: "feature/payment-retry",
		TmuxSession: "disp-payment-retry", Status: state.StatusWorking,
	}
	if err := state.Save(rec); err != nil {
		t.Fatal(err)
	}

	alive := map[string]bool{"disp-payment-retry": true}
	// Both seams, because "live" is two facts now — the session exists, and
	// something is still running in it. Leaving sessionIdle real also let the
	// developer's own tmux server answer for a session this test invented.
	busy := true
	prevAlive, prevIdle, prevNew, prevUniq := sessionAlive, sessionIdle, newSession, uniqueName
	sessionAlive = func(s supervisor.Session) bool { return alive[s.Name] }
	sessionIdle = func(supervisor.Session) (bool, bool) { return !busy, true }
	// Launch really does start a session, so the supervisor is stubbed too —
	// without it a passing assertion below left disp-payment-retry-2 and -3 on
	// the machine running the suite.
	newSession = func(supervisor.Session, string, string, string) error { return nil }
	uniqueName = func(s supervisor.Session) string { return s.Name }
	defer func() {
		sessionAlive, sessionIdle, newSession, uniqueName = prevAlive, prevIdle, prevNew, prevUniq
	}()

	_, err := Launch(repos.Repo{Name: "acme", Path: repo}, "payment retry", "go", ModeAuto, DefaultModel, DefaultRoot, false, ownAccount)
	if err == nil {
		t.Fatal("expected a duplicate of a live feature to be refused")
	}
	if !strings.Contains(err.Error(), "already live") {
		t.Errorf("unhelpful error: %v", err)
	}

	// Once the session has ended, the feature can be dispatched again — that
	// path deliberately reuses the worktree left behind.
	alive["disp-payment-retry"] = false
	if got := liveDispatch("payment-retry"); got != nil {
		t.Errorf("dead session still reported live: %#v", got)
	}

	// And the case that matters more, because it is the ordinary one: the
	// session is still there but claude has ended and it is sitting at the
	// login shell launchCommand drops to. Every finished dispatch looks like
	// this, and treating it as live refused to re-dispatch any of them.
	alive["disp-payment-retry"] = true
	busy = false
	if got := liveDispatch("payment-retry"); got != nil {
		t.Errorf("a leftover login shell reported as a live dispatcher: %#v", got)
	}
	withAliases(t, []string{"fable", "opus", "sonnet"})
	d, err := Launch(repos.Repo{Name: "acme", Path: repo}, "payment retry", "go", ModePlan, Model("opus"), DefaultRoot, true, ownAccount)
	if err != nil {
		t.Errorf("re-dispatching a finished feature was refused: %v", err)
	}
	// The only Launch in the suite that runs to completion, so it is where the
	// choices reaching the record are provable: Resume reads them back to
	// reopen the dispatcher the way it went out.
	if d != nil && d.Mode != string(ModePlan) {
		t.Errorf("the record kept mode %q, want plan", d.Mode)
	}
	if d != nil && d.Model != "opus" {
		t.Errorf("the record kept model %q, want opus", d.Model)
	}
	// Fan-out is a sentence in the prompt, not a flag, so the record has to
	// carry both the flag for screens and the sentence the session was given.
	if d != nil && !d.FanOut {
		t.Error("the record lost the fan-out choice")
	}
	if d != nil && !strings.Contains(d.Prompt, "ultracode") {
		t.Errorf("a fan-out dispatch's prompt carries no ultracode opt-in:\n%s", d.Prompt)
	}
}

// A backend that cannot see into a session — the Windows console one — must not
// have a dispatcher declared dead on a guess. Unknown keeps the refusal.
func TestLaunchRefusesWhenIdlenessIsUnknown(t *testing.T) {
	t.Setenv("CLAUDE_DISPATCHER_STATE", t.TempDir())
	repo := initRepo(t)

	rec := &state.Dispatch{
		ID: state.NewID(), Feature: "Payment Retry", Slug: "payment-retry",
		RepoPath: repo, RepoName: "acme", Branch: "feature/payment-retry",
		TmuxSession: "disp-payment-retry", Status: state.StatusWorking,
	}
	if err := state.Save(rec); err != nil {
		t.Fatal(err)
	}
	prevAlive, prevIdle := sessionAlive, sessionIdle
	sessionAlive = func(supervisor.Session) bool { return true }
	sessionIdle = func(supervisor.Session) (bool, bool) { return true, false } // idle, but unknowably so
	defer func() { sessionAlive, sessionIdle = prevAlive, prevIdle }()

	if got := liveDispatch("payment-retry"); got == nil {
		t.Error("an unreadable session was taken as proof its dispatcher had ended")
	}
}

func TestSlugify(t *testing.T) {
	cases := map[string]string{
		"Payment Retry Flow!":   "payment-retry-flow",
		"--already-sluggy--":    "already-sluggy",
		"  spaces  every/where": "spaces-every-where",
		"":                      "",
		"???":                   "",
	}
	for in, want := range cases {
		if got := Slugify(in); got != want {
			t.Errorf("Slugify(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestShellQuoteRoundTrip(t *testing.T) {
	prompts := []string{
		"plain",
		"it's got 'quotes' in it",
		`double "quotes" and $vars and ` + "`backticks`",
		"multi\nline\nprompt",
	}
	for _, p := range prompts {
		out, err := exec.Command("sh", "-c", "printf %s "+shellQuote(p)).Output()
		if err != nil {
			t.Fatalf("sh failed for %q: %v", p, err)
		}
		if string(out) != p {
			t.Errorf("round trip of %q gave %q", p, string(out))
		}
	}
}

func TestSlugifyStripsNonASCII(t *testing.T) {
	if got := Slugify("héllo wörld"); strings.Contains(got, "é") || strings.Contains(got, "ö") {
		t.Errorf("expected non-ascii stripped, got %q", got)
	}
}

// TestSlugifyCaps guards the names a dispatch creates. The slug names three
// things at once — the branch, the worktree directory and the tmux session —
// and it used to take whatever was typed as the feature name whole. Real
// records ended up with 91-character slugs and 96-character session names,
// because the dispatch prompt fed the entire typed sentence in as the name.
func TestSlugifyCaps(t *testing.T) {
	long := "several improvements here: Use the claude_design MCP (https://api.anthropic.com/v1/design/mcp, auth via /design-login) to import this project"
	got := Slugify(long)

	if n := len(strings.Split(got, "-")); n > SlugWords {
		t.Errorf("slug kept %d words, want at most %d: %q", n, SlugWords, got)
	}
	if len(got) > 60 {
		t.Errorf("slug is %d chars, too long for a path component: %q", len(got), got)
	}
	if strings.HasPrefix(got, "-") || strings.HasSuffix(got, "-") {
		t.Errorf("slug has a dangling separator: %q", got)
	}

	// Short names are untouched — the cap must not mangle the ordinary case.
	for _, s := range []string{"retry backoff", "csv export", "seat limits"} {
		if got := Slugify(s); got != strings.ReplaceAll(s, " ", "-") {
			t.Errorf("Slugify(%q) = %q, want it unchanged", s, got)
		}
	}

	// A single enormous word still has to fit.
	if got := Slugify(strings.Repeat("x", 200)); len(got) > 60 {
		t.Errorf("one long word not bounded: %d chars", len(got))
	}

	// Slugifying twice is the same as once — the cockpit names the feature from
	// the slug, and Launch slugifies that name again.
	if a, b := Slugify(long), Slugify(strings.ReplaceAll(Slugify(long), "-", " ")); a != b {
		t.Errorf("not idempotent: %q vs %q", a, b)
	}

	if Slugify("") != "" || Slugify("!!!") != "" {
		t.Error("an unnameable feature should still produce an empty slug")
	}
}

// The third fact "live" takes, and the one that decides whether a name can be
// used again: what the hooks say about the dispatcher itself.
//
// A finished dispatch keeps its session, and on a real machine it keeps its
// claude too — the REPL sits at its prompt for days after the PR merged, so the
// session probe alone answers "busy" for every feature that ever completed.
// The record is what separates "still going" from "still open".
func TestLiveDispatchReadsTheRecordAsWellAsTheSession(t *testing.T) {
	t.Setenv("CLAUDE_DISPATCHER_STATE", t.TempDir())

	rec := &state.Dispatch{
		ID: state.NewID(), Feature: "Payment Retry", Slug: "payment-retry",
		RepoName: "acme", Branch: "feature/payment-retry",
		TmuxSession: "disp-payment-retry", Status: state.StatusWorking,
	}
	if err := state.Save(rec); err != nil {
		t.Fatal(err)
	}
	prevAlive, prevIdle := sessionAlive, sessionIdle
	sessionAlive = func(supervisor.Session) bool { return true }
	sessionIdle = func(supervisor.Session) (bool, bool) { return false, true } // claude is up
	defer func() { sessionAlive, sessionIdle = prevAlive, prevIdle }()

	// Working, with claude running in its session: the collision the rule is
	// for. Two of these in one worktree is two claudes editing one checkout.
	if got := liveDispatch("payment-retry"); got == nil {
		t.Error("a working dispatcher with a live claude was not reported live")
	}
	// Waiting on the human is still going: they can answer at any moment.
	for _, st := range []state.Status{state.StatusNeedsInput, state.StatusBlocked, state.StatusLaunching} {
		rec.Status = st
		if err := state.Save(rec); err != nil {
			t.Fatal(err)
		}
		if got := liveDispatch("payment-retry"); got == nil {
			t.Errorf("a %s dispatcher was not reported live", st)
		}
	}
	// Shipped and ended are over, whatever is still on screen in the session.
	// Refusing here would block re-dispatching any name that had ever
	// completed, with no key in the cockpit to clear it: history rows offer
	// resume, not kill.
	for _, st := range []state.Status{state.StatusDone, state.StatusExited} {
		rec.Status = st
		if err := state.Save(rec); err != nil {
			t.Fatal(err)
		}
		if got := liveDispatch("payment-retry"); got != nil {
			t.Errorf("a %s dispatcher blocked its own name from being used again", st)
		}
	}
}

// A prefix is refused for exactly what git refuses in a branch name, checked
// with a slug after it, since a slug always follows.
func TestPrefixProblem(t *testing.T) {
	for _, ok := range []string{"", "feature/", "fix/", "vk-", "team/vk/", "release-2.1/"} {
		if bad := PrefixProblem(ok); bad != "" {
			t.Errorf("PrefixProblem(%q) = %q, want none", ok, bad)
		}
	}
	for _, bad := range []string{"-x/", "/x", "a//", "a..b/", "a@{/", "my fix/", "a~/", "a^/", "a:/", "a?/", "a*/", "a[/", `a\/`, ".hidden/", "x/.y/", "a.lock/", "tab\t/"} {
		if PrefixProblem(bad) == "" {
			t.Errorf("PrefixProblem(%q) accepted a prefix git refuses", bad)
		}
	}
}
