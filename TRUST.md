# What you are trusting when you run Clubhouse

This is for somebody deciding whether to run this on their machine or point
their teammates at it. Every claim here is about the code in this repo, which
is the exact code that runs on your device — the binary `install.sh` fetches is
built from a tag of it, and you can build the same tag yourself. The backend
(the control plane, the relay as deployed, the telemetry service) is **not** in
this repo, and this page never asks you to trust it: where a guarantee holds
only if the backend is honest, it says so.

## In flight: the relay cannot read your code — the operator could

Your session's git traffic and dev-server traffic ride an outbound tunnel to a
relay. The relay is not in this repo. **That does not matter for this claim**,
because the encryption is done on your machine, by code that is: read
[`sessionnet/conn.go`](./sessionnet/conn.go). A session has two credentials —
a relay ticket (which lets the relay accept your connection) and a session key
(which is stirred into the handshake and never sent to the relay). Everything
after the handshake is encrypted with a key derived from the session key, so
what leaves your laptop is ciphertext, whatever the relay is running, and
whoever else is on the venue wifi. Verify the sender, not the carrier.

The honest limit: **the control plane mints the session key** and hands it to
each member it admits ([`controlplane/types.go`](./controlplane/types.go),
`SessionKey`), so the operator of the control plane you use holds it. This
claim protects you from the network and from a relay; it does not protect you
from an operator who runs both and chooses to look. If you use somebody else's
control plane, that is the trust you are extending.

The relay in this repo ([`sessionnet/relay.go`](./sessionnet/relay.go)) speaks
the same protocol; the deployed one is a Cloudflare Durable Object speaking it.

## At rest: a managed box holds your code in clear — necessarily

The default place to run a session's services is a **managed box**: a container
the control plane provisions on hardware the operator runs. It serves the session's git, runs
your dev server and runs the conductor. That means your session's code sits in
clear on a machine that is not yours, for the life of the session — which is
short: a session expires three hours after the last real work, and the box is
never your backup (see the mirror below).

If that is not acceptable, there are two outs, and both keep everything else
the same:

- **`club box add <user@host>`** — a BYO box on a machine you control. It
  pulls `ghcr.io/nwylynko/clubhouse-box:<your-version>`, whose Dockerfile is in
  this repo ([`box/`](./box/)), so you can rebuild the image you pull and
  compare. (That proves what *your* box runs; it proves nothing about what the
  operator deploys — don't spend it on the managed claim.)
- **No box at all** — your teammates' laptops serve the session between them, and
  the code never leaves machines your team owns. The relay still carries only ciphertext.

The optional GitHub mirror is opt-in: it is used only when you pass `--mirror` or leave an
address in the form's "Sync to a GitHub repo" field. Sharing a repo never pushes to its `origin`. An
address with a user name or password in it is refused: club uses `GITHUB_TOKEN` instead. It
pushes to *your* GitHub, over *your* credentials, from whichever member serves git, and only
ever adds commits: if the mirror's `main` has commits the session doesn't, club leaves it alone
and says the push was rejected. It exists so the code can outlive the session; it
is the only durability there is.

## What the services record

Telemetry records a lot, verbatim, and the page that says exactly what, and how
long it is kept, is [`docs/what-is-recorded.md`](./docs/what-is-recorded.md) — copied here
byte-for-byte from the private repo, where a test holds each of its claims to
the shipped code, and where a second test keeps this copy identical to it.
The short version: **a laptop records nothing until a human runs `Clubhouse
telemetry on`; a managed box always records; and what is recorded includes
credentials and full request bodies with no redaction — read access to that
database is read access to every session's code.**

## What running a session executes on your device

Two things run on your machine that you did not type:

- **The dev lease** runs the repo's own committed install and dev commands
  (`.club/run.json` in the project — you can read it; each is a shell
  command, run with `sh -c`) whenever your machine holds the dev role, and
  its migrations and seeds when `main` changes them. That is your teammates'
  code, and the packages it pulls in. On Linux and macOS club runs all of it
  inside Anthropic's sandbox (srt), which it installs by itself
  ([`sandbox/dev.go`](./sandbox/dev.go)): it can't read your SSH keys, your
  cloud, GitHub, Docker registry, npm, RubyGems, Bundler, Composer, cargo,
  Poetry, uv, Cloudflare and Expo logins, your Keychain, your Claude login or
  club's own files. It can read cargo's `config.toml` and pip's `pip.conf`,
  because installs need the settings in them, so a login written there can be
  read too. Keep cargo's in `credentials.toml`, which is hidden.
  It can write only the project, temp folders, package caches, and the
  folders where the project's Python or Ruby installs packages, including pip's user folders such as `~/.local/bin` (so a
  package installed there also runs when you use that Python or Ruby
  yourself). It keeps full internet access, local sockets, and
  the app API keys in your environment (`OPENAI_API_KEY`, say). On macOS it
  can also reach the system's file-watching service (so dev servers reload)
  and its certificate-checking service (so pip and Go programs can use HTTPS). A project that
  uses Docker can reach your Docker daemon, which can reach your whole
  machine, so the sandbox doesn't hold back a project that runs Docker.
  `--sandbox off` or `CLUB_SANDBOX=off` turns the sandbox off; where srt can't
  run, club says so once and runs them as before.
- **The conductor** runs the harness CLI you picked (Claude Code, Codex,
  Grok) without a human clicking through
  ([`harness/harness.go`](./harness/harness.go),
  [`harness/sandbox.go`](./harness/sandbox.go)). It runs on whichever member
  holds the conductor lease: a teammate's laptop with a logged-in harness,
  never a managed box. Intelligence is always your own harness subscription;
  Clubhouse never holds a provider API token. The next section says what its
  agents can do on that laptop.

## What the conductor's agents can do on your machine

Three agents: **merge** (resolves conflicts), **fix** (repairs errors the dev
server logs) and **setup** (builds the first version from the brief). All three
run inside the agent CLI's own sandbox, not srt. `club doctor` says whether it
can start on your machine.

**The merge and fix agents, when the sandbox can start**
([`conductor/agentjob.go`](./conductor/agentjob.go),
[`conductor/jobdir.go`](./conductor/jobdir.go)):

- **Where:** a temporary copy of the project, deleted afterwards. It has no
  `.git`; club keeps that in its own folder, which the agent can't read.
- **Run:** any shell command, including installing dependencies and running the
  project's own checks. That runs your teammates' code. Claude Code gets only
  its Bash tool, with no MCP servers and none of your settings. Codex and Grok
  run with their usual tools and your own configuration, except for hooks:
  Codex runs none of yours, and Grok doesn't run the ones you set up for Claude
  Code or Cursor. Grok does run your own Grok hooks (`~/.grok/hooks`), because it
  has no switch to skip them for one run.
- **Internet:** yes, unrestricted.
- **Write:** the temporary copy, temp folders and a package cache club keeps in
  one of them. Grok can also write its own `~/.grok`.
- **Read:** the copy, and **any other file your account can read, except the
  hidden ones below**. The sandbox isn't limited to the project, so a private
  file somewhere else on your machine is readable. That includes cargo's
  `config.toml` and pip's `pip.conf`, so a login written there can be read.
- **Hidden:** `~/.ssh`, `~/.gnupg`, `~/.aws`, `~/.azure`, `~/.kube`,
  `~/.docker`, `~/.config/gcloud`, `~/.config/gh`, your macOS Keychains folder,
  the login files of git, npm, Yarn, PyPI, Cargo, RubyGems, Bundler,
  Composer, Poetry, uv, Cloudflare's wrangler, Terraform, Vault, 1Password's CLI and `pass`, and club's own folder. The other agent CLIs'
  folders are hidden too. Claude Code can't read its own login file, nor Codex
  its own folder; Grok's commands can read `~/.grok`. The full list is
  `credentialPaths` and `agentDeny` in
  [`harness/sandbox.go`](./harness/sandbox.go), and `ToolLogins` in
  [`sandbox/logins.go`](./sandbox/logins.go). Common tokens
  (`GITHUB_TOKEN`, `AWS_SECRET_ACCESS_KEY`, `NPM_TOKEN` and others in
  [`harness/env.go`](./harness/env.go)) are removed from its environment;
  other variables are not.
- **Time:** five minutes, then club stops it and everything it started.

**What club does with the result.** club, not the agent, does all the git. It
refuses the result if conflict markers are left, if a `.git` appeared, if a file
the agent wasn't asked about was deleted, or if more than 10 such files (or 40
MiB of them) changed. It puts back changes to club's own files. Otherwise it
commits and pushes to the session's `main`. **No person reviews it first**, and
whoever holds the dev lease then runs it. A refused merge leaves `main` as it
was, and the member resolves the conflict. A refused fix is dropped.

**When the sandbox can't start** (an older Claude Code or Codex, or on Linux no
bubblewrap, no user namespaces or, for Claude Code, no socat), the merge and fix
agents work **text-only**. They never get their tools without the sandbox. club
sends the text (the conflicted file and the project's docs, or the error and the
project's text files up to 64 KB each), the agent answers with one file's new
contents, and club writes that file itself. It runs in an empty folder:

- **Claude Code:** no tools at all.
- **Codex:** its read-only sandbox. It can't change files, but it can still run
  commands that read them, and your credential folders are not hidden from it.
  club never turns that sandbox off.
- **Grok:** no tools and no web search, and its read-only sandbox too when that
  can start.

club also uses text-only for one more try at a merge that ran out of time. If a
sandbox breaks partway through a job, club never carries on without it.

**The setup agent** has the same access as the merge and fix agents, in a
temporary copy of the project, for up to ten minutes, except that its copy has a
`.git`. The bigger difference is what happens when the sandbox can't start: **setup then runs without it**, with your
account's full access, because it can't do its job as text. An older Codex uses
Codex's older sandbox instead, which doesn't hide your credential folders. club
checks before setup begins and says so once, with how to fix it. If the sandbox
breaks partway through, setup stops.

## What is not in this repo

The control plane, the deployed relay, the telemetry ingest, the box
provisioner, and every test that needs them. This repo's job is "read this
before you run it", and its own tests are guards on the release contract, not
proof the client works — that proof runs privately, before every tag.
Contributions are welcome and land as a round trip through that private
validation.

A question about this page? Email nick@clubhouse.sh. Found something it gets
wrong? [`SECURITY.md`](./SECURITY.md).
