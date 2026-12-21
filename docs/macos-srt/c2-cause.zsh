#!/bin/zsh -f
# Step (c2): why do Keychain saves fail inside the sandbox when reads work?
# Same settings as step (c), nothing widened. A throwaway keychain FILE is
# made in the run dir, which the sandbox may already write. If saving into it
# works from inside while saving into the login keychain does not, the cause
# is file writes under ~/Library/Keychains, not the Keychain services.
# The default keychain and the search list are printed before and after, and
# the search list is put back if anything changed it. The throwaway keychain
# is deleted at the end. Only dummy values.
source ${0:A:h}/common.zsh
load_srtcmd
cd $RUNDIR
KC=$RUNDIR/club179-c2.keychain-db
A=club-179 S=club-179-c2-test
kclist() { security list-keychains -d user | sed -E "s#$HOME#~#g; s/^ +//" }
list_before=("${(@f)$(security list-keychains -d user | sed -E 's/^ *"//; s/"$//')}")
print "== K0 before: default keychain $(security default-keychain -d user | sed -E "s#$HOME#~#g; s/^ +//"); search list:"; kclist
restore_list() {
  local now=("${(@f)$(security list-keychains -d user | sed -E 's/^ *"//; s/"$//')}")
  if [[ "${(j:|:)now}" != "${(j:|:)list_before}" ]]; then
    security list-keychains -d user -s "${list_before[@]}"
    print "   search list had changed; restored it"
  fi
}
security delete-keychain $KC >/dev/null 2>&1 || true

print "== K1 OUTSIDE: make and unlock a throwaway keychain file in the run dir"
security create-keychain -p club179-dummy-pass $KC
restore_list
security unlock-keychain -p club179-dummy-pass $KC
security add-generic-password -a $A -s $S -w dummy-outside $KC
print "K1 ok: ${KC/#$HOME/~} holds $S = dummy-outside"
since=$(date '+%Y-%m-%d %H:%M:%S')

print "== K2 INSIDE: update the existing item in the THROWAWAY keychain, Claude Code's security -i form (pass: read back dummy-inside-i)"
print "add-generic-password -U -a \"$A\" -s \"$S\" -X \"$(hex dummy-inside-i)\" \"$KC\"" |
  "${srtcmd[@]}" security -i 2>$OUT/k2.err && r=0 || r=$?
print "K2 exit=$r; stderr: $(scrub <$OUT/k2.err | tr '\n' ' ')"
print "K2 read back OUTSIDE: $(security find-generic-password -a $A -s $S -w $KC 2>&1)"

print "== K3 INSIDE: create a new item in the THROWAWAY keychain (pass: read back dummy-new)"
"${srtcmd[@]}" security add-generic-password -a $A -s $S-new -w dummy-new $KC 2>$OUT/k3.err && r=0 || r=$?
print "K3 exit=$r; stderr: $(scrub <$OUT/k3.err | tr '\n' ' ')"
print "K3 read back OUTSIDE: $(security find-generic-password -a $A -s $S-new -w $KC 2>&1)"

print "== K4 INSIDE, control: create an item in the LOGIN keychain as in step (c) (expected to fail as C5 did)"
"${srtcmd[@]}" security add-generic-password -a $A -s $S-login -w dummy-login 2>$OUT/k4.err && r=0 || r=$?
print "K4 exit=$r; stderr: $(scrub <$OUT/k4.err | tr '\n' ' ')"
security delete-generic-password -a $A -s $S-login >/dev/null 2>&1 && print "K4 the login-keychain item existed after all; deleted it" || true

print "== K5 Seatbelt file-write refusals since K1 (all processes)"
/usr/bin/log show --start "$since" --style compact --predicate 'eventMessage CONTAINS "deny(" AND eventMessage CONTAINS "file-write"' 2>/dev/null |
  grep 'deny(' | sed -E "s#$HOME#~#g" | sort -u | tail -n 40 || print "  (none)"
print "== K6 other Seatbelt refusals for security(...) since K1"
/usr/bin/log show --start "$since" --style compact --predicate 'eventMessage CONTAINS "deny(" AND eventMessage CONTAINS "security("' 2>/dev/null |
  grep 'deny(' | grep -v file-write | sed -E "s#$HOME#~#g; s#^[0-9-]+ [0-9:.]+ [^ ]+ +[^ ]+ +##" | sort | uniq -c | sort -rn | head -n 20 || print "  (none)"

print "== K7 delete the throwaway keychain"
security delete-keychain $KC && print "K7 deleted ${KC/#$HOME/~}"
rm -f $KC $KC.sb-*(N) 2>/dev/null || true
restore_list
print "== K8 after: default keychain $(security default-keychain -d user | sed -E "s#$HOME#~#g; s/^ +//"); search list:"; kclist
