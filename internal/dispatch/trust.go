package dispatch

// trust.go carries a repo's Claude Code trust decision across to the worktree a
// dispatch runs in.
//
// Every dispatch materialises a brand-new directory, and Claude Code asks "do
// you trust this folder?" the first time it starts in one. Nothing answers it —
// the session is unattended by design — so claude sits on the prompt, the work
// never begins, and the record still reports "working" because the lifecycle
// hook fired on session start. Every dispatch silently did nothing.
//
// Trust is inherited, never invented: the worktree is marked trusted only when
// the repo it was cut from already is. If the user has not vouched for the repo
// then neither do we, and they answer the prompt once as they would anywhere
// else. Failing to write is never fatal — a dispatch that shows a trust prompt
// is worse than one that does not, but far better than no dispatch at all.

import (
	"encoding/json"
	"os"
	"path/filepath"
	"time"
)

// claudeConfigPath is Claude Code's own config, where project trust lives.
func claudeConfigPath() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, ".claude.json")
}

// InheritTrustFor marks worktree as trusted when repo already is, in the
// config directory a session runs under ("" is the human's own). It reports
// whether the worktree will start without a trust prompt, so the caller can say
// so rather than leaving the user to wonder why a session is idle.
//
// Trust lives in that directory's .claude.json, so a worktree trusted for the
// default login is a stranger to every other one, and a second subscription's
// session would sit on the trust dialog with nobody to answer it.
//
// The repo's trust is read from the account's own file first and then from
// the default one. Trusting a folder is the human's judgement about the code,
// not about which subscription pays for reading it, so a repo they vouched for
// under their own login is a repo they vouched for — what is still never done
// is trusting a repo nobody vouched for under any login.
func InheritTrustFor(configDir, repoPath, worktree string) bool {
	if repoPath == "" {
		return false
	}
	return inheritTrust(configDir, worktree, repoPath)
}

// inheritTrust is InheritTrustFor for a directory whose repo's trust may be
// recorded in more than one place: dir is marked trusted when one of from
// already is — in the account's own file, else under the human's own login —
// and the first such entry is the one it copies. A dir already trusted is
// trusted whatever from says, and with no from that is the only way it is. A repo has more than one
// such place because Claude Code moved where it files a repository's trust
// (see repoTrustKeys), and a human who trusted it from a newer claude, in any
// one of its checkouts, left an answer under neither the checkout this tool
// reads nor the one it gives.
func inheritTrust(configDir, dir string, from ...string) bool {
	path := claudeConfigPath()
	if configDir != "" {
		path = filepath.Join(configDir, ".claude.json")
	}
	if path == "" || dir == "" {
		return false
	}
	cfg, projects, ok := readClaudeProjects(path)
	if !ok {
		return false
	}

	if trusted, _ := projects[dir]["hasTrustDialogAccepted"].(bool); trusted {
		return true // already inherited by an earlier dispatch of this feature
	}
	if len(from) == 0 {
		return false
	}
	source := trustedEntry(projects, from)
	if source == nil && configDir != "" {
		if _, own, ok := readClaudeProjects(claudeConfigPath()); ok {
			source = trustedEntry(own, from)
		}
	}
	if source == nil {
		return false // the repo itself is not trusted — do not invent it
	}

	// Clone the repo's own project entry rather than inventing one. Claude Code
	// ignores a half-populated entry and asks anyway, and the repo's settings —
	// its allowed tools, its MCP servers — are exactly what this worktree should
	// run with, since it is the same codebase in a different directory.
	entry := map[string]any{}
	for k, v := range source {
		entry[k] = v
	}
	for k, v := range projects[dir] {
		entry[k] = v // anything already recorded for the worktree wins
	}
	entry["hasTrustDialogAccepted"] = true
	// Onboarding is per-directory and has not happened here; claiming it has is
	// what made Claude Code fall back to asking.
	delete(entry, "hasCompletedProjectOnboarding")
	entry["projectOnboardingSeenCount"] = 0
	projects[dir] = entry

	encoded, err := json.Marshal(projects)
	if err != nil {
		return false
	}
	cfg["projects"] = encoded
	out, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return false
	}
	return writeAtomic(path, out) == nil
}

// trustedEntry is the project entry of the first of from that projects records
// as trusted, or nil when none is.
func trustedEntry(projects map[string]map[string]any, from []string) map[string]any {
	for _, f := range from {
		if trusted, _ := projects[f]["hasTrustDialogAccepted"].(bool); trusted && f != "" {
			return projects[f]
		}
	}
	return nil
}

// TrustOwnDir marks a directory the dispatcher itself created as trusted, so a
// session started there does not stop on Claude Code's trust dialog before it
// reads its first word. It is the one place trust is written rather than
// inherited, and it is only for a directory under the dispatcher's own state
// (the steward's): InheritTrustFor will not invent trust for a human's repo, and
// nothing should — but a folder we made, holding nothing but our own brief, has
// no one else to ask.
func TrustOwnDir(dir string) bool { return TrustOwnDirFor("", dir) }

// TrustOwnDirFor is TrustOwnDir in the config directory a session runs under
// ("" is the human's own login): trust lives in that directory's .claude.json,
// so a folder trusted for one subscription is a stranger to every other. A
// branchless dispatch's folder (branchless.go) is the second folder of our own,
// and it can run on any account.
func TrustOwnDirFor(configDir, dir string) bool {
	path := claudeConfigPath()
	if configDir != "" {
		path = filepath.Join(configDir, ".claude.json")
	}
	if path == "" || dir == "" {
		return false
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	var cfg map[string]json.RawMessage
	if json.Unmarshal(raw, &cfg) != nil {
		return false
	}
	var projects map[string]map[string]any
	if p, ok := cfg["projects"]; ok {
		if json.Unmarshal(p, &projects) != nil {
			return false
		}
	}
	if projects == nil {
		projects = map[string]map[string]any{}
	}
	if trusted, _ := projects[dir]["hasTrustDialogAccepted"].(bool); trusted {
		return true
	}
	entry := projects[dir]
	if entry == nil {
		entry = map[string]any{}
	}
	entry["hasTrustDialogAccepted"] = true
	projects[dir] = entry
	encoded, err := json.Marshal(projects)
	if err != nil {
		return false
	}
	cfg["projects"] = encoded
	out, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return false
	}
	return writeAtomic(path, out) == nil
}

// writeAtomic replaces path in one rename, so a crash mid-write cannot leave
// Claude Code with a truncated config.
func writeAtomic(path string, data []byte) error {
	dir := filepath.Dir(path)
	f, err := os.CreateTemp(dir, ".claude-dispatcher-*.json")
	if err != nil {
		return err
	}
	tmp := f.Name()
	defer func() { _ = os.Remove(tmp) }()
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	if fi, err := os.Stat(path); err == nil {
		_ = os.Chmod(tmp, fi.Mode())
	}
	return os.Rename(tmp, path)
}

// readClaudeProjects reads one Claude Code config file as a generic map — this
// file is Claude Code's, not ours, and it carries far more than trust, so
// round-tripping every key we do not understand is the only safe way to edit
// it — along with its projects table decoded. A missing projects table is an
// empty one; an unreadable or malformed file is not ok.
func readClaudeProjects(path string) (map[string]json.RawMessage, map[string]map[string]any, bool) {
	if path == "" {
		return nil, nil, false
	}
	// Claude Code rewrites this file from every running session, and a read
	// that lands mid-write does not parse. That failure is silent — trust is
	// simply not inherited, and the session stops on its trust prompt — so a
	// file that will not parse is read again before it is given up on.
	var cfg map[string]json.RawMessage
	for attempt := 0; ; attempt++ {
		raw, err := os.ReadFile(path)
		if err != nil {
			return nil, nil, false
		}
		if json.Unmarshal(raw, &cfg) == nil {
			break
		}
		if attempt == 2 {
			return nil, nil, false
		}
		time.Sleep(100 * time.Millisecond)
	}
	var projects map[string]map[string]any
	if p, ok := cfg["projects"]; ok {
		if json.Unmarshal(p, &projects) != nil {
			return nil, nil, false
		}
	}
	if projects == nil {
		projects = map[string]map[string]any{}
	}
	return cfg, projects, true
}
