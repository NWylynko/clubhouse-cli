package gitserver_test

import (
	"context"
	"github.com/nwylynko/clubhouse-cli/gitserver"
	"github.com/nwylynko/clubhouse-cli/internal/gittest"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nwylynko/clubhouse-cli/devserver"
	sbGit "github.com/nwylynko/clubhouse-cli/git"
)

func TestServesLogs(t *testing.T) {
	gittest.RequireBin(t)
	ctx := context.Background()
	bare := filepath.Join(t.TempDir(), "bare.git")
	if err := sbGit.Run(ctx, "", "init", "--bare", bare); err != nil {
		t.Fatal(err)
	}

	captured := "compiling…\nERROR: boom\n"
	s := &gitserver.Server{Bare: bare, Logs: func() string { return captured }}
	url, err := s.Start("canonical.git")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close(ctx)

	base := url[:len(url)-len("/canonical.git")]
	resp, err := http.Get(base + "/logs")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if string(body) != captured {
		t.Fatalf("/logs = %q, want %q", body, captured)
	}
}

func TestServesLogsEmptyWhenUnset(t *testing.T) {
	gittest.RequireBin(t)
	ctx := context.Background()
	bare := filepath.Join(t.TempDir(), "bare.git")
	if err := sbGit.Run(ctx, "", "init", "--bare", bare); err != nil {
		t.Fatal(err)
	}
	s := &gitserver.Server{Bare: bare}
	url, err := s.Start("canonical.git")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close(ctx)
	base := url[:len(url)-len("/canonical.git")]
	resp, err := http.Get(base + "/logs")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", resp.StatusCode)
	}
	body, _ := io.ReadAll(resp.Body)
	if len(body) != 0 {
		t.Fatalf("expected empty logs, got %q", body)
	}
}

func TestServesLogsFilteredByStreamAndPhase(t *testing.T) {
	gittest.RequireBin(t)
	ctx := context.Background()
	bare := filepath.Join(t.TempDir(), "bare.git")
	if err := sbGit.Run(ctx, "", "init", "--bare", bare); err != nil {
		t.Fatal(err)
	}

	logs := &devserver.LogBuffer{}
	logs.WriteLine(devserver.StreamStderr, devserver.PhaseInstall, "npm WARN ERESOLVE overriding peer dependency")
	logs.WriteLine(devserver.StreamStdout, devserver.PhaseDev, "GET / 200 in 80ms")
	logs.WriteLine(devserver.StreamStderr, devserver.PhaseDev, "Failed to compile")

	s := &gitserver.Server{
		Bare: bare,
		Logs: logs.String,
		LogsSelect: func(stream, phase string) string {
			return logs.Select(devserver.Stream(stream), devserver.Phase(phase))
		},
	}
	url, err := s.Start("canonical.git")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close(ctx)
	base := url[:len(url)-len("/canonical.git")]

	get := func(path string) string {
		resp, err := http.Get(base + path)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		body, _ := io.ReadAll(resp.Body)
		return string(body)
	}

	if all := get("/logs"); !strings.Contains(all, "npm WARN") || !strings.Contains(all, "GET / 200") || !strings.Contains(all, "Failed to compile") {
		t.Fatalf("unfiltered /logs must stay the whole buffer, got %q", all)
	}

	watched := get("/logs?stream=stderr&phase=dev")
	if !strings.Contains(watched, "Failed to compile") {
		t.Fatalf("filtered view lost the dev-server error, got %q", watched)
	}
	if strings.Contains(watched, "npm WARN") || strings.Contains(watched, "GET / 200") {
		t.Fatalf("filtered view leaked install noise or stdout, got %q", watched)
	}
}
