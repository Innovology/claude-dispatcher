// Package tmux wraps the tmux CLI. tmux is the session substrate: every
// dispatcher runs as an interactive claude process inside its own tmux
// session, so sessions survive cockpit restarts and "jump in" is a plain
// attach at full fidelity.
package tmux

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"claude-dispatcher/internal/cause"
	"claude-dispatcher/internal/gcroot"
)

func Available() bool {
	_, err := exec.LookPath("tmux")
	return err == nil
}

// Server is one tmux server, addressed by its socket. Two servers are two
// separate worlds: neither can list, attach to or kill the other's sessions,
// and switch-client cannot cross between them. The zero Server is tmux's
// default socket, which is where every dispatch ran before a repo could name
// one of its own.
//
// A socket is how a repository keeps its own toolchain in front of a human.
// A pane inherits the environment of the CLIENT that asked for it — not the
// server's, and not the environment the server was started in — so which
// binaries a pane sees is decided by whoever ran the tmux command, and stays
// decided for every pane opened from that client afterwards. One server per
// repo is what keeps that answer the repo's own.
type Server struct {
	// Socket is the -L name. Empty is tmux's default socket.
	Socket string
}

// Default is "no -L": tmux's default socket, or — inside a tmux session — the
// server that session belongs to.
var Default = Server{}

// cmd builds a tmux invocation against this server.
//
// Note what is deliberately NOT here: the environment prefix a repo's sessions
// are launched under. That belongs to the two calls that spawn a pane —
// NewSession and AttachCmd — and to nothing else. On the Server it would put a
// `nix develop` evaluation behind every has-session and list-sessions, which
// the cockpit issues on every poll.
func (s Server) cmd(args ...string) *exec.Cmd {
	return s.cmdIn("", args...)
}

// cmdIn is cmd with the tmux client run under a command prefix — the repo's
// environment, when it has one. The prefix is a command and its arguments
// ("nix develop --command"), not a shell line: it is split on whitespace and
// exec'd directly, so nothing in it is quoted, globbed or expanded, and a
// prefix that is not on PATH fails the call with its own error rather than a
// shell's.
func (s Server) cmdIn(env string, args ...string) *exec.Cmd {
	if s.Socket != "" {
		args = append([]string{"-L", s.Socket}, args...)
	}
	args = append([]string{"tmux"}, args...)
	if fields := strings.Fields(env); len(fields) > 0 {
		args = append(fields, args...)
	}
	return exec.Command(args[0], args[1:]...)
}

// clientIn is cmdIn run from dir, when there is an environment prefix to run.
//
// A prefix finds its environment by looking where it stands: `nix develop` with
// no flake reference reads the flake in its working directory, searching up. So
// the client has to stand in the repo, and a process's working directory is
// wherever the human happened to start the cockpit. Started from `~`, every
// flake repo's launch died with "path /home/… does not contain a 'flake.nix'";
// started from inside another flake repo, a dispatch silently got THAT repo's
// dev shell instead of its own, which is the failure ADR 0014 exists to end.
//
// A dir that is not there is left out rather than failing the exec on a chdir:
// the prefix's own error says more than "no such file or directory" does.
func (s Server) clientIn(dir, env string, args ...string) *exec.Cmd {
	c := s.cmdIn(env, args...)
	if strings.TrimSpace(env) == "" || dir == "" {
		return c
	}
	if fi, err := os.Stat(dir); err == nil && fi.IsDir() {
		c.Dir = dir
	}
	return c
}

// starterIn is clientIn for new-session, the one command here that can start
// a server. The prefix still runs from dir, where it finds its environment, and
// then hands over to a tmux client standing in the home directory.
//
// A server stands for its whole life where the client that started it stood,
// and that was a dispatch's worktree: clientIn put it there for the prefix, and
// without a prefix it stood wherever the cockpit, or a dispatcher running the
// CLI from inside its own worktree, happened to be. A worktree is the folder
// `x` removes once its dispatch is done, and a server whose directory has gone
// opens every later pane in that dead directory, the human's own splits and
// windows included (see standIn). Measured on one machine, 2026-11-26: two of
// five servers were standing in deleted worktrees, and a third was standing in
// a branchless conversation's folder, which goes the same way when that
// conversation is finished. Home is a directory no dispatch removes.
//
// The hand-over is a fixed `/bin/sh -c 'cd "$1" && shift && exec "$@"'` after
// the prefix. Changing the client's directory before the prefix runs would
// lose the flake that `nix develop` finds by looking where it stands, and tmux
// has no flag for where its server stands. Nothing else changes: the client
// keeps the environment the prefix built, and the pane is placed by -c and by
// standIn.
func (s Server) starterIn(dir, env string, args ...string) *exec.Cmd {
	home := birthplace()
	if strings.TrimSpace(env) == "" {
		c := s.cmd(args...)
		c.Dir = home
		return c
	}
	argv := append(strings.Fields(env), "/bin/sh", "-c", `cd "$1" && shift && exec "$@"`, "sh", home)
	argv = append(argv, s.cmd(args...).Args...)
	c := exec.Command(argv[0], argv[1:]...)
	if dir != "" {
		if fi, err := os.Stat(dir); err == nil && fi.IsDir() {
			c.Dir = dir
		}
	}
	return c
}

// birthplace is where a server this package starts will stand: the home
// directory, or / when there is no home to stand in.
func birthplace() string {
	if home, err := os.UserHomeDir(); err == nil {
		if fi, err := os.Stat(home); err == nil && fi.IsDir() {
			return home
		}
	}
	return "/"
}

func (s Server) HasSession(name string) bool {
	return s.cmd("has-session", "-t", "="+name).Run() == nil
}

// ListSessions names every live session on the server, in one round trip.
// HasSession answers the same question for one name, but asking it per record
// costs a subprocess per dispatch; the opening screen wants the whole picture
// at once. No server running is not an error — it is zero sessions, which is
// exactly what a machine with nothing dispatched looks like.
func (s Server) ListSessions() []string {
	out, err := s.cmd("list-sessions", "-F", "#{session_name}").Output()
	if err != nil {
		return nil
	}
	var names []string
	for _, ln := range strings.Split(string(out), "\n") {
		if ln = strings.TrimSpace(ln); ln != "" {
			names = append(names, ln)
		}
	}
	return names
}

// NewSession starts a detached session running shellCommand in dir, with the
// tmux client itself run under env when a repo names one.
//
// shellCommand is POSIX shell, and it reaches tmux as `/bin/sh -c <command>` —
// three arguments, not one. Handed a single argument, tmux runs it through its
// `default-shell`, which is the human's to set and need not be a POSIX shell at
// all: a tmux.conf that makes nu the default shell hands nu
// `CLAUDE_DISPATCHER_ID=… claude "$(cat …)"; exec ${SHELL}`, nu refuses to
// parse it, the pane dies in milliseconds, the server exits with its last
// session — and new-session has already returned 0, so the launch reported
// success for a dispatcher that never ran. Measured on tmux 3.7b with such a
// config: every dispatch sat at "starting session" for good. Given more than one
// argument tmux (3.0 and later) execs them directly, so the command is parsed by
// the shell it was written for whatever the human's shell is.
//
// env wraps the CLIENT, not shellCommand — `nix develop --command tmux …`, not
// `tmux … "nix develop --command claude …"`. Both put the repo's binaries on
// the session's PATH, and only this one leaves the pane running the plain
// `sh -c "… claude …"` that SessionIdle reads to decide whether claude has
// ended. Wrapping the command instead makes the launcher the pane's foreground
// process, and a pane whose command is not a shell is taken at its word as
// busy — for ever, since the launcher never exits.
//
// A failure says why in one line and keeps the rest (cause.Error). With env
// set, what failed is usually the environment and not tmux at all, and `nix
// develop` building a shell prints every path it copies and every derivation
// it builds before the error — 883 lines, measured, of which the first was the
// one the record kept: "copying path '…-nss-cacert-3.115' from
// 'https://cache.nixos.org'...".
//
// And the command changes into dir itself (standIn): `-c dir` alone is not
// where the pane starts once the server's own directory has gone. And a server
// this starts stands in the home directory (starterIn), not in the worktree it
// was started for, so removing that worktree cannot leave the server there.
//
// A `nix develop` env that keeps its shell as a GC root (--profile, ADR 0042)
// is tended on both sides of the run: nix will not make the folder it writes
// the profile into, and a shell that changed leaves the generation it replaced
// rooted until somebody drops it (gcroot.Tend). A profile it cannot keep is
// left out of the run, so a root that cannot be kept never costs the session.
func (s Server) NewSession(name, dir, shellCommand, env string) error {
	env = gcroot.Tend(env)
	out, err := s.starterIn(dir, env, "new-session", "-d", "-s", name, "-c", dir, "--", "/bin/sh", "-c", standIn(dir, shellCommand)).CombinedOutput()
	gcroot.Tend(env)
	if err != nil {
		return cause.Failed("tmux new-session", out, err)
	}
	s.EnsureDetachKey()
	s.SetStatusHint(name)
	return nil
}

// standIn is shellCommand run from dir by a cd of its own, not by -c alone.
//
// -c is a request the server carries out, and a server whose own working
// directory has been deleted does not carry it out. Measured on tmux 3.7b:
// once that directory was removed, every pane the server opened started in it,
// whatever -c said — new-session and new-window, the argv form and the
// one-string form alike — and `-e PWD=…` changed only what the pane was told,
// not where it stood. Nothing reports it: new-session returns 0 and the session
// lists the right path, while claude, which will not start anywhere it cannot
// getcwd, prints "The current directory no longer exists" and exits to the
// shell, and nu then complains about $PWD at every prompt. A server stands
// wherever the client that started it stood (see starterIn), which was the
// first dispatch's worktree — the folder that dispatch's `x` removes — so on a
// real machine (player-app's server, 2026-11-26) every dispatch after that one
// came up dead in the folder of a dispatch long finished.
//
// The cd runs inside the pane, once it exists, where the server's directory has
// no say. `|| exit` because a directory that is not there must end the pane
// rather than start claude wherever it happened to land; the launch sweep then
// retires the record as a session that ended before claude reported in.
func standIn(dir, shellCommand string) string {
	if dir == "" {
		return shellCommand
	}
	return "cd " + shellQuote(dir) + " || exit; " + shellCommand
}

// shellQuote single-quotes s for a POSIX shell.
func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// SetStatusHint puts the way home in the session's status line. Note the
// trailing colon: set-option rejects the "=name" exact-match form that
// attach/kill accept.
func (s Server) SetStatusHint(name string) {
	_ = s.cmd("set-option", "-t", name+":", "status-right",
		` Ctrl-\ → back to dispatch `).Run()
}

// EnsureDetachKey binds Ctrl-\ (prefix-free, server-wide) to detach. The
// default Ctrl-b d is a timed sequence that trips people up — holding Ctrl
// for the whole chord gets silently swallowed by tmux. One chord instead.
func (s Server) EnsureDetachKey() {
	_ = s.cmd("bind-key", "-n", `C-\`, "detach-client").Run()
}

// EnsureFocusEvents asks tmux to pass focus in and out through to the programs
// it hosts. tmux ships with it off, and without it a cockpit running inside
// tmux is never told when its own pane comes back to the front — which is the
// only notice it gets that the human has returned from a session it switched
// them to, because switch-client exits at the moment they leave rather than the
// moment they come back (see AttachSwitches). Set server-wide, like the detach
// key, so it covers the cockpit's client and not just the sessions we start.
func (s Server) EnsureFocusEvents() {
	_ = s.cmd("set-option", "-g", "focus-events", "on").Run()
}

// AttachSwitches reports whether AttachCmd moves the human to another client
// instead of taking this terminal over until they detach — which decides
// whether that command's exit means "they are back" or "they have just left".
func (s Server) AttachSwitches() bool { return currentSocket() == s.socketName() }

// socketName is the socket this server is addressed by, spelled the way $TMUX
// spells it: the default server's socket file is itself named "default".
func (s Server) socketName() string {
	if s.Socket != "" {
		return s.Socket
	}
	// The zero Server passes no -L, and a bare tmux talks to $TMUX's server
	// when there is one. So inside a session its socket is that session's,
	// and only outside one is it the socket literally named "default".
	if cur := currentSocket(); cur != "" {
		return cur
	}
	return "default"
}

// currentSocket is the socket of the tmux server this process is running
// inside, or "" when it is not inside one at all. $TMUX is
// "<socket path>,<pid>,<session id>", and the socket file's base name is what
// -L names it.
func currentSocket() string {
	path, _, _ := strings.Cut(os.Getenv("TMUX"), ",")
	if path == "" {
		return ""
	}
	return filepath.Base(path)
}

func (s Server) KillSession(name string) error {
	return s.cmd("kill-session", "-t", "="+name).Run()
}

// shellCommands are the pane commands that mean "nothing is running here": the
// shell a dispatch session drops to once claude exits (see launchCommand). A
// login shell reports as "-bash", hence the leading dash trim in paneIdle. That
// shell is whatever the human uses, so the shells that are not POSIX count
// too: a pane parked at nu after claude exits is as idle as one parked at bash.
var shellCommands = map[string]bool{
	"sh": true, "bash": true, "zsh": true, "fish": true,
	"dash": true, "ksh": true, "csh": true, "tcsh": true, "login": true,
	"nu": true, "xonsh": true, "elvish": true,
}

// learnedShells are shells this machine turned out to use that the list above
// does not name: the one config.toml asked for, and the `default-shell` of a
// server we have had to ask. A hardcoded list cannot be complete — a shell can
// be a wrapper script with any name at all — and the cost of missing one is not
// cosmetic: an unrecognised pane reads as busy for ever, so the session is
// never reclaimed, Resume refuses to reopen it and a second dispatch of that
// feature is refused with it. Learning the name we ourselves launched, or the
// one tmux says it launches, closes that by construction.
var (
	learnedMu     sync.RWMutex
	learnedShells = map[string]bool{}
)

// KnowShell teaches the idle check a shell, named by path or by command.
func KnowShell(shell string) {
	name := shellName(shell)
	if name == "" {
		return
	}
	learnedMu.Lock()
	defer learnedMu.Unlock()
	learnedShells[name] = true
}

// shellName is the bare command a shell reports as: no directory, and no
// leading dash, which is how a login shell announces itself.
func shellName(shell string) string {
	s := strings.TrimSpace(shell)
	if s == "" {
		return ""
	}
	return strings.TrimPrefix(filepath.Base(s), "-")
}

// paneIdle reports whether a pane's current command is a shell waiting for
// input rather than a process doing something.
func paneIdle(cmd string) bool {
	name := shellName(cmd)
	if shellCommands[name] {
		return true
	}
	learnedMu.RLock()
	defer learnedMu.RUnlock()
	return learnedShells[name]
}

// askedDefaultShell are the servers whose default-shell we have read. Only a
// successful read is recorded, so a server that was not running when we asked
// is asked again rather than written off.
var askedDefaultShell sync.Map

// learnDefaultShell asks this server what it launches panes with and adds that
// to the known shells. It is called only when a pane is showing a command we do
// not recognise, which is the one case where the answer can change a verdict,
// and at most once per server per run: `default-shell` is a global option on a
// server that already loaded the human's config, and polling it per sweep would
// be the "never poll below the poll" rule broken for an answer that does not
// move.
func (s Server) learnDefaultShell() {
	if _, done := askedDefaultShell.Load(s.Socket); done {
		return
	}
	out, err := s.cmd("show", "-gv", "default-shell").Output()
	if err != nil {
		return
	}
	askedDefaultShell.Store(s.Socket, true)
	KnowShell(string(out))
}

// SessionIdle reports whether every pane of a session is sitting at a shell
// with nothing running under it — that is, whether the claude process it was
// launched with has ended.
//
// known is false when we could not answer (no such session, no tmux, no
// readable process table). The distinction matters to the caller: "idle"
// licenses reusing the session — Resume kills it, Launch stops treating the
// record as live — and "unknown" must never be read as either.
//
// `#{pane_current_command}` alone cannot answer this, and reading it as if it
// could is why every session we start looked idle while claude was running in
// it. A session is launched as `/bin/sh -c "… claude …; exec <shell>"`, and a
// non-interactive shell has no job control, so claude never gets a process
// group of its own: the pane's foreground group leader stays the shell, and
// tmux dutifully reports "zsh". Measured on a live dispatcher — pane_pid 51122
// reporting "zsh" with claude running as its child, pid 51136.
//
// The child is the answer. A shell-looking pane is idle only if nothing is
// running under it; once claude exits, `exec` replaces that same shell with the
// login shell, which sits there childless. A pane tmux can name a real command
// for is still taken at its word (that is the same question, already answered),
// so nothing is lost where job control does apply.
func (s Server) SessionIdle(name string) (idle, known bool) {
	out, err := s.cmd("list-panes", "-t", "="+name, "-F", "#{pane_pid} #{pane_current_command}").Output()
	if err != nil {
		return false, false
	}
	panes := parsePanes(string(out))
	// A command we cannot place is the only reason to ask the server anything:
	// it is either something running (the answer stands) or a shell nobody told
	// us about (the answer is wrong, and asking fixes it for good).
	for _, p := range panes {
		if !paneIdle(p.cmd) {
			s.learnDefaultShell()
			break
		}
	}
	return panesIdle(panes, processParents)
}

// panesIdle is SessionIdle's verdict, over what was read rather than over what
// it took to read it — the seam the tests drive, since a real answer needs a
// tmux server and a process of our own to be the child.
func panesIdle(panes []pane, parentsOf func() map[string]bool) (idle, known bool) {
	if len(panes) == 0 {
		return false, false
	}
	var parents map[string]bool // read at most once, and only if it is needed
	for _, p := range panes {
		if !paneIdle(p.cmd) {
			return false, true
		}
		if parents == nil {
			if parents = parentsOf(); parents == nil {
				// A shell in the foreground and no way to see what is under it
				// is exactly the case this function must not guess at.
				return false, false
			}
		}
		if parents[p.pid] {
			return false, true
		}
	}
	return true, true
}

// SessionPIDs is every process running in a session's panes: the pane's own
// process first, then everything descended from it, nearest first.
//
// It exists for adoption, which has to learn which Claude Code conversation a
// session is running. The pane's process is a shell, so the answer is always a
// child of it — the same reason SessionIdle reads the process table rather
// than the pane's command. Best-effort by the same rule as everything else
// here: an unreadable process table is an empty list, never a wrong one.
func (s Server) SessionPIDs(name string) []int {
	out, err := s.cmd("list-panes", "-t", "="+name, "-F", "#{pane_pid}").Output()
	if err != nil {
		return nil
	}
	var roots []int
	for _, ln := range strings.Split(string(out), "\n") {
		if pid, err := strconv.Atoi(strings.TrimSpace(ln)); err == nil && pid > 0 {
			roots = append(roots, pid)
		}
	}
	return append(roots, descendants(roots, childTable())...)
}

// PIDsBySession is SessionPIDs for every session on the server at once: each
// session's name, with every process running in its panes. One list-panes and
// one read of the process table, however many sessions there are, because the
// question it serves — "is this conversation already running somewhere on
// this server?" — has to ask all of them.
//
// A server that is not running answers nothing, and so does an unreadable
// process table past the panes' own processes: the same best-effort rule.
func (s Server) PIDsBySession() map[string][]int {
	out, err := s.cmd("list-panes", "-a", "-F", "#{session_name}\t#{pane_pid}").Output()
	if err != nil {
		return nil
	}
	roots := parsePanePIDs(string(out))
	if len(roots) == 0 {
		return nil
	}
	kids := childTable()
	all := make(map[string][]int, len(roots))
	for name, pids := range roots {
		all[name] = append(pids, descendants(pids, kids)...)
	}
	return all
}

// parsePanePIDs reads list-panes -a output of name<TAB>pane_pid into each
// session's pane processes. The pid is taken off the END, so a session name
// holding a tab of its own is still read whole.
func parsePanePIDs(out string) map[string][]int {
	roots := map[string][]int{}
	for _, ln := range strings.Split(out, "\n") {
		ln = strings.TrimRight(ln, "\r")
		i := strings.LastIndexByte(ln, '\t')
		if i <= 0 {
			continue
		}
		pid, err := strconv.Atoi(strings.TrimSpace(ln[i+1:]))
		if err != nil || pid <= 0 {
			continue
		}
		roots[ln[:i]] = append(roots[ln[:i]], pid)
	}
	return roots
}

// childTable is the process table as parent → children, nil when it could not
// be read. One read, because a session's panes are asked about together.
//
// `ps -ax -o pid=,ppid=` is the portable spelling: it is the same on macOS and
// on the Linux distributions this runs under. pgrep -P would be shorter and is
// not dependable — under a sandboxed process table it reports no children for a
// parent that plainly has one, which is the exact wrong answer here.
func childTable() map[int][]int {
	out, err := exec.Command("ps", "-ax", "-o", "pid=,ppid=").Output()
	if err != nil {
		return nil
	}
	kids := map[int][]int{}
	for _, ln := range strings.Split(string(out), "\n") {
		f := strings.Fields(ln)
		if len(f) < 2 {
			continue
		}
		pid, err1 := strconv.Atoi(f[0])
		ppid, err2 := strconv.Atoi(f[1])
		if err1 == nil && err2 == nil {
			kids[ppid] = append(kids[ppid], pid)
		}
	}
	return kids
}

// descendants walks the table breadth-first from roots. Breadth-first because
// the process we are looking for is usually the pane shell's own child, and
// the first match wins.
func descendants(roots []int, kids map[int][]int) []int {
	seen := map[int]bool{}
	for _, r := range roots {
		seen[r] = true
	}
	var out []int
	for queue := roots; len(queue) > 0; {
		var next []int
		for _, pid := range queue {
			for _, kid := range kids[pid] {
				if seen[kid] {
					continue // a cycle cannot happen in a process table, but a bad read can
				}
				seen[kid] = true
				out = append(out, kid)
				next = append(next, kid)
			}
		}
		queue = next
	}
	return out
}

// pane is one line of the list-panes read: the process tmux started for the
// pane, and what tmux believes is running in it.
type pane struct{ pid, cmd string }

func parsePanes(out string) []pane {
	var ps []pane
	for _, ln := range strings.Split(out, "\n") {
		f := strings.Fields(ln)
		if len(f) < 2 {
			continue
		}
		ps = append(ps, pane{pid: f[0], cmd: f[1]})
	}
	return ps
}

// processParents is the set of pids that have at least one live child, from
// childTable. nil when the table could not be read, which callers must treat
// as "unknown" rather than as "no children".
func processParents() map[string]bool {
	kids := childTable()
	if len(kids) == 0 {
		return nil // a process table with no processes in it is a failed read
	}
	parents := make(map[string]bool, len(kids))
	for ppid := range kids {
		parents[strconv.Itoa(ppid)] = true
	}
	return parents
}

// AttachCmd returns the command that hands the terminal over to a session.
// Inside a client of THIS server we switch rather than nest; a client of
// another server has to attach, because switch-client cannot cross servers —
// which is also the honest outcome, since that attach runs in the cockpit's own
// pane and exits when the human detaches, the one shape the caller already
// knows how to wait for.
//
// env matters here for the same reason it matters at launch: every pane the
// human opens after they arrive — a split, a new window — takes its PATH from
// the client they arrived through. Attaching without it hands them a session
// whose next pane cannot see the toolchain the first one was given.
//
// And it runs from the session's own directory, for the reason on clientIn —
// asked of tmux rather than passed in, so a session the human started
// themselves is covered as well as one a record describes.
//
// A profile the env keeps its shell under is readied first, as at launch
// (gcroot.Tend): the command runs as soon as it is handed back. One it cannot
// keep is left out, as at launch.
func (s Server) AttachCmd(name, env string) *exec.Cmd {
	env = gcroot.Tend(env)
	var dir string
	if strings.TrimSpace(env) != "" {
		dir = s.sessionPath(name)
	}
	if s.AttachSwitches() {
		return s.clientIn(dir, env, "switch-client", "-t", "="+name)
	}
	return s.clientIn(dir, env, "attach-session", "-t", "="+name)
}

// sessionPath is the directory a session was started in, "" when tmux cannot
// say. It lists rather than asks for the one session: `display-message -t
// =name` prints an empty path on tmux 3.7b, and `-t name:` matches by prefix,
// so the exact match is made here instead.
func (s Server) sessionPath(name string) string {
	for _, si := range s.SessionList() {
		if si.Name == name {
			return si.Path
		}
	}
	return ""
}

// SendKeys types text into the session and presses Enter, as if at the prompt.
//
// The target is "=name:" — the session's current pane — not the "=name" every
// session-level command here takes: send-keys wants a pane, and tmux (3.7b,
// measured) answers "=name" with "can't find pane", so the plain form typed
// nothing, ever, and the reply that used it said it had. The text goes with -l
// and after --, so it is typed as written: without them tmux looks each
// argument up as a key name first, and a reply of "Enter", "Up" or "C-c" would
// be pressed rather than typed, and one starting with "-" read as a flag.
// Enter is its own call because it is the one argument that must be a key.
//
// Only into a session of one pane. "The current pane" is whatever the human
// has in front of them, and an adopted session is theirs, with windows of its
// own: with vim in front and claude waiting in another window, the text and
// its Enter landed in vim — or in a shell, as a command. Which pane holds
// claude is not something tmux says, so with more than one nothing is typed.
func (s Server) SendKeys(name, text string) error {
	out, err := s.cmd("list-panes", "-s", "-t", "="+name, "-F", "#{pane_id}").CombinedOutput()
	if err != nil {
		return sendErr(out, err)
	}
	if n := len(strings.Fields(string(out))); n != 1 {
		return fmt.Errorf("%s has %d panes and nothing says which is claude's — answer it there", name, n)
	}
	target := "=" + name + ":"
	if out, err := s.cmd("send-keys", "-t", target, "-l", "--", text).CombinedOutput(); err != nil {
		return sendErr(out, err)
	}
	if out, err := s.cmd("send-keys", "-t", target, "Enter").CombinedOutput(); err != nil {
		return sendErr(out, err)
	}
	return nil
}

// sendErr carries tmux's own words when it gave any.
func sendErr(out []byte, err error) error {
	if msg := strings.TrimSpace(string(out)); msg != "" {
		return errors.New(msg)
	}
	return err
}

// UniqueName returns base, or base-2, base-3, … if a session already exists.
func (s Server) UniqueName(base string) string {
	name := base
	for i := 2; s.HasSession(name); i++ {
		name = fmt.Sprintf("%s-%d", base, i)
	}
	return name
}

// ---- finding the servers ----------------------------------------------------

// SocketDir is where tmux keeps its sockets: one directory per user under
// TMUX_TMPDIR, or /tmp when that is unset. It is tmux's own rule, and it has to
// be ours too — the sockets we are looking for were made by somebody else's
// tmux (a per-project shell wrapper, a hand-started server), so the only way to
// find them is to look where tmux itself would have put them.
func SocketDir() string {
	dir := os.Getenv("TMUX_TMPDIR")
	if dir == "" {
		dir = "/tmp"
	}
	return filepath.Join(dir, fmt.Sprintf("tmux-%d", os.Getuid()))
}

// Servers is every tmux server with a socket on this machine, by socket name.
//
// A socket FILE is not a server: the file outlives the process that made it, so
// a reboot or a killed server leaves one behind (on an ext4 /tmp it can sit
// there for months). Every name here is therefore a candidate, and only asking
// it settles whether anything is listening — which SessionList does, safely: a
// dead socket makes list-sessions error out, and it does NOT start a server.
// Only new-session does that.
//
// The server a bare tmux reaches is the zero Server, spelled "" as every
// record made without a socket spells it, not by its file's name ("default",
// or $TMUX's): a session claimed at ("", name) listed at ("default", name)
// matched no claim, and every dispatcher on that server read as one of the
// human's own, offered for adoption a second time.
//
// Sorted, so what a load produces never depends on the order a directory
// happened to be read in.
func Servers() []Server {
	entries, err := os.ReadDir(SocketDir())
	if err != nil {
		return nil
	}
	bare := Server{}.socketName()
	var out []Server
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		if e.Name() == bare {
			out = append(out, Server{})
			continue
		}
		out = append(out, Server{Socket: e.Name()})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Socket < out[j].Socket })
	return out
}

// SessionInfo is one session on a server: what it is called, the directory it
// was started in, and when it was created.
//
// The path is what makes a session attributable. A session this cockpit did not
// start carries no record and no dispatcher id, so the only thing tying it to a
// repository is where it is working — and `#{session_path}` is that, straight
// from tmux, for free in the listing we are already making.
//
// The creation time is what tells two sessions at one address apart. A name is
// free again the moment its session ends, and a per-project wrapper names every
// session it makes after the repo and the branch, so the session under a name
// today need not be the one a record took hold of last week. Whole seconds, as
// tmux keeps it; zero where it could not be read.
type SessionInfo struct {
	Name    string
	Path    string
	Created time.Time
}

// SessionList is every session on this server with the directory it runs in.
// A server that is not there lists nothing, which is not an error anyone acts
// on: it is what a socket file whose server has gone looks like.
func (s Server) SessionList() []SessionInfo {
	out, err := s.cmd("list-sessions", "-F", "#{session_name}\t#{session_path}\t#{session_created}").Output()
	if err != nil {
		return nil
	}
	return parseSessionList(string(out))
}

// parseSessionList reads list-sessions output of name<TAB>path<TAB>created.
// The time is taken off the END, so a path holding a tab of its own is still
// read whole, and a row without one is a name and a path with no time known.
func parseSessionList(out string) []SessionInfo {
	var sessions []SessionInfo
	for _, ln := range strings.Split(out, "\n") {
		name, rest, ok := strings.Cut(strings.TrimRight(ln, "\r"), "\t")
		if !ok || strings.TrimSpace(name) == "" {
			continue
		}
		var created time.Time
		if i := strings.LastIndexByte(rest, '\t'); i >= 0 {
			if sec, err := strconv.ParseInt(strings.TrimSpace(rest[i+1:]), 10, 64); err == nil && sec > 0 {
				rest, created = rest[:i], time.Unix(sec, 0)
			}
		}
		sessions = append(sessions, SessionInfo{Name: name, Path: strings.TrimSpace(rest), Created: created})
	}
	return sessions
}
