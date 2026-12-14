#!/usr/bin/env node
"use strict";
const club = require("../lib/club.js");
const invokedAs = process.env.npm_command === "exec" ? "npx clubhouse.sh" : "clubhouse.sh";
club.run(club.shareArgs(process.argv.slice(2)), { invokedAs });
