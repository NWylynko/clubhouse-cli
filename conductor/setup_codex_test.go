package conductor_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/nwylynko/clubhouse-cli/conductor"
	sbGit "github.com/nwylynko/clubhouse-cli/git"
	"github.com/nwylynko/clubhouse-cli/harness"
)

func TestCodexSetupScaffoldsWithExplicitPermissions(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "codex")
	const script = `#!/bin/sh
set -eu
case "$1" in
  --version) echo "codex-cli 0.179.0"; exit 0 ;;
  sandbox) exit 0 ;;
esac
[ "$1" = exec ]
shift
profile= approvals= prompt=
while [ "$#" -gt 0 ]; do
  case "$1" in
    -c|--config)
      case "$2" in
        'default_permissions="club_setup"') profile=1 ;;
        'approval_policy="never"') approvals=1 ;;
      esac
      shift 2 ;;
    --json|--skip-git-repo-check) shift ;;
    --*) echo "error: unexpected argument '$1' found" >&2; exit 2 ;;
    *) prompt="$1"; shift ;;
  esac
done
[ "$profile" = 1 ]
[ "$approvals" = 1 ]
case "$prompt" in *"vite react app"*) ;; *) exit 3 ;; esac
echo '{"scripts":{"dev":"vite --host 0.0.0.0 --port 3000"}}' > package.json
echo '<div id="root"></div>' > index.html
echo 'scaffold complete'
`
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	const pin = "codex1"
	host := newCanonical(t, pin, "vite react app")
	brain := &harness.Client{Name: harness.Codex, Bin: bin}
	setup := &conductor.Setup{
		Host: host, ID: sbGit.SessionIdentity("conductor", pin),
		Agent: conductor.HarnessScaffolder(brain), Harness: "codex",
	}
	if err := setup.Tick(context.Background()); err != nil {
		t.Fatalf("Codex setup failed before landing the scaffold: %v", err)
	}
	files := mainFiles(t, host)
	for _, path := range []string{"package.json", "index.html", conductor.MarkerFile} {
		if !has(files, path) {
			t.Fatalf("setup did not land %s on main: %v", path, files)
		}
	}
}
