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
