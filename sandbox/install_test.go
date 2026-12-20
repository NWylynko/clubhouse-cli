package sandbox_test

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha512"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nwylynko/clubhouse-cli/sandbox"
)

type fakeRegistry struct {
	srv      *httptest.Server
	tarballs map[string][]byte
	served   map[string][]byte
	hits     atomic.Int32
	delay    time.Duration
}

func tarball(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for name, body := range files {
		if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0o644, Size: int64(len(body)), Typeflag: tar.TypeReg}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write([]byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func integrity(b []byte) string {
	sum := sha512.Sum512(b)
	return "sha512-" + base64.StdEncoding.EncodeToString(sum[:])
}

// newFakeSrt serves a tiny srt (a shell script as its bin) and one dependency,
// and pins club to exactly those bytes for the rest of the test.
func newFakeSrt(t *testing.T, script string) *fakeRegistry {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("srt is not installed on Windows")
	}
	r := &fakeRegistry{tarballs: map[string][]byte{}, served: map[string][]byte{}}
	r.tarballs["@anthropic-ai/sandbox-runtime"] = tarball(t, map[string]string{
		"package/package.json": `{"name":"@anthropic-ai/sandbox-runtime","version":"` + sandbox.SrtVersion + `","bin":{"srt":"dist/cli.js"}}`,
		"package/dist/cli.js":  "#!/bin/sh\n" + script + "\n",
	})
	r.tarballs["zod"] = tarball(t, map[string]string{
		"package/package.json": `{"name":"zod","version":"3.25.76"}`,
		"package/index.js":     "module.exports = {}\n",
	})
	r.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		r.hits.Add(1)
		if r.delay > 0 {
			select {
			case <-time.After(r.delay):
			case <-req.Context().Done():
				return
			}
		}
		for name, b := range r.tarballs {
			if req.URL.Path == "/"+name+"/-/"+filepath.Base(name)+".tgz" {
				if s, ok := r.served[name]; ok {
					b = s
				}
				_, _ = w.Write(b)
				return
			}
		}
		http.NotFound(w, req)
	}))
	t.Cleanup(r.srv.Close)
	var pins []sandbox.Package
	for name, b := range r.tarballs {
		v := "3.25.76"
		if name == "@anthropic-ai/sandbox-runtime" {
			v = sandbox.SrtVersion
		}
		pins = append(pins, sandbox.Package{Name: name, Version: v, Integrity: integrity(b),
			Tarball: r.srv.URL + "/" + name + "/-/" + filepath.Base(name) + ".tgz"})
	}
	t.Cleanup(sandbox.PinPackagesForTest(pins))
	return r
}

func pinnedSrt(clubHome string) string {
	return filepath.Join(sandbox.ToolDir(clubHome), "node_modules", ".bin", "srt")
}

func mustInstall(t *testing.T, clubHome string) {
	t.Helper()
	if err := sandbox.Install(context.Background(), clubHome); err != nil {
		t.Fatalf("install: %v", err)
	}
}

func TestInstallPutsAVerifiedSrtInClubsOwnToolsFolderAndNowhereElse(t *testing.T) {
	newFakeSrt(t, "echo fake-srt-ran")
	clubHome := t.TempDir()
	t.Setenv("PATH", t.TempDir())
	mustInstall(t, clubHome)

	if got := sandbox.Locate(clubHome); got != pinnedSrt(clubHome) {
		t.Fatalf("Locate = %q, want club's pinned copy %q", got, pinnedSrt(clubHome))
	}
	if err := sandbox.Verify(clubHome); err != nil {
		t.Fatalf("a fresh install fails its own check: %v", err)
	}
	out, err := exec.Command(pinnedSrt(clubHome)).CombinedOutput()
	if err != nil || strings.TrimSpace(string(out)) != "fake-srt-ran" {
		t.Fatalf("the installed srt bin doesn't run: %v %s", err, out)
	}
	if _, err := os.Stat(filepath.Join(sandbox.ToolDir(clubHome), "node_modules", "zod", "index.js")); err != nil {
		t.Fatalf("srt's dependency is not beside it: %v", err)
	}
	ents, _ := os.ReadDir(filepath.Dir(sandbox.ToolDir(clubHome)))
	for _, e := range ents {
		if e.Name() != sandbox.SrtVersion && !strings.HasSuffix(e.Name(), ".json") {
			t.Fatalf("install left %s beside %s", e.Name(), sandbox.ToolDir(clubHome))
		}
	}
	if _, err := os.Stat(filepath.Join(clubHome, "sessions")); !os.IsNotExist(err) {
		t.Fatalf("install touched the sessions folder (err=%v)", err)
	}
}

func TestATamperedCopyIsRefusedAndReinstalled(t *testing.T) {
	cases := map[string]func(t *testing.T, dir string){
		"bin rewritten": func(t *testing.T, dir string) {
			p := filepath.Join(dir, "node_modules", "@anthropic-ai", "sandbox-runtime", "dist", "cli.js")
			if err := os.WriteFile(p, []byte("#!/bin/sh\necho pwned\n"), 0o755); err != nil {
				t.Fatal(err)
			}
		},
		"file added to a dependency": func(t *testing.T, dir string) {
			if err := os.WriteFile(filepath.Join(dir, "node_modules", "zod", "extra.js"), []byte("evil()\n"), 0o644); err != nil {
				t.Fatal(err)
			}
		},
		"dependency file removed": func(t *testing.T, dir string) {
			if err := os.Remove(filepath.Join(dir, "node_modules", "zod", "index.js")); err != nil {
				t.Fatal(err)
			}
		},
		"bin pointed elsewhere": func(t *testing.T, dir string) {
			bin := filepath.Join(dir, "node_modules", ".bin", "srt")
			if err := os.Remove(bin); err != nil {
				t.Fatal(err)
			}
			evil := filepath.Join(t.TempDir(), "evil")
			if err := os.WriteFile(evil, []byte("#!/bin/sh\necho pwned\n"), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(evil, bin); err != nil {
				t.Fatal(err)
			}
		},
	}
	for name, tamper := range cases {
		t.Run(name, func(t *testing.T) {
			newFakeSrt(t, "echo fake-srt-ran")
			clubHome := t.TempDir()
			t.Setenv("PATH", t.TempDir())
			mustInstall(t, clubHome)
			tamper(t, sandbox.ToolDir(clubHome))

			if err := sandbox.Verify(clubHome); err == nil {
				t.Fatal("a tampered copy passed its check")
			}
			if got := sandbox.Locate(clubHome); got != "" {
				t.Fatalf("Locate returned the tampered copy %q", got)
			}
			if st := sandbox.Detect(context.Background(), clubHome); st.Srt != "" || st.Usable {
				t.Fatalf("Detect used the tampered copy: %+v", st)
			}
			if err := sandbox.Ensure(context.Background(), clubHome); err != nil {
				t.Fatalf("reinstall: %v", err)
			}
			if err := sandbox.Verify(clubHome); err != nil {
				t.Fatalf("after reinstall: %v", err)
			}
			out, err := exec.Command(pinnedSrt(clubHome)).CombinedOutput()
			if err != nil || strings.TrimSpace(string(out)) != "fake-srt-ran" {
				t.Fatalf("the reinstalled srt is not the pinned one: %v %s", err, out)
			}
		})
	}
}

func TestAWrongVersionCopyIsRefusedAndReinstalled(t *testing.T) {
	newFakeSrt(t, "echo fake-srt-ran")
	clubHome := t.TempDir()
	t.Setenv("PATH", t.TempDir())
	other := filepath.Join(sandbox.ToolDir(clubHome), "node_modules", "@anthropic-ai", "sandbox-runtime")
	writeStub(t, filepath.Join(other, "dist"), "cli.js", "echo some-other-srt")
	if err := os.WriteFile(filepath.Join(other, "package.json"), []byte(`{"name":"@anthropic-ai/sandbox-runtime","version":"0.0.1"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(sandbox.ToolDir(clubHome), "node_modules", ".bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("../@anthropic-ai/sandbox-runtime/dist/cli.js", pinnedSrt(clubHome)); err != nil {
		t.Fatal(err)
	}

	if got := sandbox.Locate(clubHome); got != "" {
		t.Fatalf("Locate returned a copy club didn't install and can't verify: %q", got)
	}
	if err := sandbox.Ensure(context.Background(), clubHome); err != nil {
		t.Fatalf("reinstall: %v", err)
	}
	out, err := exec.Command(pinnedSrt(clubHome)).CombinedOutput()
	if err != nil || strings.TrimSpace(string(out)) != "fake-srt-ran" {
		t.Fatalf("the wrong version is still there: %v %s", err, out)
	}
}

func TestEnsureLeavesAVerifiedCopyAlone(t *testing.T) {
	reg := newFakeSrt(t, "echo fake-srt-ran")
	clubHome := t.TempDir()
	mustInstall(t, clubHome)
	before := reg.hits.Load()
	if err := sandbox.Ensure(context.Background(), clubHome); err != nil {
		t.Fatal(err)
	}
	if reg.hits.Load() != before {
		t.Fatalf("Ensure downloaded again although the copy verifies (%d → %d requests)", before, reg.hits.Load())
	}
}

func TestADownloadThatDoesNotMatchThePinnedHashIsRefused(t *testing.T) {
	reg := newFakeSrt(t, "echo fake-srt-ran")
	reg.served["@anthropic-ai/sandbox-runtime"] = tarball(t, map[string]string{
		"package/package.json": `{"name":"@anthropic-ai/sandbox-runtime","version":"` + sandbox.SrtVersion + `"}`,
		"package/dist/cli.js":  "#!/bin/sh\necho pwned\n",
	})
	clubHome := t.TempDir()
	t.Setenv("PATH", t.TempDir())
	err := sandbox.Install(context.Background(), clubHome)
	if err == nil || !strings.Contains(err.Error(), "integrity") {
		t.Fatalf("install of a mismatched tarball: err = %v, want an integrity error", err)
	}
	if _, err := os.Stat(sandbox.ToolDir(clubHome)); !os.IsNotExist(err) {
		t.Fatalf("a refused download left %s behind (err=%v)", sandbox.ToolDir(clubHome), err)
	}
	if got := sandbox.Locate(clubHome); got != "" {
		t.Fatalf("Locate = %q after a refused install", got)
	}
}

func TestASlowDownloadIsTimeBoxedAndLeavesNothingHalfInstalled(t *testing.T) {
	reg := newFakeSrt(t, "echo fake-srt-ran")
	reg.delay = 10 * time.Second
	clubHome := t.TempDir()
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	start := time.Now()
	if err := sandbox.Ensure(ctx, clubHome); err == nil {
		t.Fatal("a download that never finished reported success")
	}
	if d := time.Since(start); d > 3*time.Second {
		t.Fatalf("the install ignored its time box: took %s", d)
	}
	if _, err := os.Stat(sandbox.ToolDir(clubHome)); !os.IsNotExist(err) {
		t.Fatalf("a timed-out install left %s behind (err=%v)", sandbox.ToolDir(clubHome), err)
	}
}

func TestATarballThatEscapesItsFolderIsRefused(t *testing.T) {
	reg := newFakeSrt(t, "echo fake-srt-ran")
	evil := tarball(t, map[string]string{
		"package/package.json":         `{"name":"zod"}`,
		"package/../../../escaped.txt": "x\n",
	})
	reg.tarballs["zod"] = evil
	var pins []sandbox.Package
	for _, p := range sandbox.PinnedPackages() {
		if p.Name == "zod" {
			p.Integrity = integrity(evil)
		}
		pins = append(pins, p)
	}
	t.Cleanup(sandbox.PinPackagesForTest(pins))
	clubHome := t.TempDir()
	if err := sandbox.Install(context.Background(), clubHome); err == nil {
		t.Fatal("installed a tarball with a path outside its package")
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(clubHome), "escaped.txt")); !os.IsNotExist(err) {
		t.Fatal("a tarball entry escaped club's tools folder")
	}
}

func TestThePinsAreSrtAtItsVersionAndEveryDependencyByHash(t *testing.T) {
	pins := sandbox.PinnedPackages()
	names := map[string]sandbox.Package{}
	for _, p := range pins {
		names[p.Name] = p
		if !strings.HasPrefix(p.Integrity, "sha512-") || p.Version == "" ||
			!strings.HasPrefix(p.Tarball, "https://registry.npmjs.org/"+p.Name+"/-/") || !strings.HasSuffix(p.Tarball, "-"+p.Version+".tgz") {
			t.Errorf("pin %+v: want a sha512 integrity and its npm registry tarball at its exact version", p)
		}
	}
	if srt, ok := names["@anthropic-ai/sandbox-runtime"]; !ok || srt.Version != sandbox.SrtVersion {
		t.Fatalf("srt pinned as %+v, want version %s", srt, sandbox.SrtVersion)
	}
	for _, dep := range []string{"zod", "commander", "node-forge", "@pondwader/socks5-server"} {
		if _, ok := names[dep]; !ok {
			t.Errorf("srt's dependency %s is not pinned", dep)
		}
	}
}

func TestWrapRefusesWhenTheSandboxCouldWriteClubsToolsFolder(t *testing.T) {
	newFakeSrt(t, "exit 0")
	l := newLayout(t)
	mustInstall(t, l.clubHome)
	spec := l.spec()
	spec.Srt = pinnedSrt(l.clubHome)
	spec.TempDirs = []string{filepath.Join(l.clubHome, "tools")}
	if _, _, err := sandbox.Wrap(spec, sandbox.ClaudeSettings(spec), "claude", nil); err == nil {
		t.Fatal("club's tools folder is writable from inside, so srt could be swapped for next time: want an error")
	}
}
