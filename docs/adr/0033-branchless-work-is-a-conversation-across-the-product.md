# Branchless work is a conversation across the product

## Status

Accepted (2026-11-06)

## Context

Asked for as:

> there needs to be a way to dispatch a session without creating a dedicated
> branch for it

and, while it was being built:

> branchless work should be project wide. so if i wanted to chat about the
> entire project or a specific repo in it, the agent would be able to navigate
> the conversation easily

and, once a read-only version was up for review:

> a conversation might end up going into a worktree/branch or creating one.
> the point of the feature is to allow us to start a conversation about the
> project but then evolve into either a [dispatcher on a branch] or an
> orchestrator.

Every dispatch cut `<prefix><slug>` in a worktree of its own, because every
dispatch was assumed to end in a pull request, and the auto contract said so:
"Commit as you go, open the PR". Plenty of work does not end in one. Read off
the reporting store, three dispatches in a row went out asking for an answer:

- `review-163`: "quickly review it first and only provide the succinct report"
- `byga-integration-sitrep`: "what's the status of byga integration? what are
  the tests we have run and is there anything missing"
- `find-mannequin`: "… it got lost during the player-app's migration to this
  design system repo. find it"

Each got a branch named after it and a contract asking for a pull request the
brief did not want. Branches cost something in repos that already carry
170-odd each. The only other way to get a session with no branch of its own
was to start one by hand in a shared checkout and adopt it (ADR 0026). Every
adopted record on that store sits in a `main` or `dev` checkout.

The first build answered the first sentence alone: a worktree of the repo,
checked out detached at the root, with no ref created. The second sentence
changed the unit: a conversation is about a product as often as a repo, and
one that starts on a repo has to be able to follow the talk to another. A
detached checkout of one repo cannot do that. A detached checkout of every
repo in the product would be a worktree per repo per question, made to read
files the human already has on disk.

## Decision

**A dispatch can cut no branch, and then it is a conversation across its
product.** BRANCH on both dispatch forms is `own branch` (the default,
unchanged) or `no branch`. With none:

- **Nothing is cut.** No branch and no worktree, in any repo. The session
  reads each repo's canonical checkout, the one its products-lens row reads,
  given to claude with `--add-dir`.
- **The scope is the product.** No branch on a repo starts the conversation
  there and gives it every repo in that repo's product (`dispatch.ScopeOf`,
  the focus first). The product as a whole is its own row on WHERE, after its
  repos, and is branchless by construction. A product of one repo has no such
  row, and a repo in no product is a scope of one.
- **It runs in a folder of its own,** `branchless/<slug>-<id>` under the
  state dir. That folder's `CLAUDE.md` is the brief: every repo, its checkout, what
  its work merges into, and where the conversation starts. It is a brief and
  not a first message because claude reloads CLAUDE.md itself and keeps it
  through compaction, and a conversation that moves between repos is exactly
  the one that needs to look this up an hour in. The transcript is keyed by
  the folder, so Resume finds this conversation and not whichever one last
  ran in a shared checkout. The folder is trusted the way the steward's is
  (`TrustOwnDirFor`, in the account it runs under). The folder is the
  record's own, not the slug's. A slug keeps five words, and two
  conversations named as questions ("what is the status of …") share one: keyed
  by the slug, the second rewrote a finished first one's brief. The launch keeps
  a copy of the brief beside its prompt, and Resume puts it back if the folder
  has gone.
- **It starts as a conversation and can turn into work.** The contract says
  where it is: in the human's own checkouts, which it reads and never changes.
  When the talk turns into work, it goes onto a branch of its own or is sent
  out, and its CLAUDE.md names the two verbs, with the command that reaches
  this build:
  - **A dispatcher on a branch:** `claude-dispatcher worktree --repo <repo>
    <name>` (`dispatch.TakeBranch`). Given an existing branch, it goes into
    that branch's worktree, or cuts one for it. Given anything else, it cuts
    the repo's prefix and the name's slug from the root, where the repo's
    layout puts a dispatch's worktree. The record becomes branch work: branch,
    repo and base set, so the PR, provenance and done-means-live all come back,
    while its folder stays where the transcript is keyed. One branch per
    conversation, never the canonical checkout's own, taken only while the
    conversation is still going, and read from the store under the hook lock
    so two calls cannot both take one.
  - **An orchestrator:** `claude-dispatcher dispatch --repo <repo> --title …`.
    Each one it sends is an ordinary dispatcher in a repo of the same product,
    on the conversation's subscription, recorded as sent by it
    (`DispatchedBy`), steered with `status` and `reply`. At most `MaxSentOut`
    (8) of them are out at once.

  Both run from the conversation's own shell and find its record by the
  `CLAUDE_DISPATCHER_ID` its launch line set. A session cannot move its own
  launch directory, and claude's `EnterWorktree` only enters worktrees of the
  repository it was launched in, which a conversation's folder is not. Auto's
  "commit as you go, open the PR" leaves the opening contract, since there is
  no branch to commit to yet; the brief says it for when there is. The
  isolation decision stands: work happens in a worktree, never in the shared
  checkout.
- **What it will not take** (from Alex's review of the first version, each
  reproduced before it was fixed):
  - **A checkout a live dispatcher works in, or a branch one has.** The name
    alone did not say: a conversation that took "pricing fix" reused a live
    dispatcher's worktree on `feature/pricing-fix`, called it cut, and kill
    on the conversation then removed it. `liveIn` asks liveDispatch's three
    facts of every record holding that branch of the repo or working in that
    checkout (a conversation's `Checkout`, a dispatch's `WorktreePath`), and
    Launch and Resume ask it too, since a conversation's slug is not the
    work's. `CheckoutCut` is set only where the call ran `git worktree add`.
    Resume narrows it (`liveBeside`) to a checkout either record may remove.
    Two sessions on one branch are two sessions, and the harm here is a kill
    taking a checkout away from under the other. Shipped as liveIn's whole
    rule, it told the second of two orchestrators adopted in player-app's
    main checkout, which had run side by side for days, "kill it first" when
    it came back after a reboot. A checkout neither may remove is the
    human's to share.
  - **The branch its repo's work merges into**: the repo's root branch, the
    default origin names, the one `origin/HEAD` caches, `main` and `master`,
    whichever checkout it is on. Taken, it was committed to directly, and the
    tracker, which prefers a merged pull request for a branch, handed it the
    last merge and called it live. The tracker also leaves alone any merge
    older than the conversation, for the colleague's branch it may go into.
  - **A branch origin retired.** A fetch never deletes a remote-tracking ref,
    so one known only that way is checked with `ls-remote` first (ADR 0010).
- **It borrows from its focus.** One that starts on a repo takes that repo's
  tmux server, shell and toolchain (`repos.EnvIn` names the checkout's flake,
  since the folder has none). One about the whole product runs in the plain
  environment, on a server named for the product. It is not left unnamed:
  with no `-L`, tmux answers on whichever server `$TMUX` points at, and run
  end to end the conversation landed on the cockpit's own server.

`--add-dir` goes **after** the prompt. It is variadic (`--add-dir
<directories...>`), and measured on claude 2.1.317, `claude -p --add-dir <dir>
"say hi"` fails with "Input must be provided…": the prompt was read as a
directory. With the prompt first, both directories given were readable, one
with a space in its path, and a directory not given was denied.

**Every directory the session is given carries its repo's trust.** Reported
as "every time i start a branchless session from the dispatcher i am asked
whether i should add the root of the project to the trusted folders", and
then that the session "moves to main" the moment it starts. claude asks
"Adding a new directory … Is this a directory you created or one you trust?"
about every directory given with `--add-dir` that it has no trust recorded
for, and the answer "holds for this session", so it asked at every launch,
before the conversation's first word. On a project layout the directory given
is the project folder (`player-app/`), because it holds the canonical checkout
and is where the worktrees are cut, and working in the repo never trusts it:
Claude Code files a repository's trust under the repository's root, measured on
2.1.333 as `<project>/.bare` for the bare layout, and under the checkouts the
human started it in. The folder is neither. The session then went straight to
`player-app/main` to read, which is the checkout it had been trusted in all
along.

So the launch copies each directory's repo trust onto it, the way a dispatch's
worktree has always inherited its repo's (`trustFrom`, `inheritTrust`). It
does this for the repo's checkout, for the project folder, and for this tool's
own `worktrees/<repo>`. The trust is read from the checkout or from Claude
Code's own key for the repo (`repoTrustKeys`), in the account's file and then
the human's own. It is still inherited, never invented. The folder a clone's
sibling worktrees sit in is wherever the human keeps their repositories, so the
repo's trust says nothing about the rest of it. That folder is trusted only if
the human trusted it, and a repo nobody trusted confers nothing. Either way
claude asks, the record says so (`ReasonUntrustedLaunch`), and a launch stalled
there is led with "add a folder this conversation was given" rather than a
worktree it does not have.

Resume applies the same rule. It first shipped copying only the trust each
folder already had, into the account the conversation now runs under, since `a`
moves a conversation between accounts and trust is kept per account. That
missed the case that was reported again two days later. A conversation launched
before the fix was resumed, `player-app/` had no trust yet, and with nobody
watching the session sat on the dialog for three hours. Resume has no scope:
the record keeps the folders the conversation was given, not the repos behind
them. So each folder's repository is read off the disk the way discovery reads
one (`repos.Held`): a checkout, a project folder holding the common git dir,
or a folder whose every entry is a checkout of one repository. A folder that
holds the human's other repositories as well holds none, here as at launch. A
resume that leaves any folder untrusted says so on the record, as a launch does.

**Each repo's agents, skills and commands are offered in the conversation's
own folder.** Reported as "code-adversary agent isn't found for some reason
anymore". A conversation on player-app was told "Agent type 'code-adversary'
not found" while every dispatch of that repo had the agent. It then ran a
general-purpose agent told to read the definition, so the review went ahead
without the definition's tool list (Read, Grep, Glob, Bash), which is the one
thing that kept the reviewer from editing. Claude Code reads agents, skills and
commands from the `.claude` of the folder a session starts in, and from the
root of each directory it is given with `--add-dir`, never from below that
root. On a project layout the directory given is the project folder, and the
definitions are a level down in every checkout. No conversation on that layout
had ever had them; this was the first to ask for one.

Giving claude each checkout as a directory of its own would load them, but it
cannot settle a clash. design-system, in the same product, defines a
`code-adversary` of its own for its own repo. Measured on claude 2.1.337, the
last directory given wins an agent and the first one given wins a skill, so no
order of directories makes the conversation's own repo win both. The folder a
session starts in beats every directory it is given, for agents and skills
alike. So the launch links each repo's entries into the conversation's folder
(`linkRepoConfig`): `.claude/agents`, `skills` and `commands`, one link per
entry. Where two repos offer one name, the first linked keeps it. That is the
checkout the conversation took a branch in, then the repo it is on, then the
rest of the product in scope order, so a whole-product conversation goes by
name. The comparison is case-blind, as a case-blind disk and claude's lookup
are. Settings, hooks and agent memory are left out: they configure or record
work in a checkout, and the conversation works in none of the human's.

A link vouches for the repo, because the folder is trusted on our word and an
agent can declare hooks and MCP servers of its own. So a repo's entries are
linked only where the human already trusts it, in the session's account or
their own login (`trustedIn`, over the keys `heldTrustKeys` reads), the same
rule trust inheritance follows. Claude reads the entries once, as the session
starts; measured, a link made mid-session is not offered. So every link in
the folder is made again at each launch and each resume (`offeredFrom` reads
the order back off the record). This brings in an agent the repo has added
since, drops one it removed, and makes a branch taken since win a clash. It is
also how a conversation launched before this, like the one that reported it,
gets them. Anything in those folders that is not a link is the conversation's
own, and keeps its name ahead of every repo's. A link the system will not make
(Windows without Developer Mode) leaves the conversation as every one was
before.

The other fix offered, starting the session in the
root branch's checkout, would have given up the folder whose CLAUDE.md is the
brief and keys the transcript. It would also have left a branch the
conversation cuts outside every directory it was given, so working there would
mean asking.

## Consequences

- The record says `Branchless`, names the product, and carries `AddDirs`,
  which Resume passes again. `RepoName` is the focus, or empty for the whole
  product (`WholeProduct`). It is filed under the product on its record,
  because the config can only map a repo to a product.
- While it is still a conversation (`Conversation()`: branchless, no branch
  taken) there is no provenance: no base SHA, no commits, no diff, no effort
  figure, no pull request. An empty branch asks the forge nothing. `gh` reads an empty
  `--head` as no filter, so before that guard the tracker would have linked
  the repo's newest merge to the record and marked it done.
- The triage row says `no branch` where the branch would be, and `all repos`
  where a whole-product record names no repo. `y` is offered as `mark done`
  with nothing shipped, because a conversation was never going to ship, and
  "marked shipped" would claim something went live. For the same reason, a
  conversation marked done is not a ship anywhere else: history says
  "marked done", velocity does not count it as live, and the floor leaves it
  off.
- Kill and tidy leave the folder alone: it is not a checkout
  (`OwnsWorktree` is false), and resuming needs it.
- The steward leaves a conversation alone. Every stop is the human's turn to
  talk, so `status --next` never wakes it for one, and its brief says so. One
  that has taken a branch is branch work, and wakes it like any other;
  `status --json` names its `checkout`, since `worktree` is still its folder.
- The product panel's resume overlay starts a never-run conversation again
  through Resume rather than dispatching it afresh with a branch.
- Each repo's worktree folder is given with `--add-dir` beside its checkout, so
  a worktree the conversation cuts can be worked in without asking. A folder
  inside another one given is left out, as on a project layout. The checkouts
  are writable too, and "change nothing in them" is a convention, as the rest
  of the contract is.
- Each of those folders is written trusted in the session's account when its
  repo is trusted, so a conversation over a product opens without a dialog.
  The exception is a folder that holds more than its repo, which only the
  human can trust.
- The conversation's folder holds `.claude/agents`, `skills` and `commands`
  linking to its trusted repos' own entries, made again at every start. The
  brief says where two repos share a name, whose is offered. A clash is still
  one name for two repos' definitions: work in the repo that lost it gets the
  other's until a resume after taking a branch there, or is sent out to a
  dispatcher of its own.
- Kill and tidy remove the worktree a conversation cut (`RemovableCheckout`),
  never one it only went into, and never its folder. Resume rebuilds the one
  it cut, on its branch, as it rebuilds any dispatch's worktree.
- A dispatcher sent from inside a session is launched with nothing of that
  session in its environment (`ScrubSessionEnv`). A pane takes its environment
  from the client that asks for it, and Claude Code puts its session id,
  messaging socket and token, `CLAUDECODE` and the dispatcher id in its tools'
  environment. Checked end to end: the sent dispatcher's claude carried only
  its own id. It runs on the sender's account as config names it, else on the
  directory the sender's record runs under, said; `--mode` refuses a mode that
  is not one rather than reading a typo as auto.
- A conversation that took a branch is branch work like any other. Its row
  shows the branch, `y` is "mark shipped" once it has commits, and a done one
  is the ship it is.
- Paths are compared with every symlink resolved, through the deepest part
  that exists for one not made yet: on macOS every temp and state path crosses
  `/var` → `/private/var`, and a folder about to be made stopped counting as
  inside the one above it.
