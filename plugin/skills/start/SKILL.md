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

- **No, and it holds one project's files:** ask the human whether to share this folder (club makes it a git repo and commits it, leaving out env and secret files) or start a fresh session. To share it, run `npx clubhouse.sh share --agent --from=folder`. For a fresh one, use the next command.

- **No, and it's empty, a home folder, or a folder of several projects: start a fresh session.**

  ```sh
  npx clubhouse.sh share --agent --from=new --yes
  ```

Read what it prints:

- **It starts with `Ask your human:`**: ask the human exactly that, then run the command it gives with their answer.
- **`join link for the team chat:`**: the session is running in the background. Give the human the join link to paste in the team chat.
- **Still starting** (it names a log): tell the human, and read the log for the join link in a minute.
- Anything else: show the human exactly what club printed.

## 2. Check auto-sync reaches this folder

Once it's running, run:

```sh
node "${CLAUDE_PLUGIN_ROOT}/scripts/where.js"
```

Tell the human the line it prints, word for word (if it can't run, skip this step). If it says auto-sync is on, nothing else is needed. Otherwise it is the one thing they do to have every turn sync: start Claude in the session's folder.

Then use the `clubhouse` skill for when to pull and sync.
