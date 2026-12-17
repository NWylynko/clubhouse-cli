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
whoever made the change, also copied in verbatim. `make next-version` derives the
release number from their classes.

Releases carry no dates here. The tag has one, and git is not going to lose it.

A **breaking** bullet opens with the floor it requires — `- floor vX.Y.Z — …` —
which is the oldest release that still works. That prefix is not formatting: the
private services repo parses these lines out of whichever tag it pins, to check
that the control plane it is about to deploy already refuses everything the line
says is refused. So if you are holding an older binary, the floor on the bullet
that broke you is the version to upgrade to.

Releases before this file existed are in `git tag` only, and v1.15.0 to v1.16.3
have their notes on their GitHub releases only.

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
