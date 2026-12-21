# `.changes/`: release notes waiting for the next release

A pull request that changes something a person using `club` can notice adds one
file here. At release time `make next-version-consume` copies every note into
`CHANGELOG.md` under the new version, as **New**, **Improved** and **Fixed**
bullets, and deletes the files. The same bullets become the GitHub release text.

## The note

`.changes/<slug>.md`, slug in `lowercase-words-with-dashes`:

```markdown
type: new

`club resume <pin>` brings back a session that expired or was ended, from the copy of its code on your machine.
```

`type:` is one of:

| type | when |
|---|---|
| `new` | something people can do now that they couldn't before |
| `improved` | something that already worked works better |
| `fixed` | something that went wrong doesn't any more |

Then a blank line, then the note: one or two plain sentences for the people
using `club`. Say what they can do now, or what stopped going wrong and what it
used to do. Name commands as they'd type them. No ticket numbers, no package
names, no internals. It is copied verbatim, so write it for that reader.

Good:

- `` `club pull` now works in a folder you shared with `club share`. Before, it said "not in a session". ``

Not a note:

- `Fix canonical lookup in pull for shared worktrees (CLUB-141).` (that's the commit message)

One file per change. Two unrelated changes in one PR get two files.

## When a PR needs one

The PR check fails when a PR changes something that ships (non-test `.go`
outside `internal/` and the tooling under `cmd/`, `scripts/install.sh`,
`scripts/update.sh`, the npm wrapper, the agent plugin) and adds no note here.
If nobody using `club` would notice the change (a refactor, a log line), put
this line in the PR description instead:

```
Release note: none
```

Tests, docs, CI and repo tooling never need a note.

## Wire changes are separate

A change to a shape an already-installed `club` can see also gets a
`.wire-changes/` entry (see [its README](../.wire-changes/README.md)). That one
is written for compatibility. This one is written for people. A change can need
both.

Both decide the release number. `make next-version` takes the larger of the
notes' bump and the wire's: a `type: new` note, or an `additive` or `breaking`
wire entry, moves the minor; anything else moves the patch. The major stays
at 1.
