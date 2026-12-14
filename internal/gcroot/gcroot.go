// Package gcroot keeps a dispatch's dev shell through nix garbage collection,
// and lets it go once the checkout it was built for has gone.
//
// A flake repo's sessions are started with their tmux client under `nix
// develop` (ADR 0014). That process exits the moment tmux returns, and run
// without --profile it registers no GC root, so the shell it built is kept
// only while the collector finds its store paths referenced by a running
// process. Measured on one machine: 78 GB of a 140 GiB store was held that way
// and no other, and every collection deleted the shells of repos with no
// session open, so the next dispatch into one downloaded it again — 20 GB and
// more for one repo's Android SDK alone. So the client runs with
// `--profile <roots>/<checkout>/profile`: nix records the shell as a
// generation of that profile and registers the generation as a root. ADR 0042.
//
// The layout is the one a human's own `nix develop --profile` helper can keep
// too, so the two can share a directory:
//
//	<roots>/<checkout, every "/" as "%">/profile         -> profile-N-link
//	<roots>/<checkout, every "/" as "%">/profile-N-link  -> /nix/store/…
//
// Nothing outside that layout is ever removed.
package gcroot

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"unicode"
)

// profileName is what a checkout's profile is called inside its folder. nix
// names the profile's generations after it: profile-1-link, profile-2-link.
const profileName = "profile"

// nameMax is the longest name a folder can have where nix runs (NAME_MAX, on
// Linux and macOS alike). A checkout's whole path is one name in this layout,
// so a deep enough one is longer than any folder can be called.
const nameMax = 255

// encode is the folder a checkout's root is kept in: its absolute path with
// every "/" as "%".
//
// ok is false for a path that would not read back as itself — a relative one,
// or one holding a "%" of its own — because decode is how the sweep tells
// whether a checkout is still there, and a name that decoded to some other
// path would be swept while its checkout was alive. Such a checkout is simply
// not rooted. So is every checkout on a system whose paths are not
// slash-separated: there is no nix there to run.
func encode(checkout string) (string, bool) {
	if filepath.Separator != '/' || !filepath.IsAbs(checkout) {
		return "", false
	}
	c := filepath.Clean(checkout)
	if c == "/" || strings.Contains(c, "%") {
		return "", false
	}
	return strings.ReplaceAll(c, "/", "%"), true
}

// decode is the checkout a root folder's name stands for, ok false for a name
// encode could not have written — which is how a folder somebody else put in
// the directory is left alone.
func decode(name string) (string, bool) {
	if !strings.HasPrefix(name, "%") {
		return "", false
	}
	c := strings.ReplaceAll(name, "%", "/")
	if c == "/" || filepath.Clean(c) != c {
		return "", false
	}
	return c, true
}

// Profile is the profile checkout's dev shell is kept as under roots, or ""
// where it cannot be kept: no roots; roots that are not absolute, which nix
// would resolve from wherever the client stands — the worktree, putting the
// root in the feature's diff; a checkout encode refuses, or one whose name
// would be longer than a folder can be called; or a path with whitespace in
// it, since the env prefix is split on whitespace (tmux.cmdIn) and cannot
// carry one.
func Profile(roots, checkout string) string {
	if roots == "" || !filepath.IsAbs(roots) {
		return ""
	}
	name, ok := encode(checkout)
	if !ok || len(name) > nameMax {
		return ""
	}
	p := filepath.Join(roots, name, profileName)
	if strings.IndexFunc(p, unicode.IsSpace) >= 0 {
		return ""
	}
	return p
}

// isNixDevelop reports whether an env prefix's fields run `nix develop`, nix
// named by itself or by its path.
func isNixDevelop(f []string) bool {
	return len(f) >= 2 && filepath.Base(f[0]) == "nix" && f[1] == "develop"
}

// Cut takes the profile a `nix develop` env names out of it, returning the
// env without it and the profile. An env naming none — or not running nix
// develop at all — comes back as it was, with "".
//
// Only nix develop's own arguments are read: everything after --command (or
// -c, or --) belongs to the command it runs.
func Cut(env string) (string, string) {
	f := strings.Fields(env)
	if !isNixDevelop(f) {
		return env, ""
	}
	for i := 2; i < len(f); i++ {
		switch {
		case f[i] == "--command" || f[i] == "-c" || f[i] == "--":
			return env, ""
		case f[i] == "--profile" && i+1 < len(f):
			p := f[i+1]
			return strings.Join(slices.Delete(f, i, i+2), " "), p
		case strings.HasPrefix(f[i], "--profile="):
			p := strings.TrimPrefix(f[i], "--profile=")
			return strings.Join(slices.Delete(f, i, i+1), " "), p
		}
	}
	return env, ""
}

// With puts `--profile <profile>` into a `nix develop` env, straight after
// `nix develop`, where it is nix develop's argument whatever follows — a flake
// reference, other flags, --command. Any other env, or an empty profile, comes
// back as it was.
func With(env, profile string) string {
	f := strings.Fields(env)
	if profile == "" || !isNixDevelop(f) {
		return env
	}
	out := append([]string{f[0], f[1], "--profile", profile}, f[2:]...)
	return strings.Join(out, " ")
}

// Keep is env made to keep the dev shell it builds: a `nix develop` naming no
// profile is given checkout's, under roots. Anything else is passed as
// written — a [session_env] that is not nix develop is not ours to change, and
// one that names a profile of its own has said where it keeps its shell.
func Keep(env, roots, checkout string) string {
	if _, p := Cut(env); p != "" {
		return env
	}
	return With(env, Profile(roots, checkout))
}

// ours is the folder a profile sits in, when the profile is laid out the way
// Profile lays one out: called "profile", in a folder named for a checkout. A
// profile named any other way was named by somebody else — a [session_env]
// carrying its own — and is theirs to keep.
func ours(profile string) (string, bool) {
	if !filepath.IsAbs(profile) || filepath.Base(profile) != profileName {
		return "", false
	}
	dir := filepath.Dir(profile)
	if _, ok := decode(filepath.Base(dir)); !ok {
		return "", false
	}
	return dir, true
}

// Tend readies the profile env runs nix develop with, drops the generations
// it has finished with, and returns env as it can be run. It is called on each
// side of a client that runs env: before, because nix writes a profile's
// generations beside it and does not make the folder for them; after, because
// a shell that changed is a new generation, and the one it replaced is still
// rooted until somebody lets it go.
//
// Best effort, and silent: a root that could not be kept is a dev shell the
// next collection may take, which is all it ever was before. So a profile
// whose folder cannot be made, or cannot be written to, is taken out of the
// env it returns — a gc_roots pointed somewhere read-only, say. Left in, it
// would cost the session rather than the root: nix develop --profile that
// cannot write its profile exits before it runs anything.
func Tend(env string) string {
	bare, profile := Cut(env)
	dir, ok := ours(profile)
	if !ok {
		return env
	}
	if err := os.MkdirAll(dir, 0o755); err != nil || !writable(dir) {
		return bare
	}
	_, _ = prune(profile)
	return env
}

// prune drops a profile's generations older than the one it points at, and
// reports what it removed. nix develop adds a generation only when the shell
// changed, so the older ones are shells nothing will run again.
//
// A generation NEWER than the current one is kept: nix writes the link before
// it switches the profile onto it, so one may be another client's, half way
// through. And a profile that cannot be read, or points somewhere nix would
// not, prunes nothing — without a current generation nothing is known to be
// old.
func prune(profile string) ([]string, error) {
	cur, err := os.Readlink(profile)
	if err != nil {
		return nil, nil
	}
	dir := filepath.Dir(profile)
	if d := filepath.Dir(cur); d != "." && filepath.Clean(d) != dir {
		return nil, nil
	}
	base := filepath.Base(profile)
	n, ok := generation(base, filepath.Base(cur))
	if !ok {
		return nil, nil
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var removed []string
	for _, e := range entries {
		g, ok := generation(base, e.Name())
		if !ok || g >= n || e.Type()&fs.ModeSymlink == 0 {
			continue
		}
		p := filepath.Join(dir, e.Name())
		if os.Remove(p) == nil {
			removed = append(removed, p)
		}
	}
	return removed, nil
}

// generation is N for `<profile>-N-link`, the name nix gives the profile's
// Nth generation.
func generation(profile, name string) (int, bool) {
	s, ok := strings.CutPrefix(name, profile+"-")
	if !ok {
		return 0, false
	}
	s, ok = strings.CutSuffix(s, "-link")
	if !ok || s == "" || strings.Trim(s, "0123456789") != "" {
		return 0, false
	}
	n, err := strconv.Atoi(s)
	return n, err == nil
}

// Sweep lets go of every root under roots whose checkout has gone, and reports
// those checkouts. A worktree removed by hand, by another tool or by a tidy
// that ran before roots were kept leaves its folder here holding a shell
// nothing will open again; this is what hands it back to the collector.
func Sweep(roots string) []string {
	if roots == "" {
		return nil
	}
	entries, err := os.ReadDir(roots)
	if err != nil {
		return nil
	}
	var gone []string
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		if checkout, ok := drop(filepath.Join(roots, e.Name())); ok {
			gone = append(gone, checkout)
		}
	}
	return gone
}

// Forget lets go of the root env keeps its shell under, once its checkout has
// gone. It is what removing a worktree calls, so the shell it held is the
// collector's straight away rather than at the next launch's sweep — the next
// thing after a tidy is usually a collection.
func Forget(env string) bool {
	_, profile := Cut(env)
	dir, ok := ours(profile)
	if !ok {
		return false
	}
	_, ok = drop(dir)
	return ok
}

// drop removes one root folder if the checkout it is named for is gone and it
// holds nothing but a profile and its generations, reporting the checkout.
//
// "Gone" is the filesystem saying it does not exist: a checkout it cannot
// answer for — no permission to look — keeps its root. A checkout on a disk
// that is not mounted is not one of those: the folder it was mounted on is
// there and empty, so the path reads as missing, its root goes, and the next
// session there builds its shell again. git's own `worktree prune` reads it
// the same way, for the same reason. And a folder holding anything nix would
// not have written there is not only ours, so it stays.
func drop(dir string) (string, bool) {
	checkout, ok := decode(filepath.Base(dir))
	if !ok {
		return "", false
	}
	if _, err := os.Stat(checkout); !errors.Is(err, fs.ErrNotExist) {
		return "", false
	}
	if fi, err := os.Lstat(dir); err != nil || !fi.IsDir() {
		return "", false
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return "", false
	}
	for _, e := range entries {
		if e.Type()&fs.ModeSymlink == 0 {
			return "", false
		}
		if _, gen := generation(profileName, e.Name()); !gen && e.Name() != profileName {
			return "", false
		}
	}
	for _, e := range entries {
		_ = os.Remove(filepath.Join(dir, e.Name()))
	}
	return checkout, os.Remove(dir) == nil
}
