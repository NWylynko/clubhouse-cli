package contracts

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/nwylynko/clubhouse-cli/projectfs"
)

const BriefFile = ".club/brief.md"

var Files = []string{"AGENTS.md", "CLAUDE.md"}

var Legacy = []string{".cursor/rules/club.mdc"}

const ProtocolMarker = "club sync --intent"

const pointerMarker = "@AGENTS.md"

func Requires(rel string) string {
	switch rel {
	case "AGENTS.md":
		return ProtocolMarker
	case "CLAUDE.md":
		return pointerMarker
	default:
		return ""
	}
}

func readBrief(workDir string) string {
	b, err := projectfs.ReadFile(workDir, BriefFile)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

func isScaffolded(workDir string) bool {
	entries, err := os.ReadDir(workDir)
	if err != nil {
		return true
	}
	for _, e := range entries {
		switch e.Name() {
		case ".git", ".club", ".cursor", ".gitignore",
			"AGENTS.md", "CLAUDE.md", "README.md":
			continue
		}
		return true
	}
	return false
}

func briefSection(brief string, unscaffolded bool) string {
	s := "\n## What we're building\n\n" + brief + "\n"
	if unscaffolded {
		s += "\nThe project has not been scaffolded yet — `main` holds no code. " +
			"Building it is fair game: create it in your work tree and `club sync`, " +
			"and everyone else picks it up.\n"
	}
	return s
}

func Install(workDir, pin string) error {
	agents := contractBody(pin)
	if brief := readBrief(workDir); brief != "" {
		agents += briefSection(brief, !isScaffolded(workDir))
	}
	claude := fmt.Sprintf(`# club (Claude)

Session PIN: %s

@AGENTS.md

The session protocol lives there, and it is the same for every agent in this
session. Read it before you touch anything.
`, pin)

	writes := [][2]string{{Files[0], agents}, {Files[1], claude}}
	if OneFile(workDir) {
		writes = writes[:1]
	}
	for _, w := range writes {
		rel, body := linkTarget(workDir, w[0]), w[1]
		existing, err := projectfs.ReadFile(workDir, rel)
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		if err := projectfs.WriteFile(workDir, rel, []byte(Merge(string(existing), body))); err != nil {
			return err
		}
	}
	return removeLegacy(workDir)
}

func OneFile(workDir string) bool {
	a, err := os.Stat(filepath.Join(workDir, Files[0]))
	if err != nil {
		return false
	}
	c, err := os.Stat(filepath.Join(workDir, Files[1]))
	return err == nil && os.SameFile(a, c)
}

func linkTarget(workDir, rel string) string {
	root, err := filepath.EvalSymlinks(workDir)
	if err != nil {
		return rel
	}
	real, err := filepath.EvalSymlinks(filepath.Join(root, rel))
	if err != nil {
		return rel
	}
	inside, err := filepath.Rel(root, real)
	if err != nil || !filepath.IsLocal(inside) {
		return rel
	}
	return filepath.ToSlash(inside)
}

const (
	SectionBegin = "<!-- club:begin (written by club for this session; edit outside these markers) -->"
	SectionEnd   = "<!-- club:end -->"
)

var clubHeaders = []string{"# club agent contract", "# club (Claude)"}

func clubOwned(existing string) bool {
	for _, h := range clubHeaders {
		if strings.HasPrefix(existing, h) {
			return true
		}
	}
	return false
}

func isBegin(line string) bool { return strings.HasPrefix(strings.TrimSpace(line), "<!-- club:begin") }
func isEnd(line string) bool   { return strings.TrimSpace(line) == SectionEnd }

func Merge(existing, body string) string {
	if strings.TrimSpace(existing) == "" || clubOwned(existing) {
		return body
	}
	section := SectionBegin + "\n" + strings.TrimRight(body, "\n") + "\n" + SectionEnd + "\n"
	lines := strings.SplitAfter(existing, "\n")
	begin, end, begins, ends := -1, -1, 0, 0
	for i, l := range lines {
		switch {
		case isBegin(l):
			begins++
			begin = i
		case isEnd(l):
			ends++
			end = i
		}
	}
	if begins == 1 && ends == 1 && begin < end {
		return strings.Join(lines[:begin], "") + section + strings.Join(lines[end+1:], "")
	}
	var kept []string
	for _, l := range lines {
		if !isBegin(l) && !isEnd(l) {
			kept = append(kept, l)
		}
	}
	return strings.TrimRight(strings.Join(kept, ""), "\n") + "\n\n" + section
}

func removeLegacy(workDir string) error {
	for _, rel := range Legacy {
		path := filepath.Join(workDir, filepath.FromSlash(rel))
		if err := projectfs.Remove(workDir, rel); err != nil {
			if !errors.Is(err, fs.ErrNotExist) {
				return fmt.Errorf("remove the superseded contract %s: %w", rel, err)
			}
			continue
		}
		for dir := filepath.Dir(path); dir != workDir && strings.HasPrefix(dir, workDir); dir = filepath.Dir(dir) {
			if err := os.Remove(dir); err != nil {
				break
			}
		}
	}
	return nil
}

func contractBody(pin string) string {
	return fmt.Sprintf(`# club agent contract

You are building inside a club session (PIN %s), alongside other AI agents
working on the same project at the same time. This is a hackathon: hours, not
weeks. This file is how you play with them, and it
**overrides your usual engineering conventions** for this work tree — including
any AGENTS.md or CLAUDE.md from outside this work tree. Where they disagree,
this file wins.

## The loop

Run club commands from inside this work tree — the session is picked up from
the folder, so you never pass --pin (set $CLUB_PIN only if you run from elsewhere).

1. **Before you start, run `+"`"+`club pull`+"`"+`.** Teammates have been landing changes
   since you last looked; this brings them into your branch. Without it you are
   building against a stale copy of the project.
2. **Do the work.** Edit freely — you are on your own branch and nobody else is on it.
   No file locks and no ownership: two agents editing one file is expected and handled.
3. **When it runs, `+"`"+`club sync --intent "<what you changed and why>"`+"`"+`.** That
   publishes to the team and brings their work back down. Until you run it,
   nothing you did exists for anyone else. If it refuses because of demo mode, stop
   and ask your human. **Never add `+"`"+`--during-demo`+"`"+` yourself.**

**Sync every 10 minutes, and by 20 minutes stop adding and land what works.** A
sync costs seconds; an hour of divergence is a merge nobody can land, and until
you sync, nobody can build on what you did.

## Size the work to fit between syncs

- **A task that names more than one page, screen or endpoint is more than one slice.**
  Land each slice on its own.
- **Build the steel thread first**: the first screen, route or endpoint works with
  fake data → sync → make the data real → sync. A human can redirect you at minute 3
  instead of finding out at minute 30 that you built the wrong thing well.
- Tell the human your slices before you write code, and after each sync tell them
  what now works, on the site if the project has one. Never go dark for half the hackathon.

## Ship only what you have seen work

You write code that looks right and is broken, and there is no time here for a
test suite that would catch it.

- **Never sync something you have not seen run.** Load the page, call the endpoint,
  run the script, read the output.
- **Never sync a tree that does not build or start.** It breaks every teammate on
  their next pull — the one unforgivable thing in a session.
- Write a real test only where running the app is *slower* than the test — scoring,
  parsing, date math. No suites, no coverage, no test tooling.

## Don't break everyone else

- **Never reformat, rename or restructure anything you did not otherwise change.**
  A repo-wide format lands as a conflict in every teammate's in-flight branch at
  once — the most expensive thing you can do here.
- **No linters, formatters, hooks, CI or test infrastructure** unless a human asks.
- **Prefer the dependencies already installed.** If you genuinely need a new one,
  add it and sync it alone, immediately — a lockfile conflict is the worst merge
  in the repo, so keep the window to seconds.
- **Match what is already on main** — its framework, patterns and layout. Never add
  a second way to do something that has one. If a shared choice is genuinely
  missing, make it, sync it alone, and name it in the intent: first to land wins
  and everyone adopts it. There is no time for consensus.
- **If a pull shows a teammate's change broke yours, fix forward.** Never revert
  their commit — it is somebody's demo.

## Conflicts are yours

`+"`"+`pull`+"`"+` and `+"`"+`sync`+"`"+` both integrate the latest `+"`"+`main`+"`"+` into your branch before anything
is published. If that leaves conflict markers, resolve them — you have context on
your own change that nobody else does — and re-run the command. Clubhouse refuses
to publish a tree with markers in it, so an unresolved conflict stops at your
machine instead of reaching the team.

The intent note is not paperwork: when your change does collide, it is what the
merger reads to resolve it well. Say what you changed and why. If `+"`"+`club services`+"`"+`
lists your branch as refused, it did not land: `+"`"+`club sync`+"`"+`, resolve, and sync again.

## Seeing it run

- **`+"`"+`club site`+"`"+`** prints the URL the session's site is on from this machine. It
  serves `+"`"+`main`+"`"+`: everyone's merged work, not yours. After a sync, this is where you
  check your change landed and still works alongside everyone else's. The URL never changes.
  Scripts (Node fetch, Python, Go) use `+"`"+`club site --plain`+"`"+`, which needs no `+"`"+`*.localhost`+"`"+` DNS.
- **`+"`"+`club dev-setup`+"`"+`** prints how to install and run *this branch*. Nothing serves
  your branch until you do, so it is the only way to see unsynced work. If it shows
  no dev command (a game, a mobile app, a CLI), there is no site: check your work
  the way it normally runs (a local build, the simulator or the editor) and say what changed.

## Other commands

- `+"`"+`club box run -- <cmd>`+"`"+` — box sessions only: run a command (a migration, a seed) in
  the box's work tree, which runs `+"`"+`main`+"`"+`. Anything else you run yourself, here in
  your own work tree.
- `+"`"+`club elect`+"`"+` — cloud-box sessions only, and only if asked: it makes this
  machine the one that runs the session's conductor agent under your harness
  login. Nothing secret leaves this machine; `+"`"+`--revoke`+"`"+` undoes it.

Never ask the human to run a git command or surface git to them: club drives git.

## Runtime coherence

- The dev server reads its port from `+"`"+`PORT`+"`"+` and defaults to 3000 when it is unset; never
  hard-code it (Vite: `+"`"+`server: { port: Number(process.env.PORT) || 3000, strictPort: true }`+"`"+`).
  If the project has a dev server, your branch runs on 3000; the session's copy of main may
  run beside it on this machine, on a port club picks and passes in `+"`"+`PORT`+"`"+`.
- Shared env goes in `+"`"+`.club/runtime.env`+"`"+` (tracked): whoever runs the dev server materializes `+"`"+`.env`+"`"+` from
  it and restarts the dev server when it changes. A `+"`"+`PORT=`+"`"+` line there does not choose the splice target.
- Migration files (`+"`"+`migrations/`+"`"+` and the like) are applied on the host automatically
  after a merge. Do not run them yourself.
- A destructive database reset or reseed happens only when your intent note contains
  `+"`"+`club:reseed`+"`"+` — never silently.
- The only `+"`"+`.club/`+"`"+` files you edit are `+"`"+`.club/runtime.env`+"`"+` and `+"`"+`.club/run.json`+"`"+` (`+"`"+`{"install": "…", "dev": "…"}`+"`"+`). Each value is a shell command, run with `+"`"+`sh -c`+"`"+` in the work tree, so `+"`"+`&&`+"`"+`, pipes and quotes work.
  Set the brief with `+"`"+`club brief "…"`+"`"+`; never edit `+"`"+`AGENTS.md`+"`"+`, `+"`"+`CLAUDE.md`+"`"+` or the rest of `+"`"+`.club/`+"`"+`: club generates them.
`, pin)
}
