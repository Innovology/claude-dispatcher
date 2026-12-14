# Claude Dispatcher

**A terminal cockpit for running a factory of Claude Code sessions across all your repos.** Dispatch work to many repositories at once, then see — at a glance, on one screen — what's working, what shipped, and the one thing that's actually blocked waiting on you.

It sits **above** your repos, not inside any one of them. Every dispatcher is a real `claude` session in its own tmux; the cockpit is a fast, keyboard-driven viewer over all of them.

![Triage: the whole fleet ranked, with a detail panel for the selected row](docs/triage.svg)

---

## Why

You can run ten Claude Code sessions. You can't watch ten terminals. The cockpit collapses the whole fleet into one triage surface: it surfaces the blocked and the finished, keeps the busy ones out of your way, and hands the terminal straight to tmux when you want to jump in.

- **One screen, the whole factory** — dispatchers, PRs, deploys, backlog, usage and velocity across every repo and product.
- **Real data, live** — dispatch records + `git` + `gh` + Linear + Azure Boards, refreshed on an fsnotify watch and a poll. Nothing is mocked.
- **Keyboard-first** — six lenses on the number keys, one key per action, a `:` command palette, and `?` for the map. Every action `?` lists is rebindable in `[keys]`, and `?` is generated from the same table, so it can never describe a binding you don't have.
- **`/` is fzf** — not fzf-like: the matcher is linked in and called in process, so a query ranks the way it does in your terminal, and matches light up where they sit instead of the list collapsing around them.
- **Done means live** — a feature stays open until it's actually deployed, not merely merged.
- **Tokens, not dollars** — built for a Claude subscription; usage speaks in tokens and effort.

## Six lenses

Switch with the number keys. Each lens is a different question about the same factory.

| | lens | the question it answers |
|---|---|---|
| `1` | **triage** | what is blocked, claims done, or waiting on me right now? |
| `2` | **products** | how is each product (many repos) doing? `enter` opens one |
| `3` | **backlog** | GitHub Issues · Linear · Azure Boards, in one list |
| `4` | **usage** | how much of my 5-hour and weekly limits is gone, and when they reset |
| `5` | **decisions** | every decision your repos have written down, wherever it is — ADRs, registers, decided and open sections, rulings — grouped by the file it came from; `[` `]` step a group, `o` opens it in your editor, `/` searches every repo's at once — by number (`4` finds 0004), title or what it says |
| `6` | **velocity** | DORA + what actually reached production |

**Triage is the whole fleet, ranked.** One table of everything in flight — the dispatchers that want you above the ones getting on with it — and a detail panel for the row under the cursor: what it wants, where it stands, and the keys that answer it. The cursor holds its row across refreshes, so nothing moves under your hands.

**`f` narrows to what is running.** Everything working away unattended, with how long since each one last said anything. Nothing there needs you — which is why it sorts below what does. `f` cycles the other filters too.

![The fleet filtered to what is running](docs/working.svg)

**`h` is what has already finished.** Shipped, killed, or simply exited — every dispatcher whose session is over, newest first, on the table the live fleet leaves. `enter` resumes one: the worktree comes back if it was reclaimed and the conversation picks up where it stopped, so a session ending is never the end of it.

**With the fleet clear, the same screen becomes the prompt.** Give it a title — that is the branch — then the brief, which wraps for as long as it needs to be, what "done" means, and the mode it runs in: **auto** takes its own edits and safe commands, **manual** asks you before each step, **plan** changes nothing until you accept the plan. That is Claude Code's own `--permission-mode`, so the session really does open that way. `tab` moves between the fields, `space` cycles the mode, the arrows move the caret in a one-line field (`alt` with them a word, `home`/`end` the ends), `ctrl+u` clears what is before the caret — the field you are in, with the caret at its end — and `ctrl+w` the word before it, `ctrl+g` opens the brief or DONE WHEN in your `$EDITOR` (as in Claude Code), `ctrl+d` dispatches.

![Dispatching straight from an empty fleet](docs/dispatch.svg)

**A product** is many repos — the portfolio roll-up, what is stale, and where the factory is stuck:

![The products lens](docs/products.svg)

**Press `a` to say which repos make up which product.** Mark repos with `space`, `enter` moves them into the selected product, `n` names a new one, and `p` unfolds a row to show where that repo actually lives — one row is one repository, however many worktrees it has on disk. In the fold, `enter` pins which checkout the row reads from (and makes that checkout's branch the repo's root branch), and `s` names the tmux server its sessions run on. It writes straight to `[products]` in your config, so the grouping every other lens uses is one screen away rather than a file you have to remember the syntax for.

![Assigning repos to products](docs/assign.svg)

**Everything carries its hand-coding equivalent.** Four dispatchers can be four typo fixes or four rewritten services, and the row count reads exactly the same either way — so triage prices the whole table, and the row under the cursor, in the hours a senior developer would have spent writing that diff by hand. Velocity does the same for what actually reached production, week by week.

It is the one figure in the cockpit that is a model rather than a measurement, so it always says so: an `≈` wherever it appears, and the rate it assumes printed beside the total. The model reads a `git diff --numstat` — a modified line is charged once and not twice, deleting is cheaper than writing, and generated files (lockfiles, `.pb.go`, vendored trees, minified bundles) cost what running the command cost and nothing per line. It answers *how big is this change*, asked in hours; it is not a measure of value, of difficulty, or of what the dispatcher itself spent. See [`internal/effort`](internal/effort/effort.go), where the rate lives in one named constant.

**Velocity** — DORA delivery metrics beside what actually shipped, because a thousand commits that never merge isn't velocity:

![The velocity lens](docs/velocity.svg)

**One backlog** across GitHub Issues, Linear and Azure Boards — pick, then dispatch. It is grouped by product, in the order the products lens lists them, and scrolls with the cursor, saying how many tickets are above and below the screen. **`o`** orders each product by priority, newest filed, stalest, label or repo, and **`O`** turns the order round. **`p`** shows one product at a time and **`s`** one source:

![The backlog lens](docs/backlog.svg)

**`/`** narrows it to what you are looking for. **`#123`** names issue 123 (a number alone, or Linear's **`eng-124`**, works too). Any other word matches the title the way fzf matches a line, or a word of the body or labels, quoted under the ticket it was found in:

![Searching the backlog](docs/backlog-search.svg)

## Usage limits, as Claude Code reports them

The usage lens shows how much of your **5-hour and weekly limits** is gone — the same percentages claude.ai's usage page shows, because they are Claude Code's own: it hands them to its status line, and `init` installs a status line that records them (wrapping yours, if you have one). Each window shows when it resets, how old the reading is, and its **pace** — the share used against the share of the window gone, so `0.6×` is on track and anything over `1×` will run out before the reset. With more than one subscription, each gets its own bars.

Every session reports the figure from its own last request, so an idle one reports an old number; within one window usage only climbs, so the highest figure is kept. Until any session has reported, the lens falls back to an **estimate** — this machine's transcript tokens against a cap learned from real rate-limit hits — and marks it `≈`.

![The usage lens: Claude Code's own 5-hour and weekly figures, with their resets](docs/usage.svg)

## Several subscriptions

Have more than one Claude subscription? Each one is a Claude Code config directory, and a dispatch can run under any of them:

```sh
claude-dispatcher account add work          # makes ~/.claude-work, installs the hooks, logs it in
claude-dispatcher account                   # who each one is, and what each has left
```

With more than one account configured, the triage table gains an **ACCOUNT** column naming the subscription each dispatcher spends — `default` for your own login.

Both dispatch forms then offer **ACCOUNT**, and beside each one the share of its **5-hour and weekly limits still left** — `default 59%  work 92%`, with both windows and the age of the reading on the selected one. The figures are Claude Code's own: it hands them to its status line, so `init` installs a status line in every account that records them (wrapping yours, if you have one, so it still draws what it drew). An account no session has drawn a status line for yet says so rather than guess. A dispatch on an account that is not logged in, has no hooks, or has never been opened is refused at launch, and its row names the command that fixes it: those sessions would otherwise start and sit there unattended. Resume reopens a dispatcher under the account it ran on, because that is where its transcript lives.

Ran out partway through? Press `a` on the dispatcher's row and pick another account — each listed with what it has left — or from a shell:

```sh
claude-dispatcher swap <id|feature> work
```

Its conversation is copied into that account's directory (the old one keeps its copy) and resumed there under the same session id; if the last turn was ended by an API error — which is how running out arrives — it is told `continue`. It is offered only once the turn is over, since the old claude is ended to make way: a dispatcher mid-turn or on a menu says so instead. An adopted session is yours, so it is never restarted; `/login` in it instead.

## Actions are real

Every act the table offers is wired to the live session — the key hints show only what the selected dispatcher can actually do:

- **`enter`** attach the tmux session at full fidelity (`Ctrl-\` to come back). Coming back **rechecks** rather than redraws: you have just spent minutes driving that session by hand, so the forge is read again instead of replayed from cache, and any session that died without getting a `SessionEnd` out stops being reported as working
- **`y`** on a PR waiting to merge: `gh pr merge --squash --auto`, then mark live. Elsewhere it marks the record shipped, whatever the session is doing: while it is still working, on a prompt or starting, it asks first on the confirm bar (`y` again to mark, `n` to leave it). It is hidden entirely when the dispatcher has produced no commits
- **`x`** kill the session — or, on a session you adopted, release it: the record lets go and your session keeps running · **`s`** skip to the back of the table · **`ctrl+z`** undo
- **a dispatcher that finishes keeps its row.** It drops to a **finished** group at the bottom of the live table, marked ✓ with how it ended, and stays there until **`x`** dismisses it — which is a dismissal, not a kill, since there is nothing left to kill. Nothing takes a row off the table on your behalf: a dispatch that ends is a thing that happened, and a table that clears itself is a table that never told you
- **`p`** park an ask you cannot answer right now — say why, and it drops to a **parked** group at the bottom of the fleet, out of the counts, with your reason on the row. `p` again brings it back, and so does answering it: the shelf clears itself the moment a prompt reaches the session. It survives reboots — a parked dispatcher whose session died resumes from its own row
- **`d`** open the prompt · **`f`** filter the table · **`enter` on a backlog ticket** dispatches it
- **`h`** the dispatchers that have ended and left the table, **newest-worked first**, and **`enter`** on one resumes its session — `claude --resume` on the same transcript, in the same worktree, so it comes back knowing what it already did. If that conversation is still running somewhere on its repo's tmux server — after a reboot, a resume can be pressed twice before the first one's `nix develop` finishes — `enter` sends you to it instead of starting a second claude on the same transcript, and names any other session still running it so you can end the one you do not want. The order is when each was last *worked*, read from its own transcript, never when its record was last written: a finished record goes on being rewritten for the rest of its life by sweeps and forge reconciliation, and ordering by that puts whatever we last touched at the top
- **`space`** marks a dispatcher whose session is over — on the table or in history — and **`R`** resumes every marked one at once without jumping into any (with nothing marked, the row under the cursor): after a reboot, that is the fleet back in one go instead of one jump-in each. Type one line to say to each of them — `continue`, say — or nothing to just reopen them. Each comes back in its own worktree on the account it ran on, the rows turn as they land, and one that would not come back keeps its mark and says why on its row; `esc` clears the marks. From a shell: `claude-dispatcher resume <id|feature>… [--say "…"]`

## Install

Via Homebrew:

```sh
brew install innovology/tap/claude-dispatcher
claude-dispatcher init     # config + repo scan + status hook (asks first)
claude-dispatcher            # open the cockpit
```

Or from source (needs Go):

```sh
make install               # builds to ~/.local/bin/claude-dispatcher
```

Via Nix — try it, or install it into your profile:

```sh
nix run github:Innovology/claude-dispatcher            # no install
nix profile install github:Innovology/claude-dispatcher
```

Declaratively, the way you would pin any other flake-packaged tool. Add the
input:

```nix
inputs.claude-dispatcher.url = "github:Innovology/claude-dispatcher";
```

then take the package in a NixOS module:

```nix
{ pkgs, inputs, ... }:
{
  environment.systemPackages = [
    inputs.claude-dispatcher.packages.${pkgs.stdenv.hostPlatform.system}.default
  ];
}
```

or in home-manager (`home.packages`), or apply `overlays.default` and use
`pkgs.claude-dispatcher`. `inputs.nixpkgs.follows` is safe but not required:
`go.mod` asks for Go 1.26.5, so a nixpkgs older than that would fail to build.

The binary is wrapped with `git` and `tmux` on its PATH — as a fallback, so
your own copies still win — which leaves `claude` and `gh` yours to provide.
`init` records the profile path it was invoked through (`~/.nix-profile/bin/…`,
`/run/current-system/sw/bin/…`), not the `/nix/store` path behind it (or the
`.claude-dispatcher-wrapped` binary the wrapper execs), so the hook survives
upgrades and garbage collection and you do not have to re-run it after every
rebuild.

## Upgrading

When a newer release exists, the cockpit says so in the bottom-right corner.
Press **`U`** and it happens: your package manager runs behind the cockpit —
answering none of its own questions to you, because there is no terminal for
them to appear on — and all of it on screen is one bar above the footer, with
the manager's own last line beside a meter. Then it restarts itself in place,
same terminal, same tmux pane. Your dispatchers are tmux sessions and are not
touched by any of this.

Nothing is asked, and nothing is taken away either: a build that lands while
you are part-way through a dispatch prompt waits until you are done with it
before restarting. A failed upgrade leaves you where you were and puts the
package manager's own reason in the footer.

The corner is fed by a cached check (a few hours old at most, so the cockpit
does not chatter at GitHub). Pressing `U` when it shows nothing does not repeat
that cache — it goes and looks, and if a release did go out in the meantime it
upgrades to it. So `U` is always worth a press, and "`v3.2.3` is the latest" is
only ever said about a check that just ran.

Which command it runs is read from the running binary's own path, not guessed
from your OS:

| installed via | `U` runs |
|---|---|
| Homebrew cask (the tap) | `brew upgrade --cask claude-dispatcher` |
| Homebrew formula | `brew upgrade claude-dispatcher` |
| `nix profile install` | `nix profile upgrade claude-dispatcher` |
| scoop | `scoop update claude-dispatcher` |
| winget | `winget upgrade --id Innovology.claude-dispatcher` (plus the three flags that stop it asking) |

A **declarative** Nix install — home-manager, a NixOS module, a flake input —
is deliberately left alone: the version lives in a file you own, and an
imperative upgrade would either fail or install a second copy shadowing the
declared one. The footer shows the version gap and says `nix-managed` instead
of offering the key. Same for a binary we cannot place (`make install`, or a
copy you moved yourself) — it points at the releases page.

`claude-dispatcher version` prints both lines, which is the quickest way to
see why `U` is or is not on offer:

```
claude-dispatcher v3.1.2
homebrew cask · brew upgrade --cask claude-dispatcher
```

On Windows there is no exec-in-place, so `U` installs and tells you to start
the cockpit again rather than pretending to restart.

`nix develop` gives the full toolchain — Go, `golangci-lint`, `goreleaser`,
`tmux` — for working on the dispatcher itself; `nix flake check` runs the test
suite and the `gofmt` gate.

`~/.local/bin` must be on your PATH ahead of Homebrew's, or a `brew`-installed copy keeps winning:

```sh
echo 'export PATH="$HOME/.local/bin:$PATH"' >> ~/.zshrc
```

> The status hook embeds the absolute path of the binary that ran `init`. If you switch install methods, re-run `init` so the hook points at the new binary.

**Requirements:** macOS or Linux · `tmux` · `git` · the `claude` CLI · `gh` (for PR/deploy signals). Linear and Azure Boards are optional and off until configured.

## Windows

**Recommended: run under WSL2.** The full experience — real `tmux`, in-place attach, reply-without-attaching, the whole cockpit — depends on `tmux` as the process supervisor, and `tmux` is a Linux tool. Install a WSL2 distro (Ubuntu is fine), then use the **Linux** build exactly as documented above (`brew` via Linuxbrew, or `make install`). Inside the distro, `brew install innovology/tap/claude-dispatcher` is the same command as on a Mac and installs the same cask — Homebrew installs casks on Linux, and the tap's cask carries the Linux build alongside the macOS one, so `U` upgrades it in place there too. This is the recommended way to run the dispatcher on a Windows machine.

**Native preview (winget / scoop).** A native Windows build is published for early access once the publishers below are configured. It is honestly a preview: without `tmux` there is no shared session multiplexer, so **each dispatch opens in its own console window**, and **in-place attach (window focus) and reply (console input injection) are best-effort and still being hardened** — the `tmux`-grade session model for Windows is still being built. For the real cockpit experience today, use WSL2, and watch the cockpit as the native session model lands.

Once configured, install natively with:

```powershell
winget install Innovology.claude-dispatcher
# or
scoop bucket add innovology https://github.com/Innovology/scoop-bucket
scoop install claude-dispatcher
```

## Quickstart

```sh
claude-dispatcher init     # first run: writes config, scans for repos, installs the hook
claude-dispatcher            # open the cockpit
```

Press `1`–`6` to move between lenses. On triage, `j`/`k` move down the fleet, act on the selected row or `s` to skip it; `f` filters, `h` shows what has already finished, `/` finds any session by name, `d` opens the prompt. Elsewhere `j`/`k` move and `enter` opens. `:` is the command palette, `?` lists every key, and `,` opens settings.

## Settings

Press `,` in the cockpit (or `:settings`) to edit — written straight to `~/.config/claude-dispatcher/config.toml`:

- **scan roots** — the directories scanned (3 levels deep) for git repos
- **Linear API key** — turns on the Linear backlog source (or set `LINEAR_API_KEY`)
- **Azure org / project** — turns on Azure Boards (needs the `az` CLI; or set `AZURE_DEVOPS_ORG` / `AZURE_DEVOPS_PROJECT`)
- **branch prefix** — what every dispatch's branch starts with (`feature/` by default; blank is none). Either dispatch form can change it for one dispatch
- **theme** — `system` (the default) follows your light/dark switch and repaints the moment it flips, even with the cockpit open; `light` or `dark` holds one. Enter cycles it. The switch is heard from the terminal where it reports one (ghostty, kitty, foot, and tmux 3.6+ relaying them), and otherwise read from the OS every couple of seconds

Environment variables override file values, so a secret can stay out of the file.

Everything else is in the file itself, and **`e`** on the settings screen (or `:config`) opens it in your `$VISUAL`/`$EDITOR`; the cockpit applies it when you close the editor. Each table is written with a comment saying what it is for, so the file explains itself — in brief:

| key | what it does |
|---|---|
| `[products]` | which repos make up which product (the assignment editor writes it) |
| `[root_branches]` | the branch a repo's new dispatches are cut from, when it is not origin's default — e.g. a repo whose work merges into `dev` |
| `[checkouts]` | which checkout a repo's row reads from, for repos with several worktrees (`enter` in the editor's fold writes it) |
| `[sockets]` | the tmux server a repo's sessions run on — by default the repo's own name, so each repo is its own server |
| `[session_env]` | the command a repo's sessions start under; a repo with a `flake.nix` on a machine whose nix runs flakes gets `nix develop` without asking, and `repo = ""` turns that off |
| `[gates]` | the one CI check that is a repo's verdict, e.g. an `All gates green` aggregator, instead of every check at once |
| `[colors]` | the prompt-bar colour a repo's (or a product's) dispatches open in — Claude Code's `/color`: `red`, `blue`, `green`, `yellow`, `purple`, `orange`, `pink` or `cyan`; a repo's own entry wins over its product's |
| `[deploy_workflows]` | the workflow that means "deployed", when its name does not say so |
| `[linear]` | a Linear token per product (below) |
| `[accounts]` | extra Claude subscriptions (`claude-dispatcher account add`) |
| `[keys]` | rebind any action `?` lists, by its id |
| `worktrees` | `"project"` cuts dispatch checkouts beside the repo's own instead of under the state directory: `<project>/<slug>` for a `<project>/.bare` layout, `app-<slug>` for a clone whose worktrees sit beside it as `app-<name>` |
| `branch_prefix` | as in settings |
| `shell` | the shell a pane drops to when claude exits (a full path); unset asks tmux |
| `appearance_file` | a file holding `light` or `dark`, for desktops that publish their switch that way |
| `gc_roots` | where each checkout's `nix develop` shell is kept as a GC root — `gcroots/` in the state directory unless set. One folder per checkout, named for its path with every `/` as `%`: point it at the folder your own `nix develop --profile` helper keeps the same way, and a checkout opened both ways shares one root. An absolute path, or one starting with `~` |

Repos are always named the way the cockpit shows them — from the origin remote, which is not always the folder's name.

### Linear, per product

A Linear token sees one workspace, and only the teams Linear granted it — so a portfolio spanning several workspaces takes a token each.

Press `2`, then `a` for the assignment editor, `tab` to the products, and `l` on a product to paste the token its backlog is read with. It is masked as you type and never shown again — the product's line just says `linear token` — and an empty entry clears it. That is the place to do it because a token is filed under a **product name**, and that screen is where product names are made.

The same thing by hand, in `~/.config/claude-dispatcher/config.toml`:

```toml
[linear]
acme    = "lin_api_acme..."
bluefin = "lin_api_blu..."
cobalt  = "lin_api_cob..."
```

Each product is read separately, and its tickets carry it into the backlog. A product with no entry reads with `linear_api_key`, and a config naming no token at all behaves exactly as it always has: one key, one read, tickets with no product.

Adding an entry never takes anything away: `linear_api_key` keeps its own read alongside the scoped ones, so a backlog that was already reading stays whole. Two products naming the *same* token are one read, and its tickets carry no product — a shared token cannot say which of them an issue belongs to, and a wrong product is worse than none.

**Two products in one workspace: give each a key.** Linear scopes an API key to the teams you pick when you create it, so mint one per product and paste it here. Bluefin's token then cannot read cobalt's team at all — the split is the one Linear enforces, not a filter applied to a list we were handed anyway.

Unlike `linear_api_key`, these have no environment variable of their own — they live in the config file. `LINEAR_API_KEY` still overrides the unscoped one.

**Products** are edited on the products lens (`2`, then `a`), which writes the table below for you. You can still group them by hand in `~/.config/claude-dispatcher/config.toml`, using each repo's name as the cockpit shows it:

```toml
[products]
acme    = ["acme-api", "acme-web", "acme-hq"]
bluefin = ["bluefin-core", "bluefin-web"]
```

Anything unmapped is grouped under `unassigned`, which is what a fresh install shows.

## How it works

- Each dispatcher is an interactive `claude` session inside its own tmux session (`disp-<slug>`), started on a `feature/<slug>` branch (the prefix is a setting) in a worktree of its own. Sessions survive cockpit restarts; the cockpit is a stateless viewer over `~/.local/state/claude-dispatcher/`.
- **Each repo is its own tmux server** (`tmux -L <repo>`), because a tmux pane takes its environment from whoever asked for it: one server per repo keeps that repo's toolchain in front of every pane you open there. So `tmux ls` on its own no longer lists dispatch sessions — `tmux -L <repo> ls` does. A repo with a `flake.nix`, on a machine whose nix runs flakes, starts its sessions under `nix develop`, with `--profile`: each checkout's dev shell is a GC root, so `nix-collect-garbage` leaves it alone for as long as the checkout is there, and the next dispatch does not download it again. Removing the worktree (`x`, `: tidy`) lets the shell go, and each launch lets go of the shells of checkouts that have gone some other way.
- **A server never stands in a folder that goes away.** A tmux server stays in the directory it was started from, and once that directory is deleted, tmux opens every later pane there, whatever it was asked for. A server the dispatcher starts therefore stands in your home directory rather than in the worktree it was started for, and every session it launches changes into its own worktree itself. A server started by an older version may still stand in a removed worktree. Dispatches on it work, but your own new panes there open in the dead folder until that server is restarted.
- **Your own sessions are on the product panel** (`Y`): tmux sessions you started yourself in these repos, found by looking where tmux keeps its servers. `enter` jumps in, and `A` adopts one: a dispatcher record is wrapped around it, nothing about the session changes, and it starts reporting from its next hook. `x` on an adopted dispatcher releases it rather than killing it.
- **The branch is cut from a branch that is actually there.** By default that is your repo's default branch as **origin** reports it — asked over the wire, not read from `refs/remotes/origin/HEAD`, which `git clone` writes once and no fetch ever updates: a repo that has since renamed or retired its default keeps naming the branch it left behind, and forking that either kills the launch or quietly puts a whole session's work on top of a dead branch. A repo whose work goes somewhere else — merged into `dev`, say — names that branch in `[root_branches]`, and pinning a checkout in the assignment editor writes it for you. **ROOT** on either dispatch form overrides both — stack on another feature, or cut a fix from a release branch — and a name that is not a branch is refused by name rather than swapped for something else. The detail panel says what each dispatcher was cut from.
- **Not everything needs a branch.** A review, a status report or a question about the code wants an answer, not a pull request. **BRANCH** on either dispatch form switches to **no branch**: nothing is cut in any repo, and the session is a conversation that can reach every repo in the product. Pick a repo to start there, or pick the product itself — its own row after its repos — to talk about all of it. The session reads your own checkouts and never changes them, and opens without asking about them wherever you already trust their repo; it is offered each trusted repo's own agents, skills and commands, as a session started in that repo would be, with the repo it starts on winning where two share a name; the brief listing every repo and where it lives is the `CLAUDE.md` of a folder of its own, so it survives a long conversation. **When the talk turns into work, the conversation can go onto a branch itself or become an orchestrator.** To go onto a branch, `claude-dispatcher worktree --repo <repo> <name>` takes a branch of its own in a worktree, or goes into one that exists, and its row becomes an ordinary dispatcher's, with PR, CI and done-means-live. It never takes the branch its repo's work merges into, one a live dispatcher already has, or one origin has retired. As an orchestrator, `claude-dispatcher dispatch --repo <repo> --title …` sends out dispatchers of its own into the product's repos, each an ordinary one marked *sent by* the conversation, at most eight at a time. While it is still talking, its row says `no branch`, `y` marks it done, and the steward leaves it alone, because every stop it makes is your turn to talk; once it has taken a branch, the steward treats it like any other dispatcher.
- Status comes from **one** global Claude Code lifecycle hook (installed by `init` into `~/.claude/settings.json`). It maps events to states: working, needs you, blocked, done, exited.
- **Fan-outs are visible.** When a session spins out subagents, the same hooks report each one starting and stopping. The dispatcher's row says `fan-out · 3 live` beside its CI signal while they run; the detail panel counts the turn (`fanned out 12 subagents` once they are home) and names the agent types. Installed with the other hooks; existing installs re-run `init` to get it.
- **A waiting row says what it wants.** When a dispatcher stops, the row quotes the question its last message closed on — "Want me to merge it?", "Say the word and I'll…" — taken whole from the `Stop` hook, not the first line of the transcript. `r` answers it in one line without attaching; a permission prompt and a question asked through the question tool are both menus, and still take `enter`.
- **A session stuck before it starts says so.** No hook fires until a session has started, so one sitting on a startup dialog — trusting the folder, a login — used to read *starting session* for good. A launch that has said nothing for 20 seconds goes to the top as *answer its startup prompt*, and `enter` takes you to it. A dispatch's worktree, like every folder a conversation is given, inherits its repo's trust, so this is rare; when the launch could not copy that trust, the row says it is the trust prompt.
- **A question is a wait.** A session that asks through Claude Code's question tool has not ended its turn, is not idle at the prompt and is not asking permission, so none of the hooks above fire — a dispatcher sat on a four-option menu while the table read `0 want you · 1 running clean`, its background agent's `SubagentStop`s arriving every 32 seconds and reading as progress. The `PreToolUse` hook on `AskUserQuestion` reports it now and the row goes *blocked*, saying what it wants and sending you in to answer it. It stays blocked until *that* dialog is answered: a subagent working beside it is not an answer, and a subagent's own permission prompt is a wait of its own, told apart by the `PermissionRequest` hook. Existing installs re-run `init` to get the hooks.
- **An API error is not a stall.** A turn an API error ended used to fire nothing, so the row said *working* over a session sitting idle. The `StopFailure` hook reports it now, and a transient one (overloaded, server error) is retried with `continue` on a 1m/5m/15m backoff from the cockpit's poll — the row says `api error · overloaded · retry 1 of 3 in 40s` meanwhile. A usage limit, credential or billing error is yours, and the row says which. Existing installs re-run `init` to get the hook.
- **Every dispatch closes with its mode's working contract** — how far to take the work, to wait on CI or a deploy with a background task or `Monitor` rather than ending the turn, to take the next step the brief implies instead of offering it, and to stop only for a decision that is yours, ending on that one question.
- **Each product has a steward you can talk to.** Press `t` on the triage table to open the steward picker on the selected row's product: `enter` jumps into its live steward, reopens an older one where it left off, or starts a new one for a new chunk of work; `x` ends one (it stays reopenable). A steward is a Claude Code session of the dispatcher's own, one per product, and you talk to it in its session — attached, or from your phone over Remote Control — about the state of the product, the plan, the order things merge in. It sleeps on `status --next` as a background task, costing nothing while the product is quiet, and keeps each dispatcher moving toward its DONE WHEN: what the brief already settles ("want me to write the tests next?") it answers with a one-line `steward:` reply, and a dispatcher still working it reaches with a message. Anything leaving the branch it leaves for you with a note of the facts — the row reads `steward · yours: merge #12 — CI green, no review, touches billing` — unless you have given it a **ruling**: something you decided that stands for a while ("merge greens while I'm out", "#931 waits for my goldens"), written down with an end (24 hours unless you say) and confirmed by you every time it records one. Only a ruling that allows merging lets it merge, and only the pull requests it names (`--pr 12,14`, or `--pr any` for every green one while it stands), pinned to the head whose checks it read, and only when every check passed in one complete run — a workflow made green by re-running just its failed jobs waits for a whole re-run. Its own hook asks you about any attempt to record a ruling and refuses merging or pushing round that verb, however the command is spelled; it keeps a steward to its brief, and is not a sandbox. By default nothing restarts a steward on its own: after a reboot the headline says it was interrupted, and you reopen it or start fresh. Set **`steward_reopen`** to `interrupted` (on the settings screen, `,`) and the cockpit's poll reopens it instead — the same conversation, on the next poll, and if it keeps dying up to three times in a row (backing off to five and then fifteen minutes) before it leaves it to you; this needs a cockpit open, and a steward you ended with `x` never comes back. `claude-dispatcher steward [list | new <product> | open <id> | end <product|id>]` does the same from a shell.
- **A steward keeps going while you are away, and catches you up when you are back.** Every question it has for you is saved (`claude-dispatcher questions`), and it never waits on one: work that does not depend on the answer carries on, and the dispatcher it blocks sets that part aside. A question unanswered for 15 minutes (`steward_away_after`) means you are away; it stops holding anything for it. When you come back, type `recap` (`recap_keyword`) to its steward and it asks every saved question at once — the choices as menus, the rest with the context you need after hours away — and tells you what happened meanwhile. The headline counts the questions saved for you; both settings are on the settings screen (`,`).

- **The fleet is scriptable.** `claude-dispatcher status [--json] [--product <name>]` prints the triage table's reading — every live dispatcher, most urgent first, with its ask, its goal and the session name a message reaches it by; `reply`, `park` and `unpark` are its hand-acts, and `ruling`, `merge`, `ask`, `questions` and `answer` are a steward's own. They exist so a Claude Code session can steward the fleet. `dispatch` sends a new dispatcher out from a shell, and `worktree` moves a branchless conversation onto a branch; a conversation uses both.
- **A dispatcher can hand its work on.** What one dispatcher builds is often something another repo in the same product has to consume, like an endpoint in the api that the app then calls. A dispatch in a repo with others in its product is told this when it launches. From inside its session, `claude-dispatcher handoff --repo app --title "show orders" "<what it should do>"` starts that work as a dispatch in the other repo, on the same subscription, mode and model. The new dispatch is told where the work it builds on lives, and the dispatcher that handed off is finished. Both show on the triage table. The new dispatcher is running, and its detail says where its work came from. The one that handed off is held under **finished** as *handed off* until you dismiss it. It ends *exited*, not *done*: its own pull request still has to merge before it counts as shipped, and the tracker still watches for that. A handoff goes only to another repo of the same product.
- Commits are attributed to dispatchers by **provenance** — each dispatch records the SHAs its feature branch produced (base tip at launch → branch tip). No trailers in your git history.
- The **hand-coding equivalent** comes off that same provenance diff, read once per load and shared by every screen that shows it, so triage, history and velocity can never quote different hours for one branch. A branch whose diff cannot be read (no base SHA, or a branch since deleted by hand) is left out of the totals rather than counted as zero, and velocity says how many of its live features it could actually price.
- **Nothing disappears:** a session that ends — shipped, killed or simply exited — holds its row on the triage table until you dismiss it, and then moves to history rather than off the screen. `h` on triage and the product panel's `H` tab both list them, `/` on either finds one by name, and `enter` resumes one: its worktree is put back if it was reclaimed and `claude --resume` picks the same conversation up where it stopped.
- **Done means live:** when a PR merges, the tracker watches the repo's deploy workflow (auto-detected by name, or set in `[deploy_workflows]`) and flips the feature to done on a green run. Repos with no deploy workflow count merge as live.
- The layout is **responsive**: wide terminals tile into three panes, narrower ones collapse to essentials.
- **It opens on a boot screen.** The first load reads every dispatch record, asks tmux which sessions are still running, scans your roots and talks to the forge — seconds of work on a real portfolio. The opening screen shows each stage ticking off with what it found and how long it took, so the wait is legible instead of blank. Any key skips straight to the cockpit; the load carries on behind it.

## Keys

| key | action |
|---|---|
| `1`–`6` | switch lens (triage · products · backlog · usage · decisions · velocity) |
| `+` | dispatch new work — repo → feature → root → mode → model → account → fan out → prompt |
| `j` / `k` · `g` / `G` | move · first row · last row |
| `f` | cycle the triage filter (all · wants you · running · history) |
| `h` | history — every dispatcher that has ended and left the table, newest-worked first; `enter` resumes one |
| `space` · `R` | on triage or in history: mark dispatchers whose session is over · resume every marked one (or the selected one) at once, without attaching — `esc` clears the marks |
| `enter` | attach the selected dispatcher's tmux session · open what is selected |
| `y` · `x` · `s` | ship (squash-merge) · kill — dismiss, on a finished row; release, on an adopted one · skip to the back |
| `o` | open the selected dispatcher's pull request |
| `l` | on a dispatcher whose session would not start: everything the failed start printed, in your editor, at the error |
| `/` | on triage: find a session by name — a bar in the middle of the screen, the five best matches opening under it from every dispatcher, finished ones and your own sessions; `↑`/`↓` choose, `enter` opens it (attach, or resume a finished one), `esc` closes · on history (`h`, or the product panel's `H` tab) it finds in that history, the dispatchers older than the tab shows included · `: find` opens it from any lens |
| `/` · `n` · `ctrl+n` | search the list in front of you (fzf matching, lit in place) · next match · previous match |
| `O` `R` `T` `S` `H` `Y` | in a product's panel: overview · review · team · shipped · history · your own sessions |
| `space` · `A` | in your sessions: mark one · adopt it (or every marked one) as a dispatcher; it keeps running |
| `r` | reply — type one line into a waiting dispatcher's session, without attaching |
| `a` | switch account — move a stopped or finished dispatcher to another subscription and resume the same conversation there |
| `t` | stewards — jump into a product's steward, reopen an older one, or start a new one |
| `p` | park an ask with a reason · on a parked row, take it back up |
| `d` · `ctrl+z` | dispatch · put back the last thing you cleared |
| `/` | on decisions: search every repo's — `enter` keeps the matches, `esc` on one goes to it in its repo |
| `/` · `o` `O` · `p` `s` | on the backlog: search by `#number`, title or body · order, and turn it round · one product, one source |
| `,` · `:` · `?` | settings · command palette · all keys |
| `U` | upgrade to the published build — runs behind the cockpit, then comes straight back on the new build |
| `q` | quit |

To rebind one, name its action in `[keys]` — `"products.new" = "N"`. `search.open` is `/` on every lens, the finder on triage and the history tabs included, so one line moves all of it. A key already taken on the same screen (or one a global key holds), an id that is not an action, or `ctrl+c` is refused at startup by name.

<details>
<summary>Action ids</summary>

| screen | ids |
|---|---|
| anywhere | `quit` `help` `palette` `settings` `dispatch.new` `upgrade` `undo` `redraw` (`quit.now`, ctrl+c, is fixed) |
| triage | `fleet.down` `fleet.up` `fleet.first` `fleet.last` `fleet.filter` `fleet.attach` `fleet.reply` `fleet.account` `fleet.approve` `fleet.kill` `fleet.skip` `fleet.park` `fleet.dispatch` `fleet.steward` `fleet.history` `fleet.openpr` `fleet.output` `fleet.mark` `fleet.resume` `fleet.unmark` `search.open` |
| products | `products.down` `products.up` `products.open` `products.assign` `products.new` `search.open` |
| assignment editor | `editor.down` `editor.up` `editor.close` `editor.pane` `editor.mark` `editor.move` `editor.linear` `editor.unassign` `editor.reset` `editor.where` `editor.server` |
| an unfolded row | `fold.down` `fold.up` `fold.pick` `fold.leave` |
| product panel | `panel.overview` `panel.review` `panel.team` `panel.shipped` `panel.history` `panel.sessions` `sessions.mark` `sessions.adopt` `search.open` |
| settings | `settings.edit` |
| search | `search.next` `search.prev` `search.clear` |
| backlog · decisions | `list.down` `list.up` `list.open` `list.pick` `list.dispatch` `search.open` |
| backlog | `backlog.order` `backlog.reverse` `backlog.product` `backlog.source` `backlog.first` `backlog.last` `backlog.page.down` `backlog.page.up` |

</details>


## Development

`make check` runs build, vet, lint (golangci-lint), and the race-enabled test suite — the gates CI runs on every PR.

## Releasing

Merging a PR into `main` cuts the next patch release automatically (goreleaser builds macOS/Linux tarballs, Windows `.zip`s, and the Homebrew cask). Label the PR `release:minor` / `release:major` (or `skip-release`) to control the bump — the PR template reminds you. A `release: minor` line or `[skip release]` in the merge commit still works as a fallback; doc-only merges skip on their own. Releases need a `HOMEBREW_TAP_TOKEN` secret (a fine-grained PAT with contents:write on `Innovology/homebrew-tap`):

```sh
gh secret set HOMEBREW_TAP_TOKEN -R Innovology/claude-dispatcher
```

Without it the Release workflow succeeds but tags and publishes nothing, so a merge never half-releases.

### Windows publishing (optional)

The `scoop` and `winget` publishers are wired into `.goreleaser.yml` but stay a no-op until you set their tokens — the existing macOS/Linux + Homebrew release keeps working unchanged with only `HOMEBREW_TAP_TOKEN`. To turn on native Windows publishing, set up each publish repo exactly like the Homebrew tap:

- **scoop** — create an `Innovology/scoop-bucket` repo, then add a fine-grained PAT with contents:write on it:

  ```sh
  gh secret set SCOOP_BUCKET_TOKEN -R Innovology/claude-dispatcher
  ```

- **winget** (optional) — fork `microsoft/winget-pkgs` to `Innovology/winget-pkgs`, then add a PAT with contents:write on the fork (goreleaser opens the manifest PR against it under publisher `Innovology`):

  ```sh
  gh secret set WINGET_TOKEN -R Innovology/claude-dispatcher
  ```

Each publisher's `skip_upload` is templated on its token, so an unset token means the manifest is generated but never pushed — a release can never half-publish.

## Troubleshooting

- **Every new dispatch asks you to "answer its startup prompt"** (or, on an older build, sits at *starting session*) — the hook isn't firing, so no session ever reports that it started. Re-run `claude-dispatcher init`; confirm `~/.claude/settings.json` points at the installed binary. If it is only one dispatch, attach: it is usually Claude Code asking whether to trust the folder.
- **A repo's dispatches die at once with a `nix develop` error** — its `flake.nix` has no dev shell, or not one these sessions should use. `[session_env]` with `repo = ""` turns it off for that repo. The row says which build failed and why in one line; `l` on it opens all of what `nix develop` printed — the builder's log and the `nix log` command to run — at the error.
- **`SessionStart:startup hook error … .claude-dispatcher-wrapped: No such file or directory`** — the hook names a `/nix/store` build that has been garbage-collected (older releases pinned it there). Re-run `claude-dispatcher init`: it repoints every dispatcher hook at the path you invoked it through and removes the duplicates earlier installs left behind, without touching anyone else's hooks.
- **`needs you` vs `blocked` lag** — those rely on the `Notification` hook matchers (`idle_prompt` / `permission_prompt`); `Stop` covers turn completion regardless.
- **Backlog empty** — set a Linear key / Azure org in settings, and check `gh auth status` for GitHub Issues. One product's Linear tickets missing is usually the scope of its own token: a key granted only some of that workspace's teams returns nothing for the rest, rather than an error.
- **A dispatcher says *working* but has not moved, and its transcript ends on `API Error`** — the `StopFailure` hook entry is newer than your install. Re-run `claude-dispatcher init` to add it.
- **Fan-outs invisible** — the `SubagentStart`/`SubagentStop` hook entries are newer than your install. Re-run `claude-dispatcher init` to add them.
- **A dispatcher says *working* but is sitting on a question menu** — the `PreToolUse` / `AskUserQuestion` hook entry is newer than your install. Re-run `claude-dispatcher init` to add it. **Or on a subagent's permission prompt while the session's other agents keep working** — that needs the `PermissionRequest` entry, added the same way.
- Rebuilds must go to the same path (`make install`) because the hook embeds the absolute binary path.
