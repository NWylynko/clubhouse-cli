package runtime_test

import (
	"context"
	"github.com/nwylynko/clubhouse-cli/internal/gittest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nwylynko/clubhouse-cli/devserver"
	sbGit "github.com/nwylynko/clubhouse-cli/git"
	"github.com/nwylynko/clubhouse-cli/runtime"
)

func TestReconcileAppliesMigrationAndEnv(t *testing.T) {
	ctx := context.Background()
	gittest.RequireBin(t)
	sbGit.ResetResolveForTest()
	dir := t.TempDir()
	must(t, sbGit.Run(ctx, "", "init", dir))
	id := sbGit.SessionIdentity("t", "pin")
	c := &sbGit.Cmd{Dir: dir, Env: id.EnvVars()}
	must(t, os.WriteFile(filepath.Join(dir, "README"), []byte("x\n"), 0o644))
	must(t, c.Run(ctx, "add", "."))
	must(t, c.Run(ctx, "commit", "-m", "init"))
	old, _ := c.Output(ctx, "rev-parse", "HEAD")

	must(t, os.MkdirAll(filepath.Join(dir, "migrations"), 0o755))
	must(t, os.WriteFile(filepath.Join(dir, "migrations/001.sql"), []byte("CREATE TABLE t;\n"), 0o644))
	must(t, os.MkdirAll(filepath.Join(dir, ".club"), 0o755))
	must(t, os.WriteFile(filepath.Join(dir, runtime.SharedEnvPath), []byte("PORT=9\n"), 0o644))
	must(t, c.Run(ctx, "add", "."))
	must(t, c.Run(ctx, "commit", "-m", "mig+env"))
	newH, _ := c.Output(ctx, "rev-parse", "HEAD")

	marker := filepath.Join(dir, "migrated")
	res, err := runtime.Reconcile(ctx, runtime.Options{
		WorkDir:    dir,
		MigrateCmd: []string{"sh", "-c", "echo ok > " + marker},
	}, strings.TrimSpace(old), strings.TrimSpace(newH))
	if err != nil {
		t.Fatal(err)
	}
	if !res.Migrated || !res.EnvApplied {
		t.Fatalf("want migrated+env, got %+v", res)
	}
	if _, err := os.Stat(marker); err != nil {
		t.Fatal("migrate cmd did not run")
	}
	env, _ := os.ReadFile(filepath.Join(dir, ".env"))
	if !strings.Contains(string(env), "PORT=9") {
		t.Fatalf(".env: %q", env)
	}
}

func TestReseedRequiresSignal(t *testing.T) {
	ctx := context.Background()
	gittest.RequireBin(t)
	sbGit.ResetResolveForTest()
	dir := t.TempDir()
	must(t, sbGit.Run(ctx, "", "init", dir))
	id := sbGit.SessionIdentity("t", "pin")
	c := &sbGit.Cmd{Dir: dir, Env: id.EnvVars()}
	must(t, os.WriteFile(filepath.Join(dir, "a"), []byte("1\n"), 0o644))
	must(t, c.Run(ctx, "add", "."))
	must(t, c.Run(ctx, "commit", "-m", "init"))
	old, _ := c.Output(ctx, "rev-parse", "HEAD")

	marker := filepath.Join(dir, "seed")
	must(t, os.WriteFile(filepath.Join(dir, "a"), []byte("2\n"), 0o644))
	must(t, c.Run(ctx, "add", "."))
	must(t, c.Run(ctx, "commit", "-m", "no signal"))
	mid, _ := c.Output(ctx, "rev-parse", "HEAD")

	res, err := runtime.Reconcile(ctx, runtime.Options{
		WorkDir:   dir,
		ReseedCmd: []string{"sh", "-c", "echo x > " + marker},
	}, strings.TrimSpace(old), strings.TrimSpace(mid))
	if err != nil {
		t.Fatal(err)
	}
	if res.Reseeded {
		t.Fatal("reseed without signal")
	}

	must(t, os.WriteFile(filepath.Join(dir, "a"), []byte("3\n"), 0o644))
	must(t, c.Run(ctx, "add", "."))
	must(t, c.Run(ctx, "commit", "-m", "Clubhouse-Intent: club:reseed now"))
	newH, _ := c.Output(ctx, "rev-parse", "HEAD")

	res, err = runtime.Reconcile(ctx, runtime.Options{
		WorkDir:   dir,
		ReseedCmd: []string{"sh", "-c", "echo x > " + marker},
	}, strings.TrimSpace(mid), strings.TrimSpace(newH))
	if err != nil {
		t.Fatal(err)
	}
	if !res.Reseeded {
		t.Fatal("expected reseed with signal")
	}
}

func TestMigrationFailureSurfacesToLogs(t *testing.T) {
	ctx := context.Background()
	gittest.RequireBin(t)
	sbGit.ResetResolveForTest()
	dir := t.TempDir()
	must(t, sbGit.Run(ctx, "", "init", dir))
	id := sbGit.SessionIdentity("t", "pin")
	c := &sbGit.Cmd{Dir: dir, Env: id.EnvVars()}
	must(t, os.WriteFile(filepath.Join(dir, "README"), []byte("x\n"), 0o644))
	must(t, c.Run(ctx, "add", "."))
	must(t, c.Run(ctx, "commit", "-m", "init"))
	old, _ := c.Output(ctx, "rev-parse", "HEAD")

	must(t, os.MkdirAll(filepath.Join(dir, "migrations"), 0o755))
	must(t, os.WriteFile(filepath.Join(dir, "migrations/001.sql"), []byte("CREATE TABLE t;\n"), 0o644))
	must(t, c.Run(ctx, "add", "."))
	must(t, c.Run(ctx, "commit", "-m", "mig"))
	newH, _ := c.Output(ctx, "rev-parse", "HEAD")

	dev := &devserver.Supervisor{WorkDir: dir, Logs: &devserver.LogBuffer{}}
	res, err := runtime.Reconcile(ctx, runtime.Options{
		WorkDir:    dir,
		MigrateCmd: []string{"sh", "-c", "echo boom >&2; exit 3"},
		Dev:        dev,
	}, strings.TrimSpace(old), strings.TrimSpace(newH))
	if err == nil {
		t.Fatal("expected a migration error")
	}
	if res.Migrated {
		t.Fatal("failed migration must not be counted as applied")
	}
	if logs := dev.Logs.String(); !strings.Contains(logs, "ERROR:") {
		t.Fatalf("migration failure not surfaced to dev log for the error-watcher: %q", logs)
	}
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
