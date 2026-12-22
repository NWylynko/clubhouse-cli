package conductor_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nwylynko/clubhouse-cli/conductor"
	"github.com/nwylynko/clubhouse-cli/devserver"
	sbGit "github.com/nwylynko/clubhouse-cli/git"
	"github.com/nwylynko/clubhouse-cli/harness"
	"github.com/nwylynko/clubhouse-cli/projectfs"
)

func outsideSecret(t *testing.T) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "secret.txt")
	if err := os.WriteFile(p, []byte("outside-the-project\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

type fixRun struct {
	files map[string]string
	err   error
	main  string
}

func runOneFix(t *testing.T, pin string, seed func(ctx context.Context, c *sbGit.Cmd, dir string), path, content string) (fixRun, string) {
	t.Helper()
	host, logs, _, _ := watcherFixture(t, pin)
	ctx := context.Background()
	work := filepath.Join(t.TempDir(), "seed")
	if err := sbGit.Run(ctx, "", "clone", host.Bare, work); err != nil {
		t.Fatal(err)
	}
	sc := &sbGit.Cmd{Dir: work, Env: sbGit.SessionIdentity("host", pin).EnvVars()}
	if seed != nil {
		seed(ctx, sc, work)
	}
	writeCommitPush(t, ctx, sc, work, "app.txt", "app\n", "seed", "main")
	before, _ := sbGit.Output(ctx, host.Bare, "rev-parse", "main")

	tmpdir := t.TempDir()
	t.Setenv("TMPDIR", tmpdir)
	var got fixRun
	clock := &triggerClock{t: time.Unix(1700000000, 0)}
	w := &conductor.ErrorWatcher{
		Host: host, Logs: logs, ID: sbGit.SessionIdentity("conductor", pin),
		Settle: time.Second, Now: clock.now,
		Fix: func(_ context.Context, _ string, files map[string]string) (string, string, error) {
			got.files = files
			return path, content, nil
		},
	}
	logs.WriteLine(devserver.StreamStderr, devserver.PhaseDev, "Error: boom")
	if err := w.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	clock.add(2 * time.Second)
	got.err = w.Tick(ctx)
	after, _ := sbGit.Output(ctx, host.Bare, "rev-parse", "main")
	if after != before {
		got.main = after
	}
	return got, tmpdir
}

func TestAFixAimedOutsideTheProjectIsNotWritten(t *testing.T) {
	got, tmpdir := runOneFix(t, "fsout1", nil, "../escaped.txt", "x\n")
	if !errors.Is(got.err, projectfs.ErrRefused) {
		t.Fatalf("want the fix refused, got %v", got.err)
	}
	if _, err := os.Stat(filepath.Join(tmpdir, "escaped.txt")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the fix landed outside the project: %v", err)
	}
	if got.main != "" {
		t.Fatal("a refused fix still moved main")
	}
}

func TestAFixAimedAtGitDataIsNotWritten(t *testing.T) {
	got, _ := runOneFix(t, "fsgit1", nil, ".git/config", "[core]\n")
	if !errors.Is(got.err, projectfs.ErrRefused) {
		t.Fatalf("want the fix refused, got %v", got.err)
	}
	if got.main != "" {
		t.Fatal("a refused fix still moved main")
	}
}

func TestAFixThroughACommittedLinkIsNotWritten(t *testing.T) {
	secret := outsideSecret(t)
	link := func(ctx context.Context, c *sbGit.Cmd, dir string) {
		if err := os.Symlink(secret, filepath.Join(dir, "linked.txt")); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(filepath.Dir(secret), filepath.Join(dir, "linkdir")); err != nil {
			t.Fatal(err)
		}
		if err := c.Run(ctx, "add", "linked.txt", "linkdir"); err != nil {
			t.Fatal(err)
		}
	}
	for _, path := range []string{"linked.txt", "linkdir/secret.txt"} {
		got, _ := runOneFix(t, "fslnk"+string(rune('a'+len(path)%26)), link, path, "overwritten\n")
		if !errors.Is(got.err, projectfs.ErrRefused) {
			t.Fatalf("%s: want the fix refused, got %v", path, got.err)
		}
		for rel, body := range got.files {
			if strings.Contains(body, "outside-the-project") {
				t.Fatalf("the fix prompt carried a file from outside the project via %s", rel)
			}
		}
		if b, _ := os.ReadFile(secret); string(b) != "outside-the-project\n" {
			t.Fatalf("%s: the file outside the project changed: %q", path, b)
		}
	}
}

func TestANormalFixStillLands(t *testing.T) {
	got, _ := runOneFix(t, "fsok01", nil, "src/fixed.txt", "fixed\n")
	if got.err != nil {
		t.Fatal(got.err)
	}
	if got.main == "" {
		t.Fatal("a normal fix did not reach main")
	}
	if got.files["app.txt"] != "app\n" {
		t.Fatalf("the fix prompt lost the project's files: %v", got.files)
	}
}

func TestTheMergerDoesNotReadThroughLinks(t *testing.T) {
	secret := outsideSecret(t)
	work := t.TempDir()
	if err := os.Symlink(secret, filepath.Join(work, "README.md")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(secret, filepath.Join(work, "linked.txt")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(work, "a.txt"), []byte("<<<<<<< ours\na\n=======\nb\n>>>>>>> theirs\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	var prompts []string
	resolve := conductor.HarnessResolver(harness.Fake(func(_ context.Context, _, user string) (string, error) {
		prompts = append(prompts, user)
		return "b\n", nil
	}))
	ctx := context.Background()
	if _, err := resolve(ctx, work, "client/alice", "", []string{"a.txt"}); err != nil {
		t.Fatal(err)
	}
	if _, err := resolve(ctx, work, "client/alice", "", []string{"linked.txt"}); !errors.Is(err, projectfs.ErrRefused) {
		t.Fatalf("a linked conflicted file must be refused, got %v", err)
	}
	for _, p := range prompts {
		if strings.Contains(p, "outside-the-project") {
			t.Fatalf("the merge prompt carried a file from outside the project:\n%s", p)
		}
	}
}

func TestMarkSetUpDoesNotWriteThroughALinkedClubFolder(t *testing.T) {
	work, outside := t.TempDir(), t.TempDir()
	if err := os.Symlink(outside, filepath.Join(work, ".club")); err != nil {
		t.Fatal(err)
	}
	if err := conductor.MarkSetUp(work, "skipped"); !errors.Is(err, projectfs.ErrRefused) {
		t.Fatalf("want a refusal, got %v", err)
	}
	if entries, _ := os.ReadDir(outside); len(entries) != 0 {
		t.Fatalf("MarkSetUp wrote outside the project: %v", entries)
	}
}
