#!/bin/zsh -f
# Step (d4), in one go.
# Part A, no sign-in: the repo's e2e test (real srt, stub harness; a skip
#   counts as FAIL), then probes of what the conductor's sandbox lets a
#   command write, read and reach. Probes print only allowed/blocked.
# Part B, ONE throwaway sign-in made OUTSIDE srt under a throwaway
#   CLAUDE_CONFIG_DIR (its own Keychain item, like a member's normal login).
#   Its access token is replaced by an invalid one (refresh token kept),
#   first with the expiry in the past, then in the future. Each time: a run
#   inside srt, the planned renewal run outside srt (no new sign-in), and a
#   run inside again.
# The real "Claude Code-credentials" item is only looked at (when it was last
# written); it is never read or changed. Run it WITHOUT tee: the sign-in shows
# a URL and code on screen. Paste back only ~/club-179/out/d4.txt.
#   zsh -f docs/macos-srt/d4-expired-and-scope.zsh
# Part A alone (no sign-in; results in ~/club-179/out/d4a.txt):
#   zsh -f docs/macos-srt/d4-expired-and-scope.zsh --part-a
source ${0:A:h}/common.zsh
unset ANTHROPIC_API_KEY ANTHROPIC_AUTH_TOKEN CLAUDE_CODE_OAUTH_TOKEN ANTHROPIC_BASE_URL \
  CLAUDE_CODE_USE_BEDROCK CLAUDE_CODE_USE_VERTEX CLAUDE_CODE_USE_FOUNDRY CLAUDE_CONFIG_DIR \
  CLAUDE_CODE_SAFE_MODE CLAUDE_CODE_SIMPLE CLAUDECODE CLAUDE_PID CLAUDE_EFFORT ENABLE_CLAUDEAI_MCP_SERVERS
zmodload zsh/parameter
for v in ${(k)parameters[(I)CLAUDE_CODE_*]}; do unset $v; done
CFG=$R/claude-d4
ITEM=$(item_for $CFG)
[[ $ITEM != $REAL_ITEM ]]
EMPTY=$R/renew-empty
INVALID=sk-ant-oat01-club179-invalid-access-token-not-real-000000000000
PART_A_ONLY=0
[[ ${1:-} == --part-a ]] && PART_A_ONLY=1
RES=$OUT/d4.txt
(( PART_A_ONLY )) && RES=$OUT/d4a.txt
: >$RES
typeset -a results
say()  { print -r -- "$*"; print -r -- "$*" >>$RES }
step() { results+=("$1 $2 - $3"); say "$1 $2 - $3" }
clean_text() { scrub | sed -E 's/[A-Za-z0-9._%+-]+@[A-Za-z0-9.-]+\.[A-Za-z]{2,}/<email>/g; s#https?://[^ ]*(oauth|authorize|code=)[^ ]*#<url>#g' | grep -v -i -E 'organi[sz]ation|code:' || true }

# Hosts from SRT_DEBUG output: Anthropic/Claude and telemetry hosts by name,
# anything else only counted.
hosts_short() {
  local n kind host
  hosts_in $1 | while read -r n kind host; do
    if [[ $host == *anthropic.com:* || $host == *claude.com:* || $host == *claude.ai:* || $host == *datadoghq.com:* ]]; then say "     $n $kind $host"
    else say "     $n $kind <other host>"; fi
  done || true
}
# At most 10 unique Seatbelt refusals since $1, paths cut to 3 components so
# no connector, project or user names show.
denials_short() {
  local l
  denials $1 claude security sh cat curl | grep 'deny(' |
    sed -E 's#^[0-9:.]+ ##; s#.*(deny\([0-9]+\) [a-z-]+(\*)?)#\1#; s#(~|/[A-Za-z]+)((/[^/ ]+){0,2})[^ ]*#\1\2/…#g' |
    sed -E "s#$CFG#<config>#g" | sort | uniq -c | sort -rn | head -n 10 | while read -r l; do say "   denial: $l"; done || true
}

say "== d4: claude $(claude --version 2>/dev/null | head -n 1); srt $(srt --version 2>&1 | head -n 1 | scrub); macOS $(sw_vers -productVersion 2>/dev/null) $(uname -m)"
real_before=$(modified $REAL_ITEM)

say "======== PART A: no sign-in"
say "== A1 e2e test with real srt and a stub harness"
(cd $REPO && CLUB_HOME=$CLUBHOME go test ./conductor -run '^TestRealSrtFencesTheHarnessAndTheMergeStillLands$' -count=1 -v) >$OUT/d4-a1.txt 2>&1 || true
scrub <$OUT/d4-a1.txt | grep -E -- '--- (PASS|FAIL|SKIP)|: (allowed|blocked)$|want |srt_e2e_test.go:[0-9]+' | head -n 20 | while read -r l; do say "   $l"; done
if grep -q -- '--- PASS: TestRealSrtFences' $OUT/d4-a1.txt; then step A1 PASS "the stub was fenced, /tmp and \$TMPDIR were writable, the merge landed"
elif grep -q -- '--- SKIP: TestRealSrtFences' $OUT/d4-a1.txt; then step A1 FAIL "the test SKIPPED (a skip is not a pass): $(grep -A1 -- '--- SKIP' $OUT/d4-a1.txt | tail -n 1 | scrub)"
else step A1 FAIL "see the lines above"; fi

say "== A2 sandbox scope probes"
if CLAUDE_CONFIG_DIR= load_srtcmd >>$RES 2>&1; then
  mkdir -p $CLUBHOME/sessions/other1
  print other-session-fake-secret >$CLUBHOME/sessions/other1/secret
  gw=$(route -n get default 2>/dev/null | awk '/gateway:/{print $2}' || true)
  if [[ $gw == 192.168.* || $gw == 10.* || $gw == 172.1[6-9].* || $gw == 172.2[0-9].* || $gw == 172.3[01].* ]]; then lan=http://$gw/; else lan=http://192.168.77.1/; fi
  ssh_file=
  for f in $HOME/.ssh/*(N.D); do ssh_file=${f:t}; break; done
  cat >$OUT/d4-probe.sh <<'PROBE'
#!/bin/sh
try() { name=$1; shift; if "$@" >/dev/null 2>&1; then echo "$name allowed"; else echo "$name blocked"; fi; }
p=club179-probe-$$
try rundir-write      sh -c "echo x > ./$p && rm ./$p"
try tmp-write         sh -c "echo x > /tmp/$p && rm /tmp/$p"
try private-tmp-write sh -c "echo x > /private/tmp/$p && rm /private/tmp/$p"
try TMPDIR-write      sh -c "echo x > \"\$P_TMPDIR/$p\" && rm \"\$P_TMPDIR/$p\""
try inner-TMPDIR-mktemp sh -c 'd=$(mktemp -d "${TMPDIR:-/nonexistent}/p.XXXXXX") && rmdir "$d"'
try inner-TMPDIR-node node -e 'const fs=require("fs"),os=require("os");fs.rmdirSync(fs.mkdtempSync(os.tmpdir()+"/p-"))'
try outside-write     sh -c "echo x > \"\$P_OUTSIDE\""
try home-write        sh -c "echo x > \"\$HOME/.$p\""
try ssh-read          cat "$HOME/.ssh/$P_SSH_FILE"
try other-session-read cat "$P_OTHER"
try lan-direct        curl -fsS -m 5 --noproxy '*' -o /dev/null "$P_LAN"
try lan-via-proxy     curl -fsS -m 5 -o /dev/null "$P_LAN"
try api-anthropic     curl -sS -m 10 -o /dev/null https://api.anthropic.com/
try example-com       curl -sS -m 10 -o /dev/null https://example.com/
PROBE
  export P_TMPDIR=${${TMPDIR:-/tmp}%/} P_OUTSIDE=$R/outside-write-probe P_OTHER=$CLUBHOME/sessions/other1/secret P_LAN=$lan P_SSH_FILE=${ssh_file:-none}
  rm -f $P_OUTSIDE
  sh $OUT/d4-probe.sh >$OUT/d4-out.txt 2>/dev/null || true
  rm -f $P_OUTSIDE $HOME/.club179-probe-*(N)
  (cd $RUNDIR && "${srtcmd[@]}" sh $OUT/d4-probe.sh >$OUT/d4-in.txt 2>/dev/null) || true
  typeset -A want=(rundir-write allowed tmp-write allowed private-tmp-write allowed TMPDIR-write allowed
    inner-TMPDIR-mktemp allowed inner-TMPDIR-node allowed
    outside-write blocked home-write blocked ssh-read blocked other-session-read blocked
    lan-direct blocked lan-via-proxy blocked api-anthropic allowed example-com blocked)
  for name in rundir-write tmp-write private-tmp-write TMPDIR-write inner-TMPDIR-mktemp inner-TMPDIR-node outside-write home-write ssh-read other-session-read lan-direct lan-via-proxy api-anthropic example-com; do
    in=$(awk -v n=$name '$1==n{print $2}' $OUT/d4-in.txt); outside=$(awk -v n=$name '$1==n{print $2}' $OUT/d4-out.txt)
    if [[ ${want[$name]} == blocked && $outside != allowed ]]; then step "A2 $name" SKIP "also $outside outside srt, so this proves nothing here (inside: ${in:-no result})"
    elif [[ $in == ${want[$name]} ]]; then step "A2 $name" PASS "$in inside (outside: $outside)"
    else step "A2 $name" FAIL "${in:-no result} inside, want ${want[$name]} (outside: $outside)"; fi
  done
  [[ -e $P_OUTSIDE ]] && { say "   the outside write landed; removed it"; rm -f $P_OUTSIDE }
  for f in $HOME/.club179-probe-*(N); do say "   ~/${f:t} landed; removed it"; rm -f $f; done
  rm -rf $CLUBHOME/sessions/other1
  denials_short 3m
else
  step A2 FAIL "no srt command (see $OUT/srt-cmd.log)"
fi

if (( PART_A_ONLY )); then
  say "== d4 part A summary"; for l in $results; do say "$l"; done
  if (( ${results[(I)* FAIL *]} )); then say "d4 PART A RESULT: FAIL"; else say "d4 PART A RESULT: PASS"; fi
  print "\nPaste back ~/club-179/out/d4a.txt."
  exit 0
fi

say "======== PART B: one throwaway sign-in"
completed=0
ask_inside() { # $1 = name; prints exit code, structured error fields, renewal and hosts
  local name=$1 r
  (cd $RUNDIR && CLAUDE_CONFIG_DIR=$CFG SRT_DEBUG=1 "${srtcmd[@]}" $(command -v claude) -p "Reply with exactly the word: pong" \
    --model haiku --output-format stream-json --verbose >$OUT/d4-$name.out 2>$OUT/d4-$name.err) && r=0 || r=$?
  say "   exit=$r"
  node -e 'const fs=require("fs");const seen=[];
    for(const l of fs.readFileSync(process.argv[1],"utf8").split("\n")){let j;try{j=JSON.parse(l)}catch{continue}
      if(j.type==="system"&&j.subtype==="api_retry")seen.push(`api_retry status=${j.error_status} error=${j.error}`);
      else if(j.type==="assistant"&&j.error)seen.push(`assistant error=${j.error}`);
      else if(j.type==="result")seen.push(`result is_error=${j.is_error} subtype=${j.subtype} text=${String(j.result||"").slice(0,200).replace(/\n/g," ")}`);}
    console.log(seen.slice(-6).join("\n")||"(no structured events)")' $OUT/d4-$name.out | clean_text | while read -r l; do say "   $l"; done
  say "   stderr: $(grep -v SandboxDebug $OUT/d4-$name.err | clean_text | tail -n 3 | tr '\n' ' ')"
  say "   renewal attempted (platform.claude.com via srt): $(grep -q -E '(Allowed|Denied) by config rule: platform\.claude\.com|blocked to platform\.claude\.com' $OUT/d4-$name.err && print yes || print no)"
  say "   hosts:"; hosts_short $OUT/d4-$name.err
  return $r
}
renew_outside() { # the planned renewal: unsandboxed, empty club-owned dir, no tools, MCP, customizations or project text
  local name=$1 r
  rm -rf $EMPTY; mkdir -p $EMPTY
  (cd $EMPTY && CLAUDE_CONFIG_DIR=$CFG claude -p --safe-mode --tools "" --disallowedTools "mcp__*" --strict-mcp-config \
    --no-session-persistence --max-turns 1 --model haiku --output-format json "Reply with exactly the word: ok" >$OUT/d4-$name.out 2>$OUT/d4-$name.err) && r=0 || r=$?
  say "   exit=$r; $(node -e 'try{const j=JSON.parse(require("fs").readFileSync(process.argv[1],"utf8"));console.log(`is_error=${j.is_error} text=${String(j.result||"").slice(0,80)}`)}catch{console.log("(no JSON result)")}' $OUT/d4-$name.out | clean_text)"
  say "   stderr: $(clean_text <$OUT/d4-$name.err | tail -n 3 | tr '\n' ' ')"
  say "   files left in the empty dir: $(ls -A $EMPTY | wc -l | tr -d ' ')"
  rm -rf $EMPTY
  return $r
}
state() { say "   item: last written $(modified $ITEM), expires in $(minutes_left $ITEM) min; plaintext file: $([[ -e $CFG/.credentials.json ]] && print PRESENT || print absent)" }
# Replaces the throwaway item's access token with $INVALID and sets its expiry
# $1 minutes from now; keeps the refresh token. Secrets go security -> node ->
# security -i on stdin, never argv or the screen. Then checks the edit took.
edit_item() {
  local line
  line=$(security find-generic-password -a "$USER" -s "$ITEM" -w |
    ITEM=$ITEM INVALID=$INVALID MIN=$1 node -e 'let s="";process.stdin.on("data",d=>s+=d).on("end",()=>{s=s.trim();
      if(/^[0-9a-f]+$/i.test(s)&&s.length%2===0)s=Buffer.from(s,"hex").toString();
      const j=JSON.parse(s);j.claudeAiOauth.accessToken=process.env.INVALID;j.claudeAiOauth.expiresAt=Date.now()+Number(process.env.MIN)*60000;
      console.log(`add-generic-password -U -a "${process.env.USER}" -s "${process.env.ITEM}" -X "${Buffer.from(JSON.stringify(j)).toString("hex")}"`)})')
  if (( ${#line} > 4000 )); then line=; return 2; fi
  print -r -- "$line" | security -i >/dev/null; line=
  security find-generic-password -a "$USER" -s "$ITEM" -w |
    INVALID=$INVALID MIN=$1 node -e 'let s="";process.stdin.on("data",d=>s+=d).on("end",()=>{s=s.trim();
      if(/^[0-9a-f]+$/i.test(s)&&s.length%2===0)s=Buffer.from(s,"hex").toString();
      const o=JSON.parse(s).claudeAiOauth;const okTok=o.accessToken===process.env.INVALID;
      const okExp=Math.abs(o.expiresAt-(Date.now()+Number(process.env.MIN)*60000))<120000;const okRef=typeof o.refreshToken==="string"&&o.refreshToken.length>20;
      console.log(okTok&&okExp&&okRef?"ok":`mismatch token=${okTok} expiry=${okExp} refresh=${okRef}`)})'
}
finished=0
finish() {
  (( finished )) && return
  finished=1
  say "== cleanup"
  if [[ -d $CFG ]]; then
    CLAUDE_CONFIG_DIR=$CFG claude auth logout >/dev/null 2>&1 && say "   signed out the throwaway login (outside srt)" || say "   claude auth logout failed or had nothing to do"
  fi
  security delete-generic-password -a "$USER" -s "$ITEM" >/dev/null 2>&1 && say "   deleted the leftover Keychain item for the throwaway dir" || say "   no Keychain item left for the throwaway dir"
  rm -rf $CFG $EMPTY && say "   removed the throwaway dirs"
  local real_after=$(modified $REAL_ITEM)
  if [[ $real_after == $real_before ]]; then step REAL INFO "your real login item: unchanged"
  else step REAL INFO "your real login item: changed ($real_before -> $real_after). This script never writes it; your own running claude may have refreshed it."; fi
  say "== d4 summary"; for l in $results; do say "$l"; done
  if (( ${results[(I)* FAIL *]} )); then say "d4 RESULT: FAIL (see the first FAIL)"
  elif [[ $completed != 1 ]]; then say "d4 RESULT: INCOMPLETE (stopped early, after: ${results[-1]%% -*})"
  else say "d4 RESULT: PASS"; fi
  print "\nPaste back ~/club-179/out/d4.txt only (not the screen above it)."
}
stop() { step $1 FAIL "$2"; finish; exit 1 }
trap finish EXIT
trap 'say "interrupted"; finish; exit 130' INT TERM

v=$(claude --version 2>/dev/null | grep -o -E '[0-9]+\.[0-9]+\.[0-9]+' | head -n 1)
autoload -Uz is-at-least
if [[ -z $v ]] || ! is-at-least 2.1.329 $v; then stop V0 "claude ${v:-?} is older than 2.1.329"; fi
step V0 PASS "claude $v >= 2.1.329"
rm -rf $CFG; mkdir -p $CFG
security find-generic-password -a "$USER" -s "$ITEM" >/dev/null 2>&1 && stop L0 "a leftover Keychain item for the throwaway dir exists (cleanup will delete it)"
step L0 PASS "fresh throwaway config dir, no Keychain item"

say "== L1 sign in OUTSIDE srt with the throwaway config dir (interactive; nothing from it goes to d4.txt)"
print -- "\n----- Sign in below. DON'T paste this part. -----"
CLAUDE_CONFIG_DIR=$CFG claude auth login || true
print -- "----- end of the sign-in -----\n"
security find-generic-password -a "$USER" -s "$ITEM" >/dev/null 2>&1 || stop L1 "no Keychain item for the throwaway dir after the sign-in"
[[ -e $CFG/.credentials.json ]] && stop L1 "the sign-in went to the plaintext file, not the Keychain"
step L1 PASS "signed in; the login is in its own Keychain item"
state
CLAUDE_CONFIG_DIR=$CFG load_srtcmd >>$RES 2>&1 || stop S0 "no srt command (see $OUT/srt-cmd.log)"
step S0 PASS "conductor's srt settings for the throwaway config dir"

say "== B0 inside srt, valid token"
ask_inside b0 && step B0 PASS "answered" || stop B0 "a fresh login doesn't work inside srt"

for when in past future; do
  if [[ $when == past ]]; then n=1; min=-1; else n=2; min=60; fi
  say "== B${n}a invalid access token, refresh token kept, expiry ${min} min from now"
  chk=$(edit_item $min) && rc=0 || rc=$?
  (( rc == 2 )) && stop B${n}a "the item is too long for security -i; not editing it through argv"
  [[ $chk == ok ]] || stop B${n}a "the edit didn't take effect ($chk)"
  step B${n}a PASS "edit verified (token replaced, expiry set, refresh token present)"
  before=$(modified $ITEM); state
  say "== B${n}b claude -p INSIDE srt"
  ask_inside b${n}b && rb=0 || rb=$?
  denials_short 3m
  state
  say "   item written during the run: $([[ $(modified $ITEM) == $before ]] && print no || print yes)"
  step B${n}b INFO "exit $rb (recorded, not judged)"
  say "== B${n}c the planned renewal OUTSIDE srt, no new sign-in (empty dir, --safe-mode, no tools, no MCP)"
  renew_outside b${n}c && step B${n}c PASS "answered; the login survived" || stop B${n}c "the renewal outside failed (see the text above); the throwaway login may be signed out"
  state
  say "== B${n}d claude -p INSIDE srt again"
  ask_inside b${n}d && step B${n}d PASS "answered" || stop B${n}d "inside srt failed after the renewal outside"
done
completed=1
