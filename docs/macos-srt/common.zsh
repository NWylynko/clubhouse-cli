# Sourced by the step scripts. Paths are the runbook's throwaway folder;
# nothing here touches ~/.club or the installed club.
setopt err_exit pipe_fail no_unset
R=$HOME/club-179
REPO=$R/clubhouse-cli
CLUBHOME=$R/home
RUNDIR=$CLUBHOME/sessions/rb179/work
OUT=$R/out
export PATH=$R/srt/node_modules/.bin:$PATH
mkdir -p $RUNDIR $OUT

# Writes the conductor's real srt command prefix (sandbox.ClaudeSettings via
# the conductor's own wrapping code) to $OUT/srt-cmd.txt and loads it into
# $srtcmd. Pass CLAUDE_CONFIG_DIR in the environment to get its settings.
load_srtcmd() {
  rm -f $OUT/srt-cmd.txt
  (cd $REPO && CLUB_SRT_PRINT=$OUT/srt-cmd.txt CLUB_SRT_PRINT_HOME=$CLUBHOME CLUB_SRT_PRINT_DIR=$RUNDIR \
    go test ./conductor -run TestPrintTheConductorsSrtCommand -count=1 -v) >$OUT/srt-cmd.log 2>&1 || true
  grep -E '^(--- |ok|FAIL)|under srt|would not|said|nothing:' $OUT/srt-cmd.log | sed "s#$HOME#~#g"
  if [[ ! -s $OUT/srt-cmd.txt ]]; then
    print "FAIL: no srt command was printed; see $OUT/srt-cmd.log"
    return 1
  fi
  srtcmd=("${(@f)$(<$OUT/srt-cmd.txt)}")
  print "srt command loaded: ${#srtcmd} arguments, settings file ${srtcmd[3]/#$HOME/~}"
}

hex() { printf %s "$1" | od -An -tx1 | tr -d ' \n' }

# The real login's Keychain item, as Claude Code names it with no
# CLAUDE_CONFIG_DIR. Steps only ever look it up; none writes it.
REAL_ITEM="Claude Code-credentials"

# The Keychain item Claude Code uses for a given CLAUDE_CONFIG_DIR.
item_for() { print -r -- "Claude Code-credentials-$(printf %s "$1" | shasum -a 256 | cut -c1-8)" }

# Minutes until an item's access token expires. The secret goes from
# `security` straight into node, which prints only the number.
minutes_left() {
  security find-generic-password -a "$USER" -s "$1" -w 2>/dev/null |
    node -e 'let s="";process.stdin.on("data",d=>s+=d).on("end",()=>{s=s.trim();
      if(/^[0-9a-f]+$/i.test(s)&&s.length%2===0)s=Buffer.from(s,"hex").toString();
      try{console.log(Math.floor((JSON.parse(s).claudeAiOauth.expiresAt-Date.now())/60000))}catch{console.log("unknown")}})'
}

# When the item was last written (Keychain "mdat", UTC). Attributes only, no secret.
modified() {
  security find-generic-password -a "$USER" -s "$1" 2>/dev/null | grep -o -E '"mdat"<timedate>=[^ ]+ +"[0-9]{14}Z' | grep -o -E '[0-9]{14}Z' || print absent
}

# Real-login steps run only with a token that won't need a refresh mid-step.
real_login_gate() {
  local m=$(minutes_left $REAL_ITEM)
  print "real login: access token expires in $m minutes"
  if [[ $m == unknown ]]; then
    [[ ${CLUB179_ACCEPT_UNKNOWN_EXPIRY:-} == 1 ]] && return 0
    print "STOP: can't tell the real token's expiry. Run a-baseline.zsh, then rerun this step with CLUB179_ACCEPT_UNKNOWN_EXPIRY=1 within a few minutes."
    return 1
  fi
  if (( m < 30 )); then
    print "STOP: under 30 minutes left. Run a-baseline.zsh (it refreshes outside the sandbox if needed), then this step again."
    return 1
  fi
}

# Hosts srt's proxy saw, from SRT_DEBUG output. Host names only.
hosts_in() {
  grep -o -E '(Allowed by config rule|Denied by config rule|Allowed by per-command rule|Connection blocked to|HTTP request blocked to)[: ]+[A-Za-z0-9.:-]+:[0-9]+' "$@" |
    sed -E 's/Connection blocked to|HTTP request blocked to/blocked:/; s/Denied by config rule:/blocked:/; s/Allowed by (config|per-command) rule:/allowed:/' |
    sort | uniq -c || print "  (no host lines)"
}

# Seatbelt refusals in the last few minutes for the named processes.
denials() {
  local since=$1; shift
  local pred='eventMessage CONTAINS "deny("' p any=()
  for p in "$@"; do any+=("eventMessage CONTAINS \"$p(\""); done
  /usr/bin/log show --last $since --style compact --predicate "$pred AND (${(j: OR :)any})" 2>/dev/null |
    grep 'deny(' | sed -E "s#$HOME#~#g; s#^[0-9-]+ ([0-9:.]+) [^ ]+ +[^ ]+ +#\1 #" | tail -n 40 || print "  (none)"
}

scrub() { sed -E "s#$HOME#~#g; s#$USER#<user>#g" | grep -v -i -E 'bearer|authorization:|sk-ant-(oat|ort|api)[0-9]*-[A-Za-z0-9_-]{20}' }
