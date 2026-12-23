"use strict";

const test = require("node:test");
const assert = require("node:assert");
const crypto = require("node:crypto");
const fs = require("node:fs");
const http = require("node:http");
const os = require("node:os");
const path = require("node:path");
const { spawn } = require("node:child_process");

const club = require("../lib/club.js");

const FAKE = "#!/bin/sh\necho \"args:$* invoked:$CLUB_INVOKED_AS\"\nexit 7\n";
function runNode(args, env) {
  return new Promise((resolve, reject) => {
    const child = spawn(process.execPath, args, { env });
    let stdout = "";
    child.stdout.on("data", (d) => (stdout += d));
    child.stderr.resume();
    child.on("error", reject);
    child.on("close", (status) => resolve({ status, stdout }));
  });
}

const sha = (b) => crypto.createHash("sha256").update(b).digest("hex");

function release(t, { sums, body = FAKE } = {}) {
  const name = club.asset();
  const hits = [];
  const server = http.createServer((req, res) => {
    hits.push(req.url);
    if (req.url === "/" + name) return res.end(body);
    if (req.url === "/SHA256SUMS") return res.end(sums ?? `${sha(body)}  ${name}\n${"0".repeat(64)}  club-other-arch\n`);
    res.statusCode = 404;
    res.end();
  });
  return new Promise((resolve) => {
    server.listen(0, "127.0.0.1", () => {
      t.after(() => { server.closeAllConnections(); server.close(); });
      const home = fs.mkdtempSync(path.join(os.tmpdir(), "clubhouse-npm-"));
      t.after(() => fs.rmSync(home, { recursive: true, force: true }));
      resolve({ base: `http://127.0.0.1:${server.address().port}`, home, hits, name });
    });
  });
}

function withEnv(t, vars) {
  const old = {};
  for (const [k, v] of Object.entries(vars)) {
    old[k] = process.env[k];
    process.env[k] = v;
  }
  t.after(() => {
    for (const [k, v] of Object.entries(old)) {
      if (v === undefined) delete process.env[k];
      else process.env[k] = v;
    }
  });
}

test("asset names match the release matrix", () => {
  assert.equal(club.asset("darwin", "arm64"), "club-darwin-arm64");
  assert.equal(club.asset("darwin", "x64"), "club-darwin-amd64");
  assert.equal(club.asset("linux", "arm64"), "club-linux-arm64");
  assert.equal(club.asset("linux", "x64"), "club-linux-amd64");
  assert.throws(() => club.asset("win32", "x64"), /no club release is built for win32/);
  assert.throws(() => club.asset("linux", "riscv64"), /no club release is built for riscv64/);
});

test("the release version is the package version, so npm and GitHub releases match", (t) => {
  withEnv(t, { CLUB_VERSION: "" });
  delete process.env.CLUB_VERSION;
  const pkg = JSON.parse(fs.readFileSync(path.join(__dirname, "..", "package.json"), "utf8"));
  assert.equal(club.version(), "v" + pkg.version);
  process.env.CLUB_VERSION = "1.14.0";
  assert.equal(club.version(), "v1.14.0");
});

test("no arguments opens club's form for a person at a terminal, and shares for an agent or without one", () => {
  assert.deepEqual(club.shareArgs([], true), []);
  assert.deepEqual(club.shareArgs([], false), ["share"]);
  const tty = { isTTY: true };
  assert.equal(club.someoneAtATerminal({}, tty, tty), true);
  assert.equal(club.someoneAtATerminal({ CI: "false", CLAUDECODE: "0", CODEX_SANDBOX: " " }, tty, tty), true);
  assert.equal(club.someoneAtATerminal({}, {}, tty), false);
  assert.equal(club.someoneAtATerminal({}, tty, {}), false);
  assert.equal(club.someoneAtATerminal({ CLAUDECODE: "1" }, tty, tty), false);
  assert.equal(club.someoneAtATerminal({ CI: "true" }, tty, tty), false);
});

test("only club share's flags run the one-step share; anything else is plain club", () => {
  assert.deepEqual(club.shareArgs(["--agent", "--yes"]), ["share", "--agent", "--yes"]);
  assert.deepEqual(club.shareArgs(["-y", "--branch", "main", "--host=box"]), ["share", "-y", "--branch", "main", "--host=box"]);
  assert.deepEqual(club.shareArgs(["--from", "new", "--stack", "nextjs", "--prompt", "a todo app"]), ["share", "--from", "new", "--stack", "nextjs", "--prompt", "a todo app"]);
  assert.deepEqual(club.shareArgs(["join", "abc123"]), ["join", "abc123"]);
  assert.deepEqual(club.shareArgs(["abc123"]), ["abc123"]);
  assert.deepEqual(club.shareArgs(["abc123", "--wait", "--name", "ana"]), ["abc123", "--wait", "--name", "ana"]);
  assert.deepEqual(club.shareArgs(["--version"]), ["--version"]);
  assert.deepEqual(club.shareArgs(["-v"]), ["-v"]);
  assert.deepEqual(club.shareArgs(["--help"]), ["--help"]);
  assert.deepEqual(club.shareArgs(["-h"]), ["-h"]);
  assert.deepEqual(club.shareArgs(["help"]), ["help"]);
  assert.deepEqual(club.shareArgs(["--no-console"]), ["--no-console"]);
  assert.deepEqual(club.shareArgs(["--once"]), ["--once"]);
  assert.deepEqual(club.shareArgs(["--no-console", "--prompt", "what we're building"]), ["--no-console", "--prompt", "what we're building"]);
  assert.deepEqual(club.shareArgs(["--prompt=what we're building", "--no-console"]), ["--prompt=what we're building", "--no-console"]);
});

test("downloads, verifies and caches the binary", async (t) => {
  const r = await release(t);
  withEnv(t, { CLUB_RELEASE_BASE: r.base, CLUB_HOME: r.home, CLUB_VERSION: "v9.9.9" });
  const bin = await club.ensure(() => {});
  assert.equal(fs.readFileSync(bin, "utf8"), FAKE);
  assert.ok(fs.statSync(bin).mode & 0o111, "executable");
  assert.equal(bin, path.join(r.home, "npm", "v9.9.9", "club"));
  const before = r.hits.length;
  await club.ensure(() => {});
  assert.equal(r.hits.length, before, "a verified cached binary is reused without downloading");
  fs.writeFileSync(bin, "tampered");
  await club.ensure(() => {});
  assert.equal(fs.readFileSync(bin, "utf8"), FAKE, "a cached binary that no longer matches is fetched again");
});

test("refuses a binary whose checksum does not match", async (t) => {
  const r = await release(t, { sums: `${"a".repeat(64)}  ${club.asset()}\n` });
  withEnv(t, { CLUB_RELEASE_BASE: r.base, CLUB_HOME: r.home, CLUB_VERSION: "v9.9.9" });
  await assert.rejects(club.ensure(() => {}), /refusing to run it/);
  assert.ok(!fs.existsSync(path.join(r.home, "npm", "v9.9.9", "club")));
});

test("refuses a release with no checksum for this platform", async (t) => {
  const r = await release(t, { sums: `${"a".repeat(64)}  club-other-arch\n` });
  withEnv(t, { CLUB_RELEASE_BASE: r.base, CLUB_HOME: r.home, CLUB_VERSION: "v9.9.9" });
  await assert.rejects(club.ensure(() => {}), /no entry for/);
});

test("npx clubhouse.sh with no arguments and no terminal runs club share and says how it was invoked", async (t) => {
  const r = await release(t);
  const env = { ...process.env, CLUB_RELEASE_BASE: r.base, CLUB_HOME: r.home, CLUB_VERSION: "v9.9.9", npm_command: "exec" };
  const out = await runNode([path.join(__dirname, "..", "bin", "clubhouse.js")], env);
  assert.equal(out.status, 7, "the exit code is club's");
  assert.match(out.stdout, /args:share invoked:npx clubhouse\.sh/);
  const pass = await runNode([path.join(__dirname, "..", "bin", "club.js"), "join", "abc123"], env);
  assert.match(pass.stdout, /args:join abc123 invoked:$/m, "the club bin is plain club");
  const start = await runNode([path.join(__dirname, "..", "bin", "clubhouse.js"), "--no-console", "--prompt", "x"], env);
  assert.match(start.stdout, /args:--no-console --prompt x invoked:npx clubhouse\.sh/, "root start flags start a session like club does");
});

test("npx clubhouse.sh <pin> and npx clubhouse.sh join <pin> both hand club the PIN to join", async (t) => {
  const r = await release(t);
  const env = { ...process.env, CLUB_RELEASE_BASE: r.base, CLUB_HOME: r.home, CLUB_VERSION: "v9.9.9", npm_command: "exec" };
  const bin = path.join(__dirname, "..", "bin", "clubhouse.js");
  const bare = await runNode([bin, "a9wdub"], env);
  assert.match(bare.stdout, /^args:a9wdub invoked:npx clubhouse\.sh$/m, "club <pin> is a join (internal/flows/bare_pin_test.go)");
  const flags = await runNode([bin, "a9wdub", "--wait", "--name", "ana"], env);
  assert.match(flags.stdout, /^args:a9wdub --wait --name ana invoked:npx clubhouse\.sh$/m);
  const join = await runNode([bin, "join", "rufnfn"], env);
  assert.match(join.stdout, /^args:join rufnfn invoked:npx clubhouse\.sh$/m);
  const share = await runNode([bin], env);
  assert.match(share.stdout, /^args:share invoked:npx clubhouse\.sh$/m, "no arguments and no terminal still shares");
});

const STOPPABLE = `#!/bin/sh
echo $$ > "$CLUB_TEST_DIR/pid"
trap 'echo stopped > "$CLUB_TEST_DIR/term"; exit 0' TERM
while :; do sleep 0.1; done
`;

test("SIGTERM to npx clubhouse.sh stops club too, with club's exit code", async (t) => {
  const r = await release(t, { body: STOPPABLE });
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), "clubhouse-npm-stop-"));
  t.after(() => fs.rmSync(dir, { recursive: true, force: true }));
  const env = { ...process.env, CLUB_RELEASE_BASE: r.base, CLUB_HOME: r.home, CLUB_VERSION: "v9.9.9", CLUB_TEST_DIR: dir, npm_command: "exec" };
  const child = spawn(process.execPath, [path.join(__dirname, "..", "bin", "clubhouse.js"), "dev"], { env, stdio: "ignore" });
  const closed = new Promise((resolve) => child.on("close", (status, signal) => resolve({ status, signal })));
  const pidFile = path.join(dir, "pid");
  for (let i = 0; i < 200 && !fs.existsSync(pidFile); i++) await new Promise((r) => setTimeout(r, 50));
  const pid = Number(fs.readFileSync(pidFile, "utf8"));
  t.after(() => { try { process.kill(pid, "SIGKILL"); } catch {} });
  child.kill("SIGTERM");
  const { status } = await closed;
  assert.equal(status, 0, "the exit code is club's");
  assert.ok(fs.existsSync(path.join(dir, "term")), "club got the SIGTERM");
  assert.throws(() => process.kill(pid, 0), /ESRCH/, "club is not left running");
});
