package repos

import (
	"path/filepath"
	"testing"
)

// Held answers "which repository is this folder" from the folder alone, for a
// caller that has a path and not the portfolio — resuming a branchless
// conversation, whose record keeps the folders it was given and not the repos
// behind them. Each layout that holds one repository is that repository; a
// folder holding several, or other things beside its checkouts, is none.
func TestHeldIsTheOneRepositoryAFolderHolds(t *testing.T) {
	f := newFixture(t)

	// The bare layout's project folder: the common dir with checkouts beside
	// it, and a stray file the human keeps there.
	proj := f.mkdir("player-app")
	common := filepath.Join(proj, ".bare")
	f.gitDir(common, "git@github.com:Player-Pulse/player-app.git", true)
	f.worktree(common, filepath.Join(proj, "main"), "main")
	f.worktree(common, filepath.Join(proj, "billing"), "billing")
	f.write(filepath.Join(proj, "old-worktree-files.tar.gz"), "x")

	// A clone, and this tool's own folder of its dispatch worktrees.
	clone := f.mkdir("src", "shop")
	f.gitDir(filepath.Join(clone, ".git"), "git@github.com:acme/shop.git", false)
	ours := f.mkdir("state", "worktrees", "shop")
	f.worktree(filepath.Join(clone, ".git"), filepath.Join(ours, "csv-export"), "feature/csv-export")
	f.worktree(filepath.Join(clone, ".git"), filepath.Join(ours, "retry"), "feature/retry")

	for _, c := range []struct{ dir, gitDir, path string }{
		{proj, common, filepath.Join(proj, "main")},
		{filepath.Join(proj, "billing"), common, filepath.Join(proj, "main")},
		{clone, filepath.Join(clone, ".git"), clone},
		{ours, filepath.Join(clone, ".git"), clone},
	} {
		r, ok := Held(c.dir)
		if !ok || r.GitDir != c.gitDir || r.Path != c.path {
			t.Errorf("Held(%s) = %q at %q, %v; want %q at %q", c.dir, r.GitDir, r.Path, ok, c.gitDir, c.path)
		}
	}
	if r, _ := Held(proj); r.Name != "player-app" {
		t.Errorf("project folder named %q, want its origin's name", r.Name)
	}

	// Where the human keeps their clones holds them all, and so none of them;
	// so does a folder with a stranger beside one repo's checkouts.
	other := f.mkdir("src", "blog")
	f.gitDir(filepath.Join(other, ".git"), "git@github.com:acme/blog.git", false)
	mixed := f.mkdir("mixed")
	f.worktree(filepath.Join(clone, ".git"), filepath.Join(mixed, "one"), "one")
	f.mkdir("mixed", "notes")
	twoBare := f.mkdir("git")
	f.gitDir(filepath.Join(twoBare, "a.git"), "", true)
	f.gitDir(filepath.Join(twoBare, "b.git"), "", true)
	empty := f.mkdir("empty")
	for _, dir := range []string{filepath.Join(f.root, "src"), mixed, twoBare, empty, filepath.Join(f.root, "missing")} {
		if r, ok := Held(dir); ok {
			t.Errorf("Held(%s) = %q, want no repository", dir, r.GitDir)
		}
	}
}
