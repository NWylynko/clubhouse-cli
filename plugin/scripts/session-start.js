"use strict";

const { readInput, sessionHere, activeSessions, notice, club } = require("./club.js");

const input = readInput();
const here = sessionHere(input.cwd);

if (!here) {
  const [active] = activeSessions();
  if (active) {
    const line = notice(active);
    process.stdout.write(
      JSON.stringify({
        systemMessage: line,
        hookSpecificOutput: { hookEventName: "SessionStart", additionalContext: line },
      }) + "\n",
    );
  }
  process.exit(0);
}

if (here.kind === "shared") {
  process.stdout.write(
    `This folder is shared to Clubhouse session ${here.pin}. When a turn ends, the club plugin syncs it and brings teammates' merged work into it.\n`,
  );
  process.exit(0);
}

const r = club(input.cwd, ["pull"]);
if (r.ok) {
  process.stdout.write(r.output + "\n");
  process.exit(0);
}
process.stderr.write(`club pull failed:\n${r.output}\n`);
process.exit(2);
