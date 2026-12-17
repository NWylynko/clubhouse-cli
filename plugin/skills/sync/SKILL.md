---
name: sync
description: Sync your work to the Clubhouse session and bring your teammates' work back down.
argument-hint: "[what you changed and why]"
disable-model-invocation: true
---

Sync this work tree with the Clubhouse session.

The intent note says what changed and why: the merger reads it when changes collide. Use this one if the human gave it: `$ARGUMENTS`. If that is empty, write one sentence yourself about what changed since the last sync.

```sh
npx clubhouse.sh sync --intent "<intent>"
```

Run it from the session's work tree. From anywhere else, set `CLUB_PIN=<PIN>`.

- **`ok sync`**: done. Tell the human what teammates can now see.
- **Conflict markers**: resolve them in the files it names, keeping both changes where you can, then run the same command again.
- **Refused because of demo mode**: stop and tell the human. Never add `--during-demo` yourself.
- Anything else: show the human exactly what club printed.
