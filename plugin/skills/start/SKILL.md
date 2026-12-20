---
name: start
description: Start a Clubhouse session from this folder, and get the join link for your team.
disable-model-invocation: true
---

Start a Clubhouse session for the human.

## 1. Start it

Is the current folder inside a git repo (it, or a folder above it, has `.git`)?

- **Yes: share it.**

  ```sh
  npx clubhouse.sh share --agent
  ```

- **No, and it holds one project's files:** ask the human whether to share this folder (club makes it a git repo and commits it, leaving out env and secret files) or start a fresh session, and, in the same question step, what they're building if they pick fresh (see below). To share it, run `npx clubhouse.sh share --agent --from=folder`. For a fresh one, use the next command.

- **No, and it's empty, a home folder, or a folder of several projects: start a fresh session.**

  Before starting, ask the human what they're building, in one question step: one line (like "a todo app with auth"), or a starter, or both. Offer a few starters as options (`nextjs`, `vite-react`, `fastapi`, `static`); `npx clubhouse.sh stacks` lists them all. Then run:

  ```sh
  npx clubhouse.sh share --agent --from=new --prompt "<their line>" --stack <starter> --yes
  ```

  Leave out `--prompt` or `--stack` if they didn't give it. The line becomes the session's brief: the setup agent builds from it, and every teammate's agent sees it. Never start without a line or a starter unless the human says to skip it; then leave out both.

Read what it prints:

- **It starts with `Ask your human:`**: ask the human exactly that, then run the command it gives with their answer.
- **`join link for the team chat:`**: the session is running in the background. Give the human the join link to paste in the team chat.
- **Still starting** (it names a log): tell the human, and read the log for the join link in a minute.
- Anything else: show the human exactly what club printed.

If what it printed has a `sandbox` line that names `club doctor --sandbox install`, ask the human, in one question step: "Install Anthropic's sandbox (srt) so the session's merge agent can't touch the rest of your machine?" (recommend yes). Run `npx clubhouse.sh doctor --sandbox install` for yes, or `npx clubhouse.sh doctor --sandbox off` for no. club remembers the answer on this machine, so ask only once.

## 2. Check auto-sync reaches this folder

Once it's running, run:

```sh
node "${CLAUDE_PLUGIN_ROOT}/scripts/where.js"
```

Tell the human the line it prints, word for word (if it can't run, skip this step). If it says auto-sync is on, nothing else is needed. Otherwise it is the one thing they do to have every turn sync: start Claude in the session's folder.

Then use the `clubhouse` skill for when to pull and sync.
