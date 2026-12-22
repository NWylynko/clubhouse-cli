#!/bin/sh
# Checks, on this machine, that club runs a project's dev server, installs and
# migrations inside srt (sandbox/devcheck_test.go and devcheck_tools_test.go).
# Everything happens in a throwaway folder with its own HOME and CLUB_HOME,
# removed at the end; it needs node, npm, go and the network, and no sign-in.
# The docker check builds one tiny image from scratch and removes it and its
# container. It prints one PASS, FAIL, SKIP or INFO line per check. VERBOSE=1
# also prints why a check failed, which can include local paths.
set -u
cd "$(dirname "$0")/.." || exit 1

target="$(go env GOOS)-$(go env GOARCH)"
if [ ! -f "git/bundled/$target.tar.xz" ]; then
	shims=$(mktemp -d) || exit 1
	if ! command -v sha256sum >/dev/null 2>&1; then
		printf '#!/bin/sh\nexec shasum -a 256 "$@"\n' >"$shims/sha256sum"
		chmod +x "$shims/sha256sum"
	fi
	if ! PATH="$shims:/opt/homebrew/opt/coreutils/libexec/gnubin:/usr/local/opt/coreutils/libexec/gnubin:$PATH" make fetch-git >/dev/null 2>&1; then
		rm -rf "$shims"
		echo "FAIL fetching club's bundled git (on macOS it needs bash 4 or later: brew install bash)"
		exit 1
	fi
	rm -rf "$shims"
fi

# Not under $TMPDIR: the sandbox lets projects write there, which would hide
# whether it lets them write anywhere else.
root=$(mktemp -d "$HOME/.club-devcheck.XXXXXX") || exit 1
trap 'chmod -R u+w "$root" 2>/dev/null; rm -rf "$root"' EXIT INT TERM
out="$root/out.txt"
CLUB_DEV_SANDBOX_CHECK=1 CLUB_CHECK_ROOT="$root" go test -count=1 -timeout 60m -v -run '^TestDevSandboxCheck$' ./sandbox >"$out" 2>&1
status=$?
sed -n 's/^CHECK //p' "$out"
if [ "${VERBOSE:-}" = 1 ] && [ $status -ne 0 ]; then
	grep -v '^CHECK ' "$out"
fi
[ $status -eq 0 ] && echo "PASS all checks" || echo "FAIL some checks (VERBOSE=1 shows why)"
exit $status
