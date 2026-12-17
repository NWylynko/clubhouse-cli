"use strict";

const { readInput, sessionHere, club } = require("./club.js");

const input = readInput();
if (!sessionHere(input.cwd)) process.exit(0);

const intent = (input.last_assistant_message || "").trim();
const r = club(input.cwd, ["sync", "--intent", intent]);
if (!r.ok) {
  process.stdout.write(JSON.stringify({ systemMessage: `club sync failed:\n${r.output}` }) + "\n");
}
