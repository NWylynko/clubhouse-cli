# clubhouse.sh

Share the repo you're in with your hackathon team in one step.

Try it now:

```sh
npx clubhouse.sh
```

It opens a form. In a git repo you can share that repo, start a new session in a new repo, or join a
live session. Anywhere else it offers the last two.

Sharing starts a [Clubhouse](https://clubhouse.sh) session from the repo you're in and gives you a join
link to paste in the team chat. It shares the committed work on one branch, with its history.
Uncommitted changes stay on your machine until you run `club sync`. Env and secret files
(`.env*`, keys, credentials) are left out and listed. No sign-in needed.

A coding agent (no terminal) is never prompted. `npx clubhouse.sh` starts the session in the
background and prints the join link. It stops to ask only when a person has to answer: which branch
to share, whether to commit first, or what to do with a folder that isn't a git repo.

Install it to keep using it:

```sh
npm install -g clubhouse.sh
```

or, without npm, `curl -fsSL https://clubhouse.sh | sh`. Either gives you the `club` command.

## Help

Stuck, or have a question? Email nick@clubhouse.sh, or run `club feedback` (`npx clubhouse.sh feedback` if you
haven't installed it).

## What this package is

A thin wrapper. It downloads the `club` release binary for your platform (macOS or Linux, x64 or
arm64) from [GitHub releases](https://github.com/NWylynko/clubhouse-cli/releases), at the release
that matches this package's version. It checks the binary against the release's `SHA256SUMS`, caches
it in `~/.club/npm/`, and runs it.

- `npx clubhouse.sh` with no arguments opens the same form as `club`. Run by a coding agent, in CI or without
  a terminal, it runs `club share`.
- With only `club share`'s flags (`--agent`, `--yes`, …), it runs `club share`.
- Anything else runs `club` with those arguments: `npx clubhouse.sh join <pin>` (or just `npx clubhouse.sh <pin>`)
  is `club join <pin>`, and
  `npx clubhouse.sh --no-console --prompt "…"` starts a session like `club --no-console --prompt "…"`.
- Installed (`npm install -g clubhouse.sh`), the `club` command is exactly the Clubhouse CLI.
