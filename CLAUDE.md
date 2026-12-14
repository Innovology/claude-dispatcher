# Claude Dispatcher — project conventions

## Vocabulary (non-negotiable, in code and UI)
- **Dispatcher** — a single unit of execution you send work to. NEVER "agent",
  "bot", "runner", or "worker" anywhere in the product.
- **Dispatch** — the act of sending work; also the cockpit collectively.
- **Feature** — the human unit of work; history is navigated by feature, not
  by commit hash.

## Agreed decisions (2026-08-06, worktrees added 2026-08-07)
- **Multi-repo, multi-worktree, multi-product** — three independent axes:
  - *Repo* is the organising primitive; discovery via configured roots.
    - **A repository is its common dir, and its name is not its folder.**
      Discovery called any directory holding a `.git` a repo and named it for
      that directory. A `.git` marks a *checkout*, and one repo has as many as
      it has worktrees: measured on a worktree-heavy machine, **47 "repos" for
      26 repositories** — `kolchurin.dev` thirteen times, `playerpulse` eight,
      and three unrelated repositories all called `main`. Name is the identity
      everywhere (`[products]`, `ProductFor`, `discByName`, the dispatch
      worktree path), so three repos shared one key; and `gh` keys its search
      results by the *GitHub* name, so six repos cloned into a folder that is
      not their name (`ord-ai-n` → `ordain`, `prototype-player-app` →
      `Player-App-2`) had every issue and PR landing nowhere. The bare layout
      was invisible on top of that: `<project>/.bare` carries no `.git` of its
      own, so the project dir fell through to the depth check and was cut with
      all 69 checkouts inside it. So identity is the **git dir every checkout
      shares** — `<clone>/.git`, `<project>/.bare` — read from files, never a
      git process, since a discovery runs on every load; the **name comes from
      the origin remote**, folder only for a repo with no remote; one checkout
      is **canonical**, because twenty call sites stand *inside* `Repo.Path`
      and a bare repo has no working tree of its own; and the worktree list
      comes from **git's registry**, not the scan, which skips hidden dirs and
      so would report nothing for the common `.worktrees/<name>` layout. A
      repo-wide figure reads the whole repo, not the canonical checkout: the
      stale list's "untouched" is the newest commit on any branch, because
      claude-dispatcher read "49d untouched" off a `main` worktree nobody had
      pulled while its branches had commits that hour. It is
      an extension, not a replacement: the walk is unchanged, a plain clone
      resolves to itself byte-for-byte as before, and unreadable metadata falls
      back to being a repo of one named for its folder. Evidence of a repo buys
      the one level that reaches its checkouts; the budget itself does not grow,
      and a container below the limit still wants a nearer root. Nothing
      rewrites the human's `[products]`: a rename can orphan an entry, and it
      falls to "unassigned" where the editor reassigns it, because a migration
      that guessed would be editing the file this tool calls the source of
      truth. `p` on a row in the assignment editor is where the detail went —
      the absolute path it acts in and every checkout git knows of, the acting
      one marked. **And the automatic choice is a guess worth correcting**:
      three spellings of a trunk is narrow, and a repo that merges into `dev`
      matches none of them, so its row would be read from a branch nobody
      ships. The fold therefore takes the keyboard (`j`/`k` move its checkouts,
      `enter` pins one into `[checkouts]`, `esc` lets go without closing, `p`
      folds); `enter` on the one already pinned clears it, because nothing else
      removes a pin and "choose automatically again" has to be reachable; and a
      pin naming a path git does not list as a worktree of that repo is ignored,
      since a pin chooses between the checkouts that exist rather than inventing
      one. A pinned checkout is **not** a root branch — it decides what the row
      reads, while which branch a feature is cut from is the human's `Root`
      on the form, else `[root_branches]`, else the remote's default (see the
      root-branch decision below). **Pinning sets both**: it writes the
      checkout's branch to `[root_branches]` as a snapshot, because picking
      the dev folder is saying where the work lives and a dispatch then cut
      from main read as the pin not working. They stay two entries because a
      folder is not a branch — switch the clone to a feature and the pin
      follows the folder while dispatches must still start from origin/dev —
      so unpinning clears the root only if it is still the one the pin wrote.
      Full record: `docs/adr/0017-a-repository-is-its-common-dir.md`.
  - *Worktree* is per-dispatch isolation: each dispatch gets its own git
    worktree of its repo, by default under
    `~/.local/state/claude-dispatcher/worktrees/<repo>/<slug>`, so concurrent
    dispatches — and the human — never fight over one checkout. `x` removes a
    clean worktree; a dirty one is kept for inspection. (Supersedes the
    original "multi-repo, not multi-worktree" call, reversed the next day
    after two sessions collided in one working copy and a commit landed on
    the wrong branch.)
    - **Where it is cut is the human's layout, not ours.** The state directory
      is the right default — a dispatch worktree is our bookkeeping, and `x`
      deleting a folder on a keypress belongs in our own directory rather than
      in somebody's project — and the wrong one on a machine that already keeps
      a folder per branch beside a bare repo: there the dispatch checkout is
      the only one somewhere else, so git lists a worktree of `player-app`
      whose folder is not in `player-app`, invisible to every tool that reads
      the project directory. Config `worktrees = "project"` cuts it beside the
      repo's other checkouts instead (`<project>/<slug>`, no repo component —
      the project folder *is* the repo). "Project" means somewhere the others
      already are: the layout where the common git dir is not inside a working
      tree (`<project>/.bare`), or a clone whose own registered worktrees sit
      beside it named after it — playerpulse, twenty `playerpulse-<what>`
      folders next to the clone, whose dispatches were still the one checkout
      cut elsewhere — which gets `playerpulse-<slug>`, named the way those are.
      A clone with no worktree there keeps the state directory, because
      scattering checkouts through whatever directory a clone happens to sit in
      is not joining a convention, it is inventing one. The path goes on the
      record, so a dispatch made before the setting changed resumes where it
      was cut. A branch keeps its `feature/` prefix unless config's
      `branch_prefix` says otherwise, so on a layout whose folders are named
      after their branches the two can be made to read the same. That is the
      **default**, kept in settings; **PREFIX** on both forms opens on it and
      changes it for one dispatch (dx: a field under ROOT; `+`: tab on the
      feature step), and both previews read it — they printed `feature/`
      whatever the config said. A prefix git would refuse
      (`dispatch.PrefixProblem`) is refused where it is typed.
    - The feature branch is cut from the repo's **default branch as the
      remote sees it**, after a best-effort fetch — never from the repo's
      HEAD. Git's default would inherit whatever branch the human left
      checked out, so a dispatch would silently start on top of an unmerged
      feature and carry it into its own PR. Created `--no-track`, or
      `git push` would refuse a branch whose upstream has a different name.
      Which branch that is comes from the **remote**, not from
      `origin/HEAD` — see the root-branch decision below.
    - **One live dispatch per feature name.** The name is the key: the
      worktree path and the cockpit's record map are both keyed by it, so a
      second concurrent dispatch of a live name would put two sessions in one
      checkout. Launch refuses it; re-dispatching a *finished* feature is
      still fine and reuses the worktree left behind. "Live" is three facts
      (`liveDispatch`), and none of them is the tmux session on its own: it
      outlives its claude by design, because `launchCommand` ends by exec'ing
      a shell (`exitShell`), and on a real machine the claude REPL outlives the
      work too, sitting at its prompt for days after the merge. The record's
      status is the hooks' account of whether the dispatcher is still going;
      the live session catches a record they could not correct (a SIGKILL, a
      reboot); `supervisor.SessionIdle` catches the session that outlived its
      claude, and its *unknown* (a backend that cannot see into a session) is
      neither, keeping the refusal rather than guessing.
  - *Product* is the grouping lens: the cockpit list and the dispatch form's
    repo picker group by the `[products]` config, most urgent group first;
    unmapped repos fall under "unassigned". No separate group concept.
- Sessions run as interactive `claude` inside per-dispatch tmux sessions
  (`disp-<slug>`) on their repo's own tmux server; tmux is a hard dependency
  and the process supervisor. A session is addressed by the pair
  (`supervisor.Session`: socket + name), never by name alone. The cockpit is a
  stateless viewer — "jump in" hands the terminal to tmux.
- Status truth comes from one global Claude Code hook in
  `~/.claude/settings.json` (hooks cannot be injected at launch time). The
  `CLAUDE_DISPATCHER_ID` env var is the join key from session to record.
  Transcript JSONL parsing is best-effort preview only (format is internal).
  The one thing no hook can report is a session dying without getting a
  `SessionEnd` out (SIGKILL, an outside `tmux kill-session`, a tmux server
  that went down with the machine), so `dispatch.ReconcileSessions` sweeps
  working/needs-input/blocked records whose session is gone and marks them
  exited. It never sweeps a `launching` record on absence alone: no hook has
  fired for one, so its session may simply not exist *yet* — absence is only
  evidence where something proved the session once existed. A hook proves it,
  and so does the supervisor: once new-session returns, Launch and Resume stamp
  `SessionStartedAt`, and a launching record carrying it whose session is gone
  is a launch that died before claude ran, swept with a reason that says so.
- **A pane's command names its own shell.** The launch line is POSIX
  (`VAR=… claude "$(cat …)"; exec ${SHELL}`), and tmux runs a one-argument
  command through `default-shell`, which is the human's to set. A tmux.conf
  that makes nu the default shell (NixOS box, 2026-09-18) handed nu that line;
  nu refused to parse it, the pane died in milliseconds and the server went
  with it — after new-session had returned 0, so the launch reported success
  and the row said "starting session" for good. It never looked like a shell
  problem: it looked like `nix develop` taking over a minute. `tmux.NewSession`
  now passes `/bin/sh -c <line>` as separate arguments, which tmux 3.0+ execs
  directly, and nu/xonsh/elvish count as idle shells for the `exec ${SHELL}`
  that follows claude. **The shell the pane BECOMES is a different question**,
  and it is layered rather than chosen: config's `shell`, else the pane's own
  server asked for `default-shell` *from inside the pane* (the only time and
  place a value a `run-shell` job computed can be read — there is nothing in
  the file to parse, and at launch the server does not exist yet), else
  `$SHELL`, else `/bin/sh`; `-x` on the last test so a shell named in config
  and not installed falls through instead of killing the pane. It goes on the
  record (`PaneShell`) so resume reopens the way it went out. And **a shell we
  chose is one the idle check knows**: an unrecognised pane reads busy for
  ever, which strands the session against reclaim and resume, so names are
  learned as well as listed — the configured one at startup, a server's
  `default-shell` the first time one of its panes shows a command we cannot
  place, once per server per run. Full record:
  `docs/adr/0025-a-panes-command-names-its-own-shell.md`.
- **A pane stands in its own directory, and a server stands in home.** A
  handoff to player-app (2026-11-26) opened on "The current directory no longer
  exists" in the worktree of a dispatch that had finished an hour earlier. A
  tmux server stands for its whole life where the client that started it
  stood. With a prefix, `clientIn` puts that client in the dispatch's worktree,
  so the first dispatch on a server started the server there. Once `x` removed
  that worktree, tmux 3.7b ignored `-c` for every pane the server opened:
  new-session and new-window, argv and string form. `-e PWD`/
  `set-environment PWD` changed only what the pane was told, and the launch
  still reported success. That day two of five servers stood in deleted
  worktrees. So `standIn` puts `cd '<dir>' || exit;` in front of every
  `NewSession` line, which covers stranded servers without restarting them.
  `starterIn` makes the client that can start a server stand in `$HOME`: the
  prefix still runs in the worktree to find its flake, then hands over through
  a fixed `sh -c 'cd "$1" && shift && exec "$@"'`. The launch still reports
  success for a claude that died before any hook fired, and resume still
  refuses a conversation that never began. Each of those is its own decision.
  Full record: `docs/adr/0037-a-pane-stands-in-its-own-directory.md`.
- **A ghost cannot clear itself, so every load looks.** That sweep ran in one
  place — `recheckCmd`, the reload after a jump-in — so a record whose session
  had been taken away claimed *working* for as long as the cockpit stayed open
  and its row went on offering ⏎ attach, which found no session, said so and
  changed nothing: the only thing that would have retired it was coming back
  from an attach that could never happen. It is swept on every `loadSnapshot`
  now, in the boot stage that already asks the supervisor what is running (and
  reports what it retired), off ONE `supervisor.Sessions` listing rather than a
  probe per record, because a load happens on every poll and every state-file
  change. The listing only screens: a record it does not name is asked about
  directly before anything is written, since a failed listing comes back empty
  and an empty listing must never retire a fleet. ⏎ on a ghost runs the same
  sweep on that record and points at history, where ⏎ resumes — the human
  pressing the key is how a ghost gets found. Reported from WSL, where the
  distro shuts down with its last console and takes tmux with it; a suspended
  laptop or a reboot makes the same row anywhere. The full record is
  `docs/adr/0004-a-ghost-cannot-clear-itself.md`.
- **A conversation runs in one session, and the machine says where.**
  Reported after a hard reboot as "a mismatch between what the sessions think
  and what i see", with a socket mismatch as the guess. The socket was right:
  `tmux -L player-app` held `disp-one-button-production-publish` and its `-2`,
  each running `claude --resume 7c4eb271…` in the same worktree, 23 seconds
  apart. The record followed the `-2`, both claudes reported to it and wrote
  the one transcript, and they found each other over Claude Code's messaging
  and settled between them which one ran the CI. Resume judged "still
  running?" by the session the record names, and the cockpit handed it the
  snapshot's copy. The first ⏎ resumed under `nix develop` (~20s); a cold
  load that had read the records before that resume saved landed after it
  and put the row back to "finished · ⏎ resume"; the second ⏎ resumed the
  pre-resume copy, to which the new session was "a younger one that has
  taken the name", so it took `-2`. So **Resume asks the machine**:
  `dispatch.ConversationSessions` lists every session on the record's server
  whose processes include a claude on its conversation (one
  `list-panes -a` and one process-table read, `supervisor.ServerPIDs`; Claude
  Code's registry as adoption reads it, also under the record's account dir,
  else the transcript held open). Found, it starts nothing and returns
  `ResumeLive` there. The record is pointed at that session when its name is
  one a launch would give (`disp-<slug>[-N]`), its address only, on disk
  under the hook lock (`state.Load`), so a stale copy is never saved back over
  the hooks; a human's session on the same server is attached to and left
  theirs. **One resume per record at a time** (`state.TryLock`, a flock under
  `state/locks/`), refused with `ErrResuming` rather than queued, because the
  scan cannot see a claude that `nix develop` has not started yet. The
  cockpit resumes the record **on disk** (`resumeCmd`, as `swapCmd` already
  did), a second ⏎ while one is in flight starts nothing (`startResume`), and
  attaching names any twin ("also running in … — end the one you do not
  want") without ending either. Every resume is audited (`Resumed`: started,
  live, relaunched, or failed, and where). The scan covers the record's own
  server only; the Windows console backend has no process tree for it. Full
  record: `docs/adr/0035-a-conversation-runs-in-one-session.md`.
- **The newest answer wins, not the last one back.** A dispatch went on the
  table and vanished seconds later — sometimes returning, sometimes not, and
  on an empty fleet leaving the blank dispatch form, which reads as "that did
  not work". Loads were racing: an fsnotify event, the poll, a finished action
  and a jump-in each started a full snapshot load of their own however many
  were already out, and `applySnapshot` published whichever came back last. A
  load is not quick — measured on a 94-record portfolio, 4.5s warm and 61s
  cold — so when a dispatch lands, one that read the records *before* it
  existed is routinely still in flight, and it returns carrying a fleet with no
  such dispatcher in it. The placeholder that covers that window
  (`pending.go`) then retired on it, because it retired on any snapshot at all
  once the launch had reported: the rule meant "a snapshot has since read the
  records" and tested "a snapshot has since landed". So: one load at a time
  (`model.requestLoad`, `load.go`), requests collapsed into the next one rather
  than started beside it — with a 5-minute escape so a wedged load cannot
  freeze the data for good; every load numbered, and a snapshot older than the
  one already on screen dropped rather than published; and a settled
  placeholder retired only by a snapshot whose `recordsAt` (stamped at
  `state.LoadAll`, not at the end of the load) is after the launch settled.
  Reproduced and fixed against the real binary, capturing the pane once a
  second through a dispatch. Full record:
  `docs/adr/0007-the-newest-answer-wins-not-the-last-one-back.md`.
- **A shell in the pane is not an idle session.** `tmux.SessionIdle` decides
  whether claude has ended in a session, and `Resume` *kills* the session on
  that answer while `liveDispatch` lets a second dispatch take the name. It
  read `#{pane_current_command}`, which cannot answer it: a session runs
  `<shell> -c "… claude …; exec ${SHELL}"`, and a non-interactive shell has no
  job control, so claude shares the shell's process group and tmux reports the
  leader — "zsh" — throughout. Measured on a working dispatcher: pane_pid
  51122 reporting `zsh` with claude alive as its child. So every live session
  read as idle: ⏎ on a running dispatcher killed the claude it was reopening,
  and two dispatches of one name landed in one worktree (`dev-1812` and `dev
  1812`, 88 seconds apart, same branch, the second dead in 26 seconds). It
  asks what is running *under* the pane's shell now (one `ps -ax -o
  pid=,ppid=`; an unreadable table is "unknown", never "idle"), and a pane tmux
  can name a real command for is still taken at its word. `liveDispatch` reads
  the record's status alongside it, because a finished dispatch keeps its
  claude too — the REPL sits at its prompt for days after the merge — and the
  session probe alone would refuse every name that had ever completed, with no
  kill key on a history row to clear it. Full record:
  `docs/adr/0008-a-shell-in-the-pane-is-not-an-idle-session.md`.
- **A dispatch runs in its repo's environment, not the cockpit's.** Two repos
  in one product can need different versions of the same binary, and the
  isolation this product had was git isolation: a worktree per dispatch stops
  two sessions sharing a checkout and says nothing about what `go` or `psql`
  resolve to inside it. What decides that is not what the client/server split
  suggests — **a pane inherits the environment of the CLIENT that asked for
  it**, not the server's and not the environment the server was born in
  (measured on tmux 3.7b: a server started with `PATH=/plain-server-path`,
  asked by a later client carrying `PATH=/nix/store/FAKE-flake-bin`, spawns the
  pane with the client's). PATH is also the one variable that does not stick to
  a session: everything else captured at creation persists, PATH is re-taken
  from whichever client spawns each new window. So the cockpit — one process
  spanning the whole portfolio — was deciding what every dispatcher could see,
  and would go on deciding it for every pane the human opened after jumping in.
  A repository brings its own now: its **server** (`Repo.Socket`, the `-L`
  name, defaulting to the repo's own name — so each repo is its own server with
  nothing configured; `[sockets]` names one for a human who already keeps
  per-project servers, since a socket name is chosen outside the repository and
  no reading of it finds one) and its **environment** (`Repo.Env`, the command
  the client runs under — a checkout with a `flake.nix` *on a machine whose nix runs flakes*
  is launched under `nix develop`, the second half no more optional than a
  model alias we cannot vouch for — a nix binary is not enough, since flakes
  are off by default in the installer most macOS and non-NixOS users have,
  and there every dispatch of that repo would die). The prefix wraps the **client**, never the
  session's command: both put the repo's binaries on PATH and only this one
  leaves the pane running the plain `<shell> -c "… claude …"` that
  `SessionIdle` reads, since a pane whose command is not a shell is taken at
  its word as busy for ever — ADR 0008 with the sign flipped. The wrapped
  client runs **from the session's directory** (the worktree at launch, tmux's
  `session_path` at attach), because `nix develop` finds its flake where it
  stands: run from the cockpit's cwd it failed from `~` and, worse, lent a
  dispatch whichever flake repo the cockpit was opened in. **Where it stands
  need not have one**: the flake was found in the *checkout*, and a worktree
  cut from the remote's default carries that branch's files — playerpulse's
  flake is on `dev`, not `main`, and a dispatch from `origin/main` died with
  "does not contain a 'flake.nix'". So `repos.EnvIn` keeps the worktree's own
  flake where it has one and otherwise names the checkout's outright (`nix
  develop <checkout> …`), on the record, so resume and attach agree. It is applied to
  the two calls that spawn a pane and nowhere else, because on the Server it
  would put a nix evaluation behind every poll. The name alone stops being an
  address: `supervisor.Session` carries `(socket, name)` and both go on the
  record (`TmuxSocket`, `EnvCommand`) beside Mode and Root, so resume reopens
  where it ran rather than where config now says. `AttachSwitches` becomes "is
  this session on *my* server" — switch-client cannot cross servers, and the
  nested attach that results exits on the way home, which is the shape the
  caller already waits for. The sweep asks each server once rather than the
  fleet once, and still probes any record its server did not name. And the
  socket is **not** the grouping: a product is a lens over records, which carry
  their product already, so a product's sessions list across as many servers as
  it has repos. Full record:
  `docs/adr/0014-a-dispatch-runs-in-its-repos-environment.md`.
- **A dev shell is a GC root, kept per checkout.** The `nix develop` that
  wraps a flake repo's tmux client exits the moment tmux returns, and run
  without `--profile` it registers no root: the shell lasted only while a
  running pane referenced it. Measured on the NixOS machine (2026-12-04): 78
  GB of a 140 GiB store held that way and no other, every collection deleting
  the shells of repos with no session open, and the next dispatch downloading
  them again (20+ GB for player-app's Android SDK alone). `repos.EnvIn` gives
  a `nix develop` env `--profile <roots>/<checkout>/profile`, the checkout
  being the directory the session stands in — the worktree, whichever flake
  it reads, because a branch may change its own toolchain — named as its
  absolute path with every `/` as `%`. That is the layout the human's own
  helper keeps (`ndt`), so config's **`gc_roots`** can point both at one
  folder; unset is `gcroots/` in the state directory, and it must be absolute
  or `~`, since nix reads a relative profile from inside the worktree. A
  `[session_env]` gets one only when it is `nix develop` naming no profile;
  anything else is passed as written. The profile rides the record in
  `EnvCommand`, so resume and attach run the same one; `EnvIn` sets it aside
  to recognise the bare default, so a resumed worktree that lost its flake
  still gets the checkout's named; a record from before this gets one on its
  next resume, where config keeps them now. tmux **tends** it on each side
  of the client (`gcroot.Tend`): the folder made before, because nix will
  not; generations older than the current one dropped after, because a shell
  that changed leaves the old one rooted — a newer one is kept, since nix
  writes the link before it switches — and a profile whose folder cannot be
  made or written is left out of that run, because nix develop exits on a
  profile it cannot write and a root is not worth the session. **Roots do not outlive their
  checkouts**: `x` and a tidy forget the root of the worktree they removed,
  and every launch sweeps folders whose checkout has gone — in `gc_roots`
  and in the state directory's own, because a record keeps the profile it
  was launched with and a changed `gc_roots` would otherwise strand every
  root kept before it. **Nothing outside
  the layout is removed**: a folder goes only when its name decodes to a path
  the filesystem says does not exist and it holds only a profile and its
  generations; a path holding a `%` (it would decode to another) or
  whitespace (the prefix cannot carry it) is not rooted at all. Full record:
  `docs/adr/0042-a-dev-shell-is-a-gc-root.md`.
- **The sessions you started yourself.** A repo dispatches onto its own server
  (above), and a human who works that way has servers of their own on the same
  machine — one per project, started by hand long before any dispatcher. That is
  real work in these repos and the cockpit could not name one of them: it only
  asked about sockets it had a record for. Servers are found by looking where
  **tmux** puts them (`${TMUX_TMPDIR:-/tmp}/tmux-$UID`), because the sockets in
  question were made by somebody else's tmux and there is nowhere else to learn
  of them. A socket *file* is not a server — it outlives its process, and a
  reboot's leftovers sit on an ext4 `/tmp` for months — so every name found is a
  candidate and only asking settles it; asking is safe because `list-sessions`
  on a dead socket errors rather than starting one, which is what makes
  enumeration possible at all. A record claims a session by its **whole
  address** and at **any status** (a finished dispatcher's session outlives its
  claude by design and is still its own) — but only **the session it took hold
  of**. A wrapper that names its sessions `<repo>__<branch>` brings the name back
  every time, and an adoption finished two days earlier was hiding the session
  `ndt player-app` had started under it that afternoon, which could then not be
  adopted. So a session created after the record's `SessionStartedAt` only has
  its name (`HoldsSessionBorn`), and the ghost sweep and `Resume` ask the same
  rule. What is left is attributed by the
  socket when it names a repo — the launcher's own rule, so exact rather than
  inferred — and otherwise by the directory it runs in, matched against the
  repo's checkouts by path *segment* and longest-first, since `/src/app` must
  not swallow `/src/app-2` and one repo here has seven worktrees named exactly
  that way. The directory is the case that matters: a server a human named
  themselves matches no repo, and nothing but the path says whose it is. They
  are **not dispatchers and never shown as ones** — no feature, no status, no
  effort figure exists for them, so the row is the three facts that do and
  `enter` to jump in, with no kill key for something this cockpit did not start.
  A session in no known repo is dropped; a repo in no product goes to the
  `unassigned` bucket the portfolio already keeps, which is the difference
  between using a bucket and inventing one — and dropping those instead made the
  whole tab invisible on a machine with no products assigned, which is every
  machine on its first run. Full record:
  `docs/adr/0015-the-sessions-you-started-yourself.md`.
- **A session you already trust can be adopted.** Listing those sessions says
  where they are and never what they want, so moving onto this tool meant
  leaving behind the orchestrators that hold the context — reported as "if
  there's something for me to call on in those sessions i won't see it in the
  tool". The cockpit is already told: the hook is machine-wide, and 2,732 of
  the last 3,000 events in the reporting log came from sessions it never
  started, every one dropped for matching no record. `space` marks in the
  sessions tab and `A` adopts: a record is wrapped around the session and
  **nothing else changes** — no branch, no worktree, no claude, no prompt.
  The conversation is identified from the **process** — Claude Code's own
  `sessions/<pid>.json` for the claude under the pane, checked against the
  pid's start time; its open transcript second, since an idle claude holds
  none — rather than from the log, which
  only knows which conversation last reported from a *directory* and cannot
  choose between two orchestrators in one checkout; the log is the fallback
  and refuses rather than guesses. The record **does not own its directory**
  (`AdoptedAt`, `OwnsWorktree()`): the kill key's cleanup and the disk reclaim
  both ask first, because that directory is the human's checkout and was there
  before us. `x` **releases** rather than kills — not ours to end — clearing
  the session id so a released record stops answering hooks, and keeping its
  place in history. It shipped written and unwired: `x` on an adopted row took
  the kill path, ending the human's own session and its context, and only the
  directory was spared. `killCmd` releases an adopted record now and the row
  offers "release". `BaseSHA` is the commit at adoption, so provenance credits
  what happens under management and not the feature it walked in with. **And
  an adopted session is handed the convention a dispatched one is launched
  with**: a dispatch carries the working contract in its prompt, whose load-
  bearing sentence is *end your message on the one question you need
  answered* — a turn that ends is the hook that says "your move" — and a
  session somebody else started hours ago cannot be given it that way. So
  `dispatch.AdoptBrief` is **sent as a message**, the way the human would send
  one, and only into a session the poll has found at its prompt
  (`DeliverBriefs`, RetryFailed's rules): never while **blocked**, because
  typing at a menu picks one of its options; never mid-turn, because a brief
  queued behind an hour of work arrives detached from the moment it explains;
  never where claude has exited or cannot be asked, because that text lands in
  the shell. Stamped (`AdoptBriefAt`) under the hook lock before the keys go,
  so it is spent once however many polls race. Full record:
  `docs/adr/0026-a-session-you-already-trust-can-be-adopted.md`.
- **Branchless work is a conversation across the product.** Asked for as
  "a way to dispatch a session without creating a dedicated branch for it",
  then "branchless work should be project wide. so if i wanted to chat about
  the entire project or a specific repo in it, the agent would be able to
  navigate the conversation easily". Every dispatch had cut a branch and been
  told "commit as you go, open the PR", including three in a row on the
  reporting store that asked only for an answer (`review-163`: "only provide
  the succinct report"; `byga-integration-sitrep`; `find-mannequin`). **BRANCH**
  on both forms is `own branch` (default, unchanged) or `no branch`. None cuts
  **nothing**: no branch and no worktree in any repo. The session reads each
  repo's canonical checkout, given with `--add-dir`. Its **scope is the
  product**: on a repo it starts there and reaches every repo in that repo's
  product (`dispatch.ScopeOf`, focus first). The product as a whole is a row of
  its own on WHERE, **after** its repos, because an untouched form's cursor is
  on the first row; leading the group, that row made the form open on a
  conversation, found running the real binary. A product of one repo has no
  such row. It runs in **a folder of its own**, `branchless/<slug>-<id>` (the
  record's, since five-word slugs collide and one rewrote another's brief) under
  the state dir, whose CLAUDE.md is the brief (repos, checkouts, what each merges
  into, where it starts), so the brief survives compaction and the transcript
  has a key of its own. It is trusted like the steward's folder, in its
  account (`TrustOwnDirFor`); the launch keeps a copy of the brief that Resume
  restores. **Every directory it is given carries its repo's trust**
  (`trustFrom`). This was reported as being asked "whether i should add the
  root of the project to the trusted folders" at every launch: claude asks
  about each `--add-dir` it has no trust for, and the answer lasts one session.
  The project folder it was asked about was never trusted by working in the
  repo, because Claude Code files that trust under `<project>/.bare` (measured
  on 2.1.333) and the checkouts. So the launch copies the repo's trust, from
  the checkout or that key (`repoTrustKeys`), onto the checkout, the project
  folder and our `worktrees/<repo>`. Resume does the same, in the account it
  runs under. The record keeps folders and not repos, so Resume reads each
  folder's repository off the disk (`repos.Held`). Copying only a folder's own
  trust left a conversation launched before the fix on the dialog, unattended,
  for three hours. The folder a clone's sibling worktrees sit in holds the
  human's other repositories, so it gets nothing; claude asks there, and the
  record says so. **Each repo's agents, skills and commands are linked into
  its folder** (`linkRepoConfig`), reported as "code-adversary agent isn't
  found". claude reads `.claude/` from the folder it starts in and from the
  root of each `--add-dir`, never below it, so a project folder offered
  nothing. The conversation ran a general-purpose stand-in told to read the
  definition, without the definition's read-only tool list. Each checkout as an
  `--add-dir` would load them but cannot settle a clash: design-system defines
  its own `code-adversary`, and on 2.1.337 the last directory wins an agent and
  the first wins a skill. The start folder beats both, so the links give one
  winner: the taken branch's checkout, then the repo it is on, then scope
  order. Only trusted repos are linked (`trustedIn`), because a link into a
  folder trusted on our word vouches for the repo, and an agent can declare
  hooks. claude reads them only at start, so every link is made again at
  launch and resume (`offeredFrom`), which is also how a conversation from
  before this gets them. Anything there that is not a link is the
  conversation's own and is kept. **It starts as a conversation and can turn into work** — "start a
  conversation about the project but then evolve into either a [dispatcher on a
  branch] or an orchestrator". The contract says the human's checkouts are read
  and never changed, and that work goes onto a branch first. Two verbs, run from
  the session's shell and finding its record by `CLAUDE_DISPATCHER_ID`, are
  named in its CLAUDE.md. `worktree --repo <repo> <name>` (`dispatch.TakeBranch`)
  makes it a **dispatcher on a branch**: it goes into an existing branch's
  worktree, or cuts one the dispatcher's way, and the record takes the branch,
  repo and base, so the PR, provenance and done-means-live return. One branch,
  taken only while the conversation is going, read from the store under the hook
  lock. **It takes nothing that is somebody else's** (Alex's review, each case
  reproduced first): not the canonical checkout's branch; not a checkout or
  branch a live dispatcher has (`liveIn`, liveDispatch's three facts matched on
  branch and checkout as well as slug, which Launch and Resume ask too, since a
  conversation's slug is not its work's; Resume refuses only where either
  record may remove the checkout, `liveBeside`, since two orchestrators adopted
  in the human's main checkout refused each other after a reboot) — it once
  reused a live dispatcher's
  worktree, called it cut, and kill removed it, so `CheckoutCut` is set only
  where the call ran `git worktree add`; not a trunk (root branch, origin's
  default, the one `origin/HEAD` caches, main, master), which it would commit
  to and the tracker, preferring a merged PR, would call live — the tracker
  also ignores a merge older than the conversation; and not a branch origin
  retired, checked with `ls-remote` because a fetch never deletes the ref.
  `dispatch --repo … --title …` makes it an **orchestrator**: an ordinary
  dispatcher in a repo of its product, at most `MaxSentOut` (8) out at once, on
  its account (as config names it, else the directory its record runs under,
  said), `DispatchedBy` it, "sent by" on its row; an unknown `--mode` is
  refused, not read as auto. It is launched with the session's own variables
  scrubbed (`ScrubSessionEnv`), because a pane inherits its client's
  environment and Claude Code's session id, socket and `CLAUDECODE` would make
  the one it sends its child. A session cannot move its launch directory, and
  claude's EnterWorktree only enters its launch repo's worktrees, which is why
  these are our verbs. Every repo's worktree folder is given beside its
  checkout, so a cut worktree is workable without asking; kill and tidy remove
  what it cut (`RemovableCheckout`), never what it went into, and Resume
  rebuilds what it cut. Paths compare with symlinks resolved through the
  deepest part that exists, since on macOS a folder not made yet otherwise
  fell outside the one above it. `Conversation()` (branchless, no branch yet)
  is what "mark done", the not-a-ship rules and the steward key on; a
  conversation that took a branch is branch work like any other. It borrows
  server, shell and toolchain from its focus repo. A whole-product one gets a
  server **named for the product**, because no `-L` follows `$TMUX` and it
  landed on the cockpit's own server. `--add-dir` goes **after** the prompt: it
  is variadic, and measured on 2.1.317 it read a following prompt as a
  directory. The record carries `Branchless`, `AddDirs` and the product;
  `OwnsWorktree` is false, so kill and tidy leave the folder; the row says `no
  branch` / `all repos`, and `y` is **mark done** with nothing shipped, and
  nothing counts a done one as a ship (history, velocity, the floor). The
  steward never wakes for a conversation (`status --next` skips it), because
  every stop is the human's turn to talk; it does for one that took a branch,
  and `status --json` names its `checkout`. An empty branch asks the forge
  nothing, since `gh` reads an empty `--head` as every PR. Full record:
  `docs/adr/0033-branchless-work-is-a-conversation-across-the-product.md`.
- **A colour is a role, and the switch is news.** The cockpit paints only
  foregrounds onto the terminal's own ground, and it painted the dark design's
  hexes whatever that ground was: on a light terminal (NixOS/niri, ghostty
  following the desktop) the pale greys were pale grey on white, and a selected
  row was a slab of `#18222f`. Every `c…` constant is a **role** now, and a
  **theme** (`theme.go`) is the table that says what hex it is; `fg`/`paint`
  resolve at render time and `setTheme` empties the role-keyed style caches.
  `dark` is the design verbatim. `light` turns it over rather than inverting
  it: the emphasis ramp keeps its order, each hue takes its 700-ish shade so
  amber still means "wants you", and rule and selection come apart again. A
  test holds every theme to every role and to WCAG AA on its own ground. Config
  `theme` is the mode — `"system"` (or no line) follows the switch live, a
  theme's name holds it — cycled on enter in settings, applied without a reload.
  Following it takes **two reporters, because neither is enough**: the OS is
  polled every 2s (`internal/appearance`: the freedesktop portal via
  `busctl`/`gdbus`, `AppleInterfaceStyle`, `AppsUseLightTheme`; "no preference"
  is unknown, and a machine with nothing to ask stops polling), and the
  terminal is asked with mode 2031 / `CSI ? 996 n` for `CSI ? 997 ; 1|2 n`,
  which tmux 3.6+ relays and ghostty sends — instant where spoken. Bubble Tea
  v1 delivers that as its unexported unknown-CSI slice, matched by shape then
  exact content; the enabling write is safe beside the renderer because both go
  through one `*os.File` write lock, and is re-sent after a jump-in. **The
  newest change wins**: the OS answer counts only when it differs from its own
  last answer, so a terminal that said "dark" is not overruled every poll. The
  first frame is decided before the program starts (OS, else the terminal's
  background once), so boot never flashes the wrong theme. A third-party theme
  is one more table; which one `system` picks per side is one lookup
  (`themeForAppearance`) waiting for a key. **Two reporters were one short,
  and the weak one was not free**: a NixOS/niri desktop answers the portal
  `v u 0`, "no preference", while plainly in light mode — it publishes the
  switch by writing the word to a file its own tmux.conf reads. "Nothing to
  ask" stops the poll, but "asked, no preference" is not that, so the cockpit
  spawned a `busctl` every 2s for the life of the session for an answer that
  could not change. So config's **`appearance_file`** names that file
  (`appearance.FromFile`), read *before* the OS and *instead of* it when it
  answers — a read, not a subprocess — while a file that is missing or says
  anything but light/dark falls through rather than pinning a theme; and a
  poll whose last three answers were not answers drops to 30s
  (`themePollQuiet`), any real answer restoring 2s, because a preference can
  still be set later. Full record:
  `docs/adr/0016-a-colour-is-a-role-and-the-switch-is-news.md`.
- **A dispatch that did not happen is a thing that happened.** Reported as
  "when the prompt is massive the dispatcher seems to just disappear", then
  "it's not just long prompts — that last one failed with a one line prompt".
  Two causes, and the reason they were indistinguishable is the worse defect:
  `Launch` returns before `state.Save` for a refusal or any `ensureWorktree`
  failure, so there was **no record, no worktree, no session and no log line** —
  the entire account was one footer notice the next keypress replaces, and
  `dropPending` *deleted* the placeholder row on purpose, leaving a table that
  looked exactly as it had a second earlier. On an empty fleet the lens then
  falls back to the dispatch form, so submitting put the blank form back up.
  So: **every attempt is audited** (`DispatchAsked`/`DispatchLaunched`/
  `DispatchFailed` in the event log, with the feature, the repo and the reason
  verbatim — not lifecycle events, nothing derives status from them and
  `velDwellState` leaves them unbilled); **a failed launch keeps its row**,
  SIGNAL "did not start", the launch's own words in the detail lead, `x` to
  dismiss, `⏎` to **start it again** (`dispatch.Resume` on a record with no
  conversation reruns the launch in its worktree with its prompt — a resume
  would only refuse), and no snapshot retires it because what it reports is that there is
  nothing for a snapshot to find; and **a session that would not start keeps
  its record**, carrying the supervisor's words instead of the "tmux launch
  failed" that stood for every cause there is. The long-prompt cause was the
  prompt travelling *inside* the launch command, which is one argument to the
  supervisor and therefore capped: tmux carries a client command in a single
  imsg (`MAX_IMSGSIZE`, 16KB) — measured on tmux 3.7b, 16313 bytes went through
  and 16314 came back "command too long" — and cmd.exe caps at 8191 while
  flattening every newline, because a cmd command line cannot have one. It
  travels as a file now (`state/prompts/<id>.txt`, read by the session's own
  shell), leaving a fixed ~300-byte command; resume's opening message goes the
  same way under its own name, so reopening never overwrites the record of what
  was originally sent. `MaxPromptBytes` (100KB) is then the only ceiling and the
  refusal is ours, said at the moment of asking, because past the kernel's cap
  on one argument the exec fails *inside* the session and no hook ever fires.
  The `+` form's `CharLimit = 500` went with it: a silent truncation and a loud
  refusal are not two settings of one dial. Full record:
  `docs/adr/0009-a-dispatch-that-did-not-happen-is-a-thing-that-happened.md`.
- **A failure is read for its cause, and the rest is kept.** Reported as "on
  macos build i could see more errors … not so here on nixos". Two causes,
  neither about NixOS. The footer `spread` the help and the notice, and spread
  drops the right side when both do not fit, so on a laptop-width terminal
  every "launch failed" and "resume failed" vanished while a wide screen
  showed them (a multi-line one spilled down it). And a failure was its first
  line: a dispatch whose `nix develop` could not build printed 883 lines,
  measured, and the record kept "copying path '…-nss-cacert-3.115' from
  'https://cache.nixos.org'...", the one line that says nothing went wrong;
  `git worktree add` leads with "Preparing worktree" the same way. So **a
  notice never drops and never hides the keys**: one that does not fit beside
  the help takes its own line above it (the first try gave it the help's room,
  and a notice stands until the next, so the keys, `l` among them, were gone
  for as long). **A command's error is its cause** (`internal/cause`): the
  first top-level `error:`/`fatal:` line, the deepest error in the indented
  block under it (a builder's `> ` complaint, the bottom of an eval trace),
  else the last line that is not progress; store hashes dropped, 300 runes at
  most. `tmux new-session` and both worktree git calls return a `cause.Error`,
  so every `err.Error()` is that line and the output rides behind it. **The
  rest is kept**: a failed launch, relaunch or resume writes cause and output
  to `state/output/<id>.txt` (`StartOutput`), and `l` (`fleet.output`) opens it
  in `$EDITOR` at the error, offered only where there is more than the line.
  The audit keeps all of it (`cause.Full`). Full record:
  `docs/adr/0031-a-failure-is-read-for-its-cause.md`.
- **`origin/HEAD` is a cache, not an answer — and the root branch is a
  choice.** Reported as "the dispatcher attempts to fork a dead branch", with
  the launch that did it sitting in the event log 0009 had just added:
  `git branch feature/validate-json-ld from origin/dev: fatal: not a valid
  object name: 'origin/dev'`. `refs/remotes/origin/HEAD` is written **once, by
  `git clone`**, and no fetch ever updates it, so a repo that has moved its
  default branch — the trunk-based migration every one of these repos has had —
  keeps naming the branch it left behind; `symbolic-ref` reports that name
  whether or not anything is there, and `baseRef` handed it straight to
  `git branch`. Measured on the reporting repo: origin/HEAD says `dev`, `dev`
  was archived and deleted, and `ls-remote` says the remote's HEAD is `main`.
  Two failures, and the quiet one is worse — the launch **dies** where the old
  branch was pruned locally, and **succeeds on a dead branch** where it was
  not, because a plain fetch never deletes a remote-tracking ref: the
  dispatcher then spends its whole run on top of a retired base and nothing
  anywhere says so, `BaseSHA` being a commit and a commit not saying which
  branch it was the tip of. So the default is read from the **remote**
  (`ls-remote --symref`), and every candidate after it — the local cache, the
  conventional names, the checked-out HEAD — must **resolve to a commit**
  before it is offered to git; nothing rewrites the human's `origin/HEAD`,
  because resolving a base reads, it does not edit somebody's repo. And the
  human gets to say: **ROOT** is on both dispatch forms — a filtered list step
  on the `+` overlay, a typed field on the dx form (these repos carry 170-odd
  branches each, which is a list you type at, not one you cycle), refusing an
  unknown name *on the form* with the near misses named. Its default names **no
  branch**, meaning "ask origin at launch", exactly as `ModelDefault` means
  "pass no flag" — a form's only local answer is the very cache this is about.
  A root named for a branch that already exists is refused rather than agreed
  with and dropped, since a branch that exists is not re-cut from anywhere; the
  ref it *was* cut from goes on the record (`Root`, e.g. `origin/main`). Stale
  remote-tracking refs are deliberately **not** pruned: `--prune` edits the
  human's repo and can strand commits, so the form may offer a branch origin
  retired and the launch refuses it by name. **A repo can name its own root**
  (`[root_branches]`, repo → branch): a blank ROOT then cuts from that branch
  instead of origin's default, both forms say which, and a ROOT typed on the
  form still wins. It is consulted only to cut a new branch — re-dispatching a
  feature reuses its branch as before — and a configured branch that has gone
  is refused by name rather than swapped for main. Asked for on playerpulse,
  whose work merges into `dev` while origin's HEAD says `main`. Full record:
  `docs/adr/0010-origin-head-is-a-cache-not-an-answer.md`.
- **A dispatch that ends is not a dispatch that goes away — and history is
  ordered by work, not by our own writes.** Reported as "the history needs to
  be ordered by last access/last action" and "the triage should hold
  dispatchments until they are dismissed; they should not auto-dismiss", which
  is one complaint from both ends. `collectFleet` sent every finished record
  straight to history, which is not in `fleetAll`, so a dispatcher that
  finished left the triage table on the next poll: the human watching the one
  screen they watch saw a count go from 4 to 3 and a line disappear, with
  nothing saying which one or how it ended — ADR 0009's defect moved to the
  other end of the run. So a finished dispatcher **holds its row** until `x`
  takes it off: its own rank under a `finished` divider, glyph ✓, the SIGNAL a
  history row carries, `⏎` resume and `o` open pr beside a **dismiss** that is
  not a kill (there is nothing left to kill), and its own headline count,
  because folding it into "running clean" hides a finished dispatcher inside
  the number that means everything is fine. No snapshot retires it, for the
  same reason none retires a failed launch's note. The dismissal is written to
  the record (`DismissedAt`, an annotation like parking, never a status) — kept
  in the model it would come back on the next load, and come back for all ~170
  finished records the moment the cockpit restarted. What is held is `Held()`:
  finished, stamped with `FinishedAt`, not dismissed. `state.Stop` stamps
  `FinishedAt` **at the transition and nowhere else**, which is also the whole
  of the migration — a record that ended before this build has no stamp, so it
  was never held, and shipping this cannot flush a year of history onto the
  fleet. `Save` clears both whenever the status is not a finished one, an
  invariant rather than a guess, and that is what makes a resumed dispatcher
  come back clean. And history is ordered by `fleetActed`: the transcript's own
  mtime — the only clock the session writes — falling back to the record only
  when there is no transcript. `UpdatedAt` cannot answer it, because `Save`
  stamps it on every write and a finished record goes on being written for the
  rest of its life by sweeps, the tracker and forge reconciliation. Measured on
  the reporting store: a dispatcher whose transcript had not moved in seven days
  carrying an `UpdatedAt` from that morning, and five that ended on four
  different days sharing one to the second because a sweep wrote them in a loop.
  `fleetMoved` keeps its `max` for live rows — a hook save there is real
  liveness. Full record:
  `docs/adr/0012-a-dispatch-that-ends-is-not-a-dispatch-that-goes-away.md`.
- **The record is the truth; the screen must not wait for it.** Reported as
  "dismiss should move it to history" — thirty-six seconds after a dismissal
  the event log shows landing perfectly on the record. Nothing about the record
  was wrong: `dismissCmd` writes it and asks for a reload, and a reload reads
  every record, repo and forge — 4.5s warm and 61s cold on 94 records (ADR
  0007), serialised one at a time, ten to fifteen seconds measured against the
  reporting store's 212. For all of it the row sat under the `finished` divider
  it had just been taken off, the headline went on counting it, and `h` — the
  one place the flash names by hand, "h for history" — was built from the same
  stale fleet and did not have it. So `fleetNow` applies **this session's own
  dismissals over the collector's rows**, and `fleetAll`/`fleetPast` read
  nothing else: the row reads as history at once, re-ranked into history's own
  order, without the `x` just pressed on it, every other field still the
  record's. Set on the way back from the write (`dismissedMsg` carries the id;
  a dismissal that found no record moves nothing), because a row moved for a
  write that then failed is the screen promising on its own; retired by the
  snapshot that reads it back, where a **stale** load still saying "held"
  leaves it alone and one saying the row is alive again — a resume clears the
  ending — retires it, since a stale dismissal must never hide a running
  dispatcher. And **an ending the human asked for is already read**: `kill`,
  `approve merge` and `mark shipped` dismiss as they stop, so they go to
  history instead of coming back as an unread ✓ row on the next cockpit start,
  asking to dismiss a merge from hours ago; the hold is for endings nobody
  watched (`SessionEnd`, the tracker, the ghost sweep, a launch that would not
  start), and every one of those still holds. That also fixes what `cqSuppressed`
  had become: it hid a row "until the id leaves the fleet", which stopped
  happening when a finished dispatcher started keeping a row for good, so a
  killed dispatcher was missing from the triage table *and* from history for
  the rest of the session — it is retired by the row reaching a finished kind,
  which is the record catching up, the thing it was always waiting for. Full
  record:
  `docs/adr/0013-the-record-is-the-truth-the-screen-must-not-wait-for-it.md`.
- **What went down together comes back together.** Asked for as "can i
  relaunch multiple cockpit sessions at once?", over a screenshot of ten rows
  under `finished`, every one last seen 15h ago: a reboot. ⏎ resumes one and
  hands the terminal to it, so ten were ten jump-ins and ten ways back, and a
  resume with nothing said to it sits at its prompt. `space` marks a row, on the
  triage table or in history, exactly where its own ⏎ would resume it
  (`cqResumesOn`, the one rule `cqRun` and the marks both ask); `esc` clears the
  marks; and `R` resumes every mark (or the row under the cursor) with nothing
  attached, after one line said to each (`continue`, or nothing). The batch is
  `dispatch.ResumeMany`: Resume per record, plus two rules only a batch needs.
  **One record per feature**: two finished records of a reused name share a
  worktree, and Resume's live guard cannot see a first that is only just
  starting. **One lane per session server and per repository, transitively**:
  starting a server and rebuilding a worktree both race when doubled, while
  separate lanes go at once. Outcomes land one by one and turn their rows. One
  that came back, or whose claude was still running (`ResumeLive`, not sent the
  line), loses its mark. One that did not keeps it, with the cause on its own
  row, because the footer is one line and a batch fails more ways than that.
  `claude-dispatcher resume <id|feature>… [--say "…"]` is the same from a
  shell: it resolves every name before resuming any, and refuses a feature that
  several records carry, listing their ids. It is not on the steward's list,
  because starting work spends a subscription. Full record:
  `docs/adr/0036-what-went-down-together-comes-back-together.md`.
- **Coming back from a jump-in rechecks, it does not redraw.** The human has
  just spent minutes driving the session by hand, so `cockpit.recheckCmd`
  drops the gh cache, sweeps session liveness, reconciles PR/deploy and only
  then rebuilds the snapshot — the ordinary poll reload would serve forge
  state cached from before they went in and take the record's status at its
  word. Where the handover exits on the way *out* rather than on the way home
  (`switch-client` inside tmux, the raised console window on Windows —
  `supervisor.AttachSwitches`), the recheck waits for the terminal focus
  event instead. Focus alone never triggers it: a full forge re-read on every
  alt-tab is how the gh quota gets burned.
- **A load costs its slowest chain, not the sum of its calls.** Nearly all of
  a load is waiting — on GitHub, 0.3s a round trip and over a second a
  search, and on the week's transcripts — and measured on a 27-repo
  portfolio the opening screen took about 28s cold, 19 of them on PRODUCTS
  asking each repo for its deploy workflow one after another; every record
  change paid a load again before the screen moved. So: the **collectors run
  at once** (each writes only its own fields of the snapshot, and velocity,
  the one reader across them, waits on the products and the effort figures);
  inside a stage, **independent forge reads go together**
  (`warmProductForge`, a PR's checks beside its review); **usage reads each
  transcript once**, then only what was appended (transcripts are
  append-only, and a line holding neither `"usage"` nor
  `"isApiErrorMessage"` is skipped before decoding — escaped inside strings,
  those appear literally only as keys); and **what SettledTTL holds survives
  a restart** (`gh-settled.json` in the state dir, never longer than the TTL,
  gone with `InvalidateCache`). Measured: 3.7s for a first launch, 0.22s for
  every refresh after it. The floor is GitHub's own search time, about 1.2s;
  going under it would mean painting the last launch's answers, which this
  does not do.
- **The forge bill counts repositories, not pull requests — and stops when
  GitHub says stop.** Measured, one idle cockpit spent 5,409 GraphQL requests
  an hour against a limit of 5,000: it exhausted the quota by itself and took
  the dispatchers' `gh` calls and the human's down with it. Three rules keep
  it there. *Ask a repo once* — `gh.RepoPRs` gets every open PR's check
  rollup and review posture in one `pr list`, where the cockpit used to ask
  `pr checks` and `pr view` per PR. *Do not re-read history* — a PR the open
  list does not contain has merged or closed and cannot change, so it is held
  for `gh.SettledTTL`, as is the branch of an exited dispatcher that has no
  session left to raise one. *Never poll below the poll* — every cache TTL is
  at least `cockpit.refreshEvery`, or the rebuilds between polls (one per
  dispatch-record write) pay for the same answer again; a test holds the two
  the right way round. And the refusal is itself a signal: the first
  rate-limit error parks every read in `internal/gh` until the window resets,
  spawning nothing, because a collector that degrades to "no signal" cannot
  otherwise tell a quiet portfolio from a locked-out client. The cockpit says
  so — "—" in every check column is a claim about the repositories when it is
  a fact about us.
- **A repository's verdict is the gate it names.** Reported as `player-app`
  showing "✗ failing" with its trunk green and a pull request sitting ready to
  merge. The repo row's CI cell asked "is anything red": over every open pull
  request, any failing check anywhere made the whole repo red. That is the
  wrong unit. A repo with an umbrella workflow has already decided what green
  means — `pre-merge.yml`'s `All gates green` job, which depends on every lane,
  runs `if: always()` and is profile-aware, allow-listing a lane the active
  profile deliberately turned off while failing on a lane skipped for any other
  reason; its own comment says "the aggregator is the ONLY required check". The
  lanes beside it are therefore noise: SKIPPED is usually a design decision (no
  Android emulation on the Mac pool while the Nix box is free) and a FAILURE is
  usually already inside the aggregator's verdict. So `[gates]` names that one
  check per repo and the row reads **it** — the count of open pull requests
  whose gate is SUCCESS, in amber, because a green gate on an open PR is the one
  fact here that is a claim about the HUMAN, with the red count dim behind it
  (`· 2 red`) since a red gate is the dispatcher's business. The cockpit cannot
  discover this for itself and does not try: the branch-rules API answers 403 on
  this plan, and GitHub's own `mergeStateStatus` disagrees with the gate —
  measured on PR 670, `UNSTABLE`/`MERGEABLE` while `All gates green` was
  FAILURE. It is **optional, and the default is unchanged**: a repo with no
  entry renders exactly the old cell, which is a function of its own
  (`prodCICell`) rather than a branch, so an opt-in cannot alter what a repo
  that did not opt in says. A pull request with **no gate result is counted in
  nothing and shown nowhere** — the umbrella skips its aggregator on a targeted
  or dispatch run, and four of that repo's seven open pull requests carry no
  gate entry at all, so a rule that read them would swing the cell on how a run
  was started; and a repo where no open pull request carries the gate reads "—",
  the absence the rest of the cockpit means by it, never a green we have no
  evidence for. The cost is **nothing**: the conclusion is lifted off the rollup
  `gh.RepoPRs` already fetched in its one `pr list` per repo
  (`PRDetail.GateState`), and the gate's name is deliberately not a parameter of
  that read, because a name in the cache key would buy the same payload again
  for every caller that spelled it differently. Full record:
  `docs/adr/0023-a-repos-verdict-is-the-gate-it-names.md`.
- **The Linear backlog is one token per product, and team scope belongs on the
  token.** A single `linear_api_key` was the whole of the Linear source:
  everything one token could see, in one undifferentiated list, tagged with no
  product — so two products in two workspaces could only ever show one of them.
  `[linear]` maps a product to the token its backlog is read with
  now, and every ticket carries the product its read came back on; a product
  with no entry reads with the unscoped key, and a config naming none is the one
  unscoped read it always was, so nothing that predates this has to know about
  it. There is deliberately NO team filter here. A Linear key is granted its
  teams when it is created, so two products sharing a workspace get a
  team-scoped key each and the split is one the API enforces — a filter we
  applied instead would be narrowing a list we had already been handed, and
  narrowing it after `first: 50` had chosen which fifty. Two products naming one
  token are one read, and that read names **neither** of them: a shared token
  cannot say which product an issue it returns belongs to, and crediting
  whichever product sorts first would be stable and wrong — every other sharer's
  tickets filed under a product that is not theirs, which is the "—" rule again.
  The unscoped key is likewise a read of its own, never a fallback the scoped
  ones switch off: it is another workspace as easily as the same one, so naming
  one product's token must not silently empty a backlog that had been reading
  for months. It goes last, so a scoped read keeps the tag on any overlap. The
  reads go out together and merge in the order they were named, so what a load
  produces never depends on which workspace answered first. Tickets are deduped
  on the issue **id**, not its identifier: "ENG-124" is unique inside a
  workspace and this is a list of several, so dropping the second ENG-124 would
  lose a ticket nobody ever saw. That keeps the identifier collision rather than
  fixing it — `m.picked` is keyed by the identifier, so two workspaces' ENG-124s
  tick together on one `space` — and keeping it is the cheaper failure: a row
  you look at twice beats a ticket that was never on the page. The token is
  typed where the product is named: `l` on the assignment editor's products
  pane, masked, because the map is keyed by product *name* and hand-writing it
  means retyping one exactly, in another file, with a silent read under a
  product that groups nowhere as the failure. The full record is
  `docs/adr/0006-a-linear-token-is-the-scope.md`.
- **A backlog is read by product and found by its number.** Reported as "the
  backlog … doesn't scroll through the issues as the list outgrows the height
  of the page. there's no filtering". The table was drawn from the top until
  the pane ran out, so a long backlog read as the whole of it and `j` walked
  the cursor off into rows nobody could see, with `enter` dispatching one of
  them. Now it is **windowed on the cursor**. The top line of a cut table
  counts what is above and names the product on screen once that product's
  divider has scrolled away; the bottom line counts what is below. `g`/`G` and
  `pgdown`/`pgup` move through it, a page being a screen of drawn lines (less
  the cut lines), never that many tickets, so a page skips nothing undrawn. Tickets are **grouped by product in the
  products lens's order**, so lens 2 and lens 3 agree, with `unassigned` last.
  `p` narrows to one product, and the header reads "12 of 340 open" while
  anything narrows the table. The view (order · product · source) takes a line
  of its own where it does not fit beside the title, so no width hides it.
  **`o` orders each group** (priority, the default;
  newest filed; stalest; label; repo) and `O` turns the order round. The header
  names which end comes first, and the last column shows the figure being
  sorted by (FILED, LABELS, otherwise IDLE). Ties go to the more urgent ticket,
  then the one waiting longest. **A ticket missing an order's figure is last
  whichever way round**, so reversing never fills the top with what the order
  cannot place. The sources carry what that needs: `createdAt` in the same one
  GitHub search, Linear's `createdAt` and labels, and Azure's created and
  changed dates. **The sources read to their own ceilings**: the reported
  backlog read "100 open" with 141 assigned, because the GitHub search asked
  for `--limit 100`. It asks for 1000 (`gh.AssignedLimit`, the search API's
  most; a request per hundred the account has), Linear for 250 a token (one
  page), and a read that comes back full names its source in the header.
  A ticket's `tags` are kept apart from the labels line, which
  for Linear leads with the state. **`/` filters**, using the decisions matcher
  lifted into `textsearch.go` rather than copied. `#123`/`123` name GitHub issue
  123, and `eng-124`/`124` name ENG-124. An exact number outranks everything,
  and a number a ticket's begins with ranks next, because a query is typed a
  digit at a time. **A word starting with `#` is a number and nothing else**
  (`textIDs.only`), since the reader typed the sign that means "issue number".
  Otherwise a word matches the id and title as fzf matches a line, and the body
  and labels within one word. A hit found in its body quotes the matching words
  on the line under it. Hits stay grouped, best first, and **the groups go by
  their best hit**, so `#123` cannot put the 1230s of the first product above
  the ticket it names. The search has an order of its own, so esc hands back the
  browsing order, and that order ends with the search: every search starts
  best first. **The cursor is held by the ticket's id** through every re-sort,
  filter, search, load and lens switch, as triage's is. The backlog's keys are
  a keymap scope **layered on `list`**. The keymap refuses a key bound in both,
  as it does for a global key, and `keymap.ResolveLayered` asks both scopes
  about the key as pressed, never one scope's answer again in the next.
  A query being typed comes ahead of the confirm bar, as settings and the
  dispatch form do: a confirm can land on its own (`:tidy` reads its plan in
  the background) and took the "y" typed into a query. Full record:
  `docs/adr/0032-a-backlog-is-read-by-product-and-found-by-number.md`.
- **A session is found by its name.** Triage is ranked by what needs you,
  which is how the fleet is worked and not how one dispatcher is reached: it
  sits wherever its status put it, or behind `h`, or on the `Y` tab because
  you started it yourself. Asked for as an fzf search bar "akin to noice nvim",
  centred, opening downwards to the five best sessions, arrows to choose and
  enter to open. **`/` on triage is that finder**, and it is `search.open`
  bound in the fleet scope rather than an action of its own: `/` is search on
  every lens, so one `[keys]` line moves all of it. It also opens from history
  and from the form that stands in for an empty fleet (history and your own
  sessions are what is left to find there), never from a form opened with `d`,
  where `/` is a character; `: find` opens it from any other lens. **It
  searches every session the cockpit can open** — the live table in its own
  order, history newest first, then your own sessions — matched as "name
  repo" with the hits lit in both halves; that order is the tie-break, so a
  live dispatcher beats a finished one of the same name, and with nothing
  typed the bar shows the top of the table. A placeholder with no record is
  left out. **It is drawn over the lens, not instead of it** (`findOverlay`,
  composited line by line, either side's colours kept, a straddling wide
  character turned into a space): every other overlay replaces the body, and
  this one is a question asked of the table. The bar is placed for the list
  it could grow to, so the line being typed on never moves. **It owns the
  keyboard** — every letter is the query's, the motion keys are fzf's and the
  arrows, none of them the keymap's — and the selection is held by the
  session's key through a reload. **Enter runs the row's own ⏎ act**
  (`cqStartFlash`: attach, resume, start again), after filtering the table to
  where the row is and putting the cursor on it, so coming back lands where
  you went in; a session of your own is jumped into. Enter with no match keeps
  the query; esc forgets it. `?` lists it under "search": the sheet does not
  scroll and the fleet's column was full. **On a history list it finds in
  that history** — triage's `h` table, or the product panel's `H` tab — and
  nothing else: searching everything there put five live dispatchers between
  the human and the finished one they went to history for. On the tab it
  searches the product's whole past (`productPast`), the dispatchers older
  than the tab's 40 included, which no screen reached before, and enter is the
  tab's own (cursor onto the row, the resume line). Full record:
  `docs/adr/0041-a-session-is-found-by-its-name.md`.
- **A key sheet that can lie is worse than none, and `/` is fzf itself.**
  Every key was a literal in a switch with `?` hand-written beside it — merely
  duplicated while keys are fixed, and the central problem the moment they are
  not, because `?` is where you go to find out what your keys are. `internal/
  keymap` is now the one table: action id, scope, shipped key, and the sentence
  `?` prints, with `[keys]` in config.toml rebinding any of them and the sheet
  **generated** from the resolved map. A collision is refused at load with both
  actions named — including across scopes, since a lens is asked before the
  global keys are, so a lens binding that reuses `U` does not share it, it takes
  it. An unknown id, a key bound to nothing and `ctrl+c` are refused the same
  way; a bad `[keys]` keeps the defaults and says so, because the cockpit is how
  you look the ids up. **Scope** is what lets one key mean two things: `n` makes
  a product and steps to the next search match, never both at once. Resolution
  hands the switches the action's DEFAULT key, so they still read `case "n":`
  and a rebind changes which physical key arrives, not what the code is about —
  and a key whose action was rebound away is swallowed, not passed through.
  Resolving happens *after* each screen's text-entry guards: rebinding must not
  change which letters you can type. **An action the user thinks of as one thing
  must be one id** — "new product" shipped as two and rebinding moved half of
  it, caught against the real binary. `/` searches the list that has the
  keyboard (portfolio, the editor's repos, an unfolded row's checkouts) using
  fzf's own matcher linked in process, so the ranking is the one in the human's
  fingers and the match POSITIONS come back for an in-place highlight; the list
  is **lit, not filtered**, because a row's neighbours are often the point of it
  and a shrinking table makes the count at the top a different number from the
  one you were reading. `n`/`ctrl+n` jump between hits. The table first missed
  screens: the product panel's tabs and sessions keys, settings' `e`, and the
  list lenses never asked it, so a rebind there changed `?` and not the key —
  and space never marked a session, because Bubble Tea sends `" "`. Every screen
  with bindings resolves them now. `?` shows actions, not ids, so the README
  lists the ids and a test keeps it whole. Full record:
  `docs/adr/0024-a-key-sheet-that-can-lie-is-worse-than-none.md`.
- **`U` is the upgrade key and nothing else's; undo is ctrl+z.** Shift is not
  a namespace. `handleKey` resolves `U` globally, before any lens is asked, so
  a lens that wants its own capital U never sees the key — the assignment
  editor's "start over" was exactly that, dead since the upgrade key landed,
  and is ctrl+u now. And undo, the key you hit fastest and without looking,
  must not be one slipped shift from upgrading the machine in place, so it is
  a chord. That also frees `u` for the editor's unassign, which the global
  undo used to steal whenever a triage act had left something undoable.
- **An upgrade nobody is watching must not ask.** `U` was a confirm bar, then
  the terminal handed to the package manager the way `enter` hands it to tmux,
  then the re-exec. Homebrew 4.6 made ask mode the default, so the sequence had
  become: press `U`, agree, lose the screen, and be asked again by `brew` —
  two questions and a screen wipe for one keystroke that meant yes. The confirm
  existed *because* of the handover (it was a warning as much as a question),
  so the handover going takes it with it. The command runs behind the cockpit
  now, which makes "cannot ask" a correctness requirement rather than a
  courtesy: there is no terminal for a prompt to appear on and nobody to answer
  it, so a manager that stopped to ask would hang forever behind a spinning
  bar. Every question is therefore refused in advance —
  **`HOMEBREW_NO_ASK=1` in the child's environment** rather than the `-y` it
  shares a help entry with (an unknown flag fails the whole upgrade where an
  unknown variable is ignored — the same rule as claude's `--permission-mode`),
  winget's three accept/no-interactivity flags, and stdin at `/dev/null` as the
  backstop under both. All of it on screen is **one bar above the footer**,
  and everything on that bar is measured: the meter is indeterminate by
  construction (a fixed lit run sliding and wrapping — the manager does not say
  how far through it is, and a bar filling to a schedule we invented is the
  fabricated figure this cockpit refuses everywhere else), and the words beside
  it are the manager's own last line, quoted — pumps that break on `\r` as well
  as `\n`, or a download's percentage never reaches the screen at all. Owning
  the reporting also means a failure carries the manager's own `Error:` line
  into the notice, since it is no longer on a terminal anywhere. And the
  **exec waits for anything it would take away**: it replaces the process, so a
  build that lands while a dispatch prompt is half-typed holds
  (`model.inputPending`, released by the meter's own tick — the one message
  that arrives whoever has the keyboard) rather than taking it. Reading
  overlays are deliberately not on that list: help left open at lunch must not
  stop an upgrade from ever landing. No timeout — killing a package manager
  part-way through an install is the one outcome worse than a stale binary.
  Full record: `docs/adr/0011-an-upgrade-nobody-is-watching-must-not-ask.md`.
- **Amber is a claim about the human, not about CI.** The triage table used to
  mark a *running* dispatcher amber (◆, "green in ci and still not merged")
  the moment its PR's checks went green — while the session was busy doing
  manual verification and had asked nobody to merge anything. The tier could
  only ever fire on that false positive: the state it meant to name — green PR,
  session stopped — is a "review" queue row by construction (floorState), so
  every dispatcher truly waiting on a human was already in the table's top
  half. The ◆ rank is gone; a running row keeps "green, unmerged" as SIGNAL
  text and nothing louder, and the merge ask is claimed on the queue row the
  record becomes when the session actually stops. The "needs a look" filter,
  which matched exactly that tier plus the queue it duplicated, left with it.
  The full record is `docs/adr/0003-amber-is-a-claim-about-the-human.md`.
- **Decisions are read where they were written, never invented.** The
  DECISIONS lens first had two sources: an adr-tools folder, and a heading that
  names a set of decisions in the repo's own markdown (`CLAUDE.md`,
  `DECISIONS.md`, `ARCHITECTURE.md`, `README.md`) — this section is one, and
  the lens reads it. Nothing writes a record: not the cockpit, not a
  dispatcher. A commit or a PR title is not promoted to a decision, because
  inventing records is worse than an empty pane. It shipped reading only
  `doc/adr/`, which no repo in the fleet keeps, so the lens was empty for
  every repo while decisions sat in plain sight one file away.
  **And where they were written is anywhere.** The two sources were still a
  fixed list of places, and on the machine it was reported from they found
  one repo, this one, while the repos worked in daily kept hundreds:
  player-app a numbered register (`_docs/spec/stack-decisions.md`, D1–D48)
  and a record of rulings marked RATIFIED, playerpulse its open questions in
  "Open decisions" sections and `[NEEDS DECISION]` markers through `docs/`.
  So every `.md` in a checkout is read (not dependencies, build output,
  hidden folders or a nested checkout), and a decision is known by its
  **shape**: an ADR; a file titled as decisions, one per `##`; a file named
  for one decision; a section named for decisions, decided or open, one per
  bullet, sub-heading or table row; a heading marked RATIFIED, RULED,
  WITHDRAWN or "Decision N"; a line marked `[NEEDS DECISION]`. The **status
  is the repo's own word** — decided, open, superseded — taken from the
  decision's own marker or status line, never from something its body
  describes. Each is **grouped by the file it came from** (its folder beside
  it), by the folder where the file's name says nothing, and the root's
  generic files are the plain list. Measured on player-app: 116 files, 210
  decisions, 53 open, read in 28ms cold; the walk is cached two minutes and
  a file re-read only when it changes. The "plugins" box and the `a`/`s`/`e`
  keys — leftovers of a design where the cockpit accepted decisions — are
  gone; `o` opens the decision at its line in `$EDITOR`. Nobody was asked to
  move their decisions into a format: adopting the tool's format would have
  meant renumbering some 1,300 citations of "per D18" in player-app.
- **A decision is found by its number or by what it says.** Reported as "the
  decisions are great, but hard to navigate": hundreds a repo across a dozen
  repos, reached by J/K and j/k. `/` on the lens is one query over every
  repo's decisions, its hits best first where the repo's list was
  (`decsearch.go`). The matcher is fzf's own, linked in (`internal/fuzzy`),
  and so is the reading of a query: words apart must all match, each
  smart-case. A word matches three ways. An **id** is compared as a number —
  `4`, `0004`, `#4` and `adr-4` name ADR 0004, `d18` names D18 — and that
  decision is first whatever else matches, because a number is the one query
  that means one decision. The **title** matches as fzf matches a line
  ("ghostclr" finds "A ghost cannot clear itself"). The **prose** matches
  fuzzily **inside one word** only: fzf over a paragraph matches nearly
  anything — measured on this file, "gate" was found in 46 of its 50
  decisions, the second best "get a te" — and a word is a run of letters and
  digits unless the query word has punctuation of its own, because split on
  spaces `(README.md:163-181).` is one word, and "D18" matched it. The list
  is **filtered**, not lit in place: a hit found in its prose cannot show why
  on a row that carries only its title, so the line under it quotes the words
  that matched, lit, and the body pane lights them where they sit. Typing owns
  the keyboard (`q` and digits are the query's); enter keeps the hits for
  j/k, `o` and →; esc on one lands on it in its repo's list, among its
  neighbours. `/` is the products search's own action, `search.open`, bound
  in the list lenses' scope too, so one `[keys]` rebind moves both, and the
  footer and `?` name it from the keymap; the keys of a query being typed are
  not the keymap's, because every letter is text. The prose is cut up **in
  the load**, never on the keyboard's thread; a word is matched once however
  often it is written; only the hits on screen are drawn and lit. Measured on
  75 checkouts of one repo — 14,526 decisions, 2.9 million words — a
  one-letter query went from 1.1s to 22ms and drawing its hits from 1.3s to
  2ms, for 0.4s added to the load.
- **Parking is an annotation, never a status.** A session reaches a point
  where it asks something the human cannot answer right now; `p` on that queue
  row shelves it under a required, human-typed reason
  (`ParkedReason`/`ParkedAt` on the record) and it drops to a *parked* group
  at the bottom of the fleet — its own divider, its own rank between running
  and history, out of the "want you" counts. It is not a `Status` because
  status belongs to the hooks: a parked status would be flipped back by the
  next lifecycle event, or need a guard everywhere one is applied. The shelf
  therefore survives everything the machine does — including a reboot killing
  tmux; a parked row whose session died offers resume instead of attach — and
  clears on exactly three human acts: `p` again (unpark), a kill (`x` is
  abandonment, not shelving), and a prompt reaching the session
  (`UserPromptSubmit` in hookcmd), because someone just answered the question
  it was parked on. Shipping retires it like any other row: "live" outranks
  the shelf. Parked rows sit out the `s`-rotation ordering so they can never
  be dragged above the live table. The full record is
  `docs/adr/0001-parking-is-an-annotation-never-a-status.md` — this repo's
  first ADR, in the folder the DECISIONS lens reads.
- **A fan-out is hook truth, reported like ci, swept with the turn.** When a
  session spins out subagents, the cockpit sees them the way it sees checks:
  from the source that already carries every status fact. `SubagentStart`/
  `SubagentStop` hooks (installed by `init`; payload fields verified against
  the installed claude before building on them) append to and settle a
  `Subagents` list on the record — an annotation like parking, never a
  status: a start arriving on a blocked record leaves it blocked. The turn
  is the story: SessionStart clears the list, a new prompt drops the
  finished entries and keeps live ones (background agents cross turns), and
  a Stop with no background tasks sweeps anything still marked live,
  because at that point a "running" entry is a missed stop event, not a
  running agent — a count that can only go up is a ghost in miniature.
  Every other way a session ends settles it too: SessionEnd sweeps
  unconditionally, and the two hookless deaths sweep at their retirement
  sites (cockpit kill, `ReconcileSessions`). The annotation records through
  the done guard the way refreshCommits does, and `state.Lock` serialises
  the hook path — subagent events are the first that arrive in parallel,
  and unserialised load-modify-saves would drop each other's writes. The
  running row's SIGNAL says `fan-out · 3 live` beside the ci clause; the
  detail meta counts the turn and one further line names the types; the FAN
  OUT switch itself shows as config beside the mode. Existing installs
  re-run `init` to get the two new hook entries. Full record:
  `docs/adr/0005-a-fan-out-is-hook-truth-swept-with-the-turn.md`.
- **A project's colour is typed in, because there is no flag for it.**
  `[colors]` (repo name, else product name) gives a dispatch's session that
  prompt-bar colour so sessions from different projects tell apart at a
  glance. Claude Code 2.1.281 sets it only with the `/color` slash command,
  which writes an `agent-color` entry into the transcript that `--resume`
  restores (so resume and an account swap keep it); the hidden
  `--agent-color` flag is a teammate's colour and leaves a session's bar
  grey, measured. `/color` is an immediate command — measured to apply
  mid-turn without touching the turn — so `dispatch.DeliverColors` types it
  as soon as a load sees the session's id (SessionStart: the REPL is up), on
  the load that the hook's write triggers, with the poll behind it. Never on a
  menu, into a pane claude has left or cannot be seen into, into a finished
  session or an adopted one; stamped (`ColorAt`) under the hook lock before
  the keys go, so it is sent once. A value `/color` would refuse is no colour.
  Full record: `docs/adr/0028-a-projects-colour-is-typed-in.md`.
- **A field is the shape it is drawn, and every key has a way out.** Reported
  as "need to have an escape from a bad state": a brief pasted into the dx
  form's TITLE left a title that could not be deleted, a cockpit that would not
  quit and a terminal that had to be closed. Three faults, reproduced against
  the real binary. A bracketed paste is one key message with its newlines in
  it, and `typedTextFor` passed them through, so TITLE (budgeted one row) drew
  as ninety and pushed WHAT, the switches and the caret off screen.
  `dxValue`'s scroll dropped a rune from the front and re-measured the rest on
  every redraw, quadratic, and Bubble Tea redraws after every message, so each
  queued key paid it again: after a 9,163-character paste and twenty
  backspaces, **ctrl+c quit 122 seconds later** (it was resolved first all
  along, but queued behind the backspaces). And between backspace (one
  character, at an end that was off screen) and esc (the whole form) there was
  nothing. So: **`typedTextFor` is one-line text** — breaks and tabs fold to a
  space, other control characters drop — for every hand-rolled field, which is
  what bubbles' textinput (the `+` overlay) always did, and WHAT, the one
  paragraph, takes `typedBlockFor` (breaks kept as `\n`); **`tailFit`** keeps a
  row's end in one pass (200,000 characters in ~20ms, ctrl+c in 0.2s);
  **ctrl+u** deletes before the caret (the whole field, with it at the end),
  **ctrl+w** the word before it and **ctrl+k** after it, named in the footer;
  and **`featureNameMax` (80)** is a title's ceiling on both forms — the `+`
  textinput stops there, the dx form refuses at submit, on TITLE and before
  WHAT, and says so under TITLE as it grows: the length, that the brief goes in
  WHAT, and ctrl+u. A refusal, not a cut, as with `MaxPromptBytes`. Nothing
  moves the brief to WHAT for the human. **The caret moves** in the one-line
  fields (`dxcaret.go`): arrows by grapheme, alt/ctrl+arrows and alt+b/alt+f by
  word, home/end, delete, every edit at the caret; held as the bytes after it,
  tagged with its field, so edits before it never move it and the zero value is
  the end. WHAT keeps its caret at the end, because its wrap is not a layout a
  position survives; **ctrl+g** on WHAT or DONE WHEN (`dxeditor.go`) opens the
  text in the human's editor as Claude Code does, reads it back on exit, and on
  an editor error (`:cq`) leaves the field and keeps the private file, named.
  Full record: `docs/adr/0030-a-field-is-the-shape-it-is-drawn.md`.
- **A question is a wait, and it is the one wait no hook reported.** A
  dispatcher sat on a Claude Code question menu — four options, asking before
  it wrote to another repo — while the table read `1 in flight · 0 want you ·
  1 running clean` and the row's SIGNAL said `fan-out · 1 live`. The human
  found it by attaching. Nothing in the status machine was wrong: a question
  asked through the `AskUserQuestion` tool fires **nothing**, because the turn
  has not ended (no `Stop`), the prompt is not idle (no
  `Notification:idle_prompt`) and it is not a permission prompt (no
  `Notification:permission_prompt`) — the three events that are the whole of
  how a wait is reported. Worse, the session's fan-out *was* reporting:
  measured on the record (`a45d6b48871d`, session `77ac6360`, status
  `working`, reason "permission approved, working"), of 80 events 75 were
  subagent ones, and after the last status-bearing event — a permission prompt
  approved at 14:10:01 — the log holds nothing but `SubagentStop` every ~32
  seconds for forty minutes. Liveness read as progress, which is the shape
  that made the row look freshly active while it was stopped dead on a human.
  So `init` installs a `PreToolUse` hook matched on `AskUserQuestion` (the
  matcher for a tool-use hook is the tool's name) and the status machine marks
  the record **blocked**. Blocked rather than needs-input, and for the reason
  blocked exists: a menu is not a sentence `r` can type an answer into — the
  keypress has to land in the pane, so the row must send the human in rather
  than offer a reply line, which is exactly what a blocked row already does.
  `PostToolUse` clears it, because answering the question *is* the tool
  returning — but **only its own agent's tool**. "Any tool completing" shipped
  first and failed on the same record the same evening: the question went up at
  21:10:26 while a background worker beside it ran 29 tools in five minutes,
  the first of which put the row back to working for the hour the question
  stood. So the record keeps the dialogs that are open and whose each is
  (`state.Menu`): measured on claude 2.1.296, every hook a subagent fires
  carries its `agent_id`, and `PermissionRequest` (installed by `init`) reports
  every dialog, questions included, with the tool and the agent it is for. A
  dialog closes on its own tool completing; on its agent completing a
  different one or ending, because denying a prompt fires no hook at all and
  that is how a refusal is seen; and on the session's own turn ending, for its
  own. Two can be open at once — a question with a subagent's prompt queued
  behind it — and the record stays blocked until both are answered, whatever
  the session does meanwhile. `Notification:permission_prompt` says neither
  whose nor what, and 2.1.296 sends one six seconds after every question, which
  re-worded each of them as a permission prompt; it now counts only where
  nothing else reported the dialog, and that dialog any tool closes, as every
  block was before `PermissionRequest`. Existing installs re-run `init` for it;
  without it a question is still exact, and a permission prompt is what it was.
  A question also **outranks "done means live"**, beside the permission
  prompt it already let through (`reopensDone`): `track` flips a record to done
  the moment its PR merges and a dispatcher told to merge and keep working
  routinely merges mid-run, so letting one menu back onto the table and not the
  other would have frozen a questioning dispatcher at done — invisible, which
  is this same defect in the one state where marking it blocked is not enough.
  **A menu is a menu, and the kinds exist only to be worded apart.** These
  waits are all `blocked`, so the status cannot tell them apart and the
  *reason* does. `state.ReasonQuestion` is a constant because hookcmd writes
  it and the cockpit matches it, and a drifting letter would not fail, it
  would file every question under "approve a permission". What the human can
  *do* about any of them is identical, because the answer is a keypress in the
  pane. `cqMenu` is the one predicate every site asks (first rank, no `r`,
  "mark shipped" only after asking, no quoting a mid-turn record's stale
  `Said`). Tone needs no say in it at all, since it is taken from the blocked
  state they share. Tests pin the kinds to one key set and one rank while
  requiring the words to differ, so the only way to split them by accident
  is to edit that predicate.
  **The third menu is the one before the session starts.** A dispatch sat on
  Claude Code's trust dialog while its row said "starting session" for good.
  No hook fires before a session has started, so a session stopped on a
  startup dialog (trust, login, onboarding) cannot report anything. The record
  is evidence enough: the supervisor stamped `SessionStartedAt` and no hook
  has given it a `SessionID` in the time a normal start takes.
  `dispatch.LaunchStalled` (20s) makes it blocked, kind `startup` ("answer its
  startup prompt"), and the cockpit reloads once just after the threshold so
  the row turns when it does. A launch that could not copy the repo's trust
  onto its worktree says so on the record (`state.ReasonUntrustedLaunch`), and
  the lead then names the trust prompt rather than guessing.
  **And the other half of it: an ask outranks background work.** Reported an
  hour later from a live dispatcher that ended its turn on a prose question —
  "One thing needs your confirmation … OK to keep that?" — and sat at an empty
  prompt while the table read `2 in flight · 0 want you · 2 running clean`.
  Its `Stop` carried background tasks (an adversarial review agent was still
  going) and that branch was taken on the task count alone, so the ask was
  never consulted: measured on the record (`d51bc11a5c5d`), status `working`,
  reason "waiting on 2 background tasks". **This one is the tool's own
  doing** — the auto contract this project composes at launch says in the same
  breath to wait on something slow with a background task rather than ending
  the turn, and to end the message on the one question that is the human's, so
  a session obeying both lands exactly in the state the status machine read as
  "not waiting on you". The rule that background work is no human wait is right
  on its own and wrong the moment the message asks something, so at `Stop` the
  ask wins (`ask.Of`, read off `Said` — the field and the function the
  cockpit's `cqAsk` uses, so a wait claimed here is always a question the row
  can quote) and the record is needs-input with **both** facts in its reason;
  `WaitingOnTasks` stays set, because it is true and the trailing idle prompt
  defers to it, it just no longer decides. `state.ReasonTurnComplete` is
  therefore a **lead** rather than a whole reason, matched as a prefix by
  `cqKind`, since a turn that ended on a question with an agent still running
  is still a finished turn. `StopFailure` needs none of this — it is already
  needs-input, so there is nothing for an ask to outrank, and the API error
  stays the better account of why the turn ended. Nor does `reopensDone`: a
  `Stop` is exactly what a shipped feature looks like, and `ask.Of` finds an
  ask in 401 of 949 measured turn endings — mostly closers like "let me know
  if…" — so admitting a Stop that asks would drag most of a day's finished work
  back onto the table, which is the louder failure. A done dispatcher that
  stops with an ask keeps its row anyway, under the `finished` divider, because
  nothing retires a held row but `x`. Existing installs re-run `init` to get
  the entry.
  **And a watch is not background work.** An artifact the session published
  or was asked to watch is listed in every later `Stop`'s `background_tasks`
  for the rest of the session — measured on claude 2.1.299 as `type:
  "monitor"` with no `command`, "live updates for artifact …" — and it never
  ends: it wakes the session only when somebody comments or republishes,
  which is a person's move like any prompt. Counted, it held the robustness
  dispatcher at "waiting on 1 background task" for good after it said it was
  done: a running row, so no "mark shipped", and a tracker that waits for the
  turn to end before marking anything done. `pendingTasks` leaves that one
  shape out. An entry it cannot read still counts, and so does the Monitor
  tool, which lists as a shell with its command.
  **And a compaction is not a new session.** Reported as "a session that's
  sitting there on a question, but it's not being registered as wants you":
  expo-sdk-58-ios27 ended its turn at 13:10 on "May I restart Colima on
  ci-runner-2 once its current job finishes?" and read `running · session
  started`. Claude Code runs the `SessionStart` hooks after every compaction
  with `source: "compact"`, and claude 2.1.333 compacts an idle
  conversation on its own before the prompt cache expires, about an hour into
  a wait, at the empty prompt ("Compacted while idle"). The status machine
  read that as a session starting: working, with `Said` and the wait wiped.
  Five dispatchers waiting on the human read "session started" that afternoon
  for this reason.
  The session id, the transcript, the turn and its background agents all
  carry on, so the only honest reading is none: hookcmd renames it
  `SessionStart:compact` (`state.EventCompact`, the event and its matcher, as
  `Notification:idle_prompt` is) before it is logged or applied. The record
  is left as it was, it binds no launching record by directory, and the
  velocity split bills the time after it to whatever held before it, so the
  hour does not count as working and the wait it cuts stays one hand-back.
  `startup`, `resume` and `clear` are still starts.
- **A stop says what it needs, and only the human's stops reach the human.**
  Reported as "70% of the time I seem to just be pushing them along". Measured
  over 949 follow-up prompts in the transcripts: 28% of turns ended offering a
  next step or asking, 18% asking to merge, 9% ending the turn to "check back
  once CI finishes", and after 24 API errors the human typed `continue` 20 times
  after a median 23 minutes. Four causes. The row did not say what it wanted:
  SIGNAL read "it finished a turn" everywhere and the lead was each block's
  *first line*, the headline, while the ask closes the message. So `Said` rides
  the record from the `Stop` hook's `last_assistant_message` (whole, tail-capped,
  cleared by the next prompt) and `ask.Of` quotes the question it closed on —
  one extractor, shared by the row and `status`. Answering meant attaching:
  `r` on a waiting row types one line into the session (never on a permission
  prompt, which is a menu; never where claude has exited), and `SendKeys` now
  targets the *pane* (`=name:`, `-l --`) — `-t =name` got "can't find pane" from
  tmux 3.7b, so the old reply never typed anything and said it had. An API
  error was invisible: `StopFailure` fires *instead of* `Stop` and was never
  installed, so the record said working over a dead prompt. It writes a
  `Failure` annotation now (Claude Code's category, verbatim), and the cockpit
  poll retries the transient ones with `continue` on 1m/5m/15m
  (`dispatch.RetryFailed`) — only into a live, non-parked session whose claude
  is provably at its prompt, claimed under the hook lock; the count resets only
  on `Stop`; a pending retry rides with the running rows and a retry two polls
  overdue is the human's again. And auto dispatches were told how to start, not
  how to wait or when to stop — and only the triage form told them anything. The
  mode's working contract (`dispatch.Contract`) is composed at `Launch` for every
  way in: wait on slow things with a background task or `Monitor` rather than
  ending the turn, take the next step the brief implies, stop only for a
  decision that is the human's and end on that one question. Claude Code's own
  long-running machinery keeps the session going; the cockpit only acts where
  nothing inside the session can. `status [--json]`/`reply`/`park`/`unpark` put
  the triage table on the command line so a steward session can run the fleet —
  the next step, and the owner of the LAND (merge-when-green) call this
  deliberately did not make. Full record:
  `docs/adr/0018-a-stop-says-what-it-needs.md`.
- **The steward pushes what the brief settles, and leaves the rest with a
  note.** Asked for as "its own claude code session … to monitor, observe, kick
  along, pause, and act as the lead". A push is judgement ("does the brief
  already answer this?") and the cockpit never guesses, so the steward is a
  Claude Code session of the dispatcher's own (`claude-dispatcher steward`,
  `: steward`), not a rule: tmux `disp_steward` (underscore — outside every
  slug's namespace), its brief the `CLAUDE.md` of a folder under the state dir,
  its settings allowing the fleet verbs and read-only gh/git and denying
  Edit/Write, the folder trusted by `TrustOwnDir` (the one place trust is
  written, only for our own folder). Not a dispatcher: no record, no
  `CLAUDE_DISPATCHER_ID`. It sleeps on `status --next` as a background task —
  Claude Code's own long-running machinery, not a timer — which exits when a
  wait is unhandled. Handled lives on the record: `WaitingSince` (stamped per
  Stop/StopFailure/permission prompt, cleared while working), a steward `note`
  written during it, or an `Answer` stamped by any reply (`r` or `reply`) at
  the send, under the lock — found by a live run, where the moment between a
  reply and its UserPromptSubmit hook woke the steward for the same wait. It
  replies (`steward: …`) only where the brief settles the stop, and notes
  everything leaving the branch (merge, deploy, messages, deletion, spend,
  access), anything outside the brief, and permission prompts. Rows read
  `steward · yours: …` or `answered · …`; the headline says `steward watching`.
  Verified against a real steward and scratch fleet. Full record:
  `docs/adr/0019-the-steward-pushes-what-the-brief-settles.md`.
- **The steward was a switch** (`t` flipped one machine-wide steward that
  `Ensure` kept running) — superseded by the next entry, and the full record
  of what it was is `docs/adr/0020-the-steward-is-a-switch.md`.
- **A steward is a conversation per product, and it keeps moving while you are
  away.** Asked for as "have this steward per project session be interactive",
  pointing at `coordinator-10.11`, a session the human started by hand in
  `player-app/main` and talked to all afternoon. The machine-wide steward's one
  real night (2026-10-15/16) was 141 wakes, 139 notes, **no replies**, 72 notes
  on one record re-asking "merge #743?" on every CI tick, and a fleet account
  every half hour in a session nobody opened — while the human talked to the
  coordinator it was deferring to. So: **one steward per product** (a product
  is what work crosses repos in; a repo's queue fits inside it), each a
  conversation with a record under `state/stewards/<product>/<id>/`, started
  with `--session-id` so `--resume` reopens it and `--name steward-<product>`
  so dispatchers can message it, at most one current per product. **Nothing
  starts one on its own**: a reboot leaves it *interrupted* and the human
  reopens it or starts fresh — `t` on triage opens the picker (enter jumps in,
  reopens or starts; x ends; a new one over a live one is refused until it is
  ended), `steward [list|new|open|end]` from a shell; the switch, its file and
  `Ensure` are gone. **Reopening an interrupted one is a setting, off by
  default** (asked on the PR, settled as one): `steward_reopen = "interrupted"`
  has the cockpit's poll `--resume` the same conversation, told it was reopened
  by the cockpit, on `ReopenBackoff` (1m/5m/15m from the last opening; the
  first step keeps a steward still starting from reading as dead) and then
  leaves it for the human, the picker saying "did not stay up"; a reopen that
  holds 15 minutes is forgotten. One the human ended never comes back: `end`
  writes the ending before the kill, and start/reopen/end and the poll hold one
  lock (`state.LockNamed`). `/exit` in its pane is claude exiting, not an
  ending; `x` is. The brief is per product: its repos and where each keeps
  its rules (they win), the human talks to it here or over Remote Control, it
  is quiet otherwise, and a working dispatcher is messaged by the `peer` name
  `status` gives it (Claude Code's session registry) while a stopped one gets
  `reply`; `status [--next] --product` narrows it to its own. It pushes toward
  the dispatcher's **goal** — DONE WHEN, read back off the prompt into the
  record's `Goal`. **The same question asked again keeps its note**
  (`NotedAsk`); a reply does not carry. **Rulings** are written down, dated and
  end (`ruling add|end|list`, 24h unless said), their flags before their text
  (one after it is refused, not read, since "do not --allow merge yet" read as
  a grant); a merge grant names its reach in the command the human confirms
  (`--pr 12,14` or `--pr any`), because prose binds nothing;
  `merge <repo> <pr> --head <sha>` refuses without a ruling allowing that pull
  request there, then a draft, a moved head, and anything short of every check
  passed in **one complete run** of each workflow — a run made green by
  re-running only its failed jobs is caught by its carried-over jobs starting
  before the attempt did — and is pinned to the checked head and logs
  `StewardMerged`. **Questions are saved, never waited on, and asked all at
  once on recap**: every question goes through `ask` (2–4 options for a
  choice, context for someone gone for hours); the steward keeps what does not
  depend on it moving and never asks through a menu unless the human wrote that
  turn, because a menu holds the session; one unanswered for
  `steward_away_after` (15m) is postponed — `status --next` wakes the steward
  then (`now_away`) and it stops holding work for it; the human typing
  `recap_keyword` (`recap`) gets every choice as menus and the rest in prose,
  and `answer` records each. Both settings are on the settings screen; the
  headline counts saved questions. The machine-wide steward an earlier build
  ran is retired by the cockpit's poll, which says so. **What holds the
  steward to its hands is a guard, not a sandbox**: permission rules match
  spellings, so the steward's settings also install its own PreToolUse hook
  (`steward guard`), which reads every command a tool would run — quotes and
  escapes dropped, cut at the shell's separators — and asks the human about
  `ruling add` by any path, refuses any naming of the rulings file or its own
  settings, and refuses gh's merges (any flags, REST, GraphQL) and `git push`
  (a hook's ask stops auto mode for the human even over an allow rule; both
  measured on 2.1.326). It holds a steward to its brief; one that builds a
  command at run time to get round it is the same user as the human and is not
  stopped, and `merge` would accept a hand-written rulings.json.
  Verified live against a real steward on a scratch store. Full record:
  `docs/adr/0029-a-steward-is-a-conversation-per-product.md`.
- **A finished dispatcher leaves the disk when asked, and takes only what it
  can prove is ours.** Reported as "we need a way to tidy up and completely
  remove worktrees and their node-modules". Only kill ever removed a worktree,
  so every dispatcher that ended any other way left its checkout and its
  installs behind: measured, ~130 folders and ~100 GB, 98 behind finished
  records, nearly all node_modules. `: tidy` (plan read in the background, then
  the confirm bar) and `claude-dispatcher tidy [--yes]` (a listing that touches
  no folder, then the act) run `dispatch.PlanTidy`/`Tidy`. Candidates are only
  the `WorktreePath`s records name, grouped by file identity (`Aura`/`aura` on a
  case-insensitive disk are one folder); the worktrees dir also holds a full
  clone and session-made worktrees, and those are never listed. A folder goes
  only when every record naming it is finished, unparked and sessionless (`done`
  is the tracker's word, not the session's; an unaskable supervisor is "maybe
  open"), after the ghost sweep. Clean: `git worktree remove` without --force,
  so git still guards and ignored files go with it; the branch stays and
  `Resume` rebuilds. Dirty: kept, minus the node_modules git ignores and tracks
  nothing in. A detached HEAD no ref contains is kept. Each item is re-planned
  at the moment of acting, and each act is a `Tidied` event. Full record:
  `docs/adr/0021-a-finished-dispatcher-leaves-the-disk-when-asked.md`.
- **A subscription is a config directory, and what it has left is the status
  line's to say.** "Allow multiple active subscriptions … select the
  subscription and see next to it the % capacity left in the 5hr/weekly
  limit." Claude Code keys a login — settings, transcripts, credentials, the
  macOS keychain entry — to `CLAUDE_CONFIG_DIR`, so an **account** is a name
  and a directory (`[accounts]`; `claude-dispatcher account add <name>` makes
  it, installs our hooks and status line there, and logs it in). The human's
  own login is `default` and sets no variable at all, because setting it to
  `~/.claude` keys a different keychain entry. Who a directory is comes from
  `claude auth status --json`; nothing reads a credential. What it has left
  comes from the one documented place Claude Code says so: the status line's
  `rate_limits.five_hour/seven_day` (`used_percentage`, `resets_at` epoch s —
  captured from 2.1.281). `claude-dispatcher statusline` is installed in every
  account, files the reading under the session's own config dir
  (`state/accounts/`), and runs the human's old status line on the same input
  (`--then`), so theirs still draws. ACCOUNT sits beside MODEL on both forms
  with the least window's % on each name and the selected one in full with
  its age; no reading says so rather than borrowing the usage lens's learned
  estimate, and past `resets_at` a window reads full. Read when a form opens,
  not on the poll. Each config dir reads only its own `settings.json`, so a
  launch on an account with no login, no hooks or no first-run setup is
  refused by name at the launch, on its failed row (ADR 0009) — each would
  start and sit there.
  The record carries `Account` and `ConfigDir`; Resume reopens under the
  **dir**, because the transcript is there. Trust is inherited into the
  account's own `.claude.json`. Full record:
  `docs/adr/0022-a-subscription-is-a-config-directory.md`.
  - **The table says which subscription each row spends** — an ACCOUNT
    column, `default` named too, shown only when more than one account is
    configured (one would put the same word on every row) and only where the
    feature cell can spare it; the detail line's `on <name>` stays for the
    rest.
  - **The usage lens shows those figures, and a reading only goes forward.**
    The lens drew its bars from the transcript learner, while the forms already
    had Claude Code's own numbers. Measured on one Max login, the lens said 77%
    and 88% when claude.ai said 45% and 33%. The learner's denominator is the
    largest window it has ever seen, and while it is "learning" that is not a
    limit. Its header also named a reset day that was only ever today's weekday.
    The bars are now the recorded reading for each account, with the window's
    real reset and a pace (used share against elapsed share, unset for the
    window's first tenth). The learner is the fallback only where no session
    has reported, marked `≈` and given no reset day, since a trailing window
    has none.
    The reading itself flipped too. Every session draws its status line from
    its own last response, so an idle one reports an older figure. One 5-hour
    window logged 21%, 44%, 45% and 46% within five minutes, the file holding
    whichever session redrew last. Within one `resets_at` usage only climbs, so
    `mergeWindow` keeps the higher figure. A later `resets_at` starts the next
    window. An earlier one is a stale session and changes nothing, not even
    the reading's age.
  - **A conversation can change subscription.** Running out stranded a
    dispatcher on its account for the rest of the window, because `--resume`
    under another config dir answers "No conversation found" (measured on
    2.1.281). Copied into that dir's `projects/<folder>/` — beside its
    subagent folder and `file-history/<id>` — the same session id resumes
    there. So `a` on a row whose turn is over (and `swap <id> <account>`)
    copies, never moves, ends the old claude, re-points the record and
    resumes, opening with `continue` only if an API error ended the last turn.
    Mid-turn, on a menu, adopted, same account, or an account that would stall
    are refused by name. Full record:
    `docs/adr/0027-a-conversation-can-change-subscription.md`.
- **A dispatcher can hand its work on to another repo of its product.** Asked
  for as "spawn a new separate dispatch session from within an existing one":
  what a dispatcher builds is often something a repo beside it has to consume,
  and only the dispatcher knows that. `claude-dispatcher handoff --repo <repo>
  --title <words> <brief>`, run inside its session, finds it by
  `CLAUDE_DISPATCHER_ID`, or by `CLAUDE_CODE_SESSION_ID` for an adopted one,
  and launches an ordinary dispatch in the other repo. The new dispatch runs
  on the same account, mode and model, and its prompt says where the work it
  builds on lives. The session's variables are scrubbed first, because a pane
  inherits its client (ADR 0014). **Only another repo of the same product**,
  as config has it now; anything else is refused, naming the repos that would
  do. **Both ends are linked** (`HandedOffFrom`/`HandedOffTo`, lineage and
  never a status). **The run that handed off ends `exited`, not `done`.** That
  is the "correct signal" the request asked for: done means live, and a
  handoff does not make the sender's work live. The tracker still follows an
  exited record's branch to done when its own pull request merges and
  deploys. One already live keeps done. The ending is held, not dismissed
  (nobody watched it, ADR 0012), with SIGNAL "handed off". **Its session's
  wind-down cannot reopen it**: the turn the handoff ran in ends and claude
  idles, so hookcmd holds a record in the handoff's ending (`HandedOff`, read
  off `ReasonHandedOff`) as it holds a done one, and only a prompt or a dialog
  reopens it. A launch that failed ends nothing. **A dispatch is told it can do
  this.** A launch in a repo with siblings (`repos.Repo.Siblings`) gets one
  sentence before the contract, naming the product, the repos beside it and
  the command at the binary's durable path (`internal/binpath`, which `init`
  shares). The cockpit shows both ends: SIGNAL, a detail line saying where the
  work came from or went, its own count in history, and no "rejected" in the
  products lens. Full record:
  `docs/adr/0034-a-dispatcher-can-hand-its-work-on.md`.
- Features are named at dispatch time (hybrid model): the name is the key;
  branch `<branch_prefix><slug>` (`feature/` unless config or the form says
  otherwise), commits, and PRs enrich it automatically. Every
  dispatch that changes code works on a feature branch, even in repos that
  ship from main (PR from branch onto main). The one that cuts none is a
  conversation, which changes nothing (ADR 0033).
- "Done means live": a feature stays open until deployed, unless explicitly
  stated otherwise. Deploys are always GitHub Actions; `internal/track`
  flips features to done when the deploy workflow succeeds after PR merge
  (merge counts as live for repos with no deploy workflow). Auto-done only
  advances while a cockpit is open (the tracker runs from the cockpit's poll
  loop). **`y` is the manual override, and an override does not wait on the
  session.** It was offered only where the turn had ended, which made it
  unreachable exactly when it was needed: the robustness dispatcher sat at
  "working" after saying it was done (an artifact watch, above), so `y` did
  nothing, and the tracker, which waits for the turn to end, could not finish
  it either. Every live row with commits offers it now (running, on a menu,
  parked, waiting on you) — commits stay the condition, because shipping
  nothing is a claim about the work, not the session. Where the session has
  not ended its turn (working, blocked, launching) it asks first on the
  confirm bar, since the session carries on after its row has gone; `y` or
  `enter` there marks it, `n` or `esc` leaves it.
- **The dispatch form's MODE is Claude Code's permission mode, not a
  sentence about one.** A dispatch is launched with `--permission-mode` —
  `auto` (takes its own edits and safe commands), `manual` (asks before each
  step) or `plan` — recorded on the dispatch, and passed again on `Resume`,
  so a reopened dispatcher comes back the way it went out. Auto is the
  default: a dispatcher is by definition work sent somewhere else to happen,
  with nobody sitting on its permission prompt. The form's closing prompt
  sentence stays, because the flag says what claude may do without asking and
  the sentence says how far to take the work — "may edit without asking" is
  not "commit, push and open the PR". This shipped as a two-position AUTO
  switch with nothing behind it: whatever it said, the session opened in
  whatever the human's own Claude Code defaults to and stopped on its first
  permission prompt unattended. A claude too old to know a mode's current
  spelling is given the older one (`acceptEdits`/`default`) and one with no
  such flag gets none, because a rejected flag is not a degraded session —
  it is a launch that never happens.
- **The dispatch form's MODEL is a flag read from claude's own help; FAN OUT
  is a sentence in the prompt.** Both forms offer them beside MODE. MODEL is
  `--model`, and its offer is "default" (no flag at all — the human's own
  Claude Code decides) plus exactly the aliases the installed claude's help
  names, parsed the way the mode's choices are: an alias we cannot vouch for
  is never offered and never passed, because a rejected value is a launch that
  dies or a session erroring unattended. Resume passes `--model` again;
  "default" is recorded as the word, distinct from the "" of records that
  never chose. FAN OUT has no flag to pass — Claude Code's multi-agent opt-in
  is the keyword "ultracode" in the prompt — so on, the launch appends one
  closing sentence carrying it (skipped if the human already typed the
  keyword), records the composed prompt, and sets `FanOut` on the record so
  screens need not grep for it. Not re-applied on resume: the transcript
  already carries it, and a resume prompt is the human's own message. The
  ask-nothing paths (backlog enter/ctrl+d, product-panel re-dispatch) launch
  on the defaults. Full record:
  `docs/adr/0002-model-is-a-flag-fan-out-is-a-sentence.md`.
- Commit attribution is by provenance (dispatch records its branch SHAs),
  NEVER by Co-Authored-By trailers — the user strips those from commits.
- User is on a Claude subscription (not API billing): portfolio roll-up
  speaks in tokens/effort, never dollars.

## Architecture map
- `main.go` — subcommand dispatch: cockpit (default), `init`, `hook`, and the
  fleet verbs `status`/`reply`/`park`/`unpark`/`note`/`tidy`/`swap`/`resume`/`ruling`/
  `merge`/`ask`/`questions`/`answer`, the two a branchless conversation turns
  into work with, `worktree`/`dispatch`, and a dispatcher's own `handoff`
  (`internal/fleetcmd`) and `steward [list|new|open|end]` (`internal/steward`),
  `account` (`internal/accountcmd`)
  and `statusline` (the usage recorder every account runs).
- `internal/state` — dispatch records, the event log (lifecycle hooks plus the
  dispatch audit), `prompts/<id>.txt`, the prompt each dispatch is launched
  with, `output/<id>.txt`, what a session start that failed printed,
  `branchless/<slug>-<id>/`, a branchless dispatch's folder, and `locks/`, one
  per record ever resumed (`TryLock`, ADR 0035), under
  `~/.local/state/claude-dispatcher/` (override: `CLAUDE_DISPATCHER_STATE`).
  `gcroots/` there is where dev shells are kept unless config's `gc_roots`
  names another folder.
- `internal/keymap` — every action the cockpit has (id, scope, default key,
  help line), `[keys]` overrides, and the collision rules. `?` is built from it.
- `internal/fuzzy` — `/` search, wrapping fzf's own matcher in process; returns
  match positions so a hit is highlighted where it sits.
- `internal/repos` — repository discovery: the scan of the configured roots,
  and the read of git's own metadata that turns the checkouts it finds into
  repositories (common dir, name from origin, canonical checkout, the worktree
  registry). No git process — every answer comes from files, because a
  discovery runs on every load. `Held` is that read for one folder, for a
  caller with a path and no portfolio. `env.go` is the other half of what a repo
  is for a dispatch: the tmux server its sessions live on and the command
  they are launched under, both resolved rather than typed.
- `internal/gcroot` — a dispatch's dev shell kept as a nix GC root: the
  `--profile` a `nix develop` env is given, one folder per checkout (its path
  with `/` as `%`), its old generations dropped, and the roots of checkouts
  that have gone swept — never anything outside that layout (ADR 0042).
- `internal/appearance` — whether the OS is set light or dark, asked (never
  subscribed to) through the platform's own command. The cockpit's
  `theme.go` polls it and pairs it with the terminal's 2031 reports.
- `internal/account` — the Claude subscriptions a dispatch can run under (config
  directories), who each is (`claude auth status`), what each has left (the
  status line's `rate_limits`, recorded under `state/accounts/`), and what
  would stop a launch on one (ADR 0022).
- `internal/hookcmd` — receives lifecycle hook events, drives the status
  state machine (launching/working/needs-input/blocked/done/exited), and keeps
  the record's `Said` (the last message, whole) and `Failure` (StopFailure).
- `internal/ask` — the question a stopped session closed on, quoted; shared by
  the triage row and `status`.
- `internal/cause` — the line of a failed command's output that says why, and
  the error type that carries that line with the whole output behind it
  (ADR 0031).
- `internal/fleetcmd` — the triage table's reading and hand-acts on the command
  line, for a session stewarding the fleet: `status [--json|--next] [--product]`,
  `reply`, `note`, `park`, `unpark`; a steward's own `ruling` and `merge`
  (`rulings.go`) and `ask`, `questions`, `answer` (`questions.go`); and
  `handoff`, a dispatcher's own, run from inside its session (ADR 0034).
  `resume.go` is `resume`: several finished dispatchers reopened at once
  (ADR 0036).
- `internal/steward` — the product stewards (ADR 0029): each one's record,
  folder, brief (`brief.go`) and settings, start/reopen/end (`steward.go`),
  the CLI (`cmd.go`), and the product's rulings (`rulings.go`) and questions
  saved for the human (`questions.go`).
- `internal/dispatch` — branch + tmux + record creation, and `Resume`: a
  finished dispatcher's session reopened with `claude --resume <session id>`
  in its own worktree (rebuilt if it was reclaimed). A session ending never
  loses a dispatcher — triage's `h` and the product panel's `H` tab list every
  finished one and resume it. `contract.go` is the working contract every
  launch closes with; `retry.go` is the `continue` a transient API error gets. `color.go` types a
  project's `/color` into its sessions (ADR 0028).
  `tidy.go` is how a finished dispatcher's worktree leaves the disk (ADR 0021).
  `root.go` is where a feature branch starts: the remote's own default, the
  human's named `Root`, and the branch list the forms offer — and the reason
  none of it trusts `origin/HEAD`. `adopt.go` wraps a record around a session
  the human started (ADR 0026) and `brief.go` is the convention it is then
  sent; `swap.go` moves a conversation to another
  account (ADR 0027); `stall.go` is when a silent launch counts as stopped on a startup
  prompt; `trust.go` copies a repo's trust onto its worktree; `conversation.go`
  is where on its server a record's conversation is running, which Resume
  asks before it starts a claude (ADR 0035). `goal.go`
  is DONE WHEN as the prompt says it and the record reads it back; `peer.go` is
  the name each live Claude session goes by, from Claude Code's registry.
  `branching.go` is BRANCH, and `branchless.go` the dispatch that cuts
  none: a conversation across a product, in a folder of its own (ADR 0033);
  `work.go` is how it takes a branch and `send.go` how it sends dispatchers out.
  `handoff.go` is a dispatcher handing its work on to another repo of its
  product, and the sentence a launch is told it can with (ADR 0034).
  `resumemany.go` resumes several finished dispatchers at once, a lane per
  session server and repository (ADR 0036).
- `internal/binpath` — the durable path to name this binary by in anything
  that outlives the process: the hooks `init` bakes, and the command a
  dispatch's prompt names.
- `internal/supervisor` — the session backend behind one interface: tmux on
  Unix, a console window per session on Windows. A session is addressed by
  `Session` (socket + name), never by name alone.
- `internal/tmux` — the tmux CLI, per `-L` server: sessions, panes, send-keys,
  and what a pane is running (ADRs 0008, 0014, 0025).
- `internal/config` — `config.toml`: load, and `Save`, which writes the file
  whole with its explanatory comments, so a table the cockpit edits keeps them.
- `internal/gh` — the GitHub CLI for PR, check and deploy signals, every call
  best-effort and memoised; settled answers persist across launches
  (`gh-settled.json`).
- `internal/track` — "done means live": links dispatches to PRs and flips them
  done when the deploy workflow succeeds.
- `internal/initcmd` — `claude-dispatcher init`: config, state dirs, and (with
  consent) the hooks and status line in every account's `settings.json`.
- `internal/linear`, `internal/azure` — backlog sources, best-effort.
- `internal/transcript` — a best-effort activity preview from a session's
  transcript; never status truth.
- `internal/usage` — this machine's transcript tokens and a limit learned from
  429s: the usage lens's fallback where no session has reported Claude Code's
  own figures (internal/account).
- `internal/accountcmd` — `claude-dispatcher account`: list, add and log in a
  subscription.
- `internal/cockpit` — Bubble Tea cockpit; responsive tiling breakpoints at 110
  and 170 columns (more panes on wide screens, never one ballooned view).
  `collect_sessions.go` is the one collector that reads the machine rather than
  the records: the sessions on it that no dispatch claims, and `adopt.go` is
  the key that adopts one. `swap.go` is `a`, the account picker (ADR 0027).
  `resumemany.go` is `space` and `R` on triage: marking finished rows and
  resuming them all at once, nothing attached (ADR 0036).
  `search.go` is `/`, and `find.go` is `/` on triage and on the panel's
  history tab, the session finder drawn over the lens (ADR 0041);
  `editconfig.go` opens
  `config.toml` in the human's editor (`e` in settings, `:config`), and
  `dxeditor.go` the dispatch form's WHAT or DONE WHEN (ctrl+g); `dxcaret.go`
  is the caret in the form's one-line fields (ADR 0030).
  `boot.go`/`boot_view.go` are the opening screen: a console-boot sequence over
  the first `loadSnapshot`, which reports each stage as it runs. Every line is
  a real stage and every figure is what it found — the list is a description of
  that function, not decoration over it, so a stage added there gets a step here
  (a test asserts the two sets match). Any key skips it; the load continues.
  Panels get a height as well as a width: the product panel's history tab is as
  long as the product's past, and it is the lines *under* the list — the session
  id and the key that reopens it — that a fixed-height column drops first, so it
  windows around the cursor and counts what it hides rather than stopping mute.
  `prodDay` normalises to **local** before truncating: forge timestamps are UTC
  and the clock's are local, and a day compared across the two is never equal.
  `decsearch.go` is `/` on the decisions lens: every repo's decisions, cut up
  for matching once per load. `textsearch.go` is the matcher it and the
  backlog share (id, head, prose within a word); `blsearch.go` is `/` on the
  backlog, and `backlog_order.go` is what the backlog's table holds — its
  product groups, its order and its filters.
- `internal/effort` — the hand-coding equivalent: how long a senior developer
  would have taken to write a diff by hand. The ONLY figure in the product
  that is a model rather than a measurement, so every screen showing it says
  so — an `≈` on the figure, and the rate (`effort.LinesPerHour`, one named
  constant) printed beside the velocity total. Read once per load off the
  provenance diff collectFloor already ran, published on `snapshot.effortBy`
  keyed by feature, and shared by triage, history and velocity so no two
  screens can quote different hours for one branch. A feature missing from that
  map is one whose diff could not be read, which is NOT the same as one that
  wrote nothing: totals skip it and velocity says how many of its live features
  it could price. History rows take the figure from that map and never run a
  diff of their own — `fleetEndedRow` stays the cheapest row there is, so a
  machine with hundreds of finished dispatchers still polls in constant work.
- `internal/version` — the build's version (stamped by goreleaser via
  `-X claude-dispatcher/internal/version.Version`), the cached, best-effort
  check for a newer release, and `Detect()`: which package manager installed
  this binary, read from its own resolved path, and the one command that
  upgrades it. `U` in the cockpit runs that command and re-execs. A
  declaratively-installed Nix build is never upgraded imperatively — only an
  entry in the imperative profile's `manifest.json` proves it may be.
  - **A cached answer belongs to the build that recorded it.** `U` upgrades in
    place and re-execs, so the build that comes back would otherwise read a
    cache naming the release it was upgraded *from* — "latest v3.1.3" read by
    v3.2.3 compares as "you are current" and hides everything published since,
    for the rest of the TTL. The cache carries the `Build` that wrote it and a
    different one re-asks; that is also why a failed check only carries forward
    an answer this build recorded.
  - **`U` with nothing on offer checks rather than reciting the cache**
    (`version.Recheck`). The ambient answer is hours old by design, and a human
    presses `U` precisely when they think it is behind. Finding a release
    upgrades to it — they pressed it to upgrade, not to be told.

## Build
`make build` / `make vet` / `make install` (binary to ~/.local/bin — the init
hook embeds the absolute binary path, so reinstall to the same path).
