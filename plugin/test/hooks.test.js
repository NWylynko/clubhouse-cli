"use strict";

const test = require("node:test");
const assert = require("node:assert");
const fs = require("node:fs");
const os = require("node:os");
const path = require("node:path");
const { spawnSync } = require("node:child_process");

const scripts = path.join(__dirname, "..", "scripts");

function setup() {
  const tmp = fs.realpathSync(fs.mkdtempSync(path.join(os.tmpdir(), "club-plugin-")));
  const home = path.join(tmp, "club");
  const bin = path.join(tmp, "bin");
  fs.mkdirSync(bin);
  const log = path.join(tmp, "npx.log");
  fs.writeFileSync(path.join(bin, "npx"), `#!/bin/sh\necho "$PWD $*" >> "${log}"\necho "ok $2"\n`, { mode: 0o755 });
  const env = { ...process.env, CLUB_HOME: home, PATH: bin + path.delimiter + process.env.PATH };
  delete env.CLUB_PIN;
  return {
    tmp,
    home,
    calls: () => (fs.existsSync(log) ? fs.readFileSync(log, "utf8").trim().split("\n") : []),
    session(pin, { live = {}, source } = {}) {
      const root = path.join(home, "sessions", pin);
      const work = path.join(root, "work");
      fs.mkdirSync(work, { recursive: true });
      if (live) {
        fs.writeFileSync(
          path.join(root, "live.json"),
          JSON.stringify({ pid: process.pid, state: "admitted", startedAt: "2026-12-17T00:00:00Z", workTree: work, ...live }),
        );
      }
      if (source) fs.writeFileSync(path.join(root, "source.json"), JSON.stringify({ dir: source, branch: "main", two_way: true }));
      return work;
    },
    folder(name) {
      const d = path.join(tmp, name);
      fs.mkdirSync(d, { recursive: true });
      return d;
    },
    run(script, input) {
      const r = spawnSync("node", [path.join(scripts, script)], { input: JSON.stringify(input), env, encoding: "utf8" });
      return { code: r.status, out: r.stdout, err: r.stderr };
    },
  };
}

test("in a work tree: pull at start, sync at stop", () => {
  const t = setup();
  const work = t.session("abc123");
  const sub = path.join(work, "src");
  fs.mkdirSync(sub);

  const start = t.run("session-start.js", { cwd: sub });
  assert.strictEqual(start.code, 0, start.err);
  assert.match(start.out, /ok pull/);

  const stop = t.run("stop.js", { cwd: sub, last_assistant_message: "added the header" });
  assert.strictEqual(stop.code, 0, stop.err);
  assert.deepStrictEqual(t.calls(), [`${sub} clubhouse.sh pull`, `${sub} clubhouse.sh sync --intent added the header`]);
});

test("in a shared folder: says so at start, syncs at stop", () => {
  const t = setup();
  const repo = t.folder("myapp");
  t.session("abc123", { source: repo });
  const sub = t.folder("myapp/web");

  const start = t.run("session-start.js", { cwd: sub });
  assert.strictEqual(start.code, 0, start.err);
  assert.match(start.out, /shared to Clubhouse session abc123/);

  const stop = t.run("stop.js", { cwd: sub, last_assistant_message: "fixed login" });
  assert.strictEqual(stop.code, 0, stop.err);
  assert.deepStrictEqual(t.calls(), [`${sub} clubhouse.sh sync --intent fixed login`]);
});

test("elsewhere with an active session: one-line notice with the folder to start in, no sync", () => {
  const t = setup();
  const work = t.session("abc123");
  const elsewhere = t.folder("repos");

  const start = t.run("session-start.js", { cwd: elsewhere });
  assert.strictEqual(start.code, 0, start.err);
  const out = JSON.parse(start.out);
  assert.strictEqual(out.systemMessage, out.hookSpecificOutput.additionalContext);
  assert.strictEqual(out.systemMessage.split("\n").length, 1);
  assert.match(out.systemMessage, /session abc123 is running/);
  assert.ok(out.systemMessage.includes(`cd ${work} && claude`), out.systemMessage);

  const stop = t.run("stop.js", { cwd: elsewhere, last_assistant_message: "x" });
  assert.strictEqual(stop.out, "");
  assert.deepStrictEqual(t.calls(), []);
});

test("elsewhere with an active shared session: points at the shared folder", () => {
  const t = setup();
  const repo = t.folder("myapp");
  t.session("abc123", { source: repo });

  const out = JSON.parse(t.run("session-start.js", { cwd: t.folder("other") }).out);
  assert.ok(out.systemMessage.includes(`cd ${repo} && claude`), out.systemMessage);
});

test("elsewhere with no active session: silent", () => {
  const t = setup();
  t.session("dead01", { live: { pid: 2 ** 22 + 12345 } });
  t.session("wait01", { live: { state: "waiting" } });
  t.session("gone01", { live: null });
  const elsewhere = t.folder("repos");

  for (const script of ["session-start.js", "stop.js"]) {
    const r = t.run(script, { cwd: elsewhere, last_assistant_message: "x" });
    assert.strictEqual(r.code, 0, r.err);
    assert.strictEqual(r.out, "");
  }
  assert.deepStrictEqual(t.calls(), []);
});

test("where.js gives the same instruction the hook does", () => {
  const t = setup();
  const work = t.session("abc123");
  t.session("xyz789", { live: { startedAt: "2026-12-16T00:00:00Z" } });
  const elsewhere = t.folder("repos");
  const env = { ...process.env, CLUB_HOME: t.home };
  const where = (cwd, ...args) => spawnSync("node", [path.join(scripts, "where.js"), ...args], { cwd, env, encoding: "utf8" }).stdout.trim();

  const hook = JSON.parse(t.run("session-start.js", { cwd: elsewhere }).out).systemMessage;
  assert.strictEqual(where(elsewhere), hook);
  assert.match(where(elsewhere, "xyz789"), /session xyz789 is running/);
  assert.match(where(work), /Auto-sync is on/);
  assert.match(where(work, "xyz789"), /session xyz789 is running/);
  assert.match(where(elsewhere, "nope00"), /No Clubhouse session is running/);
});
