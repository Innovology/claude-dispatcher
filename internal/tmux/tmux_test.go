package tmux

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"claude-dispatcher/internal/cause"
)

func itoa(i int) string { return strconv.Itoa(i) }

// SessionIdle decides whether a dispatch session's claude process has ended and
// its name can be taken back, so what counts as "a shell" is the whole of it. A
// login shell reports with a leading dash, and anything that is not a shell is
// something running.
func TestShellCommandsCoverALoginShell(t *testing.T) {
	idle := paneIdle
	for _, sh := range []string{"zsh", "-zsh", "bash", "-bash", "sh", "fish"} {
		if !idle(sh) {
			t.Errorf("%q should read as an idle shell", sh)
		}
	}
	for _, busy := range []string{"claude", "node", "vim", "git", "python3"} {
		if idle(busy) {
			t.Errorf("%q should read as something running", busy)
		}
	}
}

// A session tmux cannot answer for is unknown, never idle: the caller reclaims
// an idle session and leaves an unknown one alone.
func TestSessionIdleIsUnknownForAMissingSession(t *testing.T) {
	idle, known := Default.SessionIdle("definitely-not-a-real-tmux-session-xyz")
	if known || idle {
		t.Errorf("SessionIdle(missing) = idle:%v known:%v", idle, known)
	}
}

// The bug this function shipped with, and the reason a dispatcher could be
// killed out from under itself: a launched session runs
// `<shell> -c "… claude …; exec $SHELL"`, so the pane's foreground process
// group leader is the shell whether or not claude is running in it, and tmux
// reports "zsh" either way. What separates the two is what is running under the
// shell.
func TestALiveClaudeUnderTheShellIsNotIdle(t *testing.T) {
	running := func() map[string]bool { return map[string]bool{"51122": true} }
	idle, known := panesIdle([]pane{{pid: "51122", cmd: "zsh"}}, running)
	if idle || !known {
		t.Errorf("a shell with a process under it = idle:%v known:%v, want busy", idle, known)
	}

	// And the session claude has left: `exec` replaced that same shell with the
	// login shell, which sits there with nothing under it.
	idle, known = panesIdle([]pane{{pid: "51122", cmd: "-zsh"}}, func() map[string]bool {
		return map[string]bool{"1": true}
	})
	if !idle || !known {
		t.Errorf("a childless login shell = idle:%v known:%v, want idle", idle, known)
	}
}

// Where tmux can name a real command — an interactive shell's job control does
// give claude its own process group — that answer still stands on its own, and
// costs no process-table read.
func TestANamedCommandNeedsNoProcessTable(t *testing.T) {
	idle, known := panesIdle([]pane{{pid: "1", cmd: "claude"}}, func() map[string]bool {
		t.Error("the process table was read for a pane tmux had already named")
		return nil
	})
	if idle || !known {
		t.Errorf("claude in the pane = idle:%v known:%v", idle, known)
	}
}

// A process table we cannot read is not evidence of an empty one: unknown,
// which leaves the session alone.
func TestAnUnreadableProcessTableIsUnknown(t *testing.T) {
	idle, known := panesIdle([]pane{{pid: "7", cmd: "zsh"}}, func() map[string]bool { return nil })
	if idle || known {
		t.Errorf("SessionIdle = idle:%v known:%v, want unknown", idle, known)
	}
}

// Any busy pane makes the session busy: the human may have split the window.
func TestOneBusyPaneMakesTheSessionBusy(t *testing.T) {
	free := func() map[string]bool { return map[string]bool{"1": true} }
	idle, known := panesIdle([]pane{{pid: "2", cmd: "-zsh"}, {pid: "3", cmd: "vim"}}, free)
	if idle || !known {
		t.Errorf("idle:%v known:%v, want busy", idle, known)
	}
}

func TestParsePanesReadsPidAndCommand(t *testing.T) {
	got := parsePanes("51122 zsh\n\n83316 claude\nrubbish\n")
	if len(got) != 2 || got[0] != (pane{"51122", "zsh"}) || got[1] != (pane{"83316", "claude"}) {
		t.Errorf("parsePanes = %+v", got)
	}
}

// The real read, against this test's own process: `ps` has to answer, and it
// has to name the parent of a process we can point at.
func TestProcessParentsSeesThisProcess(t *testing.T) {
	parents := processParents()
	if parents == nil {
		t.Skip("no readable process table here")
	}
	if !parents[itoa(os.Getppid())] {
		t.Error("the parent of this test process is not in the parent set")
	}
}

// The sockets we are looking for were made by somebody else's tmux, so the only
// way to find them is tmux's own rule for where they go: TMUX_TMPDIR, or /tmp.
func TestSocketDirFollowsTmuxsOwnRule(t *testing.T) {
	t.Setenv("TMUX_TMPDIR", "/run/user/1000")
	if got := SocketDir(); !strings.HasPrefix(got, "/run/user/1000/tmux-") {
		t.Errorf("SocketDir() = %q, want it under TMUX_TMPDIR", got)
	}
	t.Setenv("TMUX_TMPDIR", "")
	if got := SocketDir(); !strings.HasPrefix(got, "/tmp/tmux-") {
		t.Errorf("SocketDir() with no TMUX_TMPDIR = %q, want it under /tmp", got)
	}
}

// Every socket found is a candidate, never a server: the file outlives the
// process that made it. Listing one that is dead must answer nothing, and must
// not start a server to find that out — only new-session may do that.
func TestServersFindsSocketsAndADeadOneAnswersNothing(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("TMUX_TMPDIR", dir)
	sockets := filepath.Join(dir, fmt.Sprintf("tmux-%d", os.Getuid()))
	if err := os.MkdirAll(sockets, 0o700); err != nil {
		t.Fatal(err)
	}
	// A socket file with nothing behind it — a reboot's leftover.
	dead := filepath.Join(sockets, "dead-project")
	if err := os.WriteFile(dead, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(sockets, "a-directory"), 0o700); err != nil {
		t.Fatal(err)
	}

	got := Servers()
	if len(got) != 1 || got[0].Socket != "dead-project" {
		t.Fatalf("Servers() = %+v, want just the socket file", got)
	}
	if s := got[0].SessionList(); len(s) != 0 {
		t.Errorf("a dead socket listed %+v, want nothing", s)
	}
	// The probe must not have brought a server into being.
	if HasSession := (Server{Socket: "dead-project"}).HasSession("anything"); HasSession {
		t.Error("probing a dead socket started a server")
	}
	if fi, err := os.Stat(dead); err != nil || fi.Size() != 0 {
		t.Errorf("the dead socket file changed under the probe: %v", err)
	}
}

// The server a bare tmux reaches is listed as the zero Server, the way every
// record without a socket names it — not as "default", which matched no claim
// and put every dispatcher on it up for adoption again.
func TestServersSpellTheBareServerAsRecordsDo(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("TMUX_TMPDIR", dir)
	t.Setenv("TMUX", "")
	sockets := filepath.Join(dir, fmt.Sprintf("tmux-%d", os.Getuid()))
	if err := os.MkdirAll(sockets, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"default", "project"} {
		if err := os.WriteFile(filepath.Join(sockets, name), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	got := Servers()
	if len(got) != 2 || got[0].Socket != "" || got[1].Socket != "project" {
		t.Fatalf("Servers() = %+v, want the bare server as \"\" and project by name", got)
	}
}

// Asked of a real server, the listing says when the session was made, to the
// second — between the moment before new-session and the moment it returned.
func TestARealSessionListsWhenItWasMade(t *testing.T) {
	if !Available() {
		t.Skip("tmux not installed")
	}
	srv := Server{Socket: "disp-test-born-" + itoa(os.Getpid())}
	t.Cleanup(func() { _ = srv.cmd("kill-server").Run() })
	before := time.Now().Truncate(time.Second)
	if err := srv.NewSession("s", t.TempDir(), "sleep 30", ""); err != nil {
		t.Fatalf("NewSession: %v", err)
	}
	after := time.Now()
	got := srv.SessionList()
	if len(got) != 1 {
		t.Fatalf("SessionList = %+v, want the one session", got)
	}
	if c := got[0].Created; c.Before(before) || c.After(after) {
		t.Errorf("created = %v, want between %v and %v", c, before, after)
	}
}

// The report: a design-system dispatcher handed its work to player-app, and
// the new session opened on "The current directory no longer exists" in the
// folder of a dispatch finished an hour before. player-app's server had been
// started from that dispatch's worktree, `x` had since removed it, and tmux
// 3.7b then ignores -c for every pane the server opens. The server here is
// started in a folder that is then deleted, the same way; the pane must still
// stand in the directory it was asked for.
func TestAPaneStandsInItsDirectoryAfterTheServersHasGone(t *testing.T) {
	if !Available() {
		t.Skip("tmux not installed")
	}
	tmp := t.TempDir()
	gone, want := filepath.Join(tmp, "finished-dispatch"), filepath.Join(tmp, "new-dispatch")
	for _, d := range []string{gone, want} {
		if err := os.Mkdir(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	srv := Server{Socket: "disp-test-gone-" + itoa(os.Getpid())}
	t.Cleanup(func() { _ = srv.cmd("kill-server").Run() })
	first := srv.cmd("new-session", "-d", "-s", "first", "sleep 30")
	first.Dir = gone
	if out, err := first.CombinedOutput(); err != nil {
		t.Fatalf("starting the server in %s: %v: %s", gone, err, out)
	}
	if err := os.RemoveAll(gone); err != nil {
		t.Fatal(err)
	}

	marker := filepath.Join(tmp, "cwd")
	if err := srv.NewSession("s", want, "pwd -P > "+shellQuote(marker)+"; sleep 30", ""); err != nil {
		t.Fatalf("NewSession: %v", err)
	}
	var got []byte
	if !eventually(t, func() bool { got, _ = os.ReadFile(marker); return len(got) > 0 }) {
		t.Fatal("the pane never got as far as its command: it could not stand in its directory")
	}
	ran := strings.TrimSpace(string(got))
	if real, _ := filepath.EvalSymlinks(want); ran != real {
		t.Errorf("the pane started in %q, want %q", ran, real)
	}
}

// The other half of that report: the server was standing in the finished
// dispatch's worktree because the client that started it stood there. A server
// NewSession starts must stand somewhere no dispatch removes, with and without
// an environment prefix, and the prefix must still run in the worktree, where
// `nix develop` looks for its flake.
func TestAServerIsNotStartedInsideTheWorktreeItWasStartedFor(t *testing.T) {
	if !Available() {
		t.Skip("tmux not installed")
	}
	if _, err := os.Stat("/proc/self/cwd"); err != nil {
		t.Skip("no /proc to read a server's working directory from")
	}
	tmp := t.TempDir()
	home, worktree := filepath.Join(tmp, "home"), filepath.Join(tmp, "worktree")
	for _, d := range []string{home, worktree} {
		if err := os.Mkdir(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("HOME", home)
	marker := filepath.Join(tmp, "prefix-ran-in")
	prefix := filepath.Join(tmp, "record-cwd")
	if err := os.WriteFile(prefix, []byte("#!/bin/sh\npwd -P > "+shellQuote(marker)+"\nexec \"$@\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	realHome, _ := filepath.EvalSymlinks(home)
	realWorktree, _ := filepath.EvalSymlinks(worktree)

	for _, tc := range []struct{ name, env string }{{"plain", ""}, {"prefixed", prefix}} {
		t.Run(tc.name, func(t *testing.T) {
			srv := Server{Socket: "disp-test-born-in-" + tc.name + "-" + itoa(os.Getpid())}
			t.Cleanup(func() { _ = srv.cmd("kill-server").Run() })
			if err := srv.NewSession("s", worktree, "sleep 30", tc.env); err != nil {
				t.Fatalf("NewSession: %v", err)
			}
			out, err := srv.cmd("display-message", "-p", "#{pid}").Output()
			if err != nil {
				t.Fatalf("asking the server its pid: %v", err)
			}
			stands, err := os.Readlink("/proc/" + strings.TrimSpace(string(out)) + "/cwd")
			if err != nil {
				t.Fatal(err)
			}
			if stands != realHome {
				t.Errorf("the server stands in %q, want the home directory %q", stands, realHome)
			}
			if tc.env == "" {
				return
			}
			ran, err := os.ReadFile(marker)
			if err != nil {
				t.Fatalf("the prefix never ran: %v", err)
			}
			if got := strings.TrimSpace(string(ran)); got != realWorktree {
				t.Errorf("the prefix ran in %q, want the worktree %q", got, realWorktree)
			}
		})
	}
}

// A directory that is not there ends the pane instead of starting the command
// wherever tmux put it.
func TestAPaneWhoseDirectoryIsMissingRunsNothing(t *testing.T) {
	tmp := t.TempDir()
	marker := filepath.Join(tmp, "ran")
	out, err := exec.Command("/bin/sh", "-c", standIn(filepath.Join(tmp, "gone"), "touch "+shellQuote(marker))).CombinedOutput()
	if err == nil {
		t.Errorf("the line exited 0 in a directory that is not there: %s", out)
	}
	if _, err := os.Stat(marker); err == nil {
		t.Error("the command ran although its directory is missing")
	}
	if got := standIn("", "true"); got != "true" {
		t.Errorf("no directory still changed the command: %q", got)
	}
	if got := standIn("/it's/here", "true"); got != `cd '/it'\''s/here' || exit; true` {
		t.Errorf("a quote in the path was not escaped: %q", got)
	}
}

// The launch that reported this: dispatching into a flake repo from a cockpit
// started in ~ died with `path "/home/…" does not contain a 'flake.nix'`,
// because the `nix develop` wrapping the client looked for its flake where the
// cockpit stood. The prefix here is a script that records where it was run, on
// a private server, so the test is about the directory and not about nix.
func TestTheEnvironmentPrefixStandsInTheSession(t *testing.T) {
	if !Available() {
		t.Skip("tmux not installed")
	}
	tmp := t.TempDir()
	worktree := filepath.Join(tmp, "worktree")
	if err := os.Mkdir(worktree, 0o755); err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(tmp, "cwd")
	prefix := filepath.Join(tmp, "record-cwd")
	script := "#!/bin/sh\npwd > " + marker + "\nexec \"$@\"\n"
	if err := os.WriteFile(prefix, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}

	srv := Server{Socket: "disp-test-cwd-" + itoa(os.Getpid())}
	t.Cleanup(func() { _ = srv.cmd("kill-server").Run() })
	if err := srv.NewSession("s", worktree, "sleep 30", prefix); err != nil {
		t.Fatalf("NewSession: %v", err)
	}
	got, err := os.ReadFile(marker)
	if err != nil {
		t.Fatalf("the prefix never ran: %v", err)
	}
	// Both sides resolved: the shell's pwd keeps the logical path the client
	// was handed, and on macOS the temp dir is /var, a link to /private/var.
	ran, _ := filepath.EvalSymlinks(strings.TrimSpace(string(got)))
	if want, _ := filepath.EvalSymlinks(worktree); ran != want {
		t.Errorf("the environment prefix ran in %q, want the session's %q", ran, want)
	}

	if c := srv.AttachCmd("s", prefix); c.Dir != worktree {
		t.Errorf("attach ran its prefix in %q, want the session's %q", c.Dir, worktree)
	}
	// No prefix, nothing to stand anywhere for: the plain client is unchanged.
	if c := srv.AttachCmd("s", ""); c.Dir != "" {
		t.Errorf("a plain attach was given a directory: %q", c.Dir)
	}
	// A directory that has gone is left out, not a chdir failure.
	if c := srv.clientIn(filepath.Join(tmp, "gone"), prefix, "list-sessions"); c.Dir != "" {
		t.Errorf("a missing dir was kept: %q", c.Dir)
	}
}

// A `nix develop` that keeps its shell as a GC root needs the profile's folder
// to exist before it runs — nix will not make it — and leaves the generation
// it replaced rooted when the shell changed. NewSession tends both sides, and
// AttachCmd the side before. The `nix` here is a script that does what nix
// develop --profile does to the profile and records whether its folder was
// there, so the test is about the profile and not about nix.
func TestTheProfileIsTendedAroundTheClient(t *testing.T) {
	if !Available() {
		t.Skip("tmux not installed")
	}
	tmp := t.TempDir()
	worktree := filepath.Join(tmp, "worktree")
	if err := os.Mkdir(worktree, 0o755); err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(tmp, "bin")
	if err := os.Mkdir(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(tmp, "folder-was-there")
	script := `#!/bin/sh
shift
while [ "$#" -gt 0 ]; do
  case "$1" in
    --profile) profile=$2; shift 2 ;;
    --command) shift; break ;;
    *) shift ;;
  esac
done
dir=$(dirname "$profile")
[ -d "$dir" ] && echo yes >> ` + marker + `
n=1
while [ -e "$dir/profile-$n-link" ] || [ -L "$dir/profile-$n-link" ]; do n=$((n+1)); done
ln -s /nix/store/fake-$n-env "$dir/profile-$n-link"
ln -sfn "profile-$n-link" "$profile"
exec "$@"
`
	if err := os.WriteFile(filepath.Join(bin, "nix"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	roots := filepath.Join(tmp, "gcroots")
	profile := filepath.Join(roots, strings.ReplaceAll(worktree, "/", "%"), "profile")
	env := filepath.Join(bin, "nix") + " develop --profile " + profile + " --no-write-lock-file --command"

	srv := Server{Socket: "disp-test-gcroot-" + itoa(os.Getpid())}
	t.Cleanup(func() { _ = srv.cmd("kill-server").Run() })
	for _, name := range []string{"first", "second"} {
		if err := srv.NewSession(name, worktree, "sleep 30", env); err != nil {
			t.Fatalf("NewSession %s: %v", name, err)
		}
	}
	if b, _ := os.ReadFile(marker); string(b) != "yes\nyes\n" {
		t.Errorf("the profile's folder was there for %q of two runs", b)
	}
	entries, err := os.ReadDir(filepath.Dir(profile))
	if err != nil {
		t.Fatal(err)
	}
	var left []string
	for _, e := range entries {
		left = append(left, e.Name())
	}
	if want := []string{"profile", "profile-2-link"}; !reflect.DeepEqual(left, want) {
		t.Errorf("after two runs the profile's folder holds %v, want %v: the replaced generation stays rooted", left, want)
	}

	if err := os.RemoveAll(roots); err != nil {
		t.Fatal(err)
	}
	_ = srv.AttachCmd("first", env)
	if fi, err := os.Stat(filepath.Dir(profile)); err != nil || !fi.IsDir() {
		t.Errorf("attach did not ready the profile's folder: %v", err)
	}
}

func TestASessionListIsReadWholeNameAndPath(t *testing.T) {
	got := parseSessionList("disp-app-2\t/src/app-2\ndisp-app\t/src/app \r\n\nnot-a-row\n")
	want := []SessionInfo{{Name: "disp-app-2", Path: "/src/app-2"}, {Name: "disp-app", Path: "/src/app"}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("parseSessionList = %+v, want %+v", got, want)
	}
}

// The creation time is what tells two sessions at one name apart, so it is
// read with the rest — off the end, so a path with a tab in it stays whole.
func TestASessionListCarriesWhenEachSessionWasMade(t *testing.T) {
	got := parseSessionList("player-app__main\t/src/player-app/main\t1792071023\n" +
		"odd\t/src/a\tb\t1792000000\r\n" +
		"no-time\t/src/c\t\n")
	want := []SessionInfo{
		{Name: "player-app__main", Path: "/src/player-app/main", Created: time.Unix(1792071023, 0)},
		{Name: "odd", Path: "/src/a\tb", Created: time.Unix(1792000000, 0)},
		{Name: "no-time", Path: "/src/c"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("parseSessionList = %+v, want %+v", got, want)
	}
}

// Every pane of every session, grouped by the session it is in: a session with
// two windows is two roots, and a name holding a tab is read whole because the
// pid is taken off the end.
func TestPanePIDsAreGroupedBySession(t *testing.T) {
	got := parsePanePIDs("disp-a\t101\ndisp-a\t102\r\ndisp-a-2\t201\nodd\tname\t301\n\nno-pid\t\nbad\tx\n\t401\n")
	want := map[string][]int{
		"disp-a":    {101, 102},
		"disp-a-2":  {201},
		"odd\tname": {301},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("parsePanePIDs = %v, want %v", got, want)
	}
}

// Asked of a real server, every session answers with its pane's own process
// first and what runs under it after: the same list SessionPIDs gives for one.
func TestARealServerListsWhatRunsInEachSession(t *testing.T) {
	if !Available() {
		t.Skip("tmux not installed")
	}
	srv := Server{Socket: "disp-test-pids-" + itoa(os.Getpid())}
	t.Cleanup(func() { _ = srv.cmd("kill-server").Run() })
	for _, name := range []string{"one", "two"} {
		if err := srv.NewSession(name, t.TempDir(), "sleep 30", ""); err != nil {
			t.Fatalf("NewSession %s: %v", name, err)
		}
	}
	got := srv.PIDsBySession()
	if len(got) != 2 {
		t.Fatalf("PIDsBySession = %v, want both sessions", got)
	}
	for _, name := range []string{"one", "two"} {
		if want := srv.SessionPIDs(name); len(want) == 0 || !reflect.DeepEqual(got[name], want) {
			t.Errorf("%s: PIDsBySession has %v, SessionPIDs says %v", name, got[name], want)
		}
	}
	if (Server{Socket: "disp-test-pids-none-" + itoa(os.Getpid())}).PIDsBySession() != nil {
		t.Error("a server that is not running answered with sessions")
	}
}

// The report: on a machine whose tmux.conf makes nu the default shell, every
// dispatch sat at "starting session" for good. Handed one argument, tmux runs a
// pane's command through default-shell, nu could not parse the POSIX launch
// line, and the pane died with the server behind it — after new-session had
// returned 0. The default shell here is the extreme case, one that runs
// nothing at all: a session must survive it, because the launch line names
// its own shell.
func TestALaunchDoesNotRideTheHumansDefaultShell(t *testing.T) {
	if !Available() {
		t.Skip("tmux not installed")
	}
	tmp := t.TempDir()
	refuse := filepath.Join(tmp, "refuse-everything")
	if err := os.WriteFile(refuse, []byte("#!/bin/sh\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	conf := filepath.Join(tmp, "tmux.conf")
	if err := os.WriteFile(conf, []byte("set -g exit-empty off\nset -g default-shell "+refuse+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	srv := Server{Socket: "disp-test-shell-" + itoa(os.Getpid())}
	t.Cleanup(func() { _ = srv.cmd("kill-server").Run() })
	if out, err := exec.Command("tmux", "-L", srv.Socket, "-f", conf, "start-server").CombinedOutput(); err != nil {
		t.Fatalf("start-server: %v: %s", err, out)
	}

	if err := srv.NewSession("s", tmp, `X="posix only"; sleep 30; exec ${SHELL:-/bin/sh}`, ""); err != nil {
		t.Fatalf("NewSession: %v", err)
	}
	// The pane running its sleep is the session having survived its start; a
	// line handed to the refusing shell never gets that far.
	eventually(t, func() bool { idle, known := srv.SessionIdle("s"); return known && !idle })
	if !srv.HasSession("s") {
		t.Fatal("the session died: its command went through the server's default-shell")
	}
}

// What the record kept of a dispatch whose `nix develop` could not build its
// shell was the first line nix printed: a path being copied from
// cache.nixos.org. The prefix here prints that shape and fails, so the test is
// about which line the error says, not about nix — and the whole of what it
// printed is still there behind the line.
func TestAFailedEnvironmentSaysWhyNotWhatItFetchedFirst(t *testing.T) {
	tmp := t.TempDir()
	prefix := filepath.Join(tmp, "fake-nix-develop")
	script := `#!/bin/sh
echo "copying path '/nix/store/m65dckzfgr1lr90g5v6jx0iynnz38nsk-nss-cacert-3.115' from 'https://cache.nixos.org'..." >&2
echo "building '/nix/store/83cg2b1bhanmg31ixndnvxj8cgp4hmvl-chrome.deb.drv'..." >&2
echo "error: Cannot build '/nix/store/83cg2b1bhanmg31ixndnvxj8cgp4hmvl-chrome.deb.drv'." >&2
echo "       Reason: builder failed with exit code 1." >&2
echo "       > error: cannot download chrome.deb from any mirror" >&2
exit 1
`
	if err := os.WriteFile(prefix, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	srv := Server{Socket: "disp-test-cause-" + itoa(os.Getpid())}
	err := srv.NewSession("s", tmp, "sleep 30", prefix)
	if err == nil {
		t.Fatal("the session started under an environment that failed")
	}
	want := "tmux new-session: error: Cannot build 'chrome.deb.drv' — cannot download chrome.deb from any mirror"
	if err.Error() != want {
		t.Errorf("error =\n%q\nwant\n%q", err.Error(), want)
	}
	if out, ok := cause.Output(err); !ok || !strings.Contains(out, "copying path") {
		t.Errorf("the rest of what it printed is gone: %q", out)
	}
}
