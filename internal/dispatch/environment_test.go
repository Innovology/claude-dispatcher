//go:build !windows

package dispatch

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"claude-dispatcher/internal/gcroot"
	"claude-dispatcher/internal/repos"
	"claude-dispatcher/internal/state"
	"claude-dispatcher/internal/supervisor"
)

// A dispatch is started on its repo's own server, under its repo's own
// environment, and the record says so.
//
// Both are on the record rather than resolved again later because the pane
// inherits the environment of whatever asked for it: the answer is settled at
// the moment of asking, and nothing that reads the record afterwards — resume,
// attach, the sweep — gets to reach a different one.
func TestLaunchRecordsTheServerAndTheEnvironmentItUsed(t *testing.T) {
	t.Setenv("CLAUDE_DISPATCHER_STATE", t.TempDir())
	repo := initRepo(t)

	var started supervisor.Session
	var startedEnv string
	stubLaunch(t)
	newSession = func(s supervisor.Session, _, _, env string) error {
		started, startedEnv = s, env
		return nil
	}

	r := repos.Repo{Name: "playerpulse", Path: repo, Socket: "player-app", Env: repos.NixDevelop}
	d, err := Launch(r, "login fix", "fix it", ModeAuto, DefaultModel, DefaultRoot, false, ownAccount)
	if err != nil {
		t.Fatalf("Launch: %v", err)
	}

	if d.TmuxSocket != "player-app" {
		t.Errorf("record's socket = %q, want the repo's own server", d.TmuxSocket)
	}
	if d.EnvCommand != repos.NixDevelop {
		t.Errorf("record's env = %q, want %q", d.EnvCommand, repos.NixDevelop)
	}
	if started.Socket != "player-app" {
		t.Errorf("the session was started on %q, not the repo's server", started.Socket)
	}
	if startedEnv != repos.NixDevelop {
		t.Errorf("the session was started under %q, want %q", startedEnv, repos.NixDevelop)
	}
	if got := SessionOf(d); got != started {
		t.Errorf("SessionOf(record) = %+v, but the session started was %+v", got, started)
	}
}

// The dev shell a launch builds is kept as a GC root of the worktree it runs
// in, and the record carries the profile, so that every later client — the
// resume, the attach — runs the very same one rather than a fresh guess.
func TestLaunchKeepsItsDevShellAsAGCRoot(t *testing.T) {
	t.Setenv("CLAUDE_DISPATCHER_STATE", t.TempDir())
	repo := initRepo(t)
	roots := t.TempDir()

	var startedEnv string
	stubLaunch(t)
	newSession = func(_ supervisor.Session, _, _, env string) error {
		startedEnv = env
		return nil
	}

	r := repos.Repo{Name: "playerpulse", Path: repo, Socket: "player-app", Env: repos.NixDevelop, GCRoots: roots}
	d, err := Launch(r, "login fix", "fix it", ModeAuto, DefaultModel, DefaultRoot, false, ownAccount)
	if err != nil {
		t.Fatalf("Launch: %v", err)
	}
	profile := gcroot.Profile(roots, d.WorktreePath)
	if profile == "" {
		t.Fatalf("no profile for worktree %q", d.WorktreePath)
	}
	if want := gcroot.With(repos.NixDevelop, profile); d.EnvCommand != want || startedEnv != want {
		t.Errorf("record's env = %q, started under %q, want %q", d.EnvCommand, startedEnv, want)
	}
}

// A record launched before dev shells were kept names no profile, and its
// next resume gives it one where config keeps them now — keyed by its own
// worktree, like a launch's. A record that names one keeps it, wherever config
// has since moved the roots (the test after this): the record is the account
// of where its root is.
func TestResumeKeepsTheDevShellOfTheRecordsWorktree(t *testing.T) {
	t.Setenv("CLAUDE_DISPATCHER_STATE", t.TempDir())
	roots := t.TempDir()
	prev := gcRoots
	gcRoots = func() string { return roots }
	t.Cleanup(func() { gcRoots = prev })
	repo := initRepo(t)

	old := finished(t, repo)
	old.EnvCommand = repos.NixDevelop
	if err := state.Save(old); err != nil {
		t.Fatal(err)
	}
	s := &stubSupervisor{alive: map[string]bool{}}
	stubSessions(t, s)
	if _, _, err := Resume(old, ""); err != nil {
		t.Fatalf("Resume: %v", err)
	}
	want := gcroot.With(repos.NixDevelop, gcroot.Profile(roots, old.WorktreePath))
	if s.started.env != want || old.EnvCommand != want {
		t.Errorf("resumed under %q (record %q), want the worktree's profile: %q", s.started.env, old.EnvCommand, want)
	}
}

func TestResumeKeepsTheProfileTheRecordNames(t *testing.T) {
	t.Setenv("CLAUDE_DISPATCHER_STATE", t.TempDir())
	prev := gcRoots
	gcRoots = func() string { return t.TempDir() }
	t.Cleanup(func() { gcRoots = prev })
	repo := initRepo(t)

	kept := finished(t, repo)
	elsewhere := gcroot.With(repos.NixDevelop, gcroot.Profile(t.TempDir(), kept.WorktreePath))
	kept.EnvCommand = elsewhere
	if err := state.Save(kept); err != nil {
		t.Fatal(err)
	}
	s := &stubSupervisor{alive: map[string]bool{}}
	stubSessions(t, s)
	if _, _, err := Resume(kept, ""); err != nil {
		t.Fatalf("Resume: %v", err)
	}
	if s.started.env != elsewhere || kept.EnvCommand != elsewhere {
		t.Errorf("resumed under %q (record %q), want the profile it was launched with: %q", s.started.env, kept.EnvCommand, elsewhere)
	}
}

// keptShell lays out checkout's dev shell under roots the way nix develop
// --profile leaves it — a generation, and the profile pointing at it — and
// returns the env that keeps it and the folder it sits in.
func keptShell(t *testing.T, roots, checkout string) (env, dir string) {
	t.Helper()
	profile := gcroot.Profile(roots, checkout)
	if profile == "" {
		t.Fatalf("no profile for %q", checkout)
	}
	dir = filepath.Dir(profile)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("/nix/store/fake-env", filepath.Join(dir, "profile-1-link")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("profile-1-link", profile); err != nil {
		t.Fatal(err)
	}
	return gcroot.With(repos.NixDevelop, profile), dir
}

// A launch makes a root, and lets go of the roots of checkouts that have gone
// since — removed by hand, by the human's own tooling, or before roots were
// kept — while a live checkout's stays.
func TestLaunchSweepsTheRootsOfCheckoutsThatHaveGone(t *testing.T) {
	t.Setenv("CLAUDE_DISPATCHER_STATE", t.TempDir())
	repo := initRepo(t)
	roots := t.TempDir()
	_, alive := keptShell(t, roots, t.TempDir())
	_, gone := keptShell(t, roots, filepath.Join(t.TempDir(), "removed-by-hand"))
	stubLaunch(t)

	r := repos.Repo{Name: "playerpulse", Path: repo, Env: repos.NixDevelop, GCRoots: roots}
	if _, err := Launch(r, "login fix", "fix it", ModeAuto, DefaultModel, DefaultRoot, false, ownAccount); err != nil {
		t.Fatalf("Launch: %v", err)
	}
	if _, err := os.Lstat(gone); !os.IsNotExist(err) {
		t.Errorf("the root of a checkout that has gone is still there: %v", err)
	}
	if _, err := os.Lstat(alive); err != nil {
		t.Errorf("a live checkout's root was swept: %v", err)
	}
}

// A record keeps the profile it was launched with, so changing gc_roots leaves
// the roots already kept in the state directory's folder. A launch sweeps that
// folder too, or a checkout removed by hand after the change would keep its
// shell for good.
func TestLaunchSweepsTheRootsAChangedGCRootsLeftBehind(t *testing.T) {
	t.Setenv("CLAUDE_DISPATCHER_STATE", t.TempDir())
	repo := initRepo(t)
	before := t.TempDir()
	prev := stateRoots
	stateRoots = func() string { return before }
	t.Cleanup(func() { stateRoots = prev })
	_, alive := keptShell(t, before, t.TempDir())
	_, gone := keptShell(t, before, filepath.Join(t.TempDir(), "removed-by-hand"))
	stubLaunch(t)

	r := repos.Repo{Name: "playerpulse", Path: repo, Env: repos.NixDevelop, GCRoots: t.TempDir()}
	if _, err := Launch(r, "login fix", "fix it", ModeAuto, DefaultModel, DefaultRoot, false, ownAccount); err != nil {
		t.Fatalf("Launch: %v", err)
	}
	if _, err := os.Lstat(gone); !os.IsNotExist(err) {
		t.Errorf("a root left behind in the state directory's folder was not swept: %v", err)
	}
	if _, err := os.Lstat(alive); err != nil {
		t.Errorf("a live checkout's root in the state directory's folder was swept: %v", err)
	}
}

// Removing a worktree lets go of its dev shell, so the human's next garbage
// collection can have it; a worktree that is kept keeps its root.
func TestAWorktreeThatGoesTakesItsDevShellWithIt(t *testing.T) {
	repo := initRepo(t)
	roots := t.TempDir()
	wt := filepath.Join(t.TempDir(), "feat")
	if _, err := ensureWorktree(repo, wt, "feature/feat", DefaultRoot); err != nil {
		t.Fatal(err)
	}
	env, root := keptShell(t, roots, wt)

	if err := os.WriteFile(filepath.Join(wt, "wip.txt"), []byte("wip"), 0o644); err != nil {
		t.Fatal(err)
	}
	if CleanupWorktree(repo, wt, env) {
		t.Fatal("dirty worktree must not be removed")
	}
	if _, err := os.Lstat(root); err != nil {
		t.Errorf("a kept worktree lost its root: %v", err)
	}

	if err := os.Remove(filepath.Join(wt, "wip.txt")); err != nil {
		t.Fatal(err)
	}
	if !CleanupWorktree(repo, wt, env) {
		t.Fatal("clean worktree should be removed")
	}
	if _, err := os.Lstat(root); !os.IsNotExist(err) {
		t.Errorf("the removed worktree's root is still there: %v", err)
	}
}

// An adopted session's directory is the human's own checkout, and its record
// keeps that checkout's shell — the same root the human's own tooling keeps
// for it, when gc_roots points both at one folder.
func TestAnAdoptedSessionKeepsTheShellOfItsOwnCheckout(t *testing.T) {
	t.Setenv("CLAUDE_DISPATCHER_STATE", t.TempDir())
	repo := initRepo(t)
	roots := t.TempDir()
	prevAlive := sessionAlive
	sessionAlive = func(supervisor.Session) bool { return true }
	t.Cleanup(func() { sessionAlive = prevAlive })

	d, err := Adopt(Adoption{
		Session:   supervisor.Session{Name: "playerpulse__main", Socket: "player-app"},
		Dir:       repo,
		Repo:      repos.Repo{Name: "player-app", Path: repo, Env: repos.NixDevelop, GCRoots: roots},
		Feature:   "robustness formula",
		SessionID: "sid-1",
	}, time.Now())
	if err != nil {
		t.Fatalf("Adopt: %v", err)
	}
	if want := gcroot.With(repos.NixDevelop, gcroot.Profile(roots, repo)); d.EnvCommand != want {
		t.Errorf("adopted record's env = %q, want %q", d.EnvCommand, want)
	}
}

// A repo that names nothing keeps the default server and no prefix — which is
// every dispatch made before any of this existed, and every repo on a machine
// this does not apply to.
func TestLaunchWithoutARepoEnvironmentIsUnchanged(t *testing.T) {
	t.Setenv("CLAUDE_DISPATCHER_STATE", t.TempDir())
	repo := initRepo(t)

	var started supervisor.Session
	var startedEnv string
	stubLaunch(t)
	newSession = func(s supervisor.Session, _, _, env string) error {
		started, startedEnv = s, env
		return nil
	}

	d, err := Launch(repos.Repo{Name: "acme", Path: repo}, "plain", "do it", ModeAuto, DefaultModel, DefaultRoot, false, ownAccount)
	if err != nil {
		t.Fatalf("Launch: %v", err)
	}
	if d.TmuxSocket != "" || d.EnvCommand != "" {
		t.Errorf("a repo naming nothing recorded socket %q env %q", d.TmuxSocket, d.EnvCommand)
	}
	if started.Socket != "" || startedEnv != "" {
		t.Errorf("a repo naming nothing started on socket %q under %q", started.Socket, startedEnv)
	}
}

// Resume reopens where the dispatcher ran, from the record — not from whatever
// the repo's config says today. A session put back on a different server is a
// different session, and the transcript it was reopened for is on the old one.
func TestResumeReopensOnTheRecordedServer(t *testing.T) {
	t.Setenv("CLAUDE_DISPATCHER_STATE", t.TempDir())
	repo := initRepo(t)
	d := finished(t, repo)
	d.TmuxSocket, d.EnvCommand = "player-app", repos.NixDevelop
	if err := state.Save(d); err != nil {
		t.Fatal(err)
	}

	s := &stubSupervisor{alive: map[string]bool{}}
	stubSessions(t, s)

	if _, _, err := Resume(d, ""); err != nil {
		t.Fatalf("Resume: %v", err)
	}
	if s.started.socket != "player-app" {
		t.Errorf("resumed on socket %q, want the one it ran on", s.started.socket)
	}
	if s.started.env != repos.NixDevelop {
		t.Errorf("resumed under %q, want %q", s.started.env, repos.NixDevelop)
	}
	if d.TmuxSocket != "player-app" {
		t.Errorf("the record's socket changed on resume: %q", d.TmuxSocket)
	}
}

// Two repos can hold a session of the same name, and asking the wrong server
// about one gets a confident "no such session". liveDispatch must therefore
// refuse a name on the strength of the server it actually ran on.
func TestLivenessIsAskedOfTheRecordedServer(t *testing.T) {
	t.Setenv("CLAUDE_DISPATCHER_STATE", t.TempDir())
	rec := &state.Dispatch{
		ID: state.NewID(), Feature: "login", Slug: "login",
		TmuxSession: "disp-login", TmuxSocket: "player-app",
		Status: state.StatusWorking,
	}
	if err := state.Save(rec); err != nil {
		t.Fatal(err)
	}

	var asked []supervisor.Session
	prevAlive, prevIdle := sessionAlive, sessionIdle
	sessionAlive = func(s supervisor.Session) bool {
		asked = append(asked, s)
		return s.Socket == "player-app"
	}
	sessionIdle = func(supervisor.Session) (bool, bool) { return false, true }
	t.Cleanup(func() { sessionAlive, sessionIdle = prevAlive, prevIdle })

	if got := liveDispatch("login"); got == nil {
		t.Fatal("a live dispatcher on a named server was not found")
	}
	for _, s := range asked {
		if s.Socket != "player-app" {
			t.Errorf("asked server %q about a session that runs on player-app", s.Socket)
		}
	}
}

// The sweep asks each SERVER once, not each record once.
//
// The rule it has to keep is the one a ghost depends on: a listing that failed
// comes back empty, and an empty listing must never retire a fleet — so a
// record the listing does not name is asked about directly before anything is
// written. With a server per repo there are more listings, and each one can be
// empty for a reason that has nothing to do with the records under it.
func TestTheSweepAsksEachServerOnceAndStillProbes(t *testing.T) {
	t.Setenv("CLAUDE_DISPATCHER_STATE", t.TempDir())
	live := &state.Dispatch{
		ID: state.NewID(), Feature: "live", Slug: "live", TmuxSession: "disp-live",
		TmuxSocket: "player-app", Status: state.StatusWorking,
	}
	// Its server answers nothing at all — the shape of a listing that failed.
	ghost := &state.Dispatch{
		ID: state.NewID(), Feature: "ghost", Slug: "ghost", TmuxSession: "disp-ghost",
		TmuxSocket: "playerpulse", Status: state.StatusWorking,
	}
	saveAll(t, live, ghost)

	listed := map[string]int{}
	var probed []supervisor.Session
	prevList, prevAlive, prevReady := sessionList, sessionAlive, supervisorReady
	sessionList = func(socket string) []supervisor.SessionInfo {
		listed[socket]++
		if socket == "player-app" {
			return []supervisor.SessionInfo{{Session: supervisor.Session{Name: "disp-live", Socket: socket}}}
		}
		return nil
	}
	sessionAlive = func(s supervisor.Session) bool {
		probed = append(probed, s)
		return true // the listing was wrong; the session is there
	}
	supervisorReady = func() bool { return true }
	t.Cleanup(func() { sessionList, sessionAlive, supervisorReady = prevList, prevAlive, prevReady })

	retired, liveN := ReconcileSessions([]*state.Dispatch{live, ghost})

	if listed["player-app"] != 1 || listed["playerpulse"] != 1 {
		t.Errorf("listings per server = %v, want one each", listed)
	}
	if retired != 0 || liveN != 2 {
		t.Errorf("ReconcileSessions = retired:%d live:%d, want 0 and 2", retired, liveN)
	}
	if len(probed) != 1 || probed[0].Socket != "playerpulse" {
		t.Errorf("probes = %+v, want exactly the record its server did not name", probed)
	}
}
