"use strict";

const crypto = require("node:crypto");
const fs = require("node:fs");
const https = require("node:https");
const http = require("node:http");
const os = require("node:os");
const path = require("node:path");
const { spawn } = require("node:child_process");

const REPO = "nwylynko/clubhouse-cli";

// The asset names match scripts/install.sh, the Makefile's PLATFORMS and the
// release workflow (scripts/npm_test.go checks the three agree).
const OS = { darwin: "darwin", linux: "linux" };
const ARCH = { x64: "amd64", arm64: "arm64" };

function asset(platform = process.platform, arch = process.arch) {
  const o = OS[platform];
  const a = ARCH[arch];
  if (!o) throw new Error(`no club release is built for ${platform} (released: darwin, linux)`);
  if (!a) throw new Error(`no club release is built for ${arch} (released: x64, arm64)`);
  return `club-${o}-${a}`;
}

function version() {
  if (process.env.CLUB_VERSION) return process.env.CLUB_VERSION.replace(/^v?/, "v");
  const pkg = JSON.parse(fs.readFileSync(path.join(__dirname, "..", "package.json"), "utf8"));
  return "v" + pkg.version;
}

function releaseBase(tag) {
  if (process.env.CLUB_RELEASE_BASE) return process.env.CLUB_RELEASE_BASE.replace(/\/$/, "");
  return `https://github.com/${REPO}/releases/download/${tag}`;
}

function cacheDir(tag) {
  const home = process.env.CLUB_HOME || path.join(os.homedir(), ".club");
  return path.join(home, "npm", tag);
}

function get(url, redirects = 5) {
  return new Promise((resolve, reject) => {
    const lib = url.startsWith("https:") ? https : http;
    lib
      .get(url, { headers: { "User-Agent": "clubhouse.sh-npm" } }, (res) => {
        if ([301, 302, 303, 307, 308].includes(res.statusCode) && res.headers.location && redirects > 0) {
          res.resume();
          resolve(get(new URL(res.headers.location, url).toString(), redirects - 1));
          return;
        }
        if (res.statusCode !== 200) {
          res.resume();
          reject(new Error(`download failed: ${url} answered ${res.statusCode}`));
          return;
        }
        const chunks = [];
        res.on("data", (c) => chunks.push(c));
        res.on("end", () => resolve(Buffer.concat(chunks)));
        res.on("error", reject);
      })
      .on("error", reject);
  });
}

function expectedSum(sums, name) {
  for (const line of sums.split("\n")) {
    const [sum, file] = line.trim().split(/\s+/);
    if (file === name || file === "*" + name) return sum;
  }
  return "";
}

async function ensure(log = (m) => process.stderr.write(m + "\n")) {
  const tag = version();
  const name = asset();
  const dir = cacheDir(tag);
  const bin = path.join(dir, "club");
  const marker = path.join(dir, "club.sha256");
  if (fs.existsSync(bin) && fs.existsSync(marker)) {
    const want = fs.readFileSync(marker, "utf8").trim();
    const got = crypto.createHash("sha256").update(fs.readFileSync(bin)).digest("hex");
    if (want && want === got) return bin;
  }
  const base = releaseBase(tag);
  log(`clubhouse.sh: fetching ${name} from the ${tag} release`);
  const [body, sums] = await Promise.all([get(`${base}/${name}`), get(`${base}/SHA256SUMS`)]);
  const want = expectedSum(sums.toString("utf8"), name);
  if (!want) throw new Error(`the ${tag} release's SHA256SUMS has no entry for ${name}, so refusing to run an unverified binary`);
  const got = crypto.createHash("sha256").update(body).digest("hex");
  if (got !== want) throw new Error(`${name} has sha256 ${got}, but the release's SHA256SUMS says ${want}, so refusing to run it`);
  fs.mkdirSync(dir, { recursive: true });
  const tmp = `${bin}.tmp.${process.pid}`;
  fs.writeFileSync(tmp, body, { mode: 0o755 });
  fs.renameSync(tmp, bin);
  fs.writeFileSync(marker, want + "\n");
  log(`clubhouse.sh: verified the sha256 of ${name}`);
  return bin;
}

// The flags `club share` accepts (cli/npm_wrapper_test.go checks them against cli/share.go).
const SHARE_FLAGS = new Set([
  "--agent", "--yes", "-y", "--json", "--branch", "--host", "--commit-first",
  "--from", "--stack", "--prompt", "--foreground", "--control", "--sandbox",
]);

// The variables that mean a coding agent or CI is running club (share/agent.go; cli/npm_wrapper_test.go checks they agree).
const AGENT_ENV = [
  "CLAUDECODE", "CLAUDE_CODE_ENTRYPOINT", "CODEX_SANDBOX", "CODEX_SANDBOX_NETWORK_DISABLED", "CODEX_THREAD_ID",
  "CURSOR_AGENT", "CURSOR_TRACE_ID", "GEMINI_CLI", "OPENCODE", "AIDER_MODEL", "CI",
];

function someoneAtATerminal(env = process.env, stdin = process.stdin, stdout = process.stdout) {
  const agent = AGENT_ENV.some((name) => !["", "0", "false"].includes((env[name] || "").trim().toLowerCase()));
  return !agent && Boolean(stdin.isTTY && stdout.isTTY);
}

function shareArgs(args, person = someoneAtATerminal()) {
  if (args.length === 0) return person ? [] : ["share"];
  if (!args[0].startsWith("-")) return args;
  const flags = args.filter((a) => a.startsWith("-")).map((a) => a.split("=")[0]);
  return flags.every((f) => SHARE_FLAGS.has(f)) ? ["share", ...args] : args;
}

function run(args, { invokedAs } = {}) {
  ensure()
    .then((bin) => {
      const env = { ...process.env };
      if (invokedAs) env.CLUB_INVOKED_AS = invokedAs;
      return new Promise((resolve, reject) => {
        const child = spawn(bin, args, { stdio: "inherit", env });
        const forward = { SIGTERM: true, SIGHUP: true, SIGINT: false };
        const handlers = {};
        for (const [sig, send] of Object.entries(forward)) {
          handlers[sig] = () => { if (send) child.kill(sig); };
          process.on(sig, handlers[sig]);
        }
        child.on("error", reject);
        child.on("exit", (status, signal) => {
          for (const sig of Object.keys(handlers)) process.removeListener(sig, handlers[sig]);
          if (signal) process.kill(process.pid, signal);
          process.exit(status === null ? 1 : status);
          resolve();
        });
      });
    })
    .catch((err) => {
      process.stderr.write(`clubhouse.sh: ${err.message}\n`);
      process.stderr.write("clubhouse.sh: or install club directly: curl -fsSL https://clubhouse.sh | sh\n");
      process.exit(1);
    });
}

module.exports = { asset, version, expectedSum, ensure, someoneAtATerminal, shareArgs, run };
