# CHANGELOG

What changed in each release of `club`, newest first.

Each release opens with what you'll notice, under **New**, **Improved** and
**Fixed**. Those notes come from `.changes/`: whoever made a change wrote one or
two plain sentences about it in the same pull request, and
`make next-version-consume` folds them in here verbatim when the release is cut.
A release with nothing you'd notice says so in one line. The same notes, plus the
install line, are the release's GitHub release text.

Below the notes come the release's **wire-compatibility** sentences, from
`.wire-changes/`: what a `club` installed the week before would see, written by
whoever made the change, also copied in verbatim.

`make next-version` derives the release number from both: a release with a
**New** note, or with an additive or breaking wire change, moves the minor;
anything else moves the patch. The major stays at 1.

Releases carry no dates here. The tag has one, and git is not going to lose it.

A **breaking** bullet opens with the floor it requires — `- floor vX.Y.Z — …` —
which is the oldest release that still works. That prefix is not formatting: the
private services repo parses these lines out of whichever tag it pins, to check
that the control plane it is about to deploy already refuses everything the line
says is refused. So if you are holding an older binary, the floor on the bullet
that broke you is the version to upgrade to.

Releases before this file existed are in `git tag` only.

## v1.21.0

### Improved

- `club services` and the console now say when a hosted box is parked, which means it's stopped until someone is back in the session. `club box add` and `club box rm` work on a parked box too.

### Additive — an already-installed client is unaffected

- An old client keeps working: a session's box can now be in the state `parked`, which an old client shows as a box that exists, and a box now reports its `main` in the field other members already use.

## v1.20.3

### Improved

- The telemetry service will clear the contents of recorded requests, log lines and agent steps once they are more than 30 days old, and keep only the basic records. Before, it kept everything. `docs/what-is-recorded.md` says from which day, and lists what stays.

## v1.20.2

### Improved

- The page about what is recorded now says that a `club` that is too old is recorded once a day, with a count, instead of on every try.
- When Clubhouse turns `club` away because it is too old, `club` now asks again about every 10 minutes instead of every few seconds. Git sync keeps working for up to an hour, as before, so you can finish what you are pushing.

## v1.20.1

### Improved

- The page about what is recorded now says that records from clubhouse.sh can wait up to about a day before they reach the database.

## v1.20.0

### Improved

- When Codex builds the first version of a project, everyone in the session now sees each command and file edit as it happens, as they already did with Claude Code and Grok. Before, they saw one line that didn't change until it finished. This needs Codex 0.139.0 or newer.
- `club dev-setup` is gone, and running it now tells you to use `club dev`, which installs and starts your branch's dev server for you instead of printing the commands.
- When club runs Grok to merge, fix or set up a project, Grok no longer runs the hooks you set up for Claude Code or Cursor. Hooks in `~/.grok/hooks` still run, because Grok has no way to skip them for one run.

### Fixed

- `club box add` now stops within a few seconds and says so when its box is removed while it is still starting. Before, it kept waiting for up to 10 minutes.
- Ctrl-C now ends `club box run` straight away and stops the command on the box, along with everything it started, such as a dev server behind `npm run dev`. The command also stops if your laptop closes or loses its connection for about a minute. The box needs this version of `club` too: on an older box, some of it can keep running.
- On a Mac with `TMPDIR` set to a folder of your own, project commands that club runs in the sandbox can use macOS's own temp folder again. Before, tools that ignore `TMPDIR`, such as `mktemp`, failed with "Operation not permitted".
- With telemetry on, `club` is less likely to lose the last things it recorded when it stops just as the telemetry service turns a request away. It now tries once more before giving up.
- `club` now waits up to 30 seconds when Clubhouse has been idle and is still waking up, and tells you that is what it is waiting for. Before, commands like `club`, `club end`, `club resume` and rejoining a session could fail after about 10 seconds, sometimes blaming your internet connection.

### Additive — an already-installed client is unaffected

- An old client keeps working: a box now sends a small "still here" message while a `club box run` command runs, which an old client skips, and it only expects answers from a client that has sent one.

## v1.19.2

### Improved

- If you're signed in, clubhouse.sh now keeps a history of the sessions you start or join, for 90 days after each one ends. It's shown only to you, on the "My sessions" page, where you can delete it.

## v1.19.1

### Improved

- `--mirror` and the form's "github backup" now refuse an `https://` address with a user name or password in it, and tell you to set `GITHUB_TOKEN` instead. `ssh://git@github.com/org/repo.git` now works as a backup address too.
- The merge and error-fix agents can now look around your project, change several files for one fix, and run the project's checks before they finish. They work in a temporary copy of the project, inside your agent CLI's own sandbox, as the setup agent does. Before, club only sent them text and used the text they sent back. They still work that way if the sandbox can't start on your machine; `club doctor` says which applies.
- club's sandboxes now hide more of your saved logins. A project's installs, dev server, migrations and seeds, and the agents club runs, can't read your RubyGems, Bundler, Composer, cargo, Poetry or uv logins, and those agents can't read your Cloudflare (`wrangler`) login either. If a Bundler, Composer, cargo, Poetry or uv install fails and you have such a login, club names the environment variable to set instead.
- Connections between machines in a session hold up better when many arrive at once.

### Fixed

- `club box run` now exits as soon as the command on the box finishes, with that command's exit code. Before, it could stay open until its own input closed, so a script or coding agent running it hung, and every failure came back as exit code 1. A box started by an older version of `club` can still keep it open.
- Running `club conductor` on the machine that is already merging a session's work no longer stops its merges. Before, everyone's changes could stay out of main until that machine left the session or restarted `club`.
- `club dev` and the session's site now work when the dev server listens only on IPv6 localhost (`[::1]`), as Vite does by default on a Mac. Before, `club dev` never printed its URL and teammates couldn't open the site. If no port turns up within 30 seconds, `club dev` now says so and keeps waiting.
- The first `pnpm install` or Docker Compose build that club runs now works on a computer that has never used pnpm or Docker. Before, it could fail inside the sandbox because a folder was missing.
- `kill` and `club leave` from another terminal now stop a `club` that shows its console: it leaves the session and gives you your terminal back. Before, it could hang until `kill -9`. Killing `club` while its start or join form is open now starts nothing.
- When club stops an agent it was running, for example because you left the session, the commands that agent had started now stop too. Before, they could keep running in the background.

## v1.19.0

**Update everyone in your sessions to this version.** In v1.18.1 and older, sharing a repo, or starting from one with `--seed`, could replace the `main` branch of its GitHub `origin` with the session's, and drop commits the session didn't have. It could happen when `GITHUB_TOKEN` or `GH_TOKEN` was set on whichever machine was serving the session's git, not only on the one that shared it. Now club never pushes to a repo's `origin` unless you name it as the backup. A GitHub backup is used only when you ask for it, and it never overwrites commits.

Run `club update` on every machine. If you installed club with npm, run `npm install -g clubhouse.sh@latest` instead, and if you use npx, run `npx clubhouse.sh@latest`. End any session that was started on an older version with `club end`, then share again. If commits are missing from `main` on GitHub, any clone that had them still does.

### New

- `npx clubhouse.sh` and `club` now open the same form straight away. In a git repo it offers to share that repo, start a new session in a new repo, or join a live session; anywhere else it offers the last two. Before, `npx clubhouse.sh` read through the whole folder first, which could take a minute in a big one.

### Fixed

- Leaving a session now tries again for about a second if the first attempt fails. Before, one failed attempt could leave you listed as still in the session, with nothing in the log to say so.
- `club share` in your home folder now stops straight away and says to go into a project folder. Before, it read through everything in your home folder first.
- A repo whose `origin` is a folder, or an SSH address that isn't GitHub's, can now be shared. Before, `club share` stopped with an error.

## v1.18.1

### Fixed

- `club box add` on a running session now moves it onto the box with everyone's synced work. Before, the box couldn't copy the project, and the session's git stopped for about a minute. If the box can't start, the command says why and the session carries on where it was. The machine serving the session's git needs this version too: if it runs an older one, `club box add` is refused and says to run `club update` there.
- After this machine briefly loses touch with the session's git, `club pull` and `club sync` pick up teammates' merged work again within a few seconds of reconnecting. Before, they could keep giving you an old main for up to a minute.
- On a control plane without a relay, `club sync` works on the machine that takes over a session's git when the machine serving it leaves. Before, it kept trying to reach the machine that had left.

## v1.18.0

### New

- `club dev` runs your branch's dev server, with the changes you haven't synced yet, inside the same sandbox as the session's dev server, and prints its local URL. It installs dependencies first when they're missing, and Ctrl+C stops everything it started.
- club now installs Anthropic's sandbox (srt) by itself on macOS and Linux and runs your project's dev server, installs, migrations and seeds inside it, so your teammates' code can't read your SSH keys, credentials or other private files. Projects still reach the internet, local databases and Docker, and `pip install` and `bundle install` work as before. If the sandbox can't run on your machine, club says why and runs them without it; `club doctor` shows which applies. A project that uses Docker can still reach the rest of your machine through it. To turn it off, start club with `--sandbox off` (or set `CLUB_SANDBOX=off`).

### Improved

- The session's merge and fix agents can no longer change files on your machine themselves: Claude Code and Grok run with no tools, and Codex runs in its read-only sandbox. The setup agent runs inside your agent CLI's own sandbox, with your credential folders hidden from it. If that sandbox can't start on your machine, club says so once and runs setup without it. If your Claude Code or Codex is too old for this, club tells you and gives you the command to update it. Codex no longer runs your own Codex hooks during club's runs.
- When the merger resolves a conflict, it now works in a separate copy of the project, so the app you see while it works never shows half-merged files. Fixing a dev-server error no longer holds up merges, and a resolution that still has conflict markers in it is refused instead of reaching main.

### Fixed

- club now reads and writes project files that are links written as a full path (like `/Users/me/app/docs/notes.md`) to another file in the same project, instead of refusing them. Relative links already worked, and links that leave the project are still refused.
- Stopping club while it installs your project's dependencies, or runs its migrations, now stops everything they started, instead of leaving downloads or package scripts running in the background. An install that asks for input, like a password for a private package, now fails right away with that tool's own message instead of waiting with nothing on screen.
- When a project's CLAUDE.md is a link to its AGENTS.md (or the other way round), club now writes the session instructions into that one file instead of sometimes replacing them with a short pointer, which left agents without the steps to share their work. A project already hit by this gets the instructions back the next time club writes them.
- When a member's work was merged into the session, the feed in the live session console could show the same merge two or three times, the extra ones saying "clean, no AI needed" even when an AI had resolved a conflict. Each merge now shows once.

## v1.17.17

### Improved

- The merge, error-fixing and setup helpers now keep their own file reads and writes inside your project folder.

## v1.17.16

### Fixed

- When the session's git moved and the old host was slow to let go, git could be left with nobody serving it, so nobody could sync until someone restarted. Now another member picks it up on its own as soon as the old host has let go.

## v1.17.15

### Fixed

- `club hand-off git --to <member>` now actually moves git to the member you name. Before, the hand-off often bounced straight back and `club services` kept showing the old member on git.

## v1.17.14

### Fixed

- Work you synced just before the session's host changed now reaches main, even if you had already left. Before, it could stay off main until you synced again, and someone who rejoined after a host change could start from an out-of-date copy of their own work.

## v1.17.13

### Fixed

- `club sync` no longer gets stuck after you resolve a conflict by keeping your own version. Before, every later `club sync` failed with "You have not concluded your merge".

## v1.17.12

### Fixed

- In a session started with `club share`, the error-watcher now notices a dev server that stops answering or answers with a server error, and starts a fix after a few seconds. Before, it only reacted to errors in the dev server's output. In any session, it no longer acts on this in the first three minutes, while the dev server may still be installing or starting.

## v1.17.11

### Fixed

- `club box add` no longer warns that the box runs a different version of club when the two match, and `--require-version-match` no longer refuses a box that is on the same version.

## v1.17.10

### Fixed

- In a `club share` session, the error watcher no longer starts a fix agent for a dev server that is running fine. v1.17.9 could do this on machines where `<pin>.club.localhost` doesn't resolve.

## v1.17.9

### Fixed

- The `install` and `dev` commands in `.club/run.json` (and `--install`/`--dev`) now run as shell commands, so `&&`, `||`, pipes, parentheses, redirects and quotes work. Before, a line like `python3 -m venv .venv && .venv/bin/pip install -r requirements.txt` was split on spaces and failed.
- In a `club share` session, the error watcher now notices a dev server that stops answering or returns server errors without logging anything, and starts a fix. It used to miss these whenever the conductor started before the dev server's address was published.

## v1.17.8

### New

- `club doctor` checks this machine, and the setup screen of `club`, `club share` and `club join` now says once when the session's merge agent here would run without a sandbox, why, and what would fix it (a missing package, Node too old, user namespaces blocked). Set `CLUB_SANDBOX=off` to turn the sandbox off on purpose; the session works either way.
- On Linux, `club`, `club share` and `club join` offer once to install Anthropic's sandbox (srt) for the session's merge agent, into club's own folder, checked against its published hash. Scripted runs install it only with `--sandbox install` or `CLUB_SANDBOX=install`, `--sandbox off` declines it for this machine, and a failed or slow install never holds up the session.

## v1.17.7

### Improved

- On Linux, when Anthropic's sandbox (`srt`) is installed and works on your machine, the session's merge agent now runs Claude Code inside it, so code from teammates can't make it read your SSH keys or cloud credentials, write outside its own checkout, or reach your local network. Without `srt` nothing changes; on macOS, and for Grok, the merge agent still runs without a sandbox for now.

## v1.17.6

### Improved

- `club sync` stops before sending a change of more than 4000 files or 40 MiB, and lists the biggest folders so you can ignore them. `club sync --force` sends it anyway.

### Fixed

- `club sync` no longer sends game-engine and mobile build caches to your team: Godot's `.godot/`, Unity's `Library/`, `Temp/`, `Logs/`, `Obj/` and `UserSettings/`, Xcode's `DerivedData/` and `xcuserdata/`, CocoaPods' `Pods/`, Gradle's `.gradle/`, Flutter's `.dart_tool/` and Expo's `.expo/`. It skips them without changing your `.gitignore`.
- The error-watcher no longer starts a fix agent while a project installs and boots for the first time, or when the dev server only prints its normal startup lines. When it does step in because the dev server stopped answering, it now says why instead of "ERROR: unknown".

## v1.17.5

### Improved

- Every agent's instructions now cover projects with no dev server, such as games and mobile apps: they check their work the way the project normally runs and report what changed, instead of looking for a site that never exists.
- When a project's dev command finishes on its own (a build or an export rather than a server), club now says so after the second clean exit and stops restarting it. Before, it restarted it until it gave up, as if the server kept crashing.

### Fixed

- `club brief "…"` on a session whose project already has files, web apps included, now only publishes the brief for every agent; the setup agent no longer reworks the project from it. Before, setting a brief later started the setup agent, which could add a web server to a game or mobile app. On an empty session, the setup agent still builds the project from the brief.
- `club dev-setup` on a project with no dev command, such as a game or a mobile app, now says the project has no dev server and to run it the way it normally runs. Before, it still told you port 3000 and http://localhost:3000 were yours.
- Starting a session on a game, a native mobile app or a program that serves no web page no longer gets a made-up web server added to it. Before, the setup agent added Node and a `dev` script to every project, even a Godot game.
- On a project with no dev command, such as a game or a mobile app, `club site` now says the project has no dev server and exits 0, and the console's site line reads "none (project has no dev server)". Before, both said there was "no dev server yet", and `club site` failed as an error.

## v1.17.4

### Fixed

- Taking over a session now names its runtime on the first line (`project: python … — starting session`). Before, a takeover printed just "starting session".

## v1.17.3

### New

- `club <pin>` and `npx clubhouse.sh <pin>` now join that session, the same as `club join <pin>`. Before, they failed with "unknown command".

### Fixed

- When you host a session, the first line now names your project's runtime (or none, for a project that needs no runtime). Before, it named whichever toolchain your laptop had first, so a Python project could say "detected node".
- Right after `club share`, the dev server no longer reports that you don't have the project's runtime when you do. Before, the first check could say "no python" for a few seconds.

## v1.17.2

### Fixed

- Stopping `club` with Ctrl-C now waits for the git work it started to stop cleanly. Before, a git copy could keep running in the session folder after `club` had exited.

## v1.17.1

### Improved

- When a teammate on an older `club` can't be picked to run the dev server, `club services` now says their version can't tell which toolchains they have and suggests `club update`. Before, it said they didn't have the toolchain at all.

### Fixed

- The session's dev server now goes to a teammate who has the toolchain your project uses, such as Python for a FastAPI app, even if their laptop also has Node. Before, it went by whatever the person who started the session had installed first, and a project with no dev server could show "no online member has node".

## v1.17.0

### Fixed

- A teammate who has several toolchains installed, such as both Node and Python, can now run the session's dev server for a project in any of them. Before, only the first one `club` found on their laptop counted.

### Additive — an already-installed client is unaffected

- An old client keeps working: a member's capability still carries its default runtime, the new runtimes list is optional, and an old client that sends only its one runtime is still matched on it.

## v1.16.4

### Fixed

- Projects in Python (FastAPI, Django, Flask), PHP (Laravel, Symfony), Ruby (Rails, Sinatra), Rust, Bun and Expo now get a session dev server without writing `.club/run.json` by hand, so `club site` serves them. A dev command in `run.json` can also use `$PORT`, which `club` fills in with the session's port.
- When `club sync` can't merge and then can't put your folder back the way it was, it now prints a warning saying so. Before, it said nothing was changed even when the undo had failed.

## v1.16.3

### Improved

- Claude Code plugin: new `/club:start` shares the repo you're in, or starts a fresh session after asking what you're building (one line or a starter), so your team's agents know the goal from the start.
- Claude Code plugin: auto-sync now works in a folder you shared with `club share`. If a session is running but Claude was started somewhere else, Claude says so in one line and tells you the one command to fix it.
- Clearer plugin install steps: send each `/plugin` command as its own message. Update an existing install with `/plugin marketplace update clubhouse`.

### Fixed

- `club pull` now works in a folder you shared with `club share`: it brings your teammates' merged work in without publishing anything of yours. Before, it said "not in a session". With the plugin, this happens each time Claude starts there.

## v1.16.2

### Fixed

- `npx clubhouse.sh --no-console` (and `--once`) now starts a session, as the agent help says. Before, it failed with "unknown flag". `npx clubhouse.sh` on its own, or with `club share`'s flags, still shares the folder you're in.

## v1.16.1

### Fixed

- `club sync` in a folder you shared now brings back your teammates' merged work. Before, it said it had, but the folder stayed where it was. It now only says so when it actually brought something in.

## v1.16.0

### New

- **Join and sync a Clubhouse session from inside your coding agent, without installing club first.** Clubhouse is now a plugin for Claude Code, Grok Build and Codex. In Claude Code: `/plugin marketplace add NWylynko/clubhouse-cli`, then `/plugin install club@clubhouse`.
  - `/club:join <PIN>` joins a session, and `/club:sync` syncs your work.
  - In a session's work tree, it pulls when your agent starts and syncs when each turn ends. If either fails, you see club's error.
  - It runs club through `npx clubhouse.sh`, so it needs only Node 18+.
  - Codex: the plugin's skill has the agent pull and sync itself (Codex runs no plugin hooks for directory installs). Cursor: use the CLI.

### Improved

- **`what-is-recorded.md` says how long an ended session is kept.** The operator sees who started an ended session for 7 days.

## v1.15.2

### Fixed

- **Your project's git hooks no longer get in the way of `club sync`.** In projects with husky, lint-staged or commitlint, club's own behind-the-scenes commits used to run your hooks. A slow hook slowed every sync, and a strict one (like commitlint rejecting club's commit message) made `club sync` fail on a commit you never wrote. Club's own commits now skip your hooks. The one commit you ask for, the first commit `club share --commit-first` makes, still runs them. If a hook stops it, `club share` tells you which hook, shows what it said, and how to get past it.
- **Ending a session right after starting it no longer crashes club.** A timing bug could make the host's `club` crash when a session's git server shut down just after it started.

## v1.15.1

### Improved

- **A new app comes finished.** The setup agent doesn't leave TODO comments, "lorem ipsum" or "not implemented" stubs. If part of your idea has to wait, it says so in one line ("left for the team: …") when setup finishes, instead of hiding it in the code.
- **`club end` says what really happens.** Ending a session disconnects everyone, and nobody can join until a member brings it back with `club resume <pin>`, within 30 days. The same PIN comes back, and everyone else knocks again.

### Fixed

- **A coding agent shares a repo in one step.** `club share` (and `npx clubhouse.sh`) run by an agent now starts the session in the background on its own and prints the join link. It doesn't stop with a list of questions any more. When only a person can answer (which branch, or whether to commit first), it says exactly what to ask and the one command to run after. The session's log goes to `~/.club/logs`, not into your project.
- **`club sync` no longer sends stray files to your team.** In a folder you shared, it sends your commits, your edits to tracked files, and new files you've `git add`ed. Other new files (logs, scratch files, build output) stay on your machine, and `club sync` lists them so you can add the ones you meant to share.
- **No more false "node: not found".** Projects with git hooks (husky, lint-staged, commitlint) failed with "node: not found" when Node came from Homebrew, nvm, fnm, volta or asdf. That broke `club share` and `club sync`. Club's git now runs your hooks with your own PATH.
- **A new app is built once.** On the new-app path, setup could start a second time right after it finished and change the finished project. Now it runs once.
- **`club update` on an npm install tells you the right command.** It used to say it updated and then keep running the old version. Now it names `npm install -g clubhouse.sh@latest` instead of pretending to update, and so does the "a newer club is out" reminder.
- **Hints you can actually run after `npx clubhouse.sh`.** If you came in through `npx clubhouse.sh`, every next-step hint now says `npx clubhouse.sh <verb>` (for example `npx clubhouse.sh sync`), not a `club` command you don't have.

## v1.15.0

### New

- **`club share`: share the repo you're in with your team in one step.** Run it in your project folder. It starts a session from your committed work, with its history, leaves out `.env` and other secret files (and lists them), and prints a join link for the team chat. A coding agent gets every question with its default and the exact command to run, so it never gets stuck on a prompt.
- **Keep working in your own folder.** After `club share`, run `club sync` right there when you're ready. Your changes go to the team, and teammates' merged work comes back into your folder. Uncommitted edits stay uncommitted, and nothing is ever reset or thrown away. If a teammate changed a file you're still editing, it stops and tells you which.
- **`club box add` with no target** moves a running session onto a hosted box, so it keeps running when every laptop closes. The join link stays the same.
- **`npx clubhouse.sh`**: the same one-step share, with nothing to install first.

### Improved

- **Your own `AGENTS.md` and `CLAUDE.md` are kept.** Club adds its instructions in a marked section instead of replacing the file.

## v1.14.0

### Additive — an already-installed client is unaffected

- An old client keeps working: a claim may carry revive, which only `club resume` sends, and a claim without it is handled as before.

## v1.13.0

### Additive — an already-installed client is unaffected

- An old client keeps working: a claim may now carry the claimer's capability and whether it serves dev, and the control plane hands a returning box the dev lease in the same takeover that gives it git; a claim without them behaves as before.

## v1.12.0

### Additive — an already-installed client is unaffected

- An old client keeps working: the session snapshot gains an optional demo field and the control plane gains PUT /v1/sessions/{pin}/demo, demo.on and demo.off events and a demo-mode merge refusal reason, all of which an old client never sends and ignores when it reads them — though while demo mode is on, a new merger holds an old client's sync until demo mode is off.
- An old client keeps working: the control plane now appends a session.ended event when a member ends the session, which an old client logs as an unknown event kind and ignores, and its member secret simply stops working as it always did when a session expired.

## v1.11.0

### Additive — an already-installed client is unaffected

- An old client keeps working: the merger may publish a `merge.refused` event (branch, sha, reason, files) when it will not merge a conflicting branch, and an old client shows it as an unknown event or ignores it.

## v1.10.0

### Additive — an already-installed client is unaffected

- An old client keeps working: a session can name `grok` as an agent harness, and an old client that reads one runs that role mechanically, as it does for any harness it does not have.
- An old client keeps working: `/healthz` also answers `boxes` (`available`, `full` or `off`) and a `boxesReason`, which it ignores.

## v1.9.0

### Additive — an already-installed client is unaffected

- An old client keeps working: its pending frame now carries a withdrawToken it ignores, it never calls the new DELETE /v1/sessions/{pin}/redeem/{requestId} withdraw route, a knock it abandons still lapses after StreamSilentAfter and can no longer be accepted once it has, and its feed shows the new member.withdrawn session event by its raw kind.
- An old client keeps working unchanged: it never calls the new /v1/auth/* routes, never sends X-Club-Account, and ignores the new verified and accountName fields on a member.

## v1.8.0

### Additive — an already-installed client is unaffected

- An old client keeps working: a host with a durability mirror now publishes `mirror.failed` (one fixed reason code: `auth_failed`, `no_token`, `network`, `rejected` or `unknown`, plus an optional attempt count and since-timestamp) and `mirror.recovered` session events, which an old client's feed shows by their raw kind and otherwise ignores.

## v1.7.0

### Additive — an already-installed client is unaffected

- An old client keeps working: a claim may carry the id of the starter the session began from, which an old client never sends.

## v1.6.0

### Additive — an already-installed client is unaffected

- An old client keeps working: a managed box now POSTs what it is doing and any abuse flags to a new route, /v1/sessions/{pin}/box/report, which no already-installed client calls, and no existing route or field an old client uses has changed.

## v1.5.0

### Additive — an already-installed client is unaffected

- An old client is unaffected: the control plane gains POST /v1/feedback, which only `club feedback` calls, and it answers even clients below the version floor.

## v1.4.0

### Breaking — an already-installed client stops working

- floor v1.4.0 — An old client is refused: the binary is `club`, its home is `~/.club`, every env var is `CLUB_*`, every header is `X-Club-*`, session addresses are `club://`, and the deployment lives at `*.clubhouse.sh` — so a `slopball` binary has nothing here it can talk to; reinstall from clubhouse.sh.

## v1.1.0

### Additive — an already-installed client is unaffected

- An old client keeps working: `POST /v1/sessions/{pin}/box/boot-failed` is a new route only a managed box calls, and a box that never calls it fails exactly as it did before.
- An old client keeps working: the session feed gains a `box.failed` event and a `restart` flag on `box.requested`, and `member.left` now carries the member's name and role — an old console renders the new kind as its raw name and ignores the new fields, exactly as it does today.
- An old client keeps working: a lease it reads back may now carry a startFailure it ignores, the `start-failed` release is a route it never calls, and the leases table only gained nullable columns — so the previous release still boots against the new schema.

## v0.3.0

### Additive — an already-installed client is unaffected

- An old client keeps working: the telemetry ingest still records an envelope that names no build, and stores it as a null version.

## v0.2.0

### Additive — an already-installed client is unaffected

- An old client keeps working: the member documents it decodes now carry a `version` field it ignores, and the control plane records a blank version for it because it sends no `X-Club-Version` header.
