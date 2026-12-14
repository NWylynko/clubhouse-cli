# clubhouse.sh

Share the repo you're in with your hackathon team in one step.

Try it now:

```sh
npx clubhouse.sh
```

It starts a [Clubhouse](https://clubhouse.sh) session from the folder you're in and prints a join
link to paste in the team chat. It shares the committed work on one branch, with its history.
Uncommitted changes stay on your machine until you run `club sync`. Env and secret files
(`.env*`, keys, credentials) are left out and listed. No sign-in needed.

A coding agent (no terminal) is never prompted. It gets every question with its default and the
exact command to rerun, e.g. `npx clubhouse.sh --agent --yes`.

Install it to keep using it:

```sh
npm install -g clubhouse.sh
```

or, without npm, `curl -fsSL https://clubhouse.sh | sh`. Either gives you the `club` command.

## What this package is

A thin wrapper. It downloads the `club` release binary for your platform (macOS or Linux, x64 or
arm64) from [GitHub releases](https://github.com/NWylynko/clubhouse-cli/releases), at the release
that matches this package's version. It checks the binary against the release's `SHA256SUMS`, caches
it in `~/.club/npm/`, and runs it.

- `npx clubhouse.sh` with no arguments, or with flags only, runs `club share`.
- `npx clubhouse.sh <command>` runs `club <command>`, e.g. `npx clubhouse.sh join <pin>`.
- Installed (`npm install -g clubhouse.sh`), the `club` command is exactly the Clubhouse CLI.
