"use strict";

const { readInput, inSession, club } = require("./club.js");

const input = readInput();
if (!inSession(input.cwd)) process.exit(0);

const r = club(input.cwd, ["pull"]);
if (r.ok) {
  process.stdout.write(r.output + "\n");
  process.exit(0);
}
process.stderr.write(`club pull failed:\n${r.output}\n`);
process.exit(2);
