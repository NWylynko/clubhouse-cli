#!/bin/bash
# Real-agent check for club's merge, fix and setup agents (CLUB-179, CLUB-203).
#
# First, without any agent: stopping a process tree on this machine. Then for
# each agent (claude, codex, grok), with real model calls:
#   merge-text    a one-file conflict, text-only
#   merge-agent   a three-file conflict, with the agent's tools in its sandbox
#   fix-agent     an error whose fix needs two files, the same way
#   timing        a one-file conflict, text-only and with tools, side by side
#   stop          a stopped agent leaves no command running
#   setup         a project from an npm generator, plus npm install
# All but merge-text must stay inside the agent's own sandbox. It uses each
# agent's normal sign-in, runs club's tests under a throwaway CLUB_HOME, and
# changes nothing in ~/.claude, ~/.codex or ~/.grok. An agent that isn't
# installed or signed in is skipped with the reason.
#
# Usage: scripts/check-agents.sh [claude] [codex] [grok]   (no names = all three)
set -u
cd "$(dirname "$0")/.." || exit 1

export PATH="$PATH:/opt/homebrew/opt/coreutils/libexec/gnubin:/usr/local/opt/coreutils/libexec/gnubin"
archive="git/bundled/$(go env GOOS)-$(go env GOARCH).tar.xz"
if [ ! -f "$archive" ]; then
  echo "fetching club's bundled git (first run only)"
  shims=$(mktemp -d) || exit 1
  if ! command -v sha256sum >/dev/null; then
    printf '#!/bin/sh\nexec shasum -a 256 "$@"\n' >"$shims/sha256sum"
    chmod +x "$shims/sha256sum"
  fi
  if ! PATH="$shims:$PATH" make fetch-git >/dev/null; then
    rm -rf "$shims"
    echo "FAIL fetching club's bundled git (on macOS it needs bash 4 or later: brew install bash)"
    exit 1
  fi
  rm -rf "$shims"
fi

brief='a React app made with `npm create vite@latest . -- --template react`, with its dependencies installed by `npm install`'
checks="ResolvesConflict:merge-text AgentResolvesAThreeFileConflict:merge-agent AgentFixesAnErrorAcrossTwoFiles:fix-agent
OneFileConflictTextVersusAgent:timing StoppedAgentLeavesNoCommandRunning:stop ScaffoldsFromABrief:setup"
failed=0
clean() { sed -e "s#$HOME#~#g" -e "s#$(whoami)#<user>#g" -e "s#$(hostname -s)#<host>#g" | cut -c1-300; }

if out=$(go test ./devserver -run 'RunToEnd|MacProcessList' -count=1 2>&1); then
  echo "PASS stopping a process tree ($(go env GOOS))"
else
  echo "FAIL stopping a process tree ($(go env GOOS))"
  grep -E '_test.go:[0-9]+:|^panic' <<<"$out" | clean
  failed=1
fi

for a in ${@:-claude codex grok}; do
  if ! command -v "$a" >/dev/null; then
    echo "SKIP $a: not installed"
    continue
  fi
  echo "== $a $($a --version 2>&1 | head -1 | clean)"
  for t in $checks; do
    echo "   $(date +%H:%M) starting $a ${t#*:}..."
    out=$(CLUB_REAL_HARNESS=1 CLUB_REAL_SANDBOX=1 CLUB_REAL_AGENT=$a CLUB_REAL_BRIEF="$brief" \
      CLUB_REAL_EXPECT="package.json package-lock.json" \
      go test ./conductor -run "^TestRealHarness${t%%:*}\$" -count=1 -v -timeout 25m 2>&1)
    r=$(grep -oE -- '--- (PASS|FAIL|SKIP)' <<<"$out" | head -1 | cut -c5-)
    echo "${r:-FAIL} $a ${t#*:}"
    [ "${r:-FAIL}" = FAIL ] && failed=1
    [ "$r" = PASS ] || grep -vE 'TIMING' <<<"$out" | grep -E 'real_(harness|agentjob)_test.go:[0-9]+:|^panic' | tail -1 | clean
    grep -oE 'TIMING .*' <<<"$out" | clean
    grep -E 'WARN +(setup|merger|watcher) .*(sandbox|too old|ran out of time)' <<<"$out" | head -1 | clean
  done
done
exit $failed
