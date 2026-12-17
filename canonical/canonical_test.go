package canonical_test

import (
	"context"
	"github.com/nwylynko/clubhouse-cli/internal/gittest"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/nwylynko/clubhouse-cli/canonical"
	sbGit "github.com/nwylynko/clubhouse-cli/git"
	"github.com/nwylynko/clubhouse-cli/gitserver"
	"github.com/nwylynko/clubhouse-cli/syncengine"
)

func TestSyncWorkToMainOverwritesLocalModifications(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	gittest.RequireBin(t)
	root := t.TempDir()
	t.Setenv("CLUB_HOME", filepath.Join(root, "home"))
	sbGit.ResetResolveForTest()

	host, err := canonical.Create(ctx, filepath.Join(root, "canonical"), "dirty1")
	if err != nil {
		t.Fatal(err)
	}
	defer host.Close(ctx)

	if err := host.SyncWorkToMain(ctx); err != nil {
		t.Fatalf("clean SyncWorkToMain: %v", err)
	}
	readme := filepath.Join(host.Work, "README.md")
	original, err := os.ReadFile(readme)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(readme, []byte("uncommitted local edit\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(host.Work, "node_modules"), 0o755); err != nil {
		t.Fatal(err)
	}
	dep := filepath.Join(host.Work, "node_modules", "dep.js")
	if err := os.WriteFile(dep, []byte("installed\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	if err := host.SyncWorkToMain(ctx); err != nil {
		t.Fatalf("SyncWorkToMain on a dirty tree = %v, want it to reset anyway", err)
	}
	if b, err := os.ReadFile(readme); err != nil || string(b) != string(original) {
		t.Fatalf("tracked file not restored from main: %q %v", b, err)
	}
	if b, err := os.ReadFile(dep); err != nil || string(b) != "installed\n" {
		t.Fatalf("reset wiped untracked node_modules: %q %v", b, err)
	}
}

func TestClientPushOverSessionGitServer(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	gittest.RequireBin(t)
	root := t.TempDir()
	t.Setenv("CLUB_HOME", filepath.Join(root, "home"))
	sbGit.ResetResolveForTest()

	host, err := canonical.Create(ctx, filepath.Join(root, "canonical"), "srv001")
	if err != nil {
		t.Fatal(err)
	}
	defer host.Close(ctx)
	url, err := host.StartServer()
	if err != nil {
		t.Fatal(err)
	}
	if err := host.CreateClientBranch(ctx, "client/alice"); err != nil {
		t.Fatal(err)
	}
	work := filepath.Join(root, "alice")
	id := sbGit.SessionIdentity("alice", "srv001")
	if err := syncengine.CloneClient(ctx, url, work, "client/alice", id); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(work, "feat.txt"), []byte("hi\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := syncengine.Push(ctx, work, "client/alice", "origin", "add feat", id); err != nil {
		t.Fatal(err)
	}
	out, err := sbGit.Output(ctx, host.Bare, "show", "client/alice:feat.txt")
	if err != nil || out != "hi\n" {
		t.Fatalf("push did not land on bare: %q %v", out, err)
	}
}

func TestRelocateAndServe(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	gittest.RequireBin(t)
	root := t.TempDir()
	t.Setenv("CLUB_HOME", filepath.Join(root, "home"))
	sbGit.ResetResolveForTest()

	src := filepath.Join(root, "canonical")
	host, err := canonical.Create(ctx, src, "rel001")
	if err != nil {
		t.Fatal(err)
	}
	_ = host.Close(ctx)

	dst := filepath.Join(root, "moved")
	if err := copyDir(src, dst); err != nil {
		t.Fatal(err)
	}
	moved, err := canonical.Open(dst, "rel001")
	if err != nil {
		t.Fatal(err)
	}
	url, err := moved.StartServer()
	if err != nil {
		t.Fatal(err)
	}
	defer moved.Close(ctx)

	work := filepath.Join(root, "clone")
	if err := sbGit.Run(ctx, "", "clone", url, work); err != nil {
		t.Fatal(err)
	}
	body, err := os.ReadFile(filepath.Join(work, "README.md"))
	if err != nil || len(body) == 0 {
		t.Fatalf("clone from relocated canonical failed: %v %q", err, body)
	}
}

func copyDir(src, dst string) error {
	return filepath.Walk(src, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(src, path)
		target := filepath.Join(dst, rel)
		if info.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		in, err := os.Open(path)
		if err != nil {
			return err
		}
		defer in.Close()
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		out, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, info.Mode())
		if err != nil {
			return err
		}
		_, copyErr := io.Copy(out, in)
		closeErr := out.Close()
		if copyErr != nil {
			return copyErr
		}
		return closeErr
	})
}

func TestOpenRemoteFollowsAGitEndpointThatMoved(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	gittest.RequireBin(t)
	root := t.TempDir()
	t.Setenv("CLUB_HOME", filepath.Join(root, "home"))
	sbGit.ResetResolveForTest()

	host, err := canonical.Create(ctx, filepath.Join(root, "canonical"), "moved1")
	if err != nil {
		t.Fatal(err)
	}
	defer host.Close(ctx)
	before, err := host.StartServer()
	if err != nil {
		t.Fatal(err)
	}

	replicaDir := filepath.Join(root, "replica")
	if _, err := canonical.OpenRemote(ctx, replicaDir, "moved1", before); err != nil {
		t.Fatalf("open the replica against the first endpoint: %v", err)
	}

	moved := &gitserver.Server{Bare: host.Bare}
	after, err := moved.Start("canonical.git")
	if err != nil {
		t.Fatal(err)
	}
	defer moved.Close(context.Background())
	if err := host.Close(ctx); err != nil {
		t.Fatal(err)
	}
	if after == before {
		t.Fatalf("the endpoint did not move (%s) — the fixture proves nothing", after)
	}
	if err := host.CreateClientBranch(ctx, "client/bo"); err != nil {
		t.Fatal(err)
	}

	replica, err := canonical.OpenRemote(ctx, replicaDir, "moved1", after)
	if err != nil {
		t.Fatalf("re-open the replica against the endpoint that moved: %v", err)
	}
	if err := replica.Refresh(ctx); err != nil {
		t.Fatalf("the replica cannot fetch after the endpoint moved: %v", err)
	}
	if err := sbGit.Run(ctx, replica.Bare, "rev-parse", "--verify", "refs/heads/client/bo"); err != nil {
		t.Errorf("the replica's mirror never saw the branch pushed to the moved endpoint: %v", err)
	}
	if err := sbGit.Run(ctx, replica.Work, "fetch", "origin", "main"); err != nil {
		t.Errorf("the replica's work clone still points at %s: %v", before, err)
	}
}
