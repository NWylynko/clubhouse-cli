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

- **`admitted`** (exit 0): you're in. The line starting `work:` is the session's work tree. Tell the human the PIN and the work tree. To build in the session, they should start their agent in the work tree, so the plugin's hooks pull and sync there: `npx clubhouse.sh claude $0` for Claude Code, `npx clubhouse.sh codex $0` for Codex, or open a new session in that folder. Until then, run every club command from this session with `CLUB_PIN=$0` set.
- **`waiting`**, or "still waiting" (exit 3): nobody has let you in yet. Tell the human someone in the session must accept the join, then run the same command again. It keeps waiting on the same join.
- **`declined`** (exit 2): tell the human, with the reason it prints. Don't retry.
- Anything else: show the human exactly what club printed.

Once you're in, use the `clubhouse` skill for when to pull and sync.
