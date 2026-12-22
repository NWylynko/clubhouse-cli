#!/bin/sh
# Checks, on this machine, that club runs a project's dev server, installs and
# migrations inside srt (sandbox/devcheck_test.go). Everything happens in a
# throwaway folder with its own HOME and CLUB_HOME, removed at the end; it
# needs node, npm, go and the network, and no sign-in. It prints one PASS,
# FAIL, SKIP or INFO line per check. VERBOSE=1 also prints why a check failed,
# which can include local paths.
set -u
cd "$(dirname "$0")/.." || exit 1
make fetch-git >/dev/null 2>&1 || { echo "FAIL make fetch-git"; exit 1; }
root=$(mktemp -d) || exit 1
trap 'chmod -R u+w "$root" 2>/dev/null; rm -rf "$root"' EXIT INT TERM
out="$root/out.txt"
CLUB_DEV_SANDBOX_CHECK=1 CLUB_CHECK_ROOT="$root" go test -count=1 -timeout 40m -v -run '^TestDevSandboxCheck$' ./sandbox >"$out" 2>&1
status=$?
sed -n 's/^CHECK //p' "$out"
if [ "${VERBOSE:-}" = 1 ] && [ $status -ne 0 ]; then
	grep -v '^CHECK ' "$out"
fi
[ $status -eq 0 ] && echo "PASS all checks" || echo "FAIL some checks (VERBOSE=1 shows why)"
exit $status
