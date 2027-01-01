# Security

Report a vulnerability to **nick@clubhouse.sh**. Say what you found, how to
reproduce it, and which version (`club --version`) — you will get a reply
from a person, and a fix lands on `main` and in the next release rather than in
a private branch: this project fixes forward.

Please don't open a public issue for something exploitable until it is fixed.
Everything else — a hardening idea, a question about what Clubhouse does with
your data — is fine as an issue.

Before reporting, read [`TRUST.md`](./TRUST.md): several things that look like
findings (the relay carries your traffic; a managed box holds your code in
clear; telemetry records credentials verbatim) are documented behaviour with the
reasoning written down, and the report we want is "this claim is false", not
"this claim is alarming".

## CI and release rules

Every pull request is treated as untrusted input, including the ones coding
agents write. This repo's CI publishes the GitHub release and the `clubhouse.sh`
npm package people install, so these rules keep a PR from reaching a release,
widening its own permissions, or carrying a secret. `scripts/workflows_test.go`
holds the first four mechanically.

1. **Every action is pinned to a full commit SHA**, with its tag in a comment
   (`uses: owner/repo@<40-hex> # v1.2.3`). A tag can be moved to new code by
   whoever controls the action's repo; a SHA can't. Dependabot
   (`.github/dependabot.yml`) opens a weekly grouped PR to bump them.
2. **Nothing is granted by default.** Each workflow sets `permissions: {}` and
   each job asks for what it uses. Only four jobs can write: `dev-image`
   `publish` (`packages: write`, the image agents and CI work in), `release-cli`
   `publish` (`contents: write`, the GitHub release), `release-cli` `npm`
   (`id-token: write`, npm trusted publishing) and `box-image` `publish`
   (`packages: write`, the image), plus the hand-run `bundled-git-darwin`
   (`contents: write`, its own prerelease). Two more get `id-token: write`, only
   to log in to Déjà vu: `pr` `go-tests` and `deleted-branches` `report`. Checkouts
   use `persist-credentials: false`, so later steps can't read the token from
   `.git/config`.
3. **Releases happen on `v*` tags only.** `release-cli.yml` triggers on a `v*`
   tag or by hand. Its `publish` and `npm` jobs, and `box-image`'s `publish`,
   also check that the ref is a `v*` tag, so a run started by hand from a branch
   builds but publishes nothing. Until 2026-12-19 `release-cli` also built on
   every push to `main`. Nothing used that build (no workflow, script or doc
   downloads its artifact, and `pr.yml` already cross-compiles the same matrix
   on every PR), so the trigger and its `guard` job were removed.
   **The one exception is the dev image**, which nobody installs and no release is
   built in: `dev-image.yml` publishes `clubhouse-cli-dev-image` on a push to
   `main`, never for a pull request. Its `publish` job uploads the file the job
   before it tested and runs nothing from the repo.
4. **A PR that changes `.github/workflows/**` needs the `workflows-reviewed`
   label.** The `workflows-reviewed` job in `pr.yml` fails until a maintainer
   has read the workflow diff and applied the label. Labels are read from the
   API when the job runs, so after labelling, **re-run the failed job** (`gh run
   rerun <run-id> --failed`); applying the label does not start a run by
   itself. On `push` runs the job is named
   `workflows-reviewed (push run, checked on the PR)` and always passes, so only
   the `pull_request` run's `workflows-reviewed` is the gate. Dependabot's bumps
   need the label too.
5. **No secrets in commits.** The `secrets` job in `pr.yml` runs
   [gitleaks](https://github.com/gitleaks/gitleaks) (version and sha256
   pinned in the workflow) over the commits the branch adds, and fails if a
   `.env` file is added (`.env.example`, `.sample` and `.template` are fine).
   It does not rescan `main`. To test it, push a throwaway branch with a
   made-up `AKIA` key (`AKIA` plus 16 characters from A–Z and 2–7, spelling
   out FAKE), then delete the branch. gitleaks ignores AWS's documented example
   key, so that one proves nothing. Never use a real key. Don't put a test key in
   a doc either, because this job would flag it.

### Déjà vu

On a pull request, `go-tests` leaves out the Go tests that already passed on the
same code, in an agent's workspace or in CI (see [`AGENTS.md`](./AGENTS.md)).

- **Who can record a pass:** a workspace with this repo's token, and any pull
  request's `go-tests` run here. So anyone who can push a branch could record a
  false pass. A pull request from a fork gets no login, and all its tests run.
- **The login stays small:** no secret is stored in GitHub, `go-tests` never runs
  `npm install`, and no workflow uses `pull_request_target`.
- **`build` is the check main requires.** It passes on a pull request only if
  `go-tests` and `package` both succeeded. The push run's job has another name.
- **Main runs every Go test.** `main.yml` doesn't use the action, can't log in, and
  sets `DEJAVU_TOKEN` to empty, so nothing is left out even if its image ever has
  the `dejavu` command. An empty token is enough only on GitHub, where
  `scripts/dejavu` never gets one by itself; anywhere else, use `--no-skip` or plain
  `go test`. `GOFLAGS: -count=1` keeps Go from reusing its own cached test results,
  which `setup-go` carries from one run to the next.
- **Releases don't use it.**

### What these rules don't cover

- **A PR's own workflow file decides what its checks run.** `pull_request`
  runs the PR's version of `pr.yml`, so a PR could delete the
  `workflows-reviewed` job and its run would pass. That PR still changes
  `.github/workflows/**`, so the defence is the reviewer: read every workflow
  diff before applying the label, and check that the job still exists.
- **The label is only as strong as who can apply it.** Anyone with write
  access, including an agent using a maintainer's token, can label a PR. The
  label records that a person reviewed the diff; it doesn't prove it.
- **Repo settings are not in this repo.** The rules above assume settings
  only a repo admin can apply: a ruleset on `main` that requires a PR and the
  `pr` checks, `v*` tags that only a repo admin's account can create (a coding
  agent may push one with it, under the rules in [`AGENTS.md`](./AGENTS.md)),
  secret scanning with push protection, and Actions set to require SHA-pinned
  actions. A workflow can't enforce these for itself.

### Findings from 2026-12-19

- `release-cli.yml` held `contents: write` for every job and ran on every push
  to `main`. Now it holds `contents: write` in `publish` only, and runs on tags.
- `box-image.yml` granted `packages: write` to the test job, and a run started
  by hand from any branch could push `:latest`. It also put `inputs.tag`
  straight into a shell script, where a crafted input could run commands.
  `publish` now needs a `v*` tag ref and reads the input from `env`.
- A full-history gitleaks scan of `main` (at 64c1198)
  found one hit: the fake `ghp_` token fixture in
  `durability/classify_test.go`, which is meant to look like a token. No real
  secret was found.
