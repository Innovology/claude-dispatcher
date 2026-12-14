// Package config loads the dispatcher configuration: which directory roots to
// scan for repositories, and how repos map onto products for the roll-up view.
package config

import (
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/BurntSushi/toml"
)

type Config struct {
	// Roots are directories scanned (a few levels deep) for git repositories.
	Roots []string `toml:"roots"`
	// Products maps a product name to the repos that belong to it, powering the
	// portfolio roll-up lens. A repo is named as the cockpit shows it — from its
	// origin remote, which is not always the name of its folder.
	Products map[string][]string `toml:"products"`
	// DeployWorkflows overrides deploy-workflow auto-detection per repo, keyed
	// by repo name. Unlisted repos use the first workflow whose name looks
	// deploy-ish (deploy/release/publish/ship/prod).
	DeployWorkflows map[string]string `toml:"deploy_workflows"`
	// Checkouts pins which working tree a repo's row acts in, keyed by repo
	// name, for repos whose trunk is not spelled the way the automatic choice
	// guesses — the main worktree, then a checkout on main, then on master.
	// A repo that merges into `dev` matches none of those and would be read from
	// a branch nobody ships. Set from the assignment editor (`p`), and ignored
	// when it names a path git does not list as a worktree of that repo, since a
	// pin is a choice between the checkouts that exist, not a way to invent one.
	Checkouts map[string]string `toml:"checkouts,omitempty"`
	// RootBranches is the branch a repo's dispatches are cut from when the form
	// names none, keyed by repo name. Unlisted repos are cut from the remote's
	// default branch, read from origin at launch (dispatch/root.go). A pinned
	// checkout is not this: [checkouts] decides what a row reads, and a repo
	// whose work merges into `dev` while origin's HEAD says `main` needs both.
	RootBranches map[string]string `toml:"root_branches,omitempty"`
	// Sockets names the supervisor server a repo's sessions live on, keyed by
	// repo name. Unlisted repos use their own name, so every repo is its own
	// server without anyone configuring anything; an entry is for a human who
	// already keeps per-project servers under names of their own choosing,
	// which is a label chosen outside the repository and therefore not
	// something any amount of reading the repo could discover.
	Sockets map[string]string `toml:"sockets,omitempty"`
	// SessionEnv overrides the command a repo's sessions are launched under,
	// keyed by repo name. Unlisted repos are read: a checkout with a flake.nix
	// on a machine with nix is launched under `nix develop`. An entry set to ""
	// turns that off for a repo whose flake nix develop cannot open.
	SessionEnv map[string]string `toml:"session_env,omitempty"`

	// Integrations (optional). Matching env vars, when set, override these so a
	// secret can be kept out of the file. Edited in-app from the cockpit.
	LinearAPIKey string `toml:"linear_api_key,omitempty"` // Linear backlog source
	AzureOrg     string `toml:"azure_org,omitempty"`      // Azure DevOps org URL
	AzureProject string `toml:"azure_project,omitempty"`  // Azure DevOps project
	// Linear maps a product name to the Linear token its backlog is read with.
	// A token sees one workspace and only the teams Linear granted it, so a
	// portfolio spanning several workspaces needs one each — as do two products
	// in one workspace, who get a team-scoped key apiece. A product with no
	// entry reads with LinearAPIKey, which the settings editor holds. Edited on
	// the products lens's assignment editor (`l`), because this map is keyed by
	// product NAME and that screen is where names are made — hand-writing it
	// means retyping a key that has to match one exactly, in another file, with
	// silence as the only feedback when it does not.
	Linear map[string]string `toml:"linear,omitempty"`
	// Keys rebinds cockpit actions: action id → the key that runs it. Every
	// action the cockpit has is listed by `?`, which is built from the same
	// table this overrides, so the help sheet can never describe a binding the
	// cockpit does not have. An id that is not an action, a key already bound to
	// something else in the same scope, or an attempt to rebind ctrl+c, is
	// refused by name at startup rather than dropped — a silently ignored line
	// presents as a key that stopped working.
	Keys map[string]string `toml:"keys,omitempty"`
	// Gates names the ONE check that is a repo's verdict, keyed by the repo
	// NAME as the cockpit shows it — the name git knows the repository by,
	// which is not always the name of the folder it sits in: a checkout whose
	// origin remote names it something else is listed, grouped and dispatched
	// under that name everywhere. Write the folder name instead and the key
	// matches nothing, the cell stays exactly as it was, and nothing says so —
	// so take the spelling from the products lens or the assignment editor
	// rather than from the path. A repository with an umbrella workflow has already
	// decided what "green" means — an aggregator job that depends on every lane
	// and allow-lists the ones the active profile deliberately turned off — so
	// the individual check conclusions beside it are noise: a lane skipped by
	// design reads as neither pass nor fail, and a lane that failed is usually
	// already reflected in the aggregator. Naming it here is the only way the
	// cockpit can know: the branch-rules API that would say which check is
	// required answers 403 on this plan, and GitHub's own mergeStateStatus
	// disagrees with the gate (UNSTABLE, i.e. mergeable, on a pull request
	// whose aggregator is FAILURE). Unlisted repos keep the old reading of
	// every check at once, so this changes nothing for a repo that does not
	// name a gate.
	Gates map[string]string `toml:"gates,omitempty"`
	// Colors is the prompt-bar colour a dispatch's session is given — Claude
	// Code's own /color — keyed by repo name or product name, the repo's entry
	// winning. One of red, blue, green, yellow, purple, orange, pink or cyan;
	// anything else is ignored. Unlisted repos keep Claude Code's default.
	Colors map[string]string `toml:"colors,omitempty"`
	// Accounts maps a name to a Claude Code config directory: each directory
	// is its own login (Claude Code keys its credentials — the macOS keychain
	// entry included — to CLAUDE_CONFIG_DIR), so each is one subscription a
	// dispatch can run under. The human's own login is always there as
	// "default" and is never listed here. Added with `claude-dispatcher
	// account add`, which also logs the directory in and installs the hooks
	// and status line it needs.
	Accounts map[string]string `toml:"accounts,omitempty"`
	// Theme is the cockpit's colours: "system" (and empty) follows the light/
	// dark switch, live while the cockpit is open; a theme's name — "light",
	// "dark" — holds that theme whatever the switch says. Edited in settings.
	Theme string `toml:"theme,omitempty"`
	// Shell is the interactive shell a dispatch pane drops to once claude
	// exits. The launch line itself is POSIX and always runs under /bin/sh —
	// that is not configurable, because a line written for sh handed to a shell
	// that cannot parse it is a session that dies before claude ever starts.
	// This names only what replaces it at the end, so the pane you jump into is
	// the shell you use everywhere else.
	//
	// Empty is not "bash": it means ask tmux for the `default-shell` the pane
	// is sitting in, and fall back to $SHELL. The key exists because that
	// answer is only available from a running server — a tmux.conf may compute
	// its default-shell in a `run-shell` job, so there is nothing in the file
	// to read — and because a shell we were told about is one the idle check
	// can recognise by name. It is a path, not a name: the pane checks it is
	// executable, and a bare "fish" falls through to $SHELL.
	Shell string `toml:"shell,omitempty"`
	// AppearanceFile is a file whose contents are the word "light" or "dark":
	// the light/dark switch as a desktop that writes it to a file publishes it,
	// read before the portal is asked.
	//
	// The portal is not universal. On a NixOS/niri desktop running
	// dankMaterialShell it answers "no preference" while the desktop is in
	// light mode and writes that word to a file its tmux config reads. A
	// reporter that can only ask D-Bus is blind there, and a theme switch that
	// is a script rather than a desktop environment is blind the same way.
	//
	// Naming one is cheaper as well as truer: it is a read rather than a
	// subprocess, so following the switch costs nothing. A file that is
	// missing or says something else is skipped, never obeyed — see
	// appearance.FromFile.
	AppearanceFile string `toml:"appearance_file,omitempty"`
	// Worktrees is where a dispatch's own checkout is cut: "state" (the
	// default, and what every install did before this key existed) puts it
	// under ~/.local/state/claude-dispatcher/worktrees/<repo>/<slug>, and
	// "project" puts it beside the repository's other checkouts.
	//
	// The state directory is the safe default: a dispatch worktree is this
	// tool's bookkeeping, `x` deletes a clean one, and deleting inside
	// somebody's project directory on a keypress is a different proposition
	// from deleting inside our own. It is the wrong default for a machine that
	// already keeps one folder per branch beside a bare repo, where a dispatch
	// is the only checkout that lives somewhere else — invisible in the project
	// it belongs to, and listed by git as a worktree whose folder is not there.
	//
	// "project" needs somewhere the others already are. That is the layout
	// where the repository's common git dir is NOT inside a working tree
	// (`<project>/.bare` with the checkouts as siblings, giving
	// `<project>/<slug>`), or a clone whose own worktrees sit beside it named
	// after it (`app` with `app-login` next to it, giving `app-<slug>`). A
	// clone with no worktree there falls back to the state directory rather
	// than inventing a convention next to it.
	Worktrees string `toml:"worktrees,omitempty"`
	// BranchPrefix is what a dispatch's branch name starts with, before the
	// feature's slug. Unset means "feature/", which is what every dispatch has
	// always been cut as; `branch_prefix = ""` means none, so the branch is the
	// slug and nothing else.
	//
	// It is a pointer because those two are different answers and a string
	// cannot tell them apart: an absent key and an explicitly empty one both
	// decode to "", and one of them has to mean the default while the other
	// means the human asking for a bare name.
	//
	// Why anyone would: with `worktrees = "project"` the checkout is a folder
	// named for the feature beside the repo's others, and a prefixed branch
	// makes every one of them a folder whose name is not its branch — the
	// mismatch a per-branch-folder layout exists to avoid. Dropping the prefix
	// makes a dispatch indistinguishable from a worktree the human cut by
	// hand, which on such a machine is the point.
	BranchPrefix *string `toml:"branch_prefix,omitempty"`
	// GCRoots is the directory a dispatch's dev shell is kept in as a nix GC
	// root: one folder per checkout, named for its path with every "/" as
	// "%", holding the profile `nix develop --profile` records. Unset is the
	// state directory's own (gcroots/, beside worktrees/).
	//
	// It is a setting so the folder can be shared: a human whose own helper
	// keeps its `nix develop` shells the same way points this at that
	// directory, and a checkout opened both ways is one root rather than two,
	// swept by whichever notices first that its checkout has gone.
	//
	// An absolute path, or one starting with ~. Anything else is ignored for
	// the default, because nix reads a relative profile from where the client
	// stands, which is the dispatch's worktree.
	GCRoots string `toml:"gc_roots,omitempty"`
	// RecapKeyword is what the human types to a product's steward on coming
	// back, to be asked everything it saved for them while they were away:
	// each choice as a menu, the rest with the context someone gone for hours
	// needs. Unset is DefaultRecapKeyword. Read when a steward starts.
	RecapKeyword string `toml:"recap_keyword,omitempty"`
	// StewardAwayAfter is how long a question a steward asked can go
	// unanswered before it takes the human to be away: it stops holding work
	// for the answer, moves what it can around it, and saves the question for
	// the recap. A Go duration ("15m", "1h"); unset is DefaultStewardAwayAfter.
	StewardAwayAfter string `toml:"steward_away_after,omitempty"`
	// StewardReopen is whether the cockpit reopens a product's steward whose
	// session went away without anyone ending it — a reboot, a crash, claude
	// exiting. StewardReopenNever (unset) leaves it for the human to reopen
	// from the picker; StewardReopenInterrupted resumes the same conversation
	// from the poll, while a cockpit is open. A steward the human ended never
	// comes back either way (ADR 0029).
	StewardReopen string `toml:"steward_reopen,omitempty"`
}

// What steward_reopen can say. Never is first: it is the default, and the
// settings screen steps through them in this order.
const (
	StewardReopenNever       = "never"
	StewardReopenInterrupted = "interrupted"
)

// StewardReopenModes is every steward_reopen, the default first.
var StewardReopenModes = []string{StewardReopenNever, StewardReopenInterrupted}

// StewardReopenMode is steward_reopen as it is acted on. Anything but
// "interrupted" is never, because a misspelt opt-in must not turn on a machine
// acting by itself.
func (c *Config) StewardReopenMode() string {
	if c != nil && strings.EqualFold(strings.TrimSpace(c.StewardReopen), StewardReopenInterrupted) {
		return StewardReopenInterrupted
	}
	return StewardReopenNever
}

// ReopensInterruptedStewards reports whether the poll reopens an interrupted
// steward.
func (c *Config) ReopensInterruptedStewards() bool {
	return c.StewardReopenMode() == StewardReopenInterrupted
}

// DefaultBranchPrefix is what a dispatch's branch is called when nobody says
// otherwise: every dispatch works on a feature branch, including in repos that
// ship from main.
const DefaultBranchPrefix = "feature/"

// SessionColors is every colour Claude Code's /color takes, as 2.1.281's own
// argument hint lists them ("default" aside, which is the absence of one).
var SessionColors = []string{"red", "blue", "green", "yellow", "purple", "orange", "pink", "cyan"}

// ColorFor is the prompt-bar colour repo's dispatches are given: the repo's own
// [colors] entry, else its product's, else "". A value /color would refuse is
// no colour at all, rather than a session told something it answers with an
// error.
func (c *Config) ColorFor(repo, product string) string {
	if c == nil {
		return ""
	}
	for _, k := range []string{repo, product} {
		if k == "" {
			continue
		}
		if v, ok := c.Colors[k]; ok {
			v = strings.ToLower(strings.TrimSpace(v))
			if slices.Contains(SessionColors, v) {
				return v
			}
			return ""
		}
	}
	return ""
}

// DefaultRecapKeyword is what brings a steward's saved questions back when
// config names nothing else.
const DefaultRecapKeyword = "recap"

// DefaultStewardAwayAfter is how long a steward's question waits before the
// human counts as away, when config names nothing else: long enough to answer
// from the next room, short enough that an evening out does not hold a CI
// queue for the length of it.
const DefaultStewardAwayAfter = 15 * time.Minute

// Recap is the keyword that brings a steward's saved questions back.
func (c *Config) Recap() string {
	if c == nil || strings.TrimSpace(c.RecapKeyword) == "" {
		return DefaultRecapKeyword
	}
	return strings.TrimSpace(c.RecapKeyword)
}

// AwayAfter is how long a steward's question waits before the human counts as
// away. A value that does not read as a positive duration is the default, the
// settings screen refusing it before it is ever written (AwayAfterProblem).
func (c *Config) AwayAfter() time.Duration {
	if c == nil {
		return DefaultStewardAwayAfter
	}
	if d, err := time.ParseDuration(strings.TrimSpace(c.StewardAwayAfter)); err == nil && d > 0 {
		return d
	}
	return DefaultStewardAwayAfter
}

// AwayAfterProblem is why s cannot be steward_away_after, or "".
func AwayAfterProblem(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	if d, err := time.ParseDuration(s); err != nil || d <= 0 {
		return "a duration such as 15m or 1h"
	}
	return ""
}

// RootBranchFor is the branch repo's dispatches are cut from when the form
// names none, or "" for the remote's default.
func (c *Config) RootBranchFor(repo string) string {
	if c == nil {
		return ""
	}
	return strings.TrimSpace(c.RootBranches[repo])
}

// EffectiveBranchPrefix is the prefix a dispatch is cut with when nobody
// changes it on the form: branch_prefix as written, or DefaultBranchPrefix
// where it is not written at all. It is what both forms open on, so the branch
// they preview is the branch the launch cuts.
func (c *Config) EffectiveBranchPrefix() string {
	if c == nil || c.BranchPrefix == nil {
		return DefaultBranchPrefix
	}
	return strings.TrimSpace(*c.BranchPrefix)
}

// WorktreesBesideProject reports whether a dispatch's checkout is cut beside
// the repository's other ones rather than under the state directory.
func (c *Config) WorktreesBesideProject() bool {
	return c != nil && strings.EqualFold(strings.TrimSpace(c.Worktrees), "project")
}

// GCRootsPath is GCRoots with ~ expanded, or "" when none is named or the one
// named is not an absolute path.
func (c *Config) GCRootsPath() string {
	if c == nil {
		return ""
	}
	p := ExpandHome(strings.TrimSpace(c.GCRoots))
	if !filepath.IsAbs(p) {
		return ""
	}
	return filepath.Clean(p)
}

// AppearancePath is AppearanceFile with ~ expanded, or "" when none is named.
func (c *Config) AppearancePath() string {
	if c == nil {
		return ""
	}
	return ExpandHome(strings.TrimSpace(c.AppearanceFile))
}

func Dir() string {
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".config", "claude-dispatcher")
}

func Path() string { return filepath.Join(Dir(), "config.toml") }

func Load() (*Config, error) {
	var cfg Config
	if _, err := toml.DecodeFile(Path(), &cfg); err != nil {
		return nil, err
	}
	return &cfg, nil
}

// ExpandedRoots returns Roots with ~ expanded and duplicates removed.
func (c *Config) ExpandedRoots() []string {
	seen := map[string]bool{}
	var out []string
	for _, r := range c.Roots {
		p := ExpandHome(r)
		if p != "" && !seen[p] {
			seen[p] = true
			out = append(out, p)
		}
	}
	return out
}

// ProductFor returns the product a repo (by name) belongs to, or "".
func (c *Config) ProductFor(repoName string) string {
	for product, names := range c.Products {
		for _, n := range names {
			if n == repoName {
				return product
			}
		}
	}
	return ""
}

func ExpandHome(p string) string {
	if p == "~" || strings.HasPrefix(p, "~/") {
		home, err := os.UserHomeDir()
		if err != nil {
			return p
		}
		return filepath.Join(home, strings.TrimPrefix(p, "~"))
	}
	return p
}

// DefaultRoot suggests a scan root: the parent of the working directory
// (running from inside one repo usually means its siblings are repos too),
// falling back to ~.
func DefaultRoot() string {
	if wd, err := os.Getwd(); err == nil {
		return filepath.Dir(wd)
	}
	return "~"
}

// Save writes the config file, regenerating the commented template around the
// current values so the file stays self-documenting after edits from the
// cockpit settings view.
func Save(c *Config) error {
	if err := os.MkdirAll(Dir(), 0o755); err != nil {
		return err
	}
	var b strings.Builder
	b.WriteString("# Claude Dispatcher configuration.\n\n")
	b.WriteString("# Directories scanned (up to 3 levels deep) for git repositories.\n")
	b.WriteString("# Editable from the cockpit: press `,`.\n")
	b.WriteString("roots = " + tomlStrings(c.Roots) + "\n\n")
	// Top-level integration keys must precede the first [table] in TOML.
	b.WriteString("# Integrations (optional; edit in-app with `,`). Matching env vars override.\n")
	b.WriteString("# linear_api_key is the unscoped Linear key: the whole backlog when no\n")
	b.WriteString("# product names one below, and what a product with no entry is read with.\n")
	fmt.Fprintf(&b, "linear_api_key = %q\n", c.LinearAPIKey)
	b.WriteString("# Azure Boards backlog (needs the az CLI logged in): the org URL and project.\n")
	fmt.Fprintf(&b, "azure_org = %q\n", c.AzureOrg)
	fmt.Fprintf(&b, "azure_project = %q\n", c.AzureProject)
	b.WriteString("# The cockpit's colours: \"system\" follows your light/dark switch, live while\n")
	b.WriteString("# the cockpit is open; \"light\" or \"dark\" holds one. Edit in-app with `,`.\n")
	if c.Theme == "" {
		b.WriteString("# theme = \"system\"\n")
	} else {
		fmt.Fprintf(&b, "theme = %q\n", c.Theme)
	}
	b.WriteString("# The shell a dispatch pane drops to when claude exits. Unset asks tmux for\n")
	b.WriteString("# the default-shell of the server the pane runs on, then falls back to\n")
	b.WriteString("# $SHELL. Name one here to be sure — a tmux.conf that sets default-shell\n")
	b.WriteString("# from a run-shell job has nothing in the file for us to read. A full path:\n")
	b.WriteString("# a bare name is not looked up, and falls through to $SHELL.\n")
	if c.Shell == "" {
		b.WriteString("# shell = \"/usr/bin/fish\"\n")
	} else {
		fmt.Fprintf(&b, "shell = %q\n", c.Shell)
	}
	b.WriteString("# A file holding the word \"light\" or \"dark\" — your desktop's own\n")
	b.WriteString("# light/dark switch, read before the freedesktop portal is asked. Name one\n")
	b.WriteString("# when the portal reports \"no preference\" but your theme still changes,\n")
	b.WriteString("# which is every setup whose switch is a script rather than a desktop.\n")
	if c.AppearanceFile == "" {
		b.WriteString("# appearance_file = \"~/path/to/your/mode-file\"\n")
	} else {
		fmt.Fprintf(&b, "appearance_file = %q\n", c.AppearanceFile)
	}
	b.WriteString("# Where a dispatch's own checkout is cut. \"state\" (the default) keeps it\n")
	b.WriteString("# under ~/.local/state/claude-dispatcher/worktrees; \"project\" puts it beside\n")
	b.WriteString("# the repo's other checkouts: <project>/<slug> for a <project>/.bare layout,\n")
	b.WriteString("# app-<slug> for a clone whose worktrees sit beside it as app-<name>. A\n")
	b.WriteString("# clone with no worktrees beside it stays in the state directory either way.\n")
	if c.Worktrees == "" {
		b.WriteString("# worktrees = \"project\"\n")
	} else {
		fmt.Fprintf(&b, "worktrees = %q\n", c.Worktrees)
	}
	b.WriteString("# What a dispatch's branch name starts with. Unset is \"feature/\"; an empty\n")
	b.WriteString("# string is no prefix at all, so the branch is the feature's name and a\n")
	b.WriteString("# checkout folder beside the project carries the same name as its branch.\n")
	if c.BranchPrefix == nil {
		b.WriteString("# branch_prefix = \"\"\n")
	} else {
		fmt.Fprintf(&b, "branch_prefix = %q\n", *c.BranchPrefix)
	}
	b.WriteString("# Where a session's `nix develop` shell is kept as a GC root, so garbage\n")
	b.WriteString("# collection does not delete it while its checkout is there: one folder per\n")
	b.WriteString("# checkout, its path with every / as %. Unset is gcroots/ in the state\n")
	b.WriteString("# directory. Point it at the folder your own `nix develop --profile` helper\n")
	b.WriteString("# keeps, laid out the same way, to share one root per checkout. Absolute or ~.\n")
	if c.GCRoots == "" {
		b.WriteString("# gc_roots = \"~/.local/state/dev-shells/gcroots\"\n")
	} else {
		fmt.Fprintf(&b, "gc_roots = %q\n", c.GCRoots)
	}
	b.WriteString("# What you type to a product's steward when you come back, to be asked every\n")
	b.WriteString("# question it saved while you were away. Unset is \"recap\". Edit in-app with `,`.\n")
	if c.RecapKeyword == "" {
		b.WriteString("# recap_keyword = \"recap\"\n")
	} else {
		fmt.Fprintf(&b, "recap_keyword = %q\n", c.RecapKeyword)
	}
	b.WriteString("# How long a steward's question can go unanswered before it takes you to be\n")
	b.WriteString("# away: it stops holding work for the answer and saves the question for the\n")
	b.WriteString("# recap. A duration such as \"15m\" or \"1h\"; unset is 15m.\n")
	if c.StewardAwayAfter == "" {
		b.WriteString("# steward_away_after = \"15m\"\n")
	} else {
		fmt.Fprintf(&b, "steward_away_after = %q\n", c.StewardAwayAfter)
	}
	b.WriteString("# Whether a steward whose session went away without you ending it — a\n")
	b.WriteString("# reboot, a crash, claude exiting — is reopened on its own. \"never\" (unset)\n")
	b.WriteString("# leaves it for you to reopen from t; \"interrupted\" resumes the same\n")
	b.WriteString("# conversation from the cockpit's poll, while a cockpit is open. One you\n")
	b.WriteString("# ended never comes back. Edit in-app with `,`.\n")
	if c.StewardReopen == "" {
		b.WriteString("# steward_reopen = \"interrupted\"\n\n")
	} else {
		fmt.Fprintf(&b, "steward_reopen = %q\n\n", c.StewardReopen)
	}
	b.WriteString("# The Linear token each product's backlog is read with, keyed by product\n")
	b.WriteString("# name. A token sees one workspace and only the teams Linear granted it, so\n")
	b.WriteString("# two products in one workspace get a team-scoped key each — scope it where\n")
	b.WriteString("# you create it. Products with no entry read with linear_api_key above.\n")
	b.WriteString("# acme-shop = \"lin_api_...\"\n")
	b.WriteString("[linear]\n")
	for _, k := range slices.Sorted(maps.Keys(c.Linear)) {
		fmt.Fprintf(&b, "%s = %q\n", tomlKey(k), c.Linear[k])
	}
	b.WriteString("\n")
	b.WriteString("# The one check that is a repo's verdict. A repo with an umbrella workflow\n")
	b.WriteString("# has already decided what green means — an aggregator job depending on every\n")
	b.WriteString("# lane — so name that job here and the repo's row reads it instead of every\n")
	b.WriteString("# check at once. Unlisted repos keep reading every check, as they always have.\n")
	b.WriteString("# Keyed by the repo NAME as the cockpit shows it, which is the name git knows\n")
	b.WriteString("# the repository by and not always its folder's: a key spelled from the path\n")
	b.WriteString("# matches nothing and changes nothing, silently. Copy it off the products lens.\n")
	b.WriteString("# shop-api = \"All gates green\"\n")
	b.WriteString("[gates]\n")
	for _, k := range slices.Sorted(maps.Keys(c.Gates)) {
		fmt.Fprintf(&b, "%s = %q\n", tomlKey(k), c.Gates[k])
	}
	b.WriteString("\n")
	b.WriteString("# The prompt-bar colour a dispatch's session is given (Claude Code's /color),\n")
	b.WriteString("# keyed by repo name or product name; a repo's own entry wins over its product's.\n")
	b.WriteString("# red, blue, green, yellow, purple, orange, pink or cyan.\n")
	b.WriteString("# shop-api = \"orange\"\n")
	b.WriteString("[colors]\n")
	for _, k := range slices.Sorted(maps.Keys(c.Colors)) {
		fmt.Fprintf(&b, "%s = %q\n", tomlKey(k), c.Colors[k])
	}
	b.WriteString("\n")
	b.WriteString("# Further Claude subscriptions a dispatch can run under: a name, and the\n")
	b.WriteString("# Claude Code config directory logged in to it (CLAUDE_CONFIG_DIR). Your own\n")
	b.WriteString("# login is always \"default\". Add one with `claude-dispatcher account add <name>`.\n")
	b.WriteString("# work = \"~/.claude-work\"\n")
	b.WriteString("[accounts]\n")
	for _, k := range slices.Sorted(maps.Keys(c.Accounts)) {
		fmt.Fprintf(&b, "%s = %q\n", tomlKey(k), c.Accounts[k])
	}
	b.WriteString("\n")
	b.WriteString("# Map product names to repos for the portfolio roll-up. A repo is named as the\n")
	b.WriteString("# cockpit shows it — from its origin remote, not always its folder's name.\n")
	b.WriteString("# acme-shop = [\"shop-api\", \"shop-web\"]\n")
	b.WriteString("[products]\n")
	for _, k := range slices.Sorted(maps.Keys(c.Products)) {
		b.WriteString(tomlKey(k) + " = " + tomlStrings(c.Products[k]) + "\n")
	}
	b.WriteString("\n")
	b.WriteString("# Rebind any cockpit action: \"action id\" = \"key\". The README lists every id;\n")
	b.WriteString("# ? in the cockpit shows what each does and its key now. A key already bound in the\n")
	b.WriteString("# same place, an id that is not an action, or ctrl+c, is refused by name at\n")
	b.WriteString("# startup — the cockpit says so rather than ignoring the line.\n")
	b.WriteString("# \"products.new\" = \"N\"\n")
	b.WriteString("# \"search.next\" = \"n\"\n")
	b.WriteString("[keys]\n")
	for _, k := range slices.Sorted(maps.Keys(c.Keys)) {
		fmt.Fprintf(&b, "%s = %q\n", tomlKey(k), c.Keys[k])
	}
	b.WriteString("\n")
	b.WriteString("# Which checkout (folder) a repo's row reads: its staleness, decisions and\n")
	b.WriteString("# flake come from there. Unlisted repos choose automatically: the main\n")
	b.WriteString("# worktree, else a checkout on main, else master. Pin one with enter in the\n")
	b.WriteString("# assignment editor's fold (2, a, p), which also sets [root_branches] below.\n")
	b.WriteString("# A path git does not list as a worktree is ignored.\n")
	b.WriteString("# shop-api = \"/home/you/src/shop-api/dev\"\n")
	b.WriteString("[checkouts]\n")
	for _, k := range slices.Sorted(maps.Keys(c.Checkouts)) {
		fmt.Fprintf(&b, "%s = %q\n", tomlKey(k), c.Checkouts[k])
	}
	b.WriteString("\n")
	b.WriteString("# The branch a repo's new dispatches are cut from when the form names no\n")
	b.WriteString("# ROOT, always origin's copy of it. Unlisted repos use origin's default.\n")
	b.WriteString("# Why two entries for what looks like one thing: a checkout is a folder and\n")
	b.WriteString("# holds whatever is checked out there today; this is a branch. Pinning sets\n")
	b.WriteString("# both, and they part the day you switch the clone to work on something:\n")
	b.WriteString("#   [checkouts]     shop-api = \"/home/you/src/shop-api\"  # on feature-x now\n")
	b.WriteString("#   [root_branches] shop-api = \"dev\"                     # still cut from origin/dev\n")
	b.WriteString("# shop-api = \"dev\"\n")
	b.WriteString("[root_branches]\n")
	for _, k := range slices.Sorted(maps.Keys(c.RootBranches)) {
		fmt.Fprintf(&b, "%s = %q\n", tomlKey(k), c.RootBranches[k])
	}
	b.WriteString("\n")
	b.WriteString("# The tmux server each repo's sessions live on, keyed by repo name. Unlisted\n")
	b.WriteString("# repos use their own name, so each is its own server and its own PATH: a\n")
	b.WriteString("# session inherits the environment of whatever asked for it, so one server per\n")
	b.WriteString("# repo is what keeps a repo's toolchain in front of every pane you open in it.\n")
	b.WriteString("# Name one here only to match servers you already start yourself, or press\n")
	b.WriteString("# s on the repo in the assignment editor (2, then a), which writes it here.\n")
	b.WriteString("# shop-api = \"shop\"\n")
	b.WriteString("[sockets]\n")
	for _, k := range slices.Sorted(maps.Keys(c.Sockets)) {
		fmt.Fprintf(&b, "%s = %q\n", tomlKey(k), c.Sockets[k])
	}
	b.WriteString("\n")
	b.WriteString("# What a repo's sessions are launched under, so they see that repo's own\n")
	b.WriteString("# binaries. Unlisted repos are read rather than configured: a checkout with a\n")
	b.WriteString("# flake.nix, on a machine with nix, runs under `nix develop`. Set one to \"\" to\n")
	b.WriteString("# stop that for a repo whose flake has no devShell for nix develop to open.\n")
	b.WriteString("# shop-api = \"\"\n")
	b.WriteString("[session_env]\n")
	for _, k := range slices.Sorted(maps.Keys(c.SessionEnv)) {
		fmt.Fprintf(&b, "%s = %q\n", tomlKey(k), c.SessionEnv[k])
	}
	b.WriteString("\n")
	b.WriteString("# Per-repo deploy workflow override (\"done means live\" watches this workflow\n")
	b.WriteString("# succeed after a feature's PR merges). Unlisted repos auto-detect the first\n")
	b.WriteString("# workflow named like deploy/release/publish/ship/prod; repos with no deploy\n")
	b.WriteString("# workflow count merge itself as live.\n")
	b.WriteString("# shop-api = \"Deploy production\"\n")
	b.WriteString("[deploy_workflows]\n")
	for _, k := range slices.Sorted(maps.Keys(c.DeployWorkflows)) {
		fmt.Fprintf(&b, "%s = %q\n", tomlKey(k), c.DeployWorkflows[k])
	}
	return os.WriteFile(Path(), []byte(b.String()), 0o644)
}

var bareKeyRe = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)

func tomlKey(k string) string {
	if bareKeyRe.MatchString(k) {
		return k
	}
	return fmt.Sprintf("%q", k)
}

func tomlStrings(vals []string) string {
	quoted := make([]string, len(vals))
	for i, v := range vals {
		quoted[i] = fmt.Sprintf("%q", v)
	}
	return "[" + strings.Join(quoted, ", ") + "]"
}

// WriteDefault creates the config file if absent, defaulting the scan root to
// the parent directory of the current working directory (or ~).
func WriteDefault() (string, bool, error) {
	path := Path()
	if _, err := os.Stat(path); err == nil {
		return path, false, nil
	}
	if err := Save(&Config{Roots: []string{DefaultRoot()}}); err != nil {
		return path, false, err
	}
	return path, true, nil
}
