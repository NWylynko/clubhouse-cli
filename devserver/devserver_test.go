package devserver_test

import (
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/nwylynko/clubhouse-cli/devserver"
	sbGit "github.com/nwylynko/clubhouse-cli/git"
	"github.com/nwylynko/clubhouse-cli/internal/gittest"
)

func TestRunPassthroughStreamsOutput(t *testing.T) {
	dir := t.TempDir()
	var buf bytes.Buffer
	err := devserver.Run(context.Background(), dir, []string{"sh", "-c", "echo hello-from-run"}, &buf)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(buf.String(), "hello-from-run") {
		t.Fatalf("got %q", buf.String())
	}
}

func TestDevChildReceivesTheSupervisorsPortNotACommittedOne(t *testing.T) {
	dir := t.TempDir()
	must(t, os.WriteFile(filepath.Join(dir, ".env"), []byte("PORT=4000\n"), 0o644))
	t.Setenv("PORT", "4001")
	out := filepath.Join(dir, "port.out")
	s := &devserver.Supervisor{
		WorkDir: dir,
		Command: []string{"sh", "-c", "printf '%s' \"$PORT\" > port.out"},
		Logs:    &devserver.LogBuffer{},
	}
	if err := s.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	waitFor(t, 2*time.Second, func() bool {
		b, err := os.ReadFile(out)
		return err == nil && len(b) > 0
	}, "child never wrote its PORT")
	b, _ := os.ReadFile(out)
	if got, want := string(b), strconv.Itoa(s.Port()); got != want {
		t.Fatalf("child saw PORT=%s, want the supervisor's port %s", got, want)
	}
}

func TestSupervisorReportsAnImmediateExit(t *testing.T) {
	s := &devserver.Supervisor{
		WorkDir: t.TempDir(),
		Command: []string{"sh", "-c", "echo boom >&2; exit 1"},
	}
	if err := s.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	select {
	case <-s.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("supervisor never reported the process exiting")
	}
	if s.Running() {
		t.Fatal("Running() true for a process that exited")
	}
	err := s.Err()
	if err == nil {
		t.Fatal("Err() nil — a dev server that dies on startup must be visible")
	}
	if !strings.Contains(err.Error(), "1") {
		t.Fatalf("error should carry the exit status, got %v", err)
	}
	if !strings.Contains(s.Logs.String(), "boom") {
		t.Fatalf("its output must be captured for the report, got %q", s.Logs.String())
	}
	if !strings.Contains(s.Logs.Tail(5), "boom") {
		t.Fatalf("Tail should show the last lines, got %q", s.Logs.Tail(5))
	}
}

func TestSupervisorStopIsNotReportedAsAFailure(t *testing.T) {
	s := &devserver.Supervisor{
		WorkDir: t.TempDir(),
		Command: []string{"sh", "-c", "while true; do sleep 0.05; done"},
	}
	if err := s.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	if !s.Running() {
		t.Fatal("Running() false for a live process")
	}
	if err := s.Stop(); err != nil {
		t.Fatal(err)
	}
	select {
	case <-s.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("stop did not reap the process")
	}
	if err := s.Err(); err != nil {
		t.Fatalf("Err() = %v after a deliberate Stop, want nil", err)
	}
	if s.Running() {
		t.Fatal("Running() true after Stop")
	}
}

func TestSupervisorWithNoCommandIsNeitherRunningNorFailed(t *testing.T) {
	s := &devserver.Supervisor{WorkDir: t.TempDir()}
	if err := s.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	if s.Running() || s.Err() != nil {
		t.Fatalf("running=%v err=%v", s.Running(), s.Err())
	}
}

func TestPostMergeInstallOnLockfileChange(t *testing.T) {
	ctx := context.Background()
	gittest.RequireBin(t)
	root := t.TempDir()
	t.Setenv("CLUB_HOME", filepath.Join(root, "home"))
	sbGit.ResetResolveForTest()

	work := filepath.Join(root, "work")
	must(t, sbGit.Run(ctx, "", "init", work))
	id := sbGit.SessionIdentity("t", "dev001")
	c := &sbGit.Cmd{Dir: work, Env: id.EnvVars()}
	must(t, os.WriteFile(filepath.Join(work, "package.json"), []byte("{}\n"), 0o644))
	must(t, c.Run(ctx, "add", "package.json"))
	must(t, c.Run(ctx, "commit", "-m", "base"))
	must(t, c.Run(ctx, "branch", "-M", "main"))
	old, _ := c.Output(ctx, "rev-parse", "HEAD")

	must(t, os.WriteFile(filepath.Join(work, "package-lock.json"), []byte(`{"lockfileVersion":1}`+"\n"), 0o644))
	must(t, c.Run(ctx, "add", "package-lock.json"))
	must(t, c.Run(ctx, "commit", "-m", "lock"))
	newH, _ := c.Output(ctx, "rev-parse", "HEAD")

	marker := filepath.Join(root, "ran")
	err := devserver.PostMergeInstall(ctx, work, strings.TrimSpace(old), strings.TrimSpace(newH),
		[]string{"sh", "-c", "echo installed > " + marker}, sbGit.Output, nil)
	if err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(marker)
	if err != nil || !strings.Contains(string(b), "installed") {
		t.Fatalf("install marker: %q %v", b, err)
	}
}

func TestInstallRunsWithoutAnyGitRange(t *testing.T) {
	dir := t.TempDir()
	var buf bytes.Buffer
	err := devserver.Install(context.Background(), dir,
		[]string{"sh", "-c", "echo first-boot-ok; touch installed"}, &buf)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(buf.String(), "first-boot-ok") {
		t.Fatalf("install stdout/stderr must stream to the writer, got %q", buf.String())
	}
	if _, err := os.Stat(filepath.Join(dir, "installed")); err != nil {
		t.Fatalf("install command did not run in workDir: %v", err)
	}
}

func TestInstallFailureCarriesItsOutput(t *testing.T) {
	dir := t.TempDir()
	var buf bytes.Buffer
	err := devserver.Install(context.Background(), dir,
		[]string{"sh", "-c", "echo boom-from-install >&2; exit 7"}, &buf)
	if err == nil {
		t.Fatal("want a non-nil error from a failing install")
	}
	got := err.Error()
	for _, want := range []string{"install", "boom-from-install", "exit status 7"} {
		if !strings.Contains(got, want) {
			t.Fatalf("error should carry %q, got %q", want, got)
		}
	}
	if !strings.Contains(buf.String(), "boom-from-install") {
		t.Fatalf("streamed output missing failure text, got %q", buf.String())
	}
}

func TestCanceledInstallReturnsWithoutWaitingForGrandchildren(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	go func() { time.Sleep(100 * time.Millisecond); cancel() }()

	start := time.Now()
	err := devserver.Install(ctx, t.TempDir(), []string{"sh", "-c", "sleep 30"}, io.Discard)
	elapsed := time.Since(start)

	if err == nil {
		t.Fatal("a killed install must report an error")
	}
	if elapsed > 15*time.Second {
		t.Fatalf("Install blocked %s waiting for a grandchild to release the pipe — "+
			"needs a WaitDelay so host start can't hang on Ctrl-C", elapsed.Round(time.Millisecond))
	}
}

func TestPostMergeInstallStreamsToTheDevLog(t *testing.T) {
	ctx := context.Background()
	gittest.RequireBin(t)
	root := t.TempDir()
	t.Setenv("CLUB_HOME", filepath.Join(root, "home"))
	sbGit.ResetResolveForTest()

	work := filepath.Join(root, "work")
	must(t, sbGit.Run(ctx, "", "init", work))
	id := sbGit.SessionIdentity("t", "dev002")
	c := &sbGit.Cmd{Dir: work, Env: id.EnvVars()}
	must(t, os.WriteFile(filepath.Join(work, "package.json"), []byte("{}\n"), 0o644))
	must(t, c.Run(ctx, "add", "package.json"))
	must(t, c.Run(ctx, "commit", "-m", "base"))
	must(t, c.Run(ctx, "branch", "-M", "main"))
	old, _ := c.Output(ctx, "rev-parse", "HEAD")

	must(t, os.WriteFile(filepath.Join(work, "package-lock.json"), []byte(`{"lockfileVersion":1}`+"\n"), 0o644))
	must(t, c.Run(ctx, "add", "package-lock.json"))
	must(t, c.Run(ctx, "commit", "-m", "lock"))
	newH, _ := c.Output(ctx, "rev-parse", "HEAD")

	logs := &devserver.LogBuffer{}
	err := devserver.PostMergeInstall(ctx, work, strings.TrimSpace(old), strings.TrimSpace(newH),
		[]string{"sh", "-c", "echo post-merge-install-output; exit 3"}, sbGit.Output, logs)
	if err == nil {
		t.Fatal("want the failing install's error")
	}
	if !strings.Contains(logs.String(), "post-merge-install-output") {
		t.Fatalf("post-merge install output must reach the dev LogBuffer (/logs), got %q", logs.String())
	}
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func waitFor(t *testing.T, d time.Duration, ok func() bool, msg string) {
	t.Helper()
	deadline := time.Now().Add(d)
	for time.Now().Before(deadline) {
		if ok() {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal(msg)
}

func TestDetectDevReadsPackageJSONScripts(t *testing.T) {
	cases := []struct {
		name  string
		files map[string]string
		want  []string
	}{
		{
			name:  "npm project with a dev script",
			files: map[string]string{"package.json": `{"scripts":{"dev":"next dev"}}`},
			want:  []string{"npm", "run", "dev"},
		},
		{
			name: "pnpm lockfile wins the package manager",
			files: map[string]string{
				"package.json":   `{"scripts":{"dev":"vite"}}`,
				"pnpm-lock.yaml": "lockfileVersion: 9\n",
			},
			want: []string{"pnpm", "run", "dev"},
		},
		{
			name: "yarn lockfile",
			files: map[string]string{
				"package.json": `{"scripts":{"dev":"vite"}}`,
				"yarn.lock":    "# yarn\n",
			},
			want: []string{"yarn", "run", "dev"},
		},
		{
			name:  "package.json with no dev script is not a guess",
			files: map[string]string{"package.json": `{"scripts":{"build":"tsc"}}`},
			want:  nil,
		},
		{
			name:  "go module with a main package",
			files: map[string]string{"go.mod": "module x\n", "main.go": "package main\n\nfunc main() {}\n"},
			want:  []string{"go", "run", "."},
		},
		{
			name:  "go module without a main package",
			files: map[string]string{"go.mod": "module x\n", "lib.go": "package x\n"},
			want:  nil,
		},
		{
			name:  "nothing recognizable",
			files: map[string]string{"notes.txt": "hello\n"},
			want:  nil,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			for rel, body := range tc.files {
				if err := os.WriteFile(filepath.Join(dir, rel), []byte(body), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			got := devserver.DetectDev(dir)
			if strings.Join(got, " ") != strings.Join(tc.want, " ") {
				t.Fatalf("DetectDev = %v, want %v", got, tc.want)
			}
		})
	}
}
