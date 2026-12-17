"use strict";

const { sessionHere, activeSessions, notice } = require("./club.js");

const pin = process.argv[2];
const here = sessionHere(process.cwd());
if (here && (!pin || here.pin === pin)) {
  process.stdout.write(`Auto-sync is on: this folder is in Clubhouse session ${here.pin}, so the plugin syncs it at the end of every turn.\n`);
} else {
  const active = activeSessions().find((s) => !pin || s.pin === pin);
  process.stdout.write(active ? notice(active) + "\n" : "No Clubhouse session is running on this machine.\n");
}
