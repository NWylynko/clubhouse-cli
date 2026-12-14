package cli

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nwylynko/clubhouse-cli/update"
)

func TestTheWayToUpdateFollowsHowClubWasInstalled(t *testing.T) {
	home := t.TempDir()
	t.Setenv("CLUB_HOME", home)
	t.Setenv(update.InvokedEnv, "")
	npmCache := filepath.Join(home, "npm", "v1.14.0")

	if got := update.UpdateCommand("/home/a/.local/bin"); got != "club update" {
		t.Errorf("installed with curl: %q", got)
	}
	if got := update.UpdateCommand(npmCache); got != "npm install -g clubhouse.sh@latest" {
		t.Errorf("installed with npm install -g: %q", got)
	}
	t.Setenv(update.InvokedEnv, "npx clubhouse.sh")
	if got := update.UpdateCommand(npmCache); got != "npx clubhouse.sh@latest" {
		t.Errorf("run through npx: %q", got)
	}
}

func TestUpdateOnAnNpmInstallNamesTheNpmCommandAndRunsNoUpdater(t *testing.T) {
	home := t.TempDir()
	t.Setenv("CLUB_HOME", home)
	t.Setenv(update.InvokedEnv, "")
	fetched := 0
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fetched++ }))
	defer site.Close()
	prevSite, prevDir := update.SiteURL, updateBinaryDir
	update.SiteURL = site.URL
	updateBinaryDir = func() (string, error) { return filepath.Join(home, "npm", "v1.14.0"), nil }
	t.Cleanup(func() { update.SiteURL, updateBinaryDir = prevSite, prevDir })

	code, out, errb := run("update")
	if code == 0 || !strings.Contains(out+errb, "npm install -g clubhouse.sh@latest") {
		t.Fatalf("exit %d:\n%s%s", code, out, errb)
	}
	if fetched != 0 {
		t.Fatalf("the updater would replace npm's cached copy, which npm puts back on the next run; it was fetched %d times", fetched)
	}
}
