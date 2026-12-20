package console_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nwylynko/clubhouse-cli/console"
)

func workTreeWith(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for rel, body := range files {
		if err := os.WriteFile(filepath.Join(dir, rel), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func siteLine(frame string) string {
	for _, l := range strings.Split(frame, "\n") {
		if strings.HasPrefix(strings.TrimSpace(l), "site ") {
			return strings.TrimSpace(l)
		}
	}
	return ""
}

func TestTheConsoleSaysAProjectWithNoDevCommandHasNoDevServer(t *testing.T) {
	work := workTreeWith(t, map[string]string{"project.godot": "config_version=5\n"})
	m := newModel(t, console.Options{PIN: "kx7m2p", Me: "nick", WorkPath: work})
	send(m, console.SessionMsg(session("kx7m2p", member("nick", true))))
	send(m, console.DevURLMsg(""))

	line := siteLine(frame(m))
	if line != "site      none (project has no dev server)" {
		t.Fatalf("site line for a project with no dev command = %q, want %q", line, "site      none (project has no dev server)")
	}
}

func TestTheConsoleStillSaysNotUpYetWhenADevCommandIsDeclared(t *testing.T) {
	work := workTreeWith(t, map[string]string{"package.json": `{"scripts":{"dev":"vite"}}`})
	m := newModel(t, console.Options{PIN: "kx7m2p", Me: "nick", WorkPath: work})
	send(m, console.SessionMsg(session("kx7m2p", member("nick", true))))
	send(m, console.DevURLMsg(""))

	if line := siteLine(frame(m)); line != "site      no dev server up yet" {
		t.Fatalf("site line for a declared dev command that is not up = %q, want it unchanged", line)
	}
}
