# Clubhouse CLI

> **Installing club?** Run `curl -fsSL https://clubhouse.sh | sh` or `npm install -g clubhouse.sh`. You don't need to clone or build this repo.

`club` is the command-line client for [Clubhouse](https://clubhouse.sh): several people, each with their own AI coding agent (Claude Code, Codex, Cursor), build into one shared, always-running project. This repo is the source of that binary. For what Clubhouse is and how to use it, start at **[clubhouse.sh](https://clubhouse.sh)**; this README is about how it works.

Try it now: `npx clubhouse.sh` in your project folder, then pick "share this repo". It starts a session from the repo and gives you a join link for your team (Node 18+).

Install it to keep using it:

```
curl -fsSL https://clubhouse.sh | sh
```

or `npm install -g clubhouse.sh`. macOS and Linux, amd64 and arm64. A single static binary with git bundled inside it.

## Install as a plugin

You can also add Clubhouse from inside your coding agent, without installing `club` first. The plugin runs `club` through `npx clubhouse.sh`, so it needs Node 18+. It gives you `/club:start`, `/club:join <PIN>`, `/club:sync`, and a skill that tells the agent when to pull and sync.

- **`/club:start`** in a git repo shares it: your team joins with the link it prints, and you keep working in the same folder. Anywhere else, it asks what you're building (one line, or a starter) and starts a fresh session with that as its brief (or first asks whether to share the folder, if it holds a project that isn't a git repo yet).
- **`/club:join <PIN>`** joins a teammate's session. Its folder is `~/.club/sessions/<PIN>/work`.

The hooks sync the folder Claude is running in, when it's the session's: they pull when Claude starts and sync when a turn ends (in a shared repo, the sync also brings teammates' merged work in). After a fresh `/club:start` or a `/club:join`, Claude is still in the folder you started it in, so the command ends with the one thing to do: exit Claude, then run `cd <the session's folder> && claude`. Until you do, each new Claude session in another folder says so in one line. Install the plugin for your user (the default), so it's there in the session's folder too.

### Claude Code

Send this as one message:

```text
/plugin install club --marketplace NWylynko/clubhouse-cli
```

Press **y** to add the marketplace, then pick **Install for you**. The commands, skill and hooks work in the same session. To update later, send `/plugin marketplace update clubhouse`.

On an older Claude Code that doesn't offer to add the marketplace, send these as two separate messages instead (Claude Code runs one slash command per message): `/plugin marketplace add NWylynko/clubhouse-cli`, then `/plugin install club@clubhouse`.

**Grok Build** reads Claude Code's marketplaces and plugins: install it in Claude Code, and Grok Build gets the commands, skill and hooks too.

### Codex

In your shell:

```sh
codex plugin marketplace add NWylynko/clubhouse-cli && codex plugin add club@clubhouse
```

`codex plugin add` only installs from a marketplace Codex already knows, so it's two commands on one line. Then start a new Codex session: one that was already open doesn't see the plugin.

You get the commands and skill. Codex doesn't run hooks for directory installs, so the skill has the agent pull and sync itself. To update later, run `codex plugin marketplace upgrade clubhouse`, then start a new session.

**Cursor** has no plugin: install the CLI above.

## How it works

**A session** is named by a six-character PIN. The PIN finds a session but does not open it: presenting it registers a join request, and any member already inside accepts or declines it. Acceptance mints a per-member secret that every later request carries. A session holds ten members over its life, counting the box.

**The repo layer is git, and only Clubhouse touches it.** Every member's machine keeps two copies: `work/` (its own branch) and `main/` (a copy of the main branch). Whoever holds the `git` lease serves the session's git from its own `main/`. Every member works on its own branch. The `AGENTS.md` that `club join` installs into the work tree tells the member's agent to run `club pull` before a task (bring the latest `main` into its branch) and `club sync --intent "…"` after one (do the same, then publish the branch with a note saying what it was for). Clubhouse always runs the git it bundles, with the user's git configuration kept out, so a merge comes out the same on every machine.

**The session's services are three leases, not a machine.** `git` (serving the session's repository), `dev` (the supervised dev server) and `conductor` (below) are each claimed by the best-placed member and renewed while it is alive. When a lease lapses another member claims it, and a lease is never taken from a live owner. Because every member keeps a fresh copy of `main`, a new `git` holder just starts serving its own `main/`. The member who started the session is an ordinary member: it creates the session, then joins it like everyone else, and gets no lease it would not get by placement. `club take` and `club hand-off` move a lease by hand.

**The conductor is a set of agents, run through harness CLIs.** The merger integrates members' branches into `main`; a clean merge needs no AI, and a conflict is resolved by the chosen harness, leaning towards the incoming change and reading its intent note. The error-watcher reads the dev server's logs and fixes what breaks. The setup role scaffolds a new project from the session's one-line brief (a starter picked from the list becomes that brief), and the runtime reconciler applies migrations and restarts the dev server when `main` needs it. All of them shell out to Claude Code, Codex or Grok under a logged-in subscription, on a model picked from the ones that account can use. Clubhouse never uses provider API keys.

**The session network is a relay, end-to-end encrypted.** Whoever holds a lease opens an outbound WebSocket tunnel to a relay, and other members are spliced onto it, so nothing needs an open port or NAT traversal. The two ends run a handshake keyed with the session key, which the relay never sees, so the relay forwards ciphertext. Addresses look like `club://<pin>/<service>/` and name a role rather than a machine, so they survive a lease moving. Locally it is a loopback forwarder: no root, no virtual network interface.

**A box is optional.** `club --box` runs the session's services in a container that the control plane provisions; `--box-ssh user@host` runs it on a machine you own over ssh and docker. On a box the harness login stays on the laptop elected to run the conductor, and only a non-secret runner marker reaches the box.

[`TRUST.md`](./TRUST.md) walks through each of these from the point of view of someone deciding whether to run it.

## Commands

| Command | What it does |
|---|---|
| `club` | on a terminal, opens a form: share the repo you're in, start a new session from a prompt (or empty), or join a live session. Outside a repo it offers the last two. A new session's dev server runs in a cloud dev container (`--box=false` keeps it on your laptops); sharing a repo asks. `npx clubhouse.sh` opens the same form. Without a terminal, `club` starts a new session and prints its PIN |
| `club --stack <id> [--prompt "…"]` | have the setup agent scaffold a starter (Next.js, FastAPI, Rails and so on) with the framework's own tooling, then build the optional prompt on top |
| `club stacks` | list the starter ids, and whether this machine has each one's toolchain |
| `club join <pin>` | knock on a session, then stay connected and keep `main` fresh. `club <pin>`, `npx clubhouse.sh [join] <pin>` and `curl -fsSL https://clubhouse.sh/<pin> \| sh` join too |
| `club open` | open a shell in the session's work tree |
| `club claude` / `club codex` | open the work tree and start that agent there |
| `club pull` / `club sync` | the agent's verbs: before and after each task |
| `club site` | print the URL of the live dev server |
| `club monitor` | watch who's in and what's merged |
| `club box run <cmd>` | run a command on the session's box (box sessions only) |
| `club access open\|closed` | let people knock, or refuse them at the door |
| `club export <path>` | copy the work out as a plain git repository |
| `club report` | send diagnostics when something breaks |
| `club feedback` | tell the Clubhouse team about a bug or an idea (asks before attaching anything) |
| `club login` / `club logout` | optionally sign this computer in to a Clubhouse account, so teammates see a ✓ beside your name; nothing needs one |
| `club whoami` / `club auth status` | who this computer is signed in as, and where the sign-in is stored (keychain or a 0600 file) |
| `club brief` | print the brief, or `club brief "…"` to set or change it for everyone |
| `club status` | whether this machine's join is `waiting`, `admitted`, `declined` or `not running` (`--json` for scripts) |
| `club update` | update to the latest release |

`club --help` lists the rest.

### For coding agents

An agent's shell has no terminal, so start with `--no-console` and in the background: it keeps running for the whole session, and a tool call that waits on it never returns.

```sh
# Start. The PIN is on the line "session minted as <PIN>"; the session is up at "session <PIN> live".
nohup club --no-console --prompt "what we're building" > club.log 2>&1 &

# Set or change the brief (what we're building). Any member can.
club brief "what we're building" --pin <PIN>

# Let people in. Any member can do this.
club members --pin <PIN>               # lists who is waiting
club members accept <id> --pin <PIN>   # lets one in

# Join. Starts the join in the background and waits until you're let in.
# Prints "admitted" and the work tree (exit 0) or "declined" (exit 2).
# If your tool call times out first, run it again: it waits on the same join.
club join <PIN> --wait --name <name>

# Check at any time: prints waiting, admitted, declined or not running.
club status --pin <PIN>
```

Once you're in, read the work tree's `AGENTS.md` and follow it.

## This repo

This is the public half of Clubhouse: exactly the code that runs on your device, built into the binary `install.sh` downloads. The control plane, the deployed relay and the telemetry service live in a private repository, along with most of the test suite.

| Package | What it is |
|---|---|
| `cmd/club` | the binary |
| `cli` | the command tree |
| `git` | the bundled git, and the only path that shells out to it |
| `session`, `canonical`, `gitserver`, `syncengine`, `cutover` | the repo layer |
| `controlplane` | the client side of the control-plane API |
| `sessionnet`, `relayticket` | the session network and its tickets |
| `conductor`, `harness` | the role agents and the harness CLIs they drive |
| `box`, `migrate`, `placement`, `trust` | boxes, migration and lease placement |
| `scripts/` | `install.sh`, `update.sh`, and the guards that keep them in step with the release |

[`AGENTS.md`](./AGENTS.md) has the full layout and the rules for working here, including how release numbers are derived from the release notes and wire changes they carry.

## Trust and privacy

[`TRUST.md`](./TRUST.md) explains what you're trusting: what the relay can and can't see, what a cloud box holds, and what runs on your machine. Telemetry is **off by default** on your machine (`club telemetry on` to opt in). When it's on, it records the text of your coding agent's steps, which routinely includes source code, and a cloud box always records; [`docs/what-is-recorded.md`](./docs/what-is-recorded.md) lists every field. To report a security problem, see [`SECURITY.md`](./SECURITY.md).

## Help

Stuck, or have a question? Email nick@clubhouse.sh, or run `club feedback`.

## Building and contributing

Go 1.26 or later:

```
git clone https://github.com/NWylynko/clubhouse-cli
cd clubhouse-cli
make build       # fetches the pinned git it embeds, then builds dist/club-<os>-<arch>
```

Issues and PRs are welcome, and bug reports from real sessions most of all. Because most of the test suite is private, a PR is validated privately before it merges, which can take a while.

## License

[PolyForm Shield 1.0.0](./LICENSE.md). Source-available, not OSI open source: you can use it anywhere (company hackathons included), change it and ship it. The one thing it forbids is building a competing product from its code.
