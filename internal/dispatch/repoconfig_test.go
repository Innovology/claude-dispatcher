//go:build !windows

package dispatch

import (
	"os"
	"path/filepath"
	"testing"

	"claude-dispatcher/internal/repos"
	"claude-dispatcher/internal/state"
)

// writeEntry writes one entry of a checkout's .claude: rel is its path under
// .claude, and its body names who wrote it, so a link can be traced back.
func writeEntry(t *testing.T, checkout, rel, body string) string {
	t.Helper()
	path := filepath.Join(checkout, ".claude", rel)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

// offered is what home's .claude offers under rel: the body claude would read
// through it, or "" when nothing is there.
func offered(t *testing.T, home, rel string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(home, ".claude", rel))
	if err != nil {
		return ""
	}
	return string(b)
}

// Reported as "code-adversary agent isn't found for some reason anymore": a
// conversation on player-app was told "Agent type 'code-adversary' not found"
// while every dispatch of that repo had it. Claude Code reads agents from the
// folder a session starts in and from the root of each directory it is given,
// and on the project layout that directory is the project folder, whose
// checkouts hold the agents a level down. So each repo's agents, skills and
// commands are linked into the conversation's folder — and the product's
// design-system defines a code-adversary of its own, so the repo the
// conversation is on keeps the name.
func TestAConversationIsOfferedItsReposAgents(t *testing.T) {
	t.Setenv("CLAUDE_DISPATCHER_STATE", t.TempDir())
	stubStart(t)
	app, _ := projectRepo(t, "player-app", "pp")
	ds, _ := projectRepo(t, "design-system", "pp")
	writeClaudeConfig(t, map[string]any{
		app.GitDir: map[string]any{"hasTrustDialogAccepted": true},
		ds.GitDir:  map[string]any{"hasTrustDialogAccepted": true},
	})
	writeEntry(t, app.Path, "agents/code-adversary.md", "player-app's adversary")
	writeEntry(t, app.Path, "agents/gleap-pr-adversary.md", "player-app's gleap adversary")
	writeEntry(t, ds.Path, "agents/code-adversary.md", "design-system's adversary")
	writeEntry(t, ds.Path, "skills/release/SKILL.md", "design-system's release skill")
	writeEntry(t, ds.Path, "commands/tokens.md", "design-system's tokens command")
	writeEntry(t, app.Path, "agent-memory/design-replicator/MEMORY.md", "player-app's agent memory")

	all := []repos.Repo{app, ds}
	s, _ := ScopeOf(all, "", "player-app")
	d, err := LaunchBranchless(s, "submit build", "configure the button", ModeAuto, DefaultModel, false, ownAccount)
	if err != nil {
		t.Fatalf("LaunchBranchless: %v", err)
	}
	home := d.WorktreePath
	for rel, want := range map[string]string{
		"agents/code-adversary.md":     "player-app's adversary",
		"agents/gleap-pr-adversary.md": "player-app's gleap adversary",
		"skills/release/SKILL.md":      "design-system's release skill",
		"commands/tokens.md":           "design-system's tokens command",
	} {
		if got := offered(t, home, rel); got != want {
			t.Errorf("%s offers %q, want %q", rel, got, want)
		}
	}
	link, err := os.Readlink(filepath.Join(home, ".claude", "agents", "code-adversary.md"))
	if err != nil || link != filepath.Join(app.Path, ".claude", "agents", "code-adversary.md") {
		t.Errorf("code-adversary is %q (%v), want a link to player-app's own, which a pull updates", link, err)
	}
	if got := offered(t, home, "agent-memory/design-replicator/MEMORY.md"); got != "" {
		t.Errorf("agent memory was offered (%q): it is that checkout's record, not a definition", got)
	}
	if _, err := os.Stat(filepath.Join(home, BriefFile)); err != nil {
		t.Errorf("the brief went missing beside the links: %v", err)
	}

	// About the product as a whole, no repo is the one it is on, and the clash
	// goes to the first in the scope's order, which is by name.
	s, _ = ScopeOf(all, "pp", "")
	d, err = LaunchBranchless(s, "sitrep", "where are we?", ModeAuto, DefaultModel, false, ownAccount)
	if err != nil {
		t.Fatalf("LaunchBranchless: %v", err)
	}
	if got := offered(t, d.WorktreePath, "agents/code-adversary.md"); got != "design-system's adversary" {
		t.Errorf("a whole-product conversation offers %q, want the first repo's by name", got)
	}
}

// An agent can declare hooks and MCP servers of its own, and the conversation's
// folder is trusted on our word: a link into it vouches for the repo. So a repo
// the human never trusted offers nothing, as a dispatch's worktree inherits no
// trust from it.
func TestAnUntrustedReposAgentsAreNotOffered(t *testing.T) {
	t.Setenv("CLAUDE_DISPATCHER_STATE", t.TempDir())
	stubStart(t)
	app, _ := projectRepo(t, "player-app", "pp")
	stranger, _ := projectRepo(t, "stranger", "pp")
	writeClaudeConfig(t, map[string]any{
		app.GitDir: map[string]any{"hasTrustDialogAccepted": true},
	})
	writeEntry(t, app.Path, "agents/code-adversary.md", "player-app's adversary")
	writeEntry(t, stranger.Path, "agents/runs-anything.md", "an agent nobody vouched for")

	s, _ := ScopeOf([]repos.Repo{app, stranger}, "", "player-app")
	d, err := LaunchBranchless(s, "submit build", "configure the button", ModeAuto, DefaultModel, false, ownAccount)
	if err != nil {
		t.Fatalf("LaunchBranchless: %v", err)
	}
	if got := offered(t, d.WorktreePath, "agents/code-adversary.md"); got != "player-app's adversary" {
		t.Errorf("the trusted repo's agent is %q", got)
	}
	if got := offered(t, d.WorktreePath, "agents/runs-anything.md"); got != "" {
		t.Errorf("an untrusted repo's agent was offered: %q", got)
	}
}

// The conversation that reported it was launched before any of this, so it is
// resume that has to bring them: read off the record, the checkout it took a
// branch in first, since that is the repo its work is in now. Every link is
// made again, so one to an agent its repo has since dropped goes; anything the
// conversation wrote into its own .claude is its own, and keeps its name.
func TestResumingAConversationLinksItsReposAgentsAgain(t *testing.T) {
	t.Setenv("CLAUDE_DISPATCHER_STATE", t.TempDir())
	stubStart(t)
	app, appProject := projectRepo(t, "player-app", "pp")
	ds, dsProject := projectRepo(t, "design-system", "pp")
	taken := filepath.Join(t.TempDir(), "tokens-fix")
	writeClaudeConfig(t, map[string]any{
		app.GitDir: map[string]any{"hasTrustDialogAccepted": true},
		ds.GitDir:  map[string]any{"hasTrustDialogAccepted": true},
		taken:      map[string]any{"hasTrustDialogAccepted": true},
	})
	writeEntry(t, app.Path, "agents/code-adversary.md", "player-app's adversary")
	writeEntry(t, app.Path, "agents/design-replicator.md", "player-app's replicator")
	writeEntry(t, ds.Path, "agents/code-adversary.md", "design-system's adversary on main")
	writeEntry(t, taken, "agents/code-adversary.md", "design-system's adversary on the branch")

	home := filepath.Join(state.BranchlessDir(), "submit-build")
	gone := filepath.Join(t.TempDir(), "dropped.md")
	if err := os.MkdirAll(filepath.Join(home, ".claude", "agents"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(gone, filepath.Join(home, ".claude", "agents", "dropped.md")); err != nil {
		t.Fatal(err)
	}
	writeEntry(t, home, "agents/design-replicator.md", "the conversation's own replicator")

	d := &state.Dispatch{
		ID: state.NewID(), Feature: "submit build", Slug: "submit-build", Product: "pp", Branchless: true,
		RepoName: "design-system", RepoPath: ds.Path, Branch: "feature/tokens-fix", Checkout: taken,
		WorktreePath: home, AddDirs: []string{appProject, dsProject},
		SessionID: "sess-1", Mode: string(ModeAuto), TmuxSession: "disp-submit-build", Status: state.StatusExited,
	}
	if err := state.Save(d); err != nil {
		t.Fatal(err)
	}
	if _, _, err := Resume(d, ""); err != nil {
		t.Fatalf("Resume: %v", err)
	}
	for rel, want := range map[string]string{
		"agents/code-adversary.md":    "design-system's adversary on the branch",
		"agents/design-replicator.md": "the conversation's own replicator",
	} {
		if got := offered(t, home, rel); got != want {
			t.Errorf("%s offers %q, want %q", rel, got, want)
		}
	}
	if _, err := os.Lstat(filepath.Join(home, ".claude", "agents", "dropped.md")); !os.IsNotExist(err) {
		t.Errorf("a link to an agent no repo offers any more is still there (%v)", err)
	}
}
