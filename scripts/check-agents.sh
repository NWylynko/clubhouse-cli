#!/bin/bash
# Real-agent check for club's merge and setup agents (CLUB-179).
#
# For each agent (claude, codex, grok) it runs one real merge with a conflict
# and one real project setup (an npm generator that downloads a template, plus
# npm install) that must stay inside the agent's own sandbox. It uses each
# agent's normal sign-in, runs club's tests under a throwaway CLUB_HOME, and
# changes nothing in ~/.claude, ~/.codex or ~/.grok. An agent that isn't
# installed or signed in is skipped with the reason.
#
# Usage: scripts/check-agents.sh [claude] [codex] [grok]   (no names = all three)
set -u
cd "$(dirname "$0")/.." || exit 1

if [ -d /opt/homebrew/opt/coreutils/libexec/gnubin ]; then
  export PATH="/opt/homebrew/opt/coreutils/libexec/gnubin:$PATH"
fi
archive="git/bundled/$(go env GOOS)-$(go env GOARCH).tar.xz"
if [ ! -f "$archive" ]; then
  echo "fetching club's bundled git (first run only)"
  make fetch-git >/dev/null || { echo "FAIL make fetch-git"; exit 1; }
fi

brief='a React app made with `npm create vite@latest . -- --template react`, with its dependencies installed by `npm install`'
failed=0
clean() { sed -e "s#$HOME#~#g" -e "s#$(whoami)#<user>#g" -e "s#$(hostname -s)#<host>#g" | cut -c1-300; }

for a in ${@:-claude codex grok}; do
  if ! command -v "$a" >/dev/null; then
    echo "SKIP $a: not installed"
    continue
  fi
  echo "== $a $($a --version 2>&1 | head -1 | clean)"
  for t in ResolvesConflict:merge ScaffoldsFromABrief:setup; do
    echo "   $(date +%H:%M) starting $a ${t#*:}..."
    out=$(CLUB_REAL_HARNESS=1 CLUB_REAL_SANDBOX=1 CLUB_REAL_AGENT=$a CLUB_REAL_BRIEF="$brief" \
      CLUB_REAL_EXPECT="package.json package-lock.json" \
      go test ./conductor -run "^TestRealHarness${t%%:*}\$" -count=1 -v -timeout 25m 2>&1)
    r=$(grep -oE -- '--- (PASS|FAIL|SKIP)' <<<"$out" | head -1 | cut -c5-)
    echo "${r:-FAIL} $a ${t#*:}"
    [ "${r:-FAIL}" = FAIL ] && failed=1
    [ "$r" = PASS ] || grep -E 'real_harness_test.go:[0-9]+:|^panic' <<<"$out" | tail -1 | clean
    grep -E 'WARN +setup .*(sandbox|too old)' <<<"$out" | head -1 | clean
  done
done
exit $failed
