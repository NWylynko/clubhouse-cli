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
address in the form's "github backup" field. Sharing a repo never pushes to its `origin`. It
pushes to *your* GitHub, over *your* credentials, from whichever member serves git, and only
ever adds commits: if the mirror's `main` has commits the session doesn't, club leaves it alone
and says the push was rejected. It exists so the code can outlive the session; it
is the only durability there is.

## What the services record

Telemetry records a lot, verbatim, forever, and the page that says exactly what
is [`docs/what-is-recorded.md`](./docs/what-is-recorded.md) — copied here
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
  [`harness/sandbox.go`](./harness/sandbox.go)). Merging and error fixing
  are text in, text out, in an empty folder: Claude Code runs with no
  tools, Codex runs in its read-only sandbox, and Grok runs with no tools
  and in its read-only sandbox when that can start (on Linux without
  bubblewrap or user namespaces it runs with no tools only); club writes
  the result itself. Project setup runs commands (generators, installs) inside
  the agent's own sandbox, with internet access, write access to the
  project, and credential folders such as `~/.ssh`, `~/.aws` and
  `~/.config/gh` hidden from it. If that sandbox can't start on your
  machine (an older agent CLI, or on Linux no bubblewrap or no user
  namespaces), club checks this before setup begins, says so once and how
  to fix it, and runs setup without a sandbox; if the sandbox breaks partway
  through, setup stops instead. `club doctor` shows which applies. It runs on whichever
  member holds the conductor lease: on a managed box that is the box; without
  one, it is a teammate's laptop with a logged-in harness.
  Intelligence is always your own harness subscription; Clubhouse never holds a
  provider API token.

## What is not in this repo

The control plane, the deployed relay, the telemetry ingest, the box
provisioner, and every test that needs them. This repo's job is "read this
before you run it", and its own tests are guards on the release contract, not
proof the client works — that proof runs privately, before every tag.
Contributions are welcome and land as a round trip through that private
validation.

Found something this page gets wrong? [`SECURITY.md`](./SECURITY.md).
