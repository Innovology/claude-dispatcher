package dispatch

// repoconfig.go offers a branchless conversation the agents, skills and
// commands its repositories keep for Claude Code.
//
// Claude Code reads those from the .claude folder of the directory a session
// starts in, and of each directory it is given with --add-dir — at that
// directory's own root, never below it. A conversation starts in a folder of
// ours, and on the project layout the directory it is given for a repository is
// the project folder (Scope.dirs), which holds the repository's checkouts and
// no .claude of its own. The definitions are a level down, in every checkout.
// So a conversation on player-app was told "Agent type 'code-adversary' not
// found" in a product where every dispatch has that agent, and it ran a
// general-purpose one told to read the definition instead: the review happened
// without the definition's tool list, the one thing that kept the reviewer
// from editing.
//
// Giving claude each checkout as a directory of its own loads them, and decides
// a clash in a way no order of directories can make right. Two repositories of
// that product both define code-adversary, each for its own repository, and
// measured on claude 2.1.337 the last directory given wins an agent while the
// first one given wins a skill. The folder a session starts in beats every
// directory it is given, for both. So each repository's entries are linked into
// the conversation's own folder, and where two offer one name the first linked
// keeps it: the checkout the conversation took a branch in, then the repository
// it is on, then the rest of its product in the order it was given them.
//
// Claude reads them once, when the session starts — a link made mid-session is
// not offered until the next — so they are made again at every launch and
// resume: a repository's new agent arrives, a removed one goes, and a
// conversation launched before this was written is given them when it resumes.

import (
	"os"
	"path/filepath"
	"strings"

	"claude-dispatcher/internal/repos"
	"claude-dispatcher/internal/state"
)

// repoConfigKinds are the folders of a repository's .claude that hold what a
// session is offered by name. Its settings, hooks and agent memory are not
// among them: those configure or record work in that checkout, and the
// conversation works in none of the human's.
var repoConfigKinds = []string{"agents", "skills", "commands"}

// linkRepoConfig makes home's .claude/<kind> offer every entry of each
// checkout's .claude/<kind>, by a symbolic link to it, for each kind. The first
// checkout to offer a name keeps it, compared case-blind as a case-blind disk
// and claude's own lookup compare them. Every link already in home is one this
// made and is made again, so nothing stays linked to a checkout the
// conversation no longer has; anything else in those folders is the
// conversation's own, and keeps its name ahead of every repository's.
//
// A checkout's entries are offered only where the human trusts its repository
// (trustedIn), in the account the session runs under or their own: an agent
// can declare hooks and MCP servers of its own, and home is trusted on our
// word (TrustOwnDirFor), so a link into it is that word given for the
// repository. Nothing here is fatal. A link the system will not make is a
// conversation without that entry, which is what every conversation was
// before this.
func linkRepoConfig(home, configDir string, checkouts []string) {
	trusted := trustedIn(configDir)
	var from []string
	for _, c := range checkouts {
		if c == "" || !trusted(heldTrustKeys(c)...) {
			continue
		}
		seen := false
		for _, f := range from {
			if samePath(f, c) {
				seen = true
				break
			}
		}
		if !seen {
			from = append(from, c)
		}
	}
	for _, kind := range repoConfigKinds {
		dst := filepath.Join(home, ".claude", kind)
		taken := map[string]bool{}
		if entries, err := os.ReadDir(dst); err == nil {
			for _, e := range entries {
				if e.Type()&os.ModeSymlink != 0 {
					_ = os.Remove(filepath.Join(dst, e.Name()))
					continue
				}
				taken[strings.ToLower(e.Name())] = true
			}
		}
		for _, c := range from {
			src := filepath.Join(c, ".claude", kind)
			entries, err := os.ReadDir(src)
			if err != nil {
				continue
			}
			for _, e := range entries {
				name := e.Name()
				if strings.HasPrefix(name, ".") || taken[strings.ToLower(name)] {
					continue
				}
				if err := os.MkdirAll(dst, 0o755); err != nil {
					break
				}
				if os.Symlink(filepath.Join(src, name), filepath.Join(dst, name)) == nil {
					taken[strings.ToLower(name)] = true
				}
			}
		}
	}
}

// offeredFrom is where a branchless record's conversation is offered its
// repositories' agents from, first to last: the checkout it took a branch in,
// the repository it is on, then the one repository each folder it was given
// holds (repos.Held), in the order it was given them. Resume has the record and
// no scope, and this is the scope's order read back off it.
func offeredFrom(d *state.Dispatch) []string {
	from := []string{d.Checkout, d.RepoPath}
	for _, dir := range d.AddDirs {
		if r, ok := repos.Held(dir); ok {
			from = append(from, r.Path)
		}
	}
	return from
}

// trustedIn is a test of whether one of a set of folders is one the human
// trusts in configDir's Claude Code config ("" is their own login), else in
// their own: the two files inheritTrust reads a repository's trust from, read
// once for every question asked of it.
func trustedIn(configDir string) func(keys ...string) bool {
	var files []map[string]map[string]any
	own := claudeConfigPath()
	path := own
	if configDir != "" {
		path = filepath.Join(configDir, ".claude.json")
	}
	if _, projects, ok := readClaudeProjects(path); ok {
		files = append(files, projects)
	}
	if path != own {
		if _, projects, ok := readClaudeProjects(own); ok {
			files = append(files, projects)
		}
	}
	return func(keys ...string) bool {
		for _, projects := range files {
			if trustedEntry(projects, keys) != nil {
				return true
			}
		}
		return false
	}
}
