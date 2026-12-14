//go:build !windows

package gcroot

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// A checkout's folder is its path with every "/" as "%" — byte for byte what a
// human's own helper writes, which is the whole reason the two can share a
// directory — and it reads back as the same path.
func TestACheckoutIsNamedByItsPathAndReadsBack(t *testing.T) {
	const checkout = "/home/you/Dev_Projects/claude-dispatcher/main"
	name, ok := encode(checkout)
	if !ok || name != "%home%you%Dev_Projects%claude-dispatcher%main" {
		t.Fatalf("encode(%q) = %q, %v", checkout, name, ok)
	}
	if back, ok := decode(name); !ok || back != checkout {
		t.Errorf("decode(%q) = %q, %v, want the checkout back", name, back, ok)
	}
	// The same checkout spelled untidily is the same folder.
	if again, _ := encode(checkout + "/"); again != name {
		t.Errorf("a trailing slash named another folder: %q", again)
	}
}

// A path that would not read back as itself is not rooted at all, because the
// sweep decides by reading the name back: a checkout called "50%off" would
// decode to "50/off", be found missing, and lose its root while alive.
func TestACheckoutThatWouldNotReadBackIsNotEncoded(t *testing.T) {
	for _, p := range []string{"", "relative/path", "/", "/home/you/50%off"} {
		if name, ok := encode(p); ok {
			t.Errorf("encode(%q) = %q; it cannot be read back, so it must not be written", p, name)
		}
	}
}

// Only a name encode could have written is a root folder: a sweep reads every
// folder in a directory that may be shared, and leaves anything else alone.
func TestOnlyAnEncodedNameDecodes(t *testing.T) {
	for _, name := range []string{"home%you", "notes", "%", "%home%%you", "%home%you%", "%home%..%etc", "%.."} {
		if c, ok := decode(name); ok {
			t.Errorf("decode(%q) = %q; encode never writes that name", name, c)
		}
	}
}

func TestAProfileIsKeptOnlyWhereItCanBe(t *testing.T) {
	roots := t.TempDir()
	if got, want := Profile(roots, "/src/app/login"), filepath.Join(roots, "%src%app%login", "profile"); got != want {
		t.Errorf("Profile = %q, want %q", got, want)
	}
	for _, tc := range []struct{ name, roots, checkout string }{
		{"no roots", "", "/src/app"},
		// nix would read a relative profile from where the client stands, which
		// is the worktree: the root would land in the feature's diff.
		{"relative roots", "gcroots", "/src/app"},
		{"unencodable checkout", roots, "/src/50%off"},
		// The env prefix is split on whitespace, so a path holding any cannot
		// be passed in it.
		{"space in the checkout", roots, "/src/my app"},
		{"space in the roots", "/tmp/my roots", "/src/app"},
		// The whole path is one folder's name, and a folder's name has a limit.
		{"a name longer than a folder can be called", roots, "/" + strings.Repeat("a", nameMax)},
	} {
		if got := Profile(tc.roots, tc.checkout); got != "" {
			t.Errorf("%s: Profile = %q, want none", tc.name, got)
		}
	}
}

// The injection rules. A `nix develop` that names no profile is given one,
// whatever else it says; anything else is passed as written.
func TestKeepGivesANixDevelopThatNamesNoProfileOne(t *testing.T) {
	roots := t.TempDir()
	const checkout = "/src/app/login"
	p := Profile(roots, checkout)
	for _, tc := range []struct{ name, env, want string }{
		{"the default",
			"nix develop --no-write-lock-file --command",
			"nix develop --profile " + p + " --no-write-lock-file --command"},
		{"the checkout's flake named outright",
			"nix develop /src/app/main --no-write-lock-file --command",
			"nix develop --profile " + p + " /src/app/main --no-write-lock-file --command"},
		{"a [session_env] with flags of its own",
			"nix develop .#ci --impure -c",
			"nix develop --profile " + p + " .#ci --impure -c"},
		{"nix named by its path",
			"/run/current-system/sw/bin/nix develop --command",
			"/run/current-system/sw/bin/nix develop --profile " + p + " --command"},
		// After --command the words are the command's, not nix develop's.
		{"a --profile that belongs to the command",
			"nix develop --command env --profile x",
			"nix develop --profile " + p + " --command env --profile x"},
		{"a profile of its own",
			"nix develop --profile /home/you/.cache/app-shell --command",
			"nix develop --profile /home/you/.cache/app-shell --command"},
		{"a profile of its own, one word",
			"nix develop --profile=/home/you/.cache/app-shell --command",
			"nix develop --profile=/home/you/.cache/app-shell --command"},
		{"not nix develop", "direnv exec .", "direnv exec ."},
		{"nix, but not develop", "nix shell nixpkgs#go --command", "nix shell nixpkgs#go --command"},
		{"nix-shell", "nix-shell --run", "nix-shell --run"},
		{"nothing", "", ""},
	} {
		if got := Keep(tc.env, roots, checkout); got != tc.want {
			t.Errorf("%s:\n Keep(%q)\n  = %q\n want %q", tc.name, tc.env, got, tc.want)
		}
	}
	// Where no profile can be kept, nothing is added.
	if got := Keep("nix develop --command", "", checkout); got != "nix develop --command" {
		t.Errorf("no roots: Keep = %q, want it unchanged", got)
	}
	if got := Keep("nix develop --command", roots, "/src/my app"); got != "nix develop --command" {
		t.Errorf("a checkout with a space: Keep = %q, want it unchanged", got)
	}
}

// Cut and With are each other's inverse, which is what lets the checkout's
// flake still be named on resume in an env that already carries its profile.
func TestCutTakesOutWhatWithPutsIn(t *testing.T) {
	const env = "nix develop --no-write-lock-file --command"
	with := With(env, "/r/%src%app/profile")
	bare, p := Cut(with)
	if bare != env || p != "/r/%src%app/profile" {
		t.Errorf("Cut(%q) = %q, %q; want %q and the profile back", with, bare, p, env)
	}
	if bare, p := Cut(env); bare != env || p != "" {
		t.Errorf("Cut(no profile) = %q, %q; want it unchanged", bare, p)
	}
	if got := With(env, ""); got != env {
		t.Errorf("With(no profile) = %q, want it unchanged", got)
	}
	if got := With("direnv exec .", "/r/%a/profile"); got != "direnv exec ." {
		t.Errorf("With(not nix develop) = %q, want it unchanged", got)
	}
}

// generations lays out a profile the way nix leaves one: generations 1..n,
// and the profile pointing at current, as a relative link.
func generations(t *testing.T, dir string, n, current int) string {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for i := 1; i <= n; i++ {
		link := filepath.Join(dir, "profile-"+itoa(i)+"-link")
		if err := os.Symlink("/nix/store/fake-"+itoa(i)+"-env", link); err != nil {
			t.Fatal(err)
		}
	}
	profile := filepath.Join(dir, "profile")
	if current > 0 {
		if err := os.Symlink("profile-"+itoa(current)+"-link", profile); err != nil {
			t.Fatal(err)
		}
	}
	return profile
}

func itoa(i int) string { return string(rune('0' + i)) }

func names(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range entries {
		out = append(out, e.Name())
	}
	return out
}

// A shell that changed is a new generation, and the ones before the current
// one are shells nothing will run again. One newer than the current is kept:
// nix writes the link before it switches the profile, so that is another
// client half way through.
func TestPruneDropsTheGenerationsBeforeTheCurrentOne(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "%src%app")
	profile := generations(t, dir, 4, 3)
	// Things that are not generations of this profile, which stay whatever
	// their numbers say.
	for _, name := range []string{"profile-x-link", "other-1-link"} {
		if err := os.Symlink("/nix/store/x", filepath.Join(dir, name)); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "profile-0-link"), nil, 0o644); err != nil {
		t.Fatal(err)
	}

	removed, err := prune(profile)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{filepath.Join(dir, "profile-1-link"), filepath.Join(dir, "profile-2-link")}; !slices.Equal(removed, want) {
		t.Errorf("removed %v, want %v", removed, want)
	}
	want := []string{"other-1-link", "profile", "profile-0-link", "profile-3-link", "profile-4-link", "profile-x-link"}
	if got := names(t, dir); !slices.Equal(got, want) {
		t.Errorf("left %v, want %v", got, want)
	}
}

// Without a current generation nothing is known to be old, so nothing goes.
func TestPruneWithNoCurrentGenerationRemovesNothing(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "%src%app")
	profile := generations(t, dir, 2, 0)
	if removed, _ := prune(profile); len(removed) != 0 {
		t.Errorf("removed %v with no profile to say which is current", removed)
	}
	// A profile pointing outside its own folder is not one nix wrote.
	if err := os.Symlink("/elsewhere/profile-2-link", profile); err != nil {
		t.Fatal(err)
	}
	if removed, _ := prune(profile); len(removed) != 0 {
		t.Errorf("removed %v for a profile pointing elsewhere", removed)
	}
	if got := len(names(t, dir)); got != 3 {
		t.Errorf("%d entries left, want all 3", got)
	}
}

// Tend makes the folder nix will write the profile into, and drops what the
// profile has finished with — but only for a profile in this package's
// layout. One a [session_env] names for itself is the human's.
func TestTendReadiesOnlyAProfileInTheLayout(t *testing.T) {
	roots := t.TempDir()
	profile := Profile(roots, "/src/app/login")
	Tend("nix develop --profile " + profile + " --command")
	if fi, err := os.Stat(filepath.Dir(profile)); err != nil || !fi.IsDir() {
		t.Fatalf("the profile's folder was not made: %v", err)
	}

	existing := filepath.Join(roots, "%src%app%main")
	generations(t, existing, 3, 3)
	Tend("nix develop --profile " + filepath.Join(existing, "profile") + " --command")
	if got := names(t, existing); !slices.Equal(got, []string{"profile", "profile-3-link"}) {
		t.Errorf("after Tend: %v, want the profile and its current generation", got)
	}

	theirs := filepath.Join(t.TempDir(), "shells", "app")
	generations(t, theirs, 2, 2)
	Tend("nix develop --profile " + filepath.Join(theirs, "profile") + " --command")
	Tend("nix develop --profile " + filepath.Join(t.TempDir(), "nowhere", "shell") + " --command")
	if got := len(names(t, theirs)); got != 3 {
		t.Errorf("a profile outside the layout was pruned: %d entries left, want 3", got)
	}
}

// A root that cannot be kept costs the shell its root, never the session:
// nix develop --profile that cannot write its profile exits before it runs
// anything, so where the folder cannot be made or written to, the env Tend
// hands back names no profile.
func TestTendLeavesOutAProfileItCannotKeep(t *testing.T) {
	const bare = "nix develop --no-write-lock-file --command"
	withProfile := func(p string) string { return With(bare, p) }

	file := filepath.Join(t.TempDir(), "not-a-folder")
	if err := os.WriteFile(file, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if got := Tend(withProfile(Profile(file, "/src/app"))); got != bare {
		t.Errorf("roots under a file: Tend = %q, want %q", got, bare)
	}

	if os.Geteuid() != 0 { // root writes through any mode
		readOnly := Profile(t.TempDir(), "/src/app")
		dir := filepath.Dir(readOnly)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(dir, 0o555); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(dir, 0o755) })
		if got := Tend(withProfile(readOnly)); got != bare {
			t.Errorf("a folder that cannot be written to: Tend = %q, want %q", got, bare)
		}
	}

	kept := withProfile(Profile(t.TempDir(), "/src/app"))
	if got := Tend(kept); got != kept {
		t.Errorf("a profile that can be kept: Tend = %q, want it as it was, %q", got, kept)
	}
	if theirs := "nix develop --profile /somewhere/else --command"; Tend(theirs) != theirs {
		t.Errorf("a profile outside the layout was changed: %q", Tend(theirs))
	}
}

// The sweep takes the root of a checkout that has gone, and nothing else: not
// a live checkout's, not a folder holding anything nix would not have written,
// not anything whose name is not an encoded path.
func TestSweepLetsGoOfTheRootsOfCheckoutsThatHaveGone(t *testing.T) {
	roots := t.TempDir()
	alive := t.TempDir()
	gone := filepath.Join(t.TempDir(), "removed-worktree")

	at := func(checkout string) string {
		name, ok := encode(checkout)
		if !ok {
			t.Fatalf("cannot encode %q", checkout)
		}
		return filepath.Join(roots, name)
	}
	generations(t, at(alive), 2, 2)
	generations(t, at(gone), 2, 2)

	// Gone too, but holding something of somebody else's.
	goneWithNotes := filepath.Join(t.TempDir(), "removed-with-notes")
	generations(t, at(goneWithNotes), 1, 1)
	if err := os.WriteFile(filepath.Join(at(goneWithNotes), "notes.txt"), []byte("mine"), 0o644); err != nil {
		t.Fatal(err)
	}
	goneWithDir := filepath.Join(t.TempDir(), "removed-with-dir")
	generations(t, at(goneWithDir), 1, 1)
	if err := os.Mkdir(filepath.Join(at(goneWithDir), "cache"), 0o755); err != nil {
		t.Fatal(err)
	}
	// An empty folder for a gone checkout: a run that made the folder and
	// failed before nix wrote anything.
	goneEmpty := filepath.Join(t.TempDir(), "removed-before-it-built")
	if err := os.MkdirAll(at(goneEmpty), 0o755); err != nil {
		t.Fatal(err)
	}
	// Not an encoded path at all, and a link to a folder rather than a folder.
	if err := os.MkdirAll(filepath.Join(roots, "keep-me"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(at(alive), filepath.Join(roots, "%nowhere%at%all")); err != nil {
		t.Fatal(err)
	}

	swept := Sweep(roots)
	slices.Sort(swept)
	want := []string{gone, goneEmpty}
	slices.Sort(want)
	if !slices.Equal(swept, want) {
		t.Errorf("swept %v, want %v", swept, want)
	}
	for _, kept := range []string{at(alive), at(goneWithNotes), at(goneWithDir), filepath.Join(roots, "keep-me"), filepath.Join(roots, "%nowhere%at%all")} {
		if _, err := os.Lstat(kept); err != nil {
			t.Errorf("%s was removed: %v", kept, err)
		}
	}
	for _, removed := range []string{at(gone), at(goneEmpty)} {
		if _, err := os.Lstat(removed); !os.IsNotExist(err) {
			t.Errorf("%s is still there", removed)
		}
	}
	if Sweep("") != nil || Sweep(filepath.Join(roots, "no-such-dir")) != nil {
		t.Error("sweeping no directory swept something")
	}
}

// Forget is the sweep for one checkout, named by the env that kept it: what
// removing a worktree calls.
func TestForgetLetsGoOfTheRootAnEnvNamesOnceItsCheckoutHasGone(t *testing.T) {
	roots := t.TempDir()
	checkout := filepath.Join(t.TempDir(), "login")
	if err := os.Mkdir(checkout, 0o755); err != nil {
		t.Fatal(err)
	}
	env := Keep("nix develop --no-write-lock-file --command", roots, checkout)
	profile := filepath.Join(roots, mustEncode(t, checkout), "profile")
	if profileIn(t, env) != profile {
		t.Fatalf("env %q does not keep %q", env, profile)
	}
	generations(t, filepath.Dir(profile), 1, 1)

	if Forget(env) {
		t.Fatal("forgot the root of a checkout that is still there")
	}
	if err := os.Remove(checkout); err != nil {
		t.Fatal(err)
	}
	if !Forget(env) {
		t.Fatal("kept the root of a checkout that has gone")
	}
	if _, err := os.Lstat(filepath.Dir(profile)); !os.IsNotExist(err) {
		t.Errorf("the root folder is still there: %v", err)
	}
	if Forget("nix develop --no-write-lock-file --command") || Forget("") {
		t.Error("an env naming no profile forgot something")
	}
}

func mustEncode(t *testing.T, checkout string) string {
	t.Helper()
	name, ok := encode(checkout)
	if !ok {
		t.Fatalf("cannot encode %q", checkout)
	}
	return name
}

// profileIn is the profile an env names, for the tests' own assertions.
func profileIn(t *testing.T, env string) string {
	t.Helper()
	_, p := Cut(env)
	return p
}
