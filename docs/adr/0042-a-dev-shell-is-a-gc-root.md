# 42. A dev shell is a GC root, kept per checkout

Date: 2026-12-04

## Status

Accepted. Extends 0014.

## Context

ADR 0014 starts a flake repo's sessions with their tmux client under
`nix develop`:

```
nix develop --no-write-lock-file --command  tmux -L player-app  new-session -d …
```

or `nix develop <checkout> --no-write-lock-file --command …` where the
worktree has no flake of its own, and the same prefix again on every attach.
That `nix develop` is a short-lived process. It builds or fetches the dev
shell, runs the tmux client, and exits when tmux returns, which for
`new-session -d` is at once.

Run without `--profile`, `nix develop` registers no GC root. The shell's store
paths then survive a garbage collection only because the collector scans
running processes for references to the store, and the panes the shell
started still hold some. So whether a repo's dev shell survived a collection
depended on whether one of its sessions happened to be open at that moment.

Measured on the NixOS machine this was reported from, 2026-12-04: 78 GB of its
140 GiB store was held that way and no other. Every `nix-collect-garbage`
deleted the dev shells of the repos that had no session open, and the next
dispatch into one downloaded its shell again, more than 20 GB for player-app's
Android SDK alone. A cold `nix develop` is minutes (ADR 0014), so this was also
minutes of "starting session" on every first dispatch after a collection.

The machine's owner had already solved this for their own sessions. The
helper they open projects with (`ndt`, the wrapper in ADR 0015) runs
`nix develop --profile` with one profile per worktree, in a folder named after
the worktree's path with every `/` as `%`, and drops roots whose worktree has
gone. Dispatches were the shells nothing kept.

## Decision

**A `nix develop` env keeps the shell it builds, as a profile of the checkout
the session stands in.**

```
nix develop --profile <roots>/%home%you%src%app%login/profile --no-write-lock-file --command  tmux …
```

`nix develop --profile` records the shell it ran as a generation of that
profile (`profile-N-link`, with `profile` pointing at the current one) and
registers the generation as an indirect GC root. It is the flag nix develop
offers for exactly this, it costs no second evaluation, and it roots the
environment that actually ran rather than an attribute we guessed at.

- **Keyed by the checkout the session stands in.** That is the worktree,
  whichever flake its shell is read from: a branch may change its own
  toolchain (ADR 0014's reason the worktree's flake wins), so two worktrees of
  one repo can hold different shells. It is also what the root is kept *for*,
  and what the sweep reads back. Identical shells are one set of store paths,
  so a root per checkout costs a few symlinks, not disk.
- **Named the way the human's own helper names them**: the checkout's absolute
  path with every `/` as `%`, under a roots directory. That is config's
  `gc_roots`, default `gcroots/` in the state directory beside `worktrees/`.
  Pointed at the helper's folder, a checkout opened both ways is one root
  rather than two. It must be absolute (or start with `~`), because nix reads a
  relative profile from where the client stands, which is the worktree, and
  the root would land in the feature's diff.
- **Only where it can be read back.** A checkout whose path holds a `%` is not
  rooted: its name would decode to another path, be found missing, and be
  swept while the checkout was alive. Nor is one whose profile path holds
  whitespace, since the prefix is split on whitespace (`tmux.cmdIn`) and
  cannot carry it.
- **Injected into `nix develop` and nothing else** (`gcroot.Keep`, called by
  `repos.EnvIn`). A `[session_env]` that is not nix develop is passed as
  written. So is one that already names `--profile`, because it has said
  where it keeps its shell. Only nix develop's own arguments are read:
  anything after `--command` belongs to the command.
- **On the record.** The profile is part of `EnvCommand`, so resume and attach
  run the same one, and it is stable because the worktree path is: a resume
  puts a reclaimed worktree back where it was. `EnvIn` sets the profile aside
  when it checks for the bare default, so a record launched with one, resumed
  into a worktree that has lost its flake, still gets the checkout's flake
  named, with the same profile. A record from before this names no profile and
  is given one on its next resume, wherever config keeps them now. A record
  that names one keeps it even if config has since moved, because the record
  is the account of where its root is.

**The profile is tended on each side of the client** (`gcroot.Tend`, in
`tmux.NewSession` and `tmux.AttachCmd`). Before, because nix writes a
profile's generations beside it and does not make the folder. After
new-session, because nix develop adds a generation whenever the shell changed
and the one it replaced stays rooted until somebody drops it. Every generation
older than the current one is dropped. One newer than the current is kept: nix
writes the link before it switches the profile onto it, so a newer link may
belong to another client part way through. A profile that cannot be read
prunes nothing. And a profile whose folder cannot be made or written to (a
`gc_roots` somewhere read-only, or a checkout whose path is longer than a
folder can be called) is left out of that run: `nix develop --profile` that
cannot write its profile exits before it runs anything, and a root is not
worth the session it was kept for.

**Roots do not outlive their checkouts.** Where this tool removes a worktree
(`x`, through `CleanupWorktree`, and a tidy), it forgets the root that the
record's env names, once the worktree is gone. A kept worktree keeps its root.
A tidy is asked for to free the disk, and the next thing after one is usually
a collection, so the shell has to be the collector's at once. Every launch also
sweeps the roots directory for folders whose checkout no longer exists, which
covers worktrees removed by hand, by the human's own tooling, or before roots
were kept. Where `gc_roots` names another directory, the launch sweeps the
state directory's own as well: records keep the profile they were launched
with, so the roots kept before `gc_roots` changed stay where they are, and a
sweep of only the directory configured now would never reach them again.

**Nothing outside the layout is removed.** A folder is swept only when its
name is one the encoding could have written, its decoded path does not exist
(an error other than "does not exist", such as a permission, keeps it), and it
holds nothing but `profile` and `profile-N-link` symlinks. A checkout on a
disk that is not mounted reads as missing, because the folder it is mounted on
is there and empty, so its root goes, as `git worktree prune` would take its
worktree. The next session there builds the shell again. A file, a folder, or any other name in it means it is not only ours.
That is what makes a directory shared with the human's helper safe to sweep
from both sides.

## Alternatives considered

- **`nix build …devShells.<system>.default --out-link`, or `nix-store
  --add-root`.** Either is a second evaluation on every launch, and needs the
  flake's attribute spelled out where nix develop finds it itself. Neither
  roots the shell nix develop actually ran.
- **One root per repo, keyed by its flake.** It would keep the shell of the
  checkout the repo's row reads, not of the worktree the session runs in.
  Those differ whenever a branch changes its toolchain. It also would not line
  up with a helper that keeps roots per worktree.
- **`keep-outputs`/`keep-derivations` in nix.conf.** A machine-wide change to
  the human's nix, which this tool does not own, and it keeps build inputs
  rather than the environment.

## Consequences

- A dispatch's dev shell now survives collections for as long as its worktree
  exists, finished dispatchers' included. `x` and `: tidy` are therefore also
  how a shell is freed, and a tidy followed by a collection gives the disk
  back.
- Records launched before this are rooted on their next resume. Until then, a
  collection can still take their shells.
- Sessions the human started and attaches to from the product panel (ADR 0015)
  are attached under the repo's env as before, with no profile. Their shells
  belong to whatever started them, and the human's own helper roots its own.
- Changing `gc_roots` leaves earlier roots where they were, and the records
  that name them go on keeping their shells there. `x` and a tidy still
  forget them, and the launch sweeps the state directory's folder beside the
  configured one, so moving off the default strands nothing. A move from one
  folder of the human's own to another leaves the first to whatever keeps it.
- Windows has no nix to run, and a path that is not slash-separated is never
  encoded, so nothing there changes.
