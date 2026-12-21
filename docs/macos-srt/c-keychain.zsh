#!/bin/zsh -f
# Step (c): can a command inside the conductor's srt sandbox read, update and
# create Keychain items, in the forms Claude Code uses to save its login?
# Uses only throwaway items (service club-179-srt-test*), never
# "Claude Code-credentials". The values are dummies, safe to print and paste.
source ${0:A:h}/common.zsh
load_srtcmd
cd $RUNDIR
A=club-179 S=club-179-srt-test

print "== C1 make a throwaway item OUTSIDE the sandbox"
security delete-generic-password -a $A -s $S >/dev/null 2>&1 || true
security delete-generic-password -a $A -s $S-new >/dev/null 2>&1 || true
security add-generic-password -a $A -s $S -w dummy-outside
print "C1 ok: created $S = dummy-outside"

print "== C2 read it INSIDE (pass: prints dummy-outside, exit 0)"
SRT_DEBUG=1 "${srtcmd[@]}" security find-generic-password -a $A -s $S -w 2>$OUT/c2.err && r=0 || r=$?
print "C2 exit=$r"

print "== C3 update it INSIDE with Claude Code's form: security -i, add-generic-password -U ... -X <hex>"
print "add-generic-password -U -a \"$A\" -s \"$S\" -X \"$(hex dummy-inside-i)\"" |
  SRT_DEBUG=1 "${srtcmd[@]}" security -i 2>$OUT/c3.err && r=0 || r=$?
print "C3 exit=$r"
print "C3 read back OUTSIDE (pass: dummy-inside-i): $(security find-generic-password -a $A -s $S -w 2>&1)"

print "== C4 update it INSIDE with Claude Code's argv form: security add-generic-password -U ... -X <hex>"
SRT_DEBUG=1 "${srtcmd[@]}" security add-generic-password -U -a $A -s $S -X $(hex dummy-inside-argv) 2>$OUT/c4.err && r=0 || r=$?
print "C4 exit=$r"
print "C4 read back OUTSIDE (pass: dummy-inside-argv): $(security find-generic-password -a $A -s $S -w 2>&1)"

print "== C5 create a NEW item INSIDE (a first save)"
SRT_DEBUG=1 "${srtcmd[@]}" security add-generic-password -a $A -s $S-new -w dummy-new 2>$OUT/c5.err && r=0 || r=$?
print "C5 exit=$r"
print "C5 read back OUTSIDE (pass: dummy-new): $(security find-generic-password -a $A -s $S-new -w 2>&1)"

print "== C6 what Seatbelt refused for security(...) in the last 10 minutes"
/usr/bin/log show --last 10m --style compact --predicate 'eventMessage CONTAINS "deny(" AND eventMessage CONTAINS "security("' 2>/dev/null |
  tail -n 30 | sed "s#$HOME#~#g" || true
print "== C6 srt's own complaints (stderr of C2-C5)"
cat $OUT/c[2-5].err | grep -i -E 'deny|denied|violation|error|fail|keychain|not permitted' |
  grep -v -i -E 'token|authorization|bearer|cookie' | sed "s#$HOME#~#g" | head -n 40 || true

print "== C7 delete the throwaway items"
security delete-generic-password -a $A -s $S >/dev/null 2>&1 && print "C7 deleted $S" || print "C7 $S was already gone"
security delete-generic-password -a $A -s $S-new >/dev/null 2>&1 && print "C7 deleted $S-new" || print "C7 $S-new was already gone"
