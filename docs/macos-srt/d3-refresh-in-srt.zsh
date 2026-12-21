#!/bin/zsh -f
# Step (d3): what happens when a Keychain-stored login expires during a run
# inside the conductor's srt sandbox, and does the login survive it?
#
# Uses ONE throwaway sign-in, made OUTSIDE srt under a throwaway
# CLAUDE_CONFIG_DIR, so it lives in its own Keychain item like a member's
# normal login. The real "Claude Code-credentials" item is only looked at
# (when it was last written), never read or changed.
#
# Run it in a terminal WITHOUT tee: the sign-in in L1 is interactive and
# shows a URL and code on screen. Paste back only ~/club-179/out/d3.txt,
# which holds the filtered results.
#   zsh -f docs/macos-srt/d3-refresh-in-srt.zsh
source ${0:A:h}/common.zsh
CFG=$R/claude-d3
ITEM=$(item_for $CFG)
[[ $ITEM != $REAL_ITEM ]]
RES=$OUT/d3.txt
: >$RES
typeset -a results
say()  { print -r -- "$*"; print -r -- "$*" >>$RES }
step() { results+=("$1 $2 - $3"); say "$1 $2 - $3" }
clean_text() { scrub | sed -E 's/[A-Za-z0-9._%+-]+@[A-Za-z0-9.-]+\.[A-Za-z]{2,}/<email>/g; s#https?://[^ ]*(oauth|authorize|code=)[^ ]*#<url>#g' | grep -v -i -E 'organi[sz]ation|code:' }
ask_claude() { # $1 = inside|outside, $2 = name for the output files
  local where=$1 name=$2 r
  if [[ $where == inside ]]; then
    CLAUDE_CONFIG_DIR=$CFG SRT_DEBUG=1 "${srtcmd[@]}" $(command -v claude) -p "Reply with exactly the word: pong" --model haiku >$OUT/d3-$name.out 2>$OUT/d3-$name.err && r=0 || r=$?
  else
    CLAUDE_CONFIG_DIR=$CFG claude -p "Reply with exactly the word: pong" --model haiku >$OUT/d3-$name.out 2>$OUT/d3-$name.err && r=0 || r=$?
  fi
  say "   exit=$r; stdout: $(clean_text <$OUT/d3-$name.out | head -n 3 | tr '\n' ' ')"
  say "   stderr: $(grep -v SandboxDebug $OUT/d3-$name.err | clean_text | tail -n 4 | tr '\n' ' ')"
  [[ $where == inside ]] && { say "   hosts:"; hosts_in $OUT/d3-$name.err | while read -r l; do say "     $l"; done }
  return $r
}
state() { say "   item: last written $(modified $ITEM), expires in $(minutes_left $ITEM) min; plaintext file: $([[ -e $CFG/.credentials.json ]] && print PRESENT || print absent)" }
expire_item() { # the throwaway item's secret goes from security into node and back; nothing prints it
  security find-generic-password -a "$USER" -s "$ITEM" -w |
    ITEM=$ITEM node -e 'let s="";process.stdin.on("data",d=>s+=d).on("end",()=>{s=s.trim();
      if(/^[0-9a-f]+$/i.test(s)&&s.length%2===0)s=Buffer.from(s,"hex").toString();
      const j=JSON.parse(s);j.claudeAiOauth.expiresAt=Date.now()-60000;
      console.log(`add-generic-password -U -a "${process.env.USER}" -s "${process.env.ITEM}" -X "${Buffer.from(JSON.stringify(j)).toString("hex")}"`)})' |
    security -i >/dev/null
}
finish() {
  trap - EXIT INT TERM
  say "== cleanup"
  if [[ -d $CFG ]]; then
    CLAUDE_CONFIG_DIR=$CFG claude auth logout >/dev/null 2>&1 && say "   signed out the throwaway login (claude auth logout, outside srt)" || say "   claude auth logout failed or had nothing to do"
  fi
  security delete-generic-password -a "$USER" -s "$ITEM" >/dev/null 2>&1 && say "   deleted the leftover Keychain item $ITEM" || say "   no Keychain item left for the throwaway dir"
  rm -rf $CFG && say "   removed ${CFG/#$HOME/~}"
  local real_after=$(modified $REAL_ITEM)
  if [[ $real_after == $real_before ]]; then step REAL INFO "your real login item: unchanged"
  else step REAL INFO "your real login item: changed ($real_before -> $real_after). This script never writes it; your own running claude may have refreshed it."; fi
  say "== d3 summary"; for l in $results; do say "$l"; done
  if (( ${results[(I)* FAIL *]} )); then say "d3 RESULT: FAIL (see the first FAIL)"
  elif [[ $completed != 1 ]]; then say "d3 RESULT: INCOMPLETE (the script stopped early, after: ${results[-1]%% *})"
  else say "d3 RESULT: PASS"; fi
  print "\nPaste back ~/club-179/out/d3.txt only (not the screen above it)."
}
stop() { step $1 FAIL "$2"; finish; exit 1 }
real_before=$(modified $REAL_ITEM)
completed=0
trap finish EXIT
trap 'say "interrupted"; finish; exit 130' INT TERM

v=$(claude --version 2>/dev/null | grep -o -E '[0-9]+\.[0-9]+\.[0-9]+' | head -n 1)
say "== d3: claude $v; srt $(srt --version 2>&1 | head -n 1 | scrub); macOS $(sw_vers -productVersion 2>/dev/null) $(uname -m)"
autoload -Uz is-at-least
if [[ -z $v ]] || ! is-at-least 2.1.329 $v; then stop V0 "claude $v is older than 2.1.329, which changed how a sandboxed run treats a Keychain it can't write"; fi
step V0 PASS "claude $v >= 2.1.329"
rm -rf $CFG; mkdir -p $CFG
security find-generic-password -a "$USER" -s "$ITEM" >/dev/null 2>&1 && stop L0 "a leftover Keychain item $ITEM exists; it was not made by this run (cleanup will delete it)"
step L0 PASS "fresh throwaway config dir, no Keychain item"

say "== L1 sign in OUTSIDE srt with the throwaway config dir (interactive; nothing from here goes to d3.txt)"
print -- "\n----- Sign in below with the account you want to test. DON'T paste this part. -----"
CLAUDE_CONFIG_DIR=$CFG claude auth login || true
print -- "----- end of the sign-in -----\n"
security find-generic-password -a "$USER" -s "$ITEM" >/dev/null 2>&1 || stop L1 "no Keychain item $ITEM after the sign-in"
[[ -e $CFG/.credentials.json ]] && stop L1 "the sign-in went to the plaintext file, not the Keychain"
step L1 PASS "signed in; the login is in its own Keychain item"
state

if ! CLAUDE_CONFIG_DIR=$CFG load_srtcmd >>$RES 2>&1; then stop S0 "no srt command (see $OUT/srt-cmd.log)"; fi
step S0 PASS "conductor's srt settings for the throwaway config dir"

say "== A inside srt, fresh token"
ask_claude inside a && step A PASS "answered" || stop A "a fresh login doesn't work inside srt"
state

say "== B inside srt, token expired (the throwaway item's expiry moved 1 minute into the past)"
expire_item
b0=$(modified $ITEM); state
ask_claude inside b && rb=0 || rb=$?
b1=$(modified $ITEM); state
renew=$(grep -c -E 'Allowed by config rule: platform\.claude\.com' $OUT/d3-b.err || true)
say "   renewal attempted (platform.claude.com via srt): $([[ $renew -gt 0 ]] && print yes || print no); item written during B: $([[ $b0 == $b1 ]] && print no || print yes)"
denials 3m claude security | while read -r l; do say "   denial: $l"; done
step B INFO "exit $rb (expected: a clean failure that says why, with the login left intact)"

say "== C OUTSIDE srt, no new sign-in (the key result)"
ask_claude outside c && step C PASS "the login survived B and renewed outside" || stop C "the login did NOT survive B: a member would be signed out"
state

say "== D inside srt again"
ask_claude inside d && step D PASS "answered" || stop D "inside srt failed after renewing outside"

say "== E is 'claude auth status' outside srt enough to renew an expired login?"
expire_item; state
CLAUDE_CONFIG_DIR=$CFG claude auth status --text >/dev/null 2>&1 && re=0 || re=$?
state
m=$(minutes_left $ITEM)
if [[ $m == <-> ]] && (( m > 30 )); then step E PASS "auth status renewed it (exit $re)"; else step E INFO "auth status did not renew it (exit $re, expires in $m min)"; fi
completed=1
