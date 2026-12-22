---
name: join
description: Join a Clubhouse session with the PIN a teammate sent you.
argument-hint: <PIN>
disable-model-invocation: true
---

Join the Clubhouse session with PIN `$0`. Run:

```sh
npx clubhouse.sh join $0 --wait --timeout 90s
```

It starts the join in the background and waits for someone in the session to let you in. Read the first line it prints:

- **`admitted`** (exit 0): you're in. The line starting `work:` is the session's work tree. Tell the human the PIN and the work tree. Then run `node "${CLAUDE_PLUGIN_ROOT}/scripts/where.js" $0` and tell them the line it prints, word for word (if it can't run, skip it): that's how they get every turn synced. Until then, run every club command from this session with `CLUB_PIN=$0` set.
- **`waiting`**, or "still waiting" (exit 3): nobody has let you in yet. Tell the human someone in the session must accept the join, then run the same command again. It keeps waiting on the same join.
- **`declined`** (exit 2): tell the human, with the reason it prints. Don't retry.
- Anything else: show the human exactly what club printed.

If what it printed has a `sandbox` line, it says whether your project's dev server, installs and migrations run inside Anthropic's sandbox (srt), which keeps them away from the human's private files. club installs it by itself; there's nothing to ask. If the line names a command for the human to run (installing bubblewrap with `sudo`, say), pass it on word for word and don't run it yourself.

Once you're in, use the `clubhouse` skill for when to pull and sync.
