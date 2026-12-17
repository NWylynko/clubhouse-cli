package update_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nwylynko/clubhouse-cli/update"
)

func site(t *testing.T, latest string) *httptest.Server {
	t.Helper()
	root, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/version" {
			if latest == "" {
				http.NotFound(w, r)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]string{"latest": latest})
			return
		}
		body, err := os.ReadFile(filepath.Join(root, "clubhouse-cli", "scripts", strings.TrimPrefix(r.URL.Path, "/")))
		if err != nil {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write(body)
	}))
	t.Cleanup(srv.Close)
	prev := update.SiteURL
	update.SiteURL = srv.URL
	t.Cleanup(func() { update.SiteURL = prev })
	return srv
}

var newClubSum = func() string {
	sum := sha256.Sum256([]byte("the new club-linux-amd64\n"))
	return hex.EncodeToString(sum[:])
}()

func TestApplyReplacesTheBinaryItIsPointedAt(t *testing.T) {
	requireSh(t)
	requireCurl(t)
	site(t, "v9.9.9")

	dir := t.TempDir()
	stub := filepath.Join(dir, "stub")
	dest := filepath.Join(dir, "bin")
	for _, d := range []string{stub, dest} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	writeExec(t, filepath.Join(stub, "uname"), "#!/bin/sh\ncase \"$1\" in -s) echo Linux ;; -m) echo x86_64 ;; *) echo Linux ;; esac\n")
	realCurl, err := exec.LookPath("curl")
	if err != nil {
		t.Skip("no curl on this machine")
	}
	writeExec(t, filepath.Join(stub, "curl"), "#!/bin/sh\n"+
		"out=; url=; prev=\n"+
		"for a in \"$@\"; do case \"$prev\" in -o) out=$a ;; esac; case \"$a\" in -*) ;; *) url=$a ;; esac; prev=$a; done\n"+
		"case \"$url\" in\n"+
		"  https://github.com/*/releases/*/SHA256SUMS) [ -n \"$out\" ] || exit 2; printf '%s  club-linux-amd64\\n' "+newClubSum+" > \"$out\" ;;\n"+
		"  https://github.com/*/releases/*) [ -n \"$out\" ] || exit 2; printf 'the new %s\\n' \"${url##*/}\" > \"$out\" ;;\n"+
		"  *) exec "+realCurl+" \"$@\" ;;\n"+
		"esac\n")
	writeExec(t, filepath.Join(stub, "gh"), "#!/bin/sh\necho 'fake gh: the installer must not use gh' >&2; exit 2\n")
	t.Setenv("GITHUB_TOKEN", "")
	t.Setenv("GH_TOKEN", "")
	writeExec(t, filepath.Join(dest, "club"), "#!/bin/sh\necho the old one\n")

	t.Setenv("PATH", stub+string(os.PathListSeparator)+os.Getenv("PATH"))
	realRCs := shellRCs(t)
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("ZDOTDIR", "")
	t.Setenv("SHELL", "/bin/zsh")
	var out bytes.Buffer
	if err := update.Apply(context.Background(), &out, dest); err != nil {
		t.Fatalf("Apply failed: %v\n%s", err, out.String())
	}
	for path, before := range realRCs {
		if after := readRC(t, path); after != before {
			t.Fatalf("Apply edited the real %s:\n%s", path, out.String())
		}
	}
	if rc := readRC(t, filepath.Join(home, ".zshrc")); !strings.Contains(rc, `export PATH="`+dest+`:$PATH"`) {
		t.Fatalf("the installer did not add %s to PATH in the test's own .zshrc — it is %q\n%s", dest, rc, out.String())
	}
	body, err := os.ReadFile(filepath.Join(dest, "club"))
	if err != nil {
		t.Fatalf("the binary is gone after an update: %v\n%s", err, out.String())
	}
	if !strings.Contains(string(body), "the new club-linux-amd64") {
		t.Fatalf("the binary was not replaced — it is still %q\n%s", body, out.String())
	}
	if !strings.Contains(out.String(), dest) {
		t.Fatalf("Apply said nothing about where it installed:\n%s", out.String())
	}
}

func shellRCs(t *testing.T) map[string]string {
	t.Helper()
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	zdotdir := os.Getenv("ZDOTDIR")
	if zdotdir == "" {
		zdotdir = home
	}
	rcs := map[string]string{}
	for _, path := range []string{
		filepath.Join(zdotdir, ".zshrc"),
		filepath.Join(home, ".bashrc"),
		filepath.Join(home, ".bash_profile"),
		filepath.Join(home, ".profile"),
		filepath.Join(home, ".config", "fish", "config.fish"),
	} {
		rcs[path] = readRC(t, path)
	}
	return rcs
}

func readRC(t *testing.T, path string) string {
	t.Helper()
	body, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return "<absent>"
	}
	if err != nil {
		t.Fatal(err)
	}
	return string(body)
}

func TestApplyFailsLoudlyWhenTheSiteIsGone(t *testing.T) {
	requireSh(t)
	srv := site(t, "v9.9.9")
	srv.Close()

	var out bytes.Buffer
	err := update.Apply(context.Background(), &out, t.TempDir())
	if err == nil {
		t.Fatalf("Apply reported success against a dead site:\n%s", out.String())
	}
	if !strings.Contains(err.Error(), update.SiteURL) {
		t.Fatalf("the error must name the site it could not reach: %v", err)
	}
}

func TestLatestReadsTheSitesVersion(t *testing.T) {
	site(t, "v0.4.1")
	got, err := update.Latest(context.Background())
	if err != nil {
		t.Fatalf("Latest failed: %v", err)
	}
	if got != "v0.4.1" {
		t.Fatalf("Latest = %q, want v0.4.1", got)
	}
}

func TestBehind(t *testing.T) {
	for _, tc := range []struct {
		name, current, latest string
		want                  bool
	}{
		{"a released client behind the latest", "v0.2.2", "v0.2.3", true},
		{"two minors behind", "v0.2.9", "v0.4.0", true},
		{"already on the latest", "v0.2.3", "v0.2.3", false},
		{"ahead of the latest (a local build past the tag)", "v0.3.0", "v0.2.3", false},
		{"commits past the latest tag", "v0.2.3-5-gabc1234", "v0.2.3", false},
		{"an unstamped dev build", "0.0.0-dev", "v0.9.9", false},
		{"an unparseable client", "banana", "v0.9.9", false},
		{"no answer from the site", "v0.2.2", "", false},
		{"an unparseable answer", "v0.2.2", "latest", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := update.Behind(tc.current, tc.latest); got != tc.want {
				t.Fatalf("Behind(%q, %q) = %v, want %v", tc.current, tc.latest, got, tc.want)
			}
		})
	}
}

func TestCheckNudgesWhenBehind(t *testing.T) {
	site(t, "v9.9.9")
	line := update.Check(context.Background(), "v0.2.2")
	for _, want := range []string{"v9.9.9", "v0.2.2", "club update"} {
		if !strings.Contains(line, want) {
			t.Fatalf("the nudge must name %q so it is actionable without another lookup: %q", want, line)
		}
	}
}

func TestCheckIsSilentWhenTheSiteIsUnreachable(t *testing.T) {
	srv := site(t, "v9.9.9")
	srv.Close()
	if line := update.Check(context.Background(), "v0.2.2"); line != "" {
		t.Fatalf("an unreachable site produced output: %q", line)
	}
}

func TestCheckIsSilentOnTheLatest(t *testing.T) {
	site(t, "v0.2.2")
	if line := update.Check(context.Background(), "v0.2.2"); line != "" {
		t.Fatalf("a client on the latest version was nudged: %q", line)
	}
}

func TestStartCheckNeverBlocks(t *testing.T) {
	hang := make(chan struct{})
	asked := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		close(asked)
		<-hang
	}))
	t.Cleanup(srv.Close)
	t.Cleanup(func() { close(hang) })
	prev := update.SiteURL
	update.SiteURL = srv.URL
	t.Cleanup(func() { update.SiteURL = prev })

	read := update.StartCheck(context.Background(), "v0.2.2")
	if line := read(); line != "" {
		t.Fatalf("a check that had not answered produced a nudge: %q", line)
	}
	<-asked
	if line := read(); line != "" {
		t.Fatalf("a check still waiting on the site produced a nudge: %q", line)
	}
}

func TestStartCheckReportsAnAnswerThatArrivedInTime(t *testing.T) {
	answered := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]string{"latest": "v9.9.9"})
		close(answered)
	}))
	t.Cleanup(srv.Close)
	prev := update.SiteURL
	update.SiteURL = srv.URL
	t.Cleanup(func() { update.SiteURL = prev })

	read := update.StartCheck(context.Background(), "v0.2.2")
	<-answered
	var line string
	for line == "" {
		line = read()
	}
	if !strings.Contains(line, "v9.9.9") {
		t.Fatalf("the nudge did not carry the answer the site gave: %q", line)
	}
}

func writeExec(t *testing.T, path, body string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
}

func requireSh(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("sh"); err != nil {
		t.Skip("no POSIX sh on this machine")
	}
}

func requireCurl(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("curl"); err != nil {
		t.Skip("no curl on this machine")
	}
}
