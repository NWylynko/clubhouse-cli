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

// The same rule as resolvePin in cli/verbs.go: $CLUB_PIN, or a folder under
// $CLUB_HOME/sessions/<pin>/.
function inSession(cwd, env = process.env) {
  if (env.CLUB_PIN) return true;
  const home = env.CLUB_HOME || path.join(os.homedir(), ".club");
  const rel = path.relative(real(path.join(home, "sessions")), real(cwd));
  return rel !== "" && !rel.startsWith("..") && !path.isAbsolute(rel);
}

function club(cwd, args) {
  const r = spawnSync("npx", ["clubhouse.sh", ...args], { cwd, encoding: "utf8", stdio: ["ignore", "pipe", "pipe"] });
  if (r.error) return { ok: false, output: `npx clubhouse.sh ${args[0]}: ${r.error.message}` };
  return { ok: r.status === 0, output: (r.stdout + r.stderr).trim() };
}

module.exports = { readInput, inSession, club };
