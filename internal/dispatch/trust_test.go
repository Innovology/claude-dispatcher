package dispatch

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

// writeClaudeConfig lays down a ~/.claude.json with the given projects plus a
// key we do not understand, so the round-trip is exercised.
func writeClaudeConfig(t *testing.T, projects map[string]any) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	cfg := map[string]any{
		"projects":         projects,
		"someOtherSetting": "must survive",
		"numberOfStartups": 41,
		"tipsHistory":      map[string]any{"a": 1},
	}
	b, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, ".claude.json"), b, 0o600); err != nil {
		t.Fatal(err)
	}
	return home
}

func readProjects(t *testing.T, home string) map[string]map[string]any {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(home, ".claude.json"))
	if err != nil {
		t.Fatal(err)
	}
	var cfg struct {
		Projects map[string]map[string]any `json:"projects"`
	}
	if err := json.Unmarshal(b, &cfg); err != nil {
		t.Fatalf("config is no longer valid JSON: %v", err)
	}
	return cfg.Projects
}

// The whole point: a worktree of a trusted repo starts without a prompt.
func TestInheritTrustFromATrustedRepo(t *testing.T) {
	home := writeClaudeConfig(t, map[string]any{
		"/repos/shop": map[string]any{"hasTrustDialogAccepted": true, "allowedTools": []string{"Bash"}},
	})
	if !InheritTrustFor("", "/repos/shop", "/state/worktrees/shop/csv-export") {
		t.Fatal("a worktree of a trusted repo should inherit trust")
	}
	got := readProjects(t, home)
	if v, _ := got["/state/worktrees/shop/csv-export"]["hasTrustDialogAccepted"].(bool); !v {
		t.Errorf("worktree not marked trusted: %+v", got)
	}
	// The repo's own entry, and its other settings, must be untouched.
	if v, _ := got["/repos/shop"]["hasTrustDialogAccepted"].(bool); !v {
		t.Error("the repo's own trust was disturbed")
	}
	if got["/repos/shop"]["allowedTools"] == nil {
		t.Error("unrelated project settings were dropped")
	}
}

// Trust is inherited, never invented.
func TestInheritTrustRefusesWhenTheRepoIsNotTrusted(t *testing.T) {
	home := writeClaudeConfig(t, map[string]any{
		"/repos/shop": map[string]any{"hasTrustDialogAccepted": false},
	})
	if InheritTrustFor("", "/repos/shop", "/state/worktrees/shop/x") {
		t.Error("an untrusted repo must not confer trust on its worktree")
	}
	if _, ok := readProjects(t, home)["/state/worktrees/shop/x"]; ok {
		t.Error("nothing should have been written for the worktree")
	}

	// A repo Claude Code has never seen is equally not a licence.
	if InheritTrustFor("", "/repos/never-opened", "/state/worktrees/never/x") {
		t.Error("an unknown repo must not confer trust")
	}
}

// The config belongs to Claude Code; every key we do not understand round-trips.
func TestInheritTrustPreservesTheRestOfTheConfig(t *testing.T) {
	home := writeClaudeConfig(t, map[string]any{
		"/repos/shop": map[string]any{"hasTrustDialogAccepted": true},
	})
	InheritTrustFor("", "/repos/shop", "/state/worktrees/shop/y")

	b, _ := os.ReadFile(filepath.Join(home, ".claude.json"))
	var cfg map[string]any
	if err := json.Unmarshal(b, &cfg); err != nil {
		t.Fatalf("config no longer parses: %v", err)
	}
	if cfg["someOtherSetting"] != "must survive" {
		t.Errorf("unknown top-level keys were lost: %v", cfg["someOtherSetting"])
	}
	if cfg["tipsHistory"] == nil {
		t.Error("tipsHistory was dropped")
	}
}

// A missing or unreadable config is not fatal — the dispatch still goes out, it
// just shows a trust prompt.
func TestInheritTrustDegradesQuietly(t *testing.T) {
	t.Setenv("HOME", t.TempDir()) // no .claude.json at all
	if InheritTrustFor("", "/repos/shop", "/state/worktrees/shop/z") {
		t.Error("with no config there is nothing to inherit")
	}

	home := t.TempDir()
	t.Setenv("HOME", home)
	if err := os.WriteFile(filepath.Join(home, ".claude.json"), []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if InheritTrustFor("", "/repos/shop", "/state/worktrees/shop/z") {
		t.Error("a corrupt config must not be treated as trust")
	}
	// And it must be left exactly as found, not half-rewritten.
	if b, _ := os.ReadFile(filepath.Join(home, ".claude.json")); string(b) != "{not json" {
		t.Errorf("a config we could not parse was modified: %q", b)
	}
}

// Re-dispatching the same feature must not double-write or flip anything back.
func TestInheritTrustIsIdempotent(t *testing.T) {
	home := writeClaudeConfig(t, map[string]any{
		"/repos/shop": map[string]any{"hasTrustDialogAccepted": true},
	})
	wt := "/state/worktrees/shop/again"
	if !InheritTrustFor("", "/repos/shop", wt) {
		t.Fatal("first call should inherit")
	}
	if !InheritTrustFor("", "/repos/shop", wt) {
		t.Fatal("second call should report the worktree is already trusted")
	}
	if v, _ := readProjects(t, home)[wt]["hasTrustDialogAccepted"].(bool); !v {
		t.Error("trust was lost on the second pass")
	}
}

// TrustOwnDir trusts the dispatcher's own folder, keeping every key it does not
// understand, and leaves an existing entry's settings alone.
func TestTrustOwnDir(t *testing.T) {
	home := writeClaudeConfig(t, map[string]any{
		"/state/steward": map[string]any{"allowedTools": []any{"Read"}},
	})
	if !TrustOwnDir("/state/steward") || !TrustOwnDir("/state/other") {
		t.Fatal("TrustOwnDir reported failure")
	}
	p := readProjects(t, home)
	if p["/state/steward"]["hasTrustDialogAccepted"] != true || p["/state/other"]["hasTrustDialogAccepted"] != true {
		t.Fatalf("not trusted: %v", p)
	}
	if p["/state/steward"]["allowedTools"] == nil {
		t.Error("an existing entry's settings were dropped")
	}
	raw, _ := os.ReadFile(filepath.Join(home, ".claude.json"))
	var cfg map[string]any
	_ = json.Unmarshal(raw, &cfg)
	if cfg["someOtherSetting"] != "must survive" {
		t.Error("a key we do not own was lost")
	}
}

// A second account's .claude.json has never heard of the repo; the human's
// own trust in it is carried across, into that account's file.
func TestInheritTrustForAnotherAccount(t *testing.T) {
	writeClaudeConfig(t, map[string]any{
		"/repos/shop": map[string]any{"hasTrustDialogAccepted": true, "allowedTools": []any{"Bash"}},
	})
	acct := t.TempDir()
	_ = os.WriteFile(filepath.Join(acct, ".claude.json"), []byte(`{"hasCompletedOnboarding":true}`), 0o600)
	if !InheritTrustFor(acct, "/repos/shop", "/state/worktrees/shop/w") {
		t.Fatal("the worktree was not trusted for the account")
	}
	got := readProjects(t, acct)["/state/worktrees/shop/w"]
	if trusted, _ := got["hasTrustDialogAccepted"].(bool); !trusted {
		t.Errorf("entry = %v", got)
	}
	// Never invented: a repo nobody trusted under any login stays untrusted.
	if InheritTrustFor(acct, "/repos/never", "/state/worktrees/never/w") {
		t.Error("trusted a repo nobody vouched for")
	}
}

// A branchless dispatch's folder can run on any account, and trust lives in
// the config directory the session runs under: trusted only for the human's
// own login, a second subscription's session would stop on the dialog.
func TestTrustOwnDirForAnotherAccount(t *testing.T) {
	home := writeClaudeConfig(t, nil)
	acct := t.TempDir()
	_ = os.WriteFile(filepath.Join(acct, ".claude.json"), []byte(`{"hasCompletedOnboarding":true}`), 0o600)
	if !TrustOwnDirFor(acct, "/state/branchless/sitrep") {
		t.Fatal("TrustOwnDirFor reported failure")
	}
	if p := readProjects(t, acct); p["/state/branchless/sitrep"]["hasTrustDialogAccepted"] != true {
		t.Errorf("not trusted in the account's own file: %v", p)
	}
	if p := readProjects(t, home); p["/state/branchless/sitrep"] != nil {
		t.Errorf("written to the human's own file instead: %v", p)
	}
}

// A repo's trust can be recorded in more than one place, and a directory
// inherits it from whichever has it: the first trusted source is the entry
// copied, an untrusted one ahead of it is passed over, and none trusted is
// nothing written.
func TestInheritTrustTakesTheFirstTrustedSource(t *testing.T) {
	home := writeClaudeConfig(t, map[string]any{
		"/p/app/main":  map[string]any{"hasTrustDialogAccepted": false},
		"/p/app/.bare": map[string]any{"hasTrustDialogAccepted": true, "allowedTools": []any{"Bash(go:*)"}},
	})
	if !inheritTrust("", "/p/app", "/p/app/main", "/p/app/.bare") {
		t.Fatal("a folder whose repo is trusted under its second key did not inherit it")
	}
	got := readProjects(t, home)["/p/app"]
	if trusted, _ := got["hasTrustDialogAccepted"].(bool); !trusted || got["allowedTools"] == nil {
		t.Errorf("entry = %v, want the trusted source's, trusted", got)
	}

	if inheritTrust("", "/q/other", "/q/other/main", "/q/other/.bare") {
		t.Error("trusted a folder none of whose sources is")
	}
	if inheritTrust("", "/q/other") {
		t.Error("trusted a folder with nothing to inherit from")
	}
	if _, ok := readProjects(t, home)["/q/other"]; ok {
		t.Error("something was written for a folder that inherited nothing")
	}
}

// A folder the human trusted themselves is trusted whatever it would inherit
// from, including nothing — the one way a folder with no repo of its own is.
func TestInheritTrustKeepsWhatTheHumanTrusted(t *testing.T) {
	writeClaudeConfig(t, map[string]any{
		"/src": map[string]any{"hasTrustDialogAccepted": true},
	})
	if !inheritTrust("", "/src") {
		t.Error("a folder the human trusted was reported untrusted")
	}
}
