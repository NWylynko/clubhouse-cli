---
name: clubhouse
description: How to work in a Clubhouse session. Use when the working folder is a Clubhouse work tree (under ~/.club/sessions/, or its AGENTS.md starts "# club agent contract"), a folder shared with `club share`, or CLUB_PIN is set, and before and after every task there.
---

# Working in a Clubhouse session

Several people, each with their own coding agent, are building one project at the same time. Each of you works on your own branch; `club` merges everyone into `main`. Run `club` as `npx clubhouse.sh` (it needs Node 18+, nothing else). Run it from inside the work tree, or the folder that was shared; from anywhere else, set `CLUB_PIN=<PIN>`.

The work tree's `AGENTS.md` is the session's full contract. Where it and this skill disagree, it wins.

## When to pull and sync

Do this yourself, every time. Don't count on hooks: Codex doesn't run plugin hooks for directory installs, and other agents may not run them either. Where the plugin's hooks do run, pulling or syncing again is harmless.

1. **Before each task: `npx clubhouse.sh pull`.** Teammates have been landing changes; this brings them into your branch.
2. **Do the work.** Edit freely. Two agents editing one file is expected and handled.
3. **When it runs: `npx clubhouse.sh sync --intent "<what you changed and why>"`.** Until you sync, nothing you did exists for anyone else.

In a shared folder, `pull` brings teammates' merged work into the folder, and `sync` publishes yours and brings theirs in.

Sync every 10 minutes or so, and after every slice that works. Split work that names more than one page, screen or endpoint into slices, and sync each.

## Rules

- **Never sync what you haven't seen run, and never sync a tree that doesn't build or start.** It breaks every teammate on their next pull.
- **Conflicts are yours.** If pull or sync leaves conflict markers, resolve them and run it again. club refuses to publish a tree with markers in it.
- **If sync refuses because of demo mode, stop and ask the human.** Never add `--during-demo` yourself.
- Never reformat, rename or restructure code you didn't otherwise change. Prefer the dependencies already installed; if you add one, sync it alone, right away.
- If a teammate's change broke yours, fix forward. Never revert their commit.
- Never ask the human to run git: club drives git.
- Don't edit `AGENTS.md`, `CLAUDE.md` or `.club/` except `.club/runtime.env` and `.club/run.json`. Set the brief with `npx clubhouse.sh brief "…"`.

## Seeing it run

- `npx clubhouse.sh site` prints the URL of the session's site, which serves everyone's merged work.
- `npx clubhouse.sh dev` runs this branch, with your unsynced work, in the sandbox: the only way to see work you haven't synced. Use it instead of `npm run dev` and the like. Run it in the background and read the URL from the line that starts with `http://`; SIGTERM stops it.
- If it fails because the sandbox blocks something the project needs, never turn the sandbox off yourself: tell the human what it blocked (they can run `npx clubhouse.sh dev --sandbox off`) and carry on with the checks that don't need the dev server.

## Not in a session yet?

The human starts one with `/club:start`, or joins one with `/club:join <PIN>`. If they ask you to start a fresh one (not from a project folder), first ask what they're building, in one question step: one line, or a starter (`npx clubhouse.sh stacks` lists them). Then pass it at start: `npx clubhouse.sh share --agent --from=new --prompt "<their line>" --stack <starter> --yes`, leaving out what they didn't give. Skip the question only if they say so. The plugin's hooks sync only in the session's folder, the one Claude was started in. If the human started Claude somewhere else, `node "${CLAUDE_PLUGIN_ROOT}/scripts/where.js"` prints the one thing to do about it.
