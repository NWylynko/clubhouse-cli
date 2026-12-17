package gitserver_test

import (
	"bufio"
	"context"
	"encoding/json"
	"github.com/nwylynko/clubhouse-cli/gitserver"
	"github.com/nwylynko/clubhouse-cli/internal/gittest"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nwylynko/clubhouse-cli/devserver"
	sbGit "github.com/nwylynko/clubhouse-cli/git"
)

func TestServesLogsWithACursorForFollowing(t *testing.T) {
	gittest.RequireBin(t)
	ctx := context.Background()
	bare := filepath.Join(t.TempDir(), "bare.git")
	if err := sbGit.Run(ctx, "", "init", "--bare", bare); err != nil {
		t.Fatal(err)
	}

	logs := &devserver.LogBuffer{}
	logs.WriteLine(devserver.StreamStderr, devserver.PhaseInstall, "npm WARN peer dep")
	logs.WriteLine(devserver.StreamStdout, devserver.PhaseDev, "ready on :3000")

	s := &gitserver.Server{
		Bare: bare,
		Logs: logs.String,
		LogsSelect: func(stream, phase string) string {
			return logs.Select(devserver.Stream(stream), devserver.Phase(phase))
		},
		LogsSince:     logs.Since,
		LogsSubscribe: logs.Subscribe,
	}
	url, err := s.Start("canonical.git")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close(ctx)
	base := url[:len(url)-len("/canonical.git")]

	follow := func(path string) devserver.LogPage {
		resp, err := http.Get(base + path)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("%s → %d", path, resp.StatusCode)
		}
		body, _ := io.ReadAll(resp.Body)
		var page devserver.LogPage
		if err := json.Unmarshal(body, &page); err != nil {
			t.Fatalf("%s returned %q: %v", path, body, err)
		}
		return page
	}

	first := follow("/logs?since=0")
	if len(first.Lines) != 2 || first.Lines[1].Text != "ready on :3000" {
		t.Fatalf("first page = %+v", first.Lines)
	}
	if first.Lines[0].Stream != devserver.StreamStderr || first.Lines[0].Phase != devserver.PhaseInstall {
		t.Fatalf("tags did not survive the wire: %+v", first.Lines[0])
	}

	if caught := follow("/logs?since=" + itoa(first.Cursor)); len(caught.Lines) != 0 {
		t.Fatalf("a caught-up follower was re-sent %d line(s)", len(caught.Lines))
	}
	logs.WriteLine(devserver.StreamStderr, devserver.PhaseDev, "Failed to compile")
	next := follow("/logs?since=" + itoa(first.Cursor))
	if len(next.Lines) != 1 || next.Lines[0].Text != "Failed to compile" {
		t.Fatalf("follow page = %+v", next.Lines)
	}

	filtered := follow("/logs?since=0&stream=stderr&phase=dev")
	if len(filtered.Lines) != 1 || filtered.Lines[0].Text != "Failed to compile" {
		t.Fatalf("filtered page = %+v", filtered.Lines)
	}
}

func TestLogsWithoutACursorStaysPlainText(t *testing.T) {
	gittest.RequireBin(t)
	ctx := context.Background()
	bare := filepath.Join(t.TempDir(), "bare.git")
	if err := sbGit.Run(ctx, "", "init", "--bare", bare); err != nil {
		t.Fatal(err)
	}
	logs := &devserver.LogBuffer{}
	logs.WriteLine(devserver.StreamStderr, devserver.PhaseDev, "Failed to compile")

	s := &gitserver.Server{Bare: bare, Logs: logs.String, LogsSince: logs.Since, LogsSubscribe: logs.Subscribe}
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
	if string(body) != logs.String() {
		t.Fatalf("/logs = %q, want the merged text buffer %q", body, logs.String())
	}
	if ct := resp.Header.Get("Content-Type"); ct != "text/plain; charset=utf-8" {
		t.Fatalf("content-type = %q", ct)
	}
}

func TestServesLogsAsAHeldStream(t *testing.T) {
	gittest.RequireBin(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	bare := filepath.Join(t.TempDir(), "bare.git")
	if err := sbGit.Run(ctx, "", "init", "--bare", bare); err != nil {
		t.Fatal(err)
	}
	logs := &devserver.LogBuffer{}
	s := &gitserver.Server{
		Bare:          bare,
		Logs:          logs.String,
		LogsSince:     logs.Since,
		LogsSubscribe: logs.Subscribe,
	}
	url, err := s.Start("canonical.git")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close(ctx)
	base := url[:len(url)-len("/canonical.git")]

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/logs?since=0&stream=stderr&phase=dev", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Accept", "text/event-stream")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(resp.Body)
		t.Fatalf("SSE status %d: %s", resp.StatusCode, b)
	}
	if ct := resp.Header.Get("Content-Type"); ct != "text/event-stream" {
		t.Fatalf("content-type = %q, want text/event-stream", ct)
	}

	pages := make(chan devserver.LogPage, 4)
	go func() {
		defer close(pages)
		sc := bufio.NewScanner(resp.Body)
		sc.Buffer(make([]byte, 0, 64*1024), 1024*1024)
		var event, data string
		for sc.Scan() {
			line := sc.Text()
			switch {
			case strings.HasPrefix(line, "event:"):
				event = strings.TrimSpace(strings.TrimPrefix(line, "event:"))
			case strings.HasPrefix(line, "data:"):
				data = strings.TrimSpace(strings.TrimPrefix(line, "data:"))
			case line == "":
				if event == "page" && data != "" {
					var page devserver.LogPage
					if err := json.Unmarshal([]byte(data), &page); err == nil {
						pages <- page
					}
				}
				event, data = "", ""
			}
		}
	}()

	logs.WriteLine(devserver.StreamStderr, devserver.PhaseDev, "Failed to compile")
	select {
	case page := <-pages:
		if len(page.Lines) != 1 || page.Lines[0].Text != "Failed to compile" {
			t.Fatalf("stream page = %+v", page)
		}
		cancel()
		resp.Body.Close()
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for a streamed log page")
	}
}

func itoa(n int64) string {
	if n == 0 {
		return "0"
	}
	var b []byte
	for n > 0 {
		b = append([]byte{byte('0' + n%10)}, b...)
		n /= 10
	}
	return string(b)
}
