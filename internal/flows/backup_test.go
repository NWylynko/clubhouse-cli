package flows_test

import (
	"context"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nwylynko/clubhouse-cli/controlplane"
	sbGit "github.com/nwylynko/clubhouse-cli/git"
	"github.com/nwylynko/clubhouse-cli/internal/fakecontrol"
	"github.com/nwylynko/clubhouse-cli/internal/gittest"
)

const backupToken = "fake-token-for-tests"

func ownerGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	id := sbGit.Identity{Name: "owner", Email: "owner@example.invalid"}
	out, err := (&sbGit.Cmd{Dir: dir, Env: id.EnvVars()}).Output(context.Background(), args...)
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(out)
}

func machineWithToken(t *testing.T, cp *fakecontrol.Server, remote *gittest.HTTPSRemote) *machine {
	t.Helper()
	m := newMachine(t, cp, "host")
	m.env = append(m.env, "GITHUB_TOKEN="+backupToken, "GH_TOKEN=")
	_, _ = m.club(newRepo(t, map[string]string{"a": "a"}), "share", "--agent", "--branch", "none")
	bundles, _ := filepath.Glob(filepath.Join(m.home, "git", "*", "share", "git-minimal", "curl-ca-bundle.crt"))
	if len(bundles) != 1 {
		t.Fatalf("no CA bundle under %s", m.home)
	}
	f, err := os.OpenFile(bundles[0], os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if _, err := f.Write(append([]byte("\n"), remote.Cert...)); err != nil {
		t.Fatal(err)
	}
	return m
}

func commitOnRemote(t *testing.T, remote *gittest.HTTPSRemote) {
	t.Helper()
	dir := t.TempDir()
	ownerGit(t, dir, "clone", "-q", "-b", "main", remote.Bare, ".")
	writeFile(t, filepath.Join(dir, "teammate.txt"), "only on the remote\n")
	ownerGit(t, dir, "add", "-A")
	ownerGit(t, dir, "commit", "-q", "-m", "a teammate's commit")
	ownerGit(t, dir, "push", "-q", remote.Bare, "main")
}

func TestSharingARepoNeverPushesToItsOrigin(t *testing.T) {
	for name, prepare := range map[string]func(t *testing.T, repo string, remote *gittest.HTTPSRemote){
		"main": func(*testing.T, string, *gittest.HTTPSRemote) {},
		"another branch": func(t *testing.T, repo string, _ *gittest.HTTPSRemote) {
			ownerGit(t, repo, "checkout", "-q", "-b", "feature")
			ownerGit(t, repo, "commit", "-q", "--allow-empty", "-m", "feature")
		},
		"origin ahead": func(t *testing.T, _ string, remote *gittest.HTTPSRemote) { commitOnRemote(t, remote) },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			cp, remote := fakecontrol.Start(t), gittest.StartHTTPSRemote(t, backupToken)
			host := machineWithToken(t, cp, remote)
			repo := newRepo(t, map[string]string{"index.js": "1\n"})
			ownerGit(t, repo, "push", "-q", remote.Bare, "main")
			ownerGit(t, repo, "remote", "add", "origin", remote.URL)
			prepare(t, repo, remote)
			before := ownerGit(t, remote.Bare, "for-each-ref")

			pin, _ := share(t, host, repo)
			writeFile(t, filepath.Join(repo, "index.js"), "2\n")
			host.mustClub(repo, "sync")
			waitFor(t, "the synced change on the session's main", time.Minute, func() bool {
				return mainHas(context.Background(), gitURL(cp, pin), repo, "index.js", "2\n")
			})
			time.Sleep(2 * time.Second)

			sess, _ := cp.Session(pin)
			if ep, ok := sess.Endpoints[controlplane.EndpointMirror]; ok {
				t.Errorf("the session was given %s as its GitHub backup, and nobody asked for one", ep.URL)
			}
			if after := ownerGit(t, remote.Bare, "for-each-ref"); after != before {
				t.Errorf("origin changed\nbefore: %s\nafter:  %s", before, after)
			}
		})
	}
}

func TestABackupAnOlderClubRecordedUnaskedIsNotPushedTo(t *testing.T) {
	cp, remote := fakecontrol.Start(t), gittest.StartHTTPSRemote(t, backupToken)
	host := machineWithToken(t, cp, remote)
	repo := newRepo(t, map[string]string{"index.js": "1\n"})
	cp.Before(func(r *http.Request) {
		if r.Method != http.MethodPut || !strings.HasSuffix(r.URL.Path, "/endpoints/"+controlplane.EndpointMirror) {
			return
		}
		body, _ := io.ReadAll(r.Body)
		old := strings.Replace(string(body), `"requested"`, `"starter"`, 1)
		r.Body, r.ContentLength = io.NopCloser(strings.NewReader(old)), int64(len(old))
	})
	d := host.start(host.home, "--no-console", "--seed", repo, "--mirror", remote.URL)
	waitFor(t, "club to say it isn't backing up", time.Minute, func() bool {
		return strings.Contains(d.output(), "not backing up to "+remote.URL)
	})
	waitFor(t, "the session to go live", time.Minute, func() bool { return joinLine.MatchString(d.output()) })
	time.Sleep(2 * time.Second)
	if refs := ownerGit(t, remote.Bare, "for-each-ref"); refs != "" {
		t.Errorf("club pushed to a backup nobody asked for: %s", refs)
	}
}

func TestARepoWhoseOriginCannotBeABackupCanBeShared(t *testing.T) {
	for _, origin := range []string{"git@git.example.invalid:org/repo.git", "ssh://git@git.example.invalid/org/repo.git", "/nonexistent/repo.git"} {
		t.Run(origin, func(t *testing.T) {
			t.Parallel()
			cp := fakecontrol.Start(t)
			repo := newRepo(t, map[string]string{"index.js": "1\n"})
			ownerGit(t, repo, "remote", "add", "origin", origin)
			host := newMachine(t, cp, "host")
			if out, err := host.club(host.home, "--no-console", "--mirror", origin); err == nil || !strings.Contains(out, "is not recorded: use an https:// URL") {
				t.Errorf("--mirror %s: err %v, want a clear refusal\n%s", origin, err, out)
			}
			share(t, host, repo)
		})
	}
}

func TestAChosenBackupGetsTheSessionsMainAndIsNeverOverwritten(t *testing.T) {
	for name, hasCommits := range map[string]bool{"empty remote": false, "remote with other commits": true} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			cp, remote := fakecontrol.Start(t), gittest.StartHTTPSRemote(t, backupToken)
			host := machineWithToken(t, cp, remote)
			seed := newRepo(t, map[string]string{"index.js": "1\n"})
			if hasCommits {
				ownerGit(t, newRepo(t, map[string]string{"theirs.txt": "x\n"}), "push", "-q", remote.Bare, "main")
			}
			before := ownerGit(t, remote.Bare, "for-each-ref")

			d := host.start(host.home, "--no-console", "--seed", seed, "--mirror", remote.URL)
			if hasCommits {
				waitFor(t, "the refused push to be reported", time.Minute, func() bool {
					return strings.Contains(d.output(), "durability mirror is failing (rejected)")
				})
				if after := ownerGit(t, remote.Bare, "for-each-ref"); after != before {
					t.Errorf("the backup's own commits were overwritten\nbefore: %s\nafter:  %s", before, after)
				}
				return
			}
			waitFor(t, "the session's main on the backup", time.Minute, func() bool {
				return mainHas(context.Background(), remote.Bare, seed, "index.js", "1\n")
			})
			var pin string
			waitFor(t, "the join line", time.Minute, func() bool {
				if m := joinLine.FindStringSubmatch(d.output()); m != nil {
					pin = m[1]
				}
				return pin != ""
			})
			writeFile(t, filepath.Join(host.work(pin), "index.js"), "2\n")
			host.mustClub(host.work(pin), "sync", "--intent", "say two")
			waitFor(t, "a later merge on the backup", time.Minute, func() bool {
				return mainHas(context.Background(), remote.Bare, seed, "index.js", "2\n")
			})
		})
	}
}

func TestABackupAddressWithALoginInItIsRefused(t *testing.T) {
	for _, address := range []string{
		"https://someone:fake-login@git.example.invalid/org/repo.git",
		"https://fake-login@git.example.invalid/org/repo.git",
		"https://someone:fake-login/x@git.example.invalid/org/repo.git",
		"ssh://someone:fake-login@git.example.invalid/org/repo.git",
		"ssh://git:fake-login@github.com/org/repo.git",
		"ssh://git@someone:fake-login@github.com/org/repo.git",
	} {
		t.Run(address, func(t *testing.T) {
			t.Parallel()
			host := newMachine(t, fakecontrol.Start(t), "host")
			out, err := host.club(host.home, "--no-console", "--mirror", address)
			if err == nil || !strings.Contains(out, "GITHUB_TOKEN") {
				t.Errorf("err %v, want a refusal that names GITHUB_TOKEN\n%s", err, out)
			}
			if strings.Contains(out, "fake-login") {
				t.Errorf("the refusal repeats the login:\n%s", out)
			}
			if sessions, _ := filepath.Glob(filepath.Join(host.home, "sessions", "*")); len(sessions) != 0 {
				t.Errorf("a session was started: %v", sessions)
			}
		})
	}
}

func TestTheLoginInASeedAddressIsNotPrinted(t *testing.T) {
	host := newMachine(t, fakecontrol.Start(t), "host")
	out, err := host.club(host.home, "--no-console", "--seed-url", "https://someone:fake-login@127.0.0.1:1/org/repo.git")
	if err == nil {
		t.Fatalf("a seed that can't be reached must stop the start:\n%s", out)
	}
	if !strings.Contains(out, "seeding main for") || !strings.Contains(out, "https://127.0.0.1:1/org/repo.git") {
		t.Errorf("the output should still name the address:\n%s", out)
	}
	if strings.Contains(out, "fake-login") {
		t.Errorf("the output shows the login:\n%s", out)
	}
}

func TestAGitHubSSHBackupAddressIsRecordedAsHTTPS(t *testing.T) {
	const want = "https://github.com/org/repo.git"
	for _, address := range []string{"ssh://git@github.com/org/repo.git", "git@github.com:org/repo.git"} {
		t.Run(address, func(t *testing.T) {
			t.Parallel()
			cp := fakecontrol.Start(t)
			host := newMachine(t, cp, "host")
			// Without a token club pushes nothing, so the test never calls GitHub.
			host.env = append(host.env, "GITHUB_TOKEN=", "GH_TOKEN=")
			d := host.start(host.home, "--no-console", "--mirror", address)
			var pin string
			waitFor(t, "the join line", time.Minute, func() bool {
				if m := joinLine.FindStringSubmatch(d.output()); m != nil {
					pin = m[1]
				}
				return pin != ""
			})
			sess, _ := cp.Session(pin)
			if got := sess.Endpoints[controlplane.EndpointMirror].URL; got != want {
				t.Errorf("the session records the backup %q, want %q", got, want)
			}
		})
	}
}
