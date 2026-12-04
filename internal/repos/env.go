package repos

// env.go answers the two questions that decide where a repository's dispatchers
// run and what they can see: which supervisor server their sessions live on,
// and what command those sessions are launched under.
//
// Both are properties of the REPOSITORY, not of the machine and not of the
// product. A product is a grouping lens over repos that may have nothing in
// common but a goal; its members can be a Go service, a Node app and a flake,
// and each has to bring its own. See docs/adr/0014.

import (
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"claude-dispatcher/internal/config"
	"claude-dispatcher/internal/gcroot"
	"claude-dispatcher/internal/state"
)

// NixDevelop is the command a flake repo's sessions are launched under.
//
// --command runs the rest INSIDE the dev shell, which is what puts the flake's
// binaries on the session's PATH. --no-write-lock-file is there because a repo
// with a flake and no flake.lock would otherwise have one written by whichever
// dispatch happened to start first — into that dispatch's worktree, where it
// lands in the feature's diff and in the provenance every effort and shipping
// figure is read from. A dispatch may read a repo's inputs; it does not get to
// decide them.
const NixDevelop = "nix develop --no-write-lock-file --command"

// socketFor is the supervisor server a repo's sessions live on.
//
// The default is the repo's own name — which is the name git knows it by, not
// its folder (see repoName) — so that every repo is its own server without
// anybody configuring anything. A human who already keeps per-project servers
// of their own names theirs in [sockets], because a socket name is a label
// chosen outside the repository and there is nothing inside it to read.
func socketFor(cfg *config.Config, name string) string {
	if cfg != nil {
		if s, ok := cfg.Sockets[name]; ok {
			return strings.TrimSpace(s)
		}
	}
	return name
}

// envFor is the command prefix a repo's sessions are launched under.
//
// A checkout with a flake.nix, on a machine whose nix runs flakes, is a repo
// that has said where its toolchain comes from — so we use it, and nobody types
// anything. The second half of that is not optional: plenty of repos carry a
// flake as an optional convenience, and on a machine without a nix that runs
// flakes (nixAvailable), launching under one would turn every dispatch into a
// launch that dies. This is the same rule the mode
// and model flags follow — what we cannot vouch for, we do not pass.
//
// An explicit [session_env] entry wins, including an empty one, which is how a
// flake with no devShell (nix develop fails outright) is told to stop trying.
func envFor(cfg *config.Config, name, checkout string) string {
	if cfg != nil {
		if e, ok := cfg.SessionEnv[name]; ok {
			return strings.TrimSpace(e)
		}
	}
	if checkout == "" || !hasFlake(checkout) || !nixAvailable() {
		return ""
	}
	return NixDevelop
}

// EnvIn is env made to work from dir, the directory a session actually runs
// in, given that it was resolved for checkout.
//
// The flake that decided env was the CHECKOUT's — the one the repo's row reads
// — and a session runs somewhere else: a worktree cut from the remote's
// default, or from a ROOT the human named. Those need not carry the same
// files. Reported on playerpulse, whose flake is on `dev` and not on `main`:
// the dispatch was cut from origin/main, `nix develop` stood in a worktree
// with no flake.nix, searched up, found nothing, and the session never
// started. A flake in dir is still the one used — it is the code being worked
// on, and a branch may change its own toolchain — but where dir has none, the
// checkout's is named outright rather than searched for, so the dispatch gets
// the repo's environment as the human runs it.
//
// Only the bare NixDevelop is rewritten: an explicit [session_env] says what
// it means and is passed as written. The reference is a plain path unless it
// holds whitespace, which the env string is split on (tmux.cmdIn), and then a
// git+file URL with the path escaped.
//
// And a `nix develop` is made to keep what it builds (ADR 0042): run without
// --profile it registers no GC root, so the shell lasts only while a running
// process holds it, and a collection deletes the shell of every repo with no
// session open. It is given dir's profile under roots — dir, the checkout the
// session stands in, because that is what a profile is kept for and what the
// sweep reads back — unless it names one of its own, and nothing else is
// changed. The profile goes on the record with the rest of the prefix, so
// resume and attach run the same one: dir is the record's worktree, which a
// resume puts back at the same path.
func EnvIn(env, checkout, dir, roots string) string {
	return gcroot.Keep(envFrom(env, checkout, dir), roots, dir)
}

// envFrom is EnvIn's first half: env made to find its flake from dir. A
// profile already in env is set aside while it is read and kept, because a
// record launched with one is still the bare NixDevelop when it is resumed into
// a worktree that has lost its flake.
func envFrom(env, checkout, dir string) string {
	bare, profile := gcroot.Cut(env)
	if bare != NixDevelop || dir == "" || checkout == "" || hasFlake(dir) || !hasFlake(checkout) {
		return env
	}
	ref := checkout
	if strings.ContainsAny(ref, " \t\n") {
		ref = (&url.URL{Scheme: "git+file", Path: checkout}).String()
	}
	return gcroot.With("nix develop "+ref+" --no-write-lock-file --command", profile)
}

// GCRootsFor is the directory a repo's dev shells are kept in as nix GC roots:
// config's gc_roots, else the state directory's own.
//
// It is one directory for every repo rather than a table, because what is
// kept there is keyed by checkout, and a checkout's path already says which
// repo it is. It is a setting at all so that it can be a folder the human's
// own tooling keeps its roots in too (see config.Config.GCRoots).
func GCRootsFor(cfg *config.Config) string {
	if p := cfg.GCRootsPath(); p != "" {
		return p
	}
	return state.GCRootsDir()
}

// shellFor is the interactive shell a dispatch pane drops to once claude
// exits, or "" for "ask the session's own tmux server".
//
// It is global rather than per-repo, and deliberately so: a shell is a property
// of the human at the keyboard, not of the code they are dispatching into. The
// repo carries it anyway (Repo.Shell) because the launch reads everything it
// needs off the repo, which is also what makes a [shells] table a one-line
// change here if a repo ever needs its own.
func shellFor(cfg *config.Config) string {
	if cfg == nil {
		return ""
	}
	return strings.TrimSpace(cfg.Shell)
}

// worktreeLayoutFor is the directory a dispatch's own checkout is cut in and
// what its folder is called there before the feature's slug, or "" for the
// state directory this tool keeps its own under.
//
// Two layouts have a place for one, and both are read off what git already
// lists rather than assumed:
//
//   - A project: the folder the checkouts share, holding the common git dir
//     (`<project>/.bare`) with `main` and every branch beside it. The checkout
//     is `<project>/<slug>`.
//   - A clone whose worktrees sit beside it: `<dir>/app`, with `<dir>/app-login`
//     and `<dir>/app-billing` registered as its worktrees. The checkout is
//     `<dir>/app-<slug>`, named the way the human's are. playerpulse grew
//     twenty of these, and while only the first layout counted, its dispatches
//     were the one checkout of it that lived somewhere else.
//
// A clone with no such worktree stays in the state directory: its parent is
// wherever the human keeps their repositories, and cutting into it would be
// scattering folders through somebody's source directory rather than joining a
// convention they already keep. One worktree made that way is the convention.
func worktreeLayoutFor(cfg *config.Config, gitDir string, wts []Worktree) (root, prefix string) {
	if !cfg.WorktreesBesideProject() || gitDir == "" {
		return "", ""
	}
	if filepath.Base(gitDir) != ".git" {
		return filepath.Dir(gitDir), ""
	}
	for _, w := range wts {
		if !w.Main {
			continue
		}
		if sep := siblingSeparator(w.Path, wts); sep != "" {
			return filepath.Dir(w.Path), filepath.Base(w.Path) + sep
		}
	}
	return "", ""
}

// siblingSeparator is what joins a clone's name to the names of its worktrees
// beside it — "-" for `app-login` next to `app`, the commonest where they
// differ — or "" when none sit there. A worktree anywhere else (Claude Code's
// `.claude/worktrees/…` inside the clone, the state directory, one made by
// hand in /tmp) says nothing about this layout.
func siblingSeparator(clone string, wts []Worktree) string {
	parent, base := filepath.Dir(clone), filepath.Base(clone)
	seps := []string{"-", "_", "."}
	count := map[string]int{}
	for _, w := range wts {
		if w.Main || filepath.Dir(w.Path) != parent {
			continue
		}
		name := filepath.Base(w.Path)
		for _, sep := range seps {
			if len(name) > len(base+sep) && strings.HasPrefix(name, base+sep) {
				count[sep]++
				break
			}
		}
	}
	best := ""
	for _, sep := range seps {
		if count[sep] > count[best] {
			best = sep
		}
	}
	return best
}

// branchPrefixFor is what this repo's dispatch branches start with, or nil for
// the default. nil rather than a resolved string, so a Repo nobody configured
// — a test's, a demo's — still cuts `feature/…` rather than a bare slug: the
// two answers must not share the zero value when one of them is "no prefix".
func branchPrefixFor(cfg *config.Config) *string {
	if cfg == nil || cfg.BranchPrefix == nil {
		return nil
	}
	p := strings.TrimSpace(*cfg.BranchPrefix)
	return &p
}

func hasFlake(checkout string) bool {
	_, err := os.Stat(filepath.Join(checkout, "flake.nix"))
	return err == nil
}

// nixAvailable reports a nix that can run `nix develop` on a flake, read once.
// Discover runs on every load, over every repo in the portfolio, and this
// answer cannot change while the cockpit is open in any way that matters more
// than asking would cost.
//
// A nix binary is not enough. Flakes and the `nix` command are experimental
// features, off by default in the installer most people use on macOS and on
// Linux outside NixOS, and there `nix develop` refuses before it starts — every
// dispatch and every jump-in for a repo carrying a flake.nix would fail, on a
// machine whose owner never asked for nix to be involved. So the features are
// asked for (`nix config show experimental-features`, which itself fails when
// the nix command is off). Determinate Nix ships flakes as stable rather than
// experimental, so its build counts whatever that list says.
var nixAvailable = sync.OnceValue(func() bool {
	if _, err := exec.LookPath("nix"); err != nil {
		return false
	}
	out, err := exec.Command("nix", "config", "show", "experimental-features").Output()
	if err != nil {
		// Before nix 2.20 (NixOS 23.11 ships 2.18) the command is `nix
		// show-config`, which takes no name and prints every setting.
		all, err := exec.Command("nix", "show-config").Output()
		if err != nil {
			return false
		}
		out = []byte(configValue(string(all), "experimental-features"))
	}
	version, _ := exec.Command("nix", "--version").Output()
	return flakesOn(string(out), string(version))
})

// configValue is one setting's value out of `nix show-config`'s
// "name = value" lines, "" when it is not there.
func configValue(all, name string) string {
	for _, ln := range strings.Split(all, "\n") {
		k, v, ok := strings.Cut(ln, "=")
		if ok && strings.TrimSpace(k) == name {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

// flakesOn reads the two answers nixAvailable asks for: the enabled features,
// and the version line, which names Determinate Nix where it is that build.
func flakesOn(features, version string) bool {
	if strings.Contains(version, "Determinate") {
		return true
	}
	f := strings.Fields(features)
	return slices.Contains(f, "flakes") && slices.Contains(f, "nix-command")
}
