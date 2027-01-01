# What Clubhouse records

This page is for someone deciding whether to run Clubhouse. It describes what the
software actually does, not what it intends to do: every claim on it is checked
against the shipped code by an automated test, so a change that made one of
these statements false would fail the build.

Read the five headline facts and stop there if that is all you need. The rest is
detail for people who want it.

---

## The five things to know

1. **Credentials are recorded verbatim.** Session keys, member secrets and
   `Authorization` headers are written to the telemetry database exactly as they
   appeared on the wire, along with the full body of every request and response.
   Two things are taken out, the operator key and a login that is part of a URL
   (both below), and there is no setting that takes out anything else. **Read
   access to the telemetry database is read access to every session's code.**
   The one exception is signing in to a Clubhouse account: sign-in requests are recorded
   without their bodies and without their `Authorization` header, and the account
   token header is left out of every recorded request (below). Those tokens last
   for months.

2. **Contents are cleared after 30 days. The basic records stay.**
   From 1 January 2027, a daily job clears the contents of records that are more
   than 30 days old, counted from when they reached the database: request
   headers, request and response bodies, log lines and the text of your agent's
   steps. It does not happen to the minute, and a backlog, such as everything
   recorded before that day, can take several days. The record itself is never
   deleted: what happened, when, in which session, and from which IP address
   (the full list is below). Until that day, everything is kept.

3. **A client sends nothing unless you turn it on.** A laptop records nothing
   until a human runs `club telemetry on`. The default is off on every
   machine, and `club telemetry status` will tell you which it is and why.
   The one exception is deliberate and requires you to type it: `club report`
   uploads one session, once, when you ask it to. `club feedback` is not
   telemetry: it sends what you type, and diagnostics only if you say yes
   (see below).

4. **An opted-in client records the SESSION, not only itself.** Clubhouse's
   narration is session-wide — other people's branches landing, merges the
   conductor performed, what each role is doing. If you turn telemetry on, you
   are recording facts about everyone in the session with you, not just your own
   machine. Your teammates are not asked.

5. **A managed box always records, regardless of what anyone chose.** A box we
   provision is our container on our hardware, and it records unconditionally. A
   *BYO* box — one you provisioned on a machine you own with `club box add` —
   inherits the setting of the laptop that ran that command, because it is your
   hardware.

---

## Where it goes

To a telemetry service run by whoever operates the control plane you are using,
into its own postgres database. The address is not configured on your machine:
the control plane tells your Clubhouse where to post, in the same reply that
tells it where the session relay is.

If you run your own control plane, that is your database and nobody else's. If
you use somebody else's, it is theirs.

## What is recorded, by name

Every record carries a timestamp, which service produced it, the version of the
software that produced it, and — where they are known — the session's pin, the
session's permanent id, and the member id of the machine involved.

**From the control plane**, for every HTTP request it serves — with four
exceptions, recorded nowhere: `/healthz`, the automated liveness probe its own
container runs every two seconds, everything under `/v1/operator/`, the
operator API's routes, `/v1/feedback`, where `club feedback` posts, and a
managed box's report about itself (all three below). Repeated requests from a
`club` that is too old are counted instead (also below):

| name | what it is |
| --- | --- |
| `control.request.open` | a request arriving: method, route, the client's IP address, **every request header**, and **the request body** |
| `control.request.close` | the same request finishing: status, duration, bytes, and **the response body** |
| `control.stream.open` / `control.stream.close` | a member holding the live session stream, and how long it lasted. No body is recorded for these |
| `control.stream.overflow` | a member that fell too far behind and had its stream ended |
| `control.broadcast` | one push to the members watching a session, with how many were listening |

**A `club` that is too old is recorded once a day, not on every try.** The
control plane refuses requests from a version below its minimum. The first
refused request from an address and version is recorded like any other. For the
next 24 hours, further ones from the same address and version are only counted,
and the next one recorded after that carries the count. The count is kept in
memory: a restart of the control plane loses it, and the next refused request is
then recorded as a first one. If very many different ones ask at the same time,
some are still recorded on every try.

**Operator routes are excluded from recording, not redacted.** Requests carry the
operator key in the `X-Club-Operator-Key` header, and headers are otherwise
recorded verbatim, so recording them would put a credential that can end any
session into the telemetry database. Their responses (every live session's
creator address) are not recorded either. The request still appears in the
control plane's own log, with its path and source address and without headers.
Every operator write is also logged there, naming what it did and to what.

A request to any other route that carries an `X-Club-Operator-Key` header is
recorded as normal, but the header's value is written as `[redacted]`. Its
presence stays visible; the value is never stored. It is the only header
treated this way.

**Sign-in requests are recorded without their credentials.** Requests under
`/v1/auth/`, where a Clubhouse account signs in, refreshes its token, signs out
and lists its machines, are recorded with their route, status, timing and
headers, but with no request body, no response body, and no `Authorization` or
`Cookie` header. The `X-Club-Account` header, which carries an account's token,
is left out of every recorded request on every route, not written as
`[redacted]`: its presence is not recorded either.

**A login inside a URL is removed before a record is stored.** When a URL in a
recorded body, a log line or a record's other details has a user name or
password in it, that part is taken out and the rest is kept:
`https://user:password@host/org/repo.git` is stored as
`https://host/org/repo.git`. This applies to every record on this page,
whichever program sent it. It works on the text, so it has limits. These are
stored as they arrived:

- a login in a request header, or in any other field of a record;
- a login without `://` before it;
- a URL that is percent-encoded as a whole (`https%3A%2F%2F…`), or inside JSON
  that writes `/` as `\/`;
- a password with an unencoded `/`, `?`, `#`, space, quote or backslash in it;
- a login split over two records, or cut off by the size limit (below).

It can also remove text that is not a login, when an `@` follows `://` with none
of those characters in between: `ssh://git@host/…` is stored as `ssh://host/…`.

The route is recorded as a pattern (`/v1/sessions/{pin}/members/{id}/sync`),
never as the substituted path. The IP address is the one the control plane sees,
which behind a proxy is the address the proxy reports.

Your copy of Clubhouse tells the control plane which version it is, on every
request it makes. That version is kept on your membership record for as long as
the session exists — it is how the people running the service can tell whether
anyone still in a live session is running a build too old for it, before an
upgrade cuts them off mid-session — and, because every request header is
recorded, it also appears in the recorded request itself. If you turned
telemetry on, the records your own machine sends name that same version too.

If a session starts from a starter project (`club --stack nextjs`, or one picked
from the list `club` offers), the request that creates the session names that
starter's id, so the recorded request carries it. The id is always one of the
fixed list `club stacks` prints. It is never text you typed.

When a session ends, because it went idle, because a member ran `club end`, or
because the people running the service stopped it, the control plane keeps a
small record of its PIN for 30 days. It holds the PIN, when the session ended,
how it ended (`expired`, `ended` or `killed`), and what kind of box it had: none,
one of your own, or a managed box's provider and size. It never holds member
names or code, and after its first 7 days (below) it holds no machine names or
addresses either. It is there so that `club resume <pin>` can bring the
session back from a member's copy, and so that the PIN is not handed to someone
else's session in the meantime. It is deleted after 30 days, or as soon as the
session is resumed.

For the first 7 days of those 30, the record also keeps, for the operator only,
who started the session: when it started, the name of the machine that started
it, the network address it was started from, how many members it had, and, if
the person who started it was signed in, a link to their account (never its
name or email, which are looked up from the account when the operator reads
the record). These let the operator tell a session someone ran apart from one
of their own tests after it has ended. They are shown on the operator's Admin
page, read through the operator API, and are never recorded in the telemetry
database. They are deleted 7 days after the session ended, or as soon as the
session is resumed.

If a session has a durability mirror and the member serving git cannot push to
it, that member tells the control plane, and tells it again once pushes succeed, so the recorded
request carries that report. It is one code from a fixed list (`auth_failed`,
`no_token`, `network`, `rejected` or `unknown`), and at most how many attempts
have failed and since when. It is never the token, never any other credential,
never the error text and never a URL. The error itself stays on that member's
own machine, in that session's `mirror.log`.

**From the session relay**, which carries your traffic between machines:

| name | what it is |
| --- | --- |
| `relay.register` | a machine offering a service to the session, and whether it was allowed |
| `relay.connect` | a machine connecting to one, and whether it was allowed |
| `relay.splice.close` | a finished connection: how many bytes crossed it and how long it lived |

**The relay records no content**, and cannot: traffic between two machines in a
session is encrypted end to end, so the relay forwards bytes it is unable to
read. Volume and duration are all it knows.

**From your machine**, only if you turned telemetry on:

| name | what it is |
| --- | --- |
| `client.log` | every line Clubhouse prints to your terminal, with its level and which subsystem produced it |
| `client.harness` | every step your coding agent takes — what it is thinking, which tool it ran, and **the text of that step**, which routinely includes source code |

**From a managed box**, every 30 seconds while it runs — and only a managed box:

| name | what it is |
| --- | --- |
| `client.box.sample` | what the box is doing in that window: CPU use for the whole box and for each of its busiest processes (up to 20, with a count of all of them), each process's **name only**, how many outbound connections are open and how many distinct addresses they go to, how many of them go to mail ports (25, 465, 587) or common mining-pool ports (3333, 4444, 5555, 14444) and which port, bytes sent and received since the last sample, and whether anyone pushed to the session's git in the window |

**A sample never contains a command line.** The name of a process is read from
the kernel's short name for it and nothing else; the arguments a process was
started with can contain API keys and passwords, and everything recorded here is
stored verbatim, so they are not read at all. A sample also never contains the
remote addresses themselves, only their number.

**What a managed box tells the control plane.** Every 30 seconds the box also
sends that same sample to the control plane, together with any abuse flag it has
raised, so the people running the service can see the latest sample next to the
session and get a phone alert when a box looks abused. The box checks six rules
against what it just measured: the whole box above 90% CPU for ten minutes with
no git push in that time; 50 or more distinct remote addresses in five minutes;
any outbound connection to port 25 (465 and 587 are not flagged); any outbound
connection to a mining-pool port; more than 2 GB sent in an hour; and a process
whose name is on a short list of mining and scanning tools. To apply them it
looks at connections that are open, being opened, or closed within the last
minute, and keeps their remote addresses in memory for five minutes; the
addresses are never sent or recorded. The control plane keeps only the latest
sample and the latest report of each flag for each session, deletes them with the
session, and sends at most one phone push per flag per session every ten
minutes. Nothing is stopped or blocked automatically; a person decides.

This report does not depend on the telemetry setting: it is how the service
protects itself against misuse of the boxes it runs. It is recorded nowhere else.
Its route is excluded from the request recording above, because its content is
the sample already recorded once as `client.box.sample`, and recording the
request as well would store every sample three times.

A BYO box (one you set up with `club box add` on a machine you own) records no
samples and sends no report, whatever you chose: it is your machine.

**When you run `club report`**:

| name | what it is |
| --- | --- |
| `client.report` | one bundle about one session: its full state, its event history, the dev server's output, your git branch topology, the box's container log, and the tail of that session's log from your machine |

**From clubhouse.sh**, the site the installer and updater are downloaded from:

| name | what it is |
| --- | --- |
| `site.request` | one request to the site: which route it asked for (`/install.sh`, `/update.sh`, `/version`, the markdown homepage, or an invite link), the status it got, how long it took, what kind of program asked (`curl`, `wget`, Clubhouse itself, a browser, or other), the country Cloudflare's network placed it in, and, for an invite link, the session pin in that link |

This is recorded by the site whether or not you turned telemetry on, because
it happens before Clubhouse is on your machine. Clubhouse asks `/version` once
at the start of every session, so that request is recorded too. **The site
records no IP address, no request headers and no body.** The program is reduced
to one of those five words, never the full `User-Agent`. The site's other pages
are not recorded. If the telemetry service does not answer within two seconds,
that request's record is dropped and nothing counts it.

These records can wait in the telemetry service for up to about a day before
they reach its database, or longer if they can't be written then. A record the
service refuses is dropped.

## What is cleared, and what stays

From the day named at the top of this page, a job runs once a day in the
telemetry service. It takes the records that reached the database more than 30
days ago, oldest first, and stops after about five minutes. The next day's run
continues where it stopped. So contents are usually cleared 30 days after we receive
them plus up to a day, and later than that while there is a backlog or when a
run fails.

**Cleared:** the headers, the body, and every other detail of the record that is
not in the list below. For `client.log`, `client.harness` and `client.report`
the body is the log line, the text of the step and the report itself. For
`client.box.sample` it is the whole sample.

**Kept, with no end date:**

- the record's name, its times, the service and version that produced it, the
  session's pin and permanent id, and the member id;
- the IP address, method, route, status, duration and size of a request, and the
  id that ties its records together;
- the level and subsystem of a log line, whether a body was cut, and how many
  records were lost before this one;
- which service a relay record is about and how it went, which tool and what
  kind of step an agent's record is about, and the program, country and invite
  pin of a request to clubhouse.sh;
- three facts taken from the contents before they are cleared: whether the
  request reported a sync, whether it reported a merge, and which version of
  `club` joined a session;
- the date the contents were cleared.

Clearing changes the live database. The database's host can restore an earlier
state for a limited time, and that state still has the contents. We can also keep
our own backups of the telemetry and control plane databases: data deleted from
a live database, such as an ended session's PIN record, your session history or
your account, can stay in them for about 30 days more. Telemetry records go into
those backups without the contents that this job clears.

## When you run `club feedback`

`club feedback` sends what you type to the control plane you are using, which
files it as an issue in the issue tracker of whoever runs that control plane —
for the public deployment, the Clubhouse team's Linear workspace. It is not
recorded in the telemetry database: requests to `/v1/feedback` are excluded from
recording, like the operator routes. The control plane's own log notes that
feedback arrived, the id it was given and the address it came from, never its
text or your email address.

What is sent:

- **Always:** your message.
- **Only if you give one:** the email address you typed, so somebody can reply.
- **Only if you answer yes, or pass `--diagnostics`:** the fields below. They are
  printed in full, exactly as they will be sent, before you are asked.

| field | what it is |
| --- | --- |
| `cli_version` | which version of Clubhouse you are running |
| `os`, `arch` | your operating system and processor architecture |
| `telemetry` | whether telemetry is `on` or `off` on this machine |
| `current_pin` | the PIN of the session you ran it from, if any |
| `recent_sessions` | up to three other sessions on this machine active in the last seven days: their PINs and when each was last active, to the minute |
| `errors` | up to the 25 most recent warning and error lines from those sessions' logs on this machine, each cut to 300 characters, with your home directory replaced by `~`, your username by `[user]`, and any `Bearer` credential, anything after a `?` in a URL, and any run of 24 or more token-like characters replaced by `[redacted]` |

Never sent: member secrets, session keys, relay tickets, environment variables,
command lines, file contents, git data and your working directory. If it cannot
be sent, your message is kept on your machine under `~/.club/feedback/`.

## Sizes and gaps

A recorded body is capped at 64 KiB and flagged when it was cut. Delivery is
best-effort and never blocks Clubhouse: if the telemetry service is slow or down,
records are dropped rather than queued forever, and the count of what was lost
is recorded alongside the next records that arrive — so a gap in the data shows
up as a gap rather than as silence.

## What is kept on your own machine either way

Clubhouse writes each session's own log to `~/.club/sessions/<pin>/client.log`
whether or not telemetry is on. That file never leaves your machine on its own;
it exists so that `club report` has something to send if you later decide to
send one. Deleting it, or the session directory, removes it.

## If you sign in to a Clubhouse account

A Clubhouse account is optional. Nothing needs one: not joining a session, not
starting one, and not a managed box. Signing in is not telemetry and is not
affected by the telemetry setting. Sign-in itself happens on clubhouse.sh
through Clerk, the identity provider; your email address and password stay
with Clerk.

The control plane keeps, in its own database rather than the telemetry one:

- the account id Clerk gave you, and the display name your Clerk profile
  carries, refreshed each time you approve a sign-in or open your account
  page on clubhouse.sh. Never your email: a name
  that looks like an email address is stored as no name at all;
- each machine you signed in from, by the name and operating system it
  reported, and when it was last used;
- the account's tokens, stored only as a SHA-256 hash, never the token itself;
- a short record of account events: a sign-in approved, a sign-in refused
  with only the class of reason (`expired`, `issuer`, `audience`, `alg`,
  `signature`, `malformed`, `missing`, `stale` or `suspended`), a token reused, a machine signed
  out, every machine signed out at once, an account suspended or deleted, and
  every token revoked. Deleting your account removes everything on this list,
  the session history below included, except
  these events, which keep only an id that no longer leads to you. These never include a
  token, an email address or a name;
- your session history, shown only to you, on the "My sessions" page of
  clubhouse.sh. For each session you started or joined while signed in, it holds
  the session's PIN and permanent id, whether you started it, when you joined,
  when it ended, and how many people joined it. It never holds anyone's name, a
  machine name, an address or code. Each entry is deleted 90 days after its
  session ended. "Delete my history" on that page deletes all of them at once.
  It does not touch the records of ended sessions described above, which the
  operator keeps whether or not anyone was signed in.

If your copy of Clubhouse sends its account token when it creates a session,
knocks to join one, or rejoins one as itself, the control plane links that
membership to your account, in its own database. The link never decides
anything: the same requests succeed or fail the same way without it. A
machine someone invites and a managed box are never linked. Deleting or
suspending the account removes the link's effect from every session. The
account id itself is never sent to anyone but the operator (below) and is not
recorded in the telemetry database; the token header is left out as described above.

What a linked membership does show: everyone in that session sees your
account's display name and a ✓ beside your member name, and a join request
says whether the person knocking is signed in. Those two facts travel in the
same session state and events as member names do, so the telemetry database
records them the same way it records names, in the response bodies and event
payloads described above. Never your email, and never the account id.

The operator who runs the deployment sees, on its Admin page, the display name,
Clerk account id and suspension of each signed-in member of a live session, so
they can look the account up in Clerk; that page reads the operator API, whose
requests and responses are not recorded in the telemetry database. Its Realtime
page shows the same three facts beside each signed-in member, looked up from the
operator API at the moment the page shows them, by the session PIN and member id
telemetry already carries; the account is still not recorded in the telemetry
database, and a member whose session has ended shows only that member id.

## Turning it off

```
club telemetry off      # this machine sends nothing
club telemetry status   # what the current setting is, and why
```

Off is recorded as a decision, so a future version changing its default cannot
quietly re-enable you.

## What we do not do

- There is no redaction mode, no `LOG_BODIES` switch and no sampling. The two
  fixed redactions, the operator key header's value and a login inside a URL,
  are described above. What is described above is what happens.
- There is no way to read records back out of the telemetry service over HTTP.
  It accepts records and answers a health check; that is its entire interface.
- Nothing is sold, shared or sent anywhere else. It goes to one database and its
  backups, belonging to whoever runs the control plane. Only the records from
  clubhouse.sh can wait in the telemetry service first, as described above.
- Feedback is the one thing that reaches a third party, and only because you
  sent it: `club feedback` becomes an issue in the operator's Linear workspace.
