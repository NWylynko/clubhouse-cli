"use strict";

const fs = require("node:fs");
const os = require("node:os");
const path = require("node:path");
const { spawnSync } = require("node:child_process");

function readInput() {
  return JSON.parse(fs.readFileSync(0, "utf8"));
}

function real(p) {
  try {
    return fs.realpathSync(p);
  } catch {
    return path.resolve(p);
  }
}

function readJSON(file) {
  try {
    return JSON.parse(fs.readFileSync(file, "utf8"));
  } catch {
    return null;
  }
}

function sessionsRoot(env) {
  return path.join(env.CLUB_HOME || path.join(os.homedir(), ".club"), "sessions");
}

function pins(env) {
  try {
    return fs.readdirSync(sessionsRoot(env), { withFileTypes: true }).filter((e) => e.isDirectory()).map((e) => e.name);
  } catch {
    return [];
  }
}

function inside(dir, p) {
  const rel = path.relative(dir, p);
  return rel === "" || (!rel.startsWith("..") && !path.isAbsolute(rel));
}

// Where the hooks sync, by the rules club itself uses: $CLUB_PIN or a folder
// under sessions/<pin>/ (resolvePin in cli/verbs.go), or a folder `club share`
// shared, recorded as sessions/<pin>/source.json (share.FindSource).
function sessionHere(cwd, env = process.env) {
  if (env.CLUB_PIN) return { kind: "work", pin: env.CLUB_PIN };
  const root = real(sessionsRoot(env));
  const here = real(cwd);
  const rel = path.relative(root, here);
  if (rel !== "" && !rel.startsWith("..") && !path.isAbsolute(rel)) {
    return { kind: "work", pin: rel.split(path.sep)[0] };
  }
  let best = null;
  for (const pin of pins(env)) {
    const file = path.join(root, pin, "source.json");
    const src = readJSON(file);
    if (!src || !src.dir || !inside(real(src.dir), here)) continue;
    const mtime = fs.statSync(file).mtimeMs;
    if (!best || mtime > best.mtime) best = { kind: "shared", pin, dir: src.dir, mtime };
  }
  return best && { kind: best.kind, pin: best.pin, dir: best.dir };
}

function alive(pid) {
  if (!(pid > 0)) return false;
  try {
    process.kill(pid, 0);
    return true;
  } catch (e) {
    return e.code === "EPERM";
  }
}

// Sessions running on this machine that someone is in, newest first: the same
// test as session.StatusOf's "admitted".
function activeSessions(env = process.env) {
  const root = sessionsRoot(env);
  const out = [];
  for (const pin of pins(env)) {
    const live = readJSON(path.join(root, pin, "live.json"));
    if (!live || !alive(live.pid)) continue;
    if (live.state !== "admitted" && !live.readyAt) continue;
    const src = readJSON(path.join(root, pin, "source.json"));
    const folder = (src && src.dir) || live.workTree || path.join(root, pin, "work");
    out.push({ pin, folder, startedAt: live.startedAt || "" });
  }
  return out.sort((a, b) => (a.startedAt < b.startedAt ? 1 : -1));
}

function shellPath(p) {
  const home = os.homedir();
  const shown = inside(home, p) && p !== home ? "~/" + path.relative(home, p) : p;
  return /^[\w@%+=:,./~-]+$/.test(shown) ? shown : "'" + p.replace(/'/g, "'\\''") + "'";
}

function startHere(s) {
  return `exit Claude, then run \`cd ${shellPath(s.folder)} && claude\``;
}

function notice(s) {
  return `Clubhouse session ${s.pin} is running, but Claude isn't in its folder, so nothing here syncs to it. To sync automatically, ${startHere(s)}.`;
}

function club(cwd, args) {
  const r = spawnSync("npx", ["clubhouse.sh", ...args], { cwd, encoding: "utf8", stdio: ["ignore", "pipe", "pipe"] });
  if (r.error) return { ok: false, output: `npx clubhouse.sh ${args[0]}: ${r.error.message}` };
  return { ok: r.status === 0, output: (r.stdout + r.stderr).trim() };
}

module.exports = { readInput, sessionHere, activeSessions, notice, startHere, club };
