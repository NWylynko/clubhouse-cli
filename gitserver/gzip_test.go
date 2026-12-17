package gitserver_test

import (
	"bytes"
	"compress/gzip"
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	sbGit "github.com/nwylynko/clubhouse-cli/git"
	"github.com/nwylynko/clubhouse-cli/gitserver"
	"github.com/nwylynko/clubhouse-cli/internal/gittest"
)

func TestGzippedUploadPackRequestIsDecoded(t *testing.T) {
	gittest.RequireBin(t)
	ctx := context.Background()
	dir := t.TempDir()
	bare, seed := seedRepo(t, ctx, dir, "gzip01")

	s := &gitserver.Server{Bare: bare}
	url, err := s.Start("canonical.git")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close(ctx)

	head := revParse(t, ctx, seed, "HEAD")
	var body bytes.Buffer
	pktLine(&body, "want "+head+" multi_ack_detailed side-band-64k thin-pack ofs-delta agent=git/test\n")
	body.WriteString("0000")
	pktLine(&body, "done\n")

	var gz bytes.Buffer
	zw := gzip.NewWriter(&gz)
	if _, err := zw.Write(body.Bytes()); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}

	req, err := http.NewRequest("POST", url+"/git-upload-pack", bytes.NewReader(gz.Bytes()))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/x-git-upload-pack-request")
	req.Header.Set("Content-Encoding", "gzip")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	got, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(got, []byte("NAK")) {
		t.Fatalf("upload-pack answered %d bytes without a NAK — the gzipped body never reached it decoded: %q",
			len(got), truncate(got))
	}
	if !bytes.Contains(got, []byte("PACK")) {
		t.Fatalf("no pack in the response (%d bytes): %q", len(got), truncate(got))
	}
}

func TestRealGitFetchOverAGzippedRequest(t *testing.T) {
	gittest.RequireBin(t)
	ctx := context.Background()
	dir := t.TempDir()
	bare, seed := seedRepo(t, ctx, dir, "gzip02")

	c := &sbGit.Cmd{Dir: seed, Env: sbGit.SessionIdentity("host", "gzip02").EnvVars()}
	run := func(args ...string) {
		t.Helper()
		if err := c.Run(ctx, args...); err != nil {
			t.Fatalf("%v: %v", args, err)
		}
	}
	const branches = 90
	for i := 0; i < branches; i++ {
		b := fmt.Sprintf("client/agent-%02d", i)
		run("checkout", "-B", b, "main")
		write(t, seed, "f.txt", fmt.Sprintf("%s first\n", b))
		run("add", "-A")
		run("commit", "-m", "first "+b)
		run("push", "-q", bare, b)
	}

	s := &gitserver.Server{Bare: bare}
	url, err := s.Start("canonical.git")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close(ctx)

	clone := filepath.Join(dir, "clone")
	if err := sbGit.Run(ctx, "", "clone", "-q", url, clone); err != nil {
		t.Fatalf("clone: %v", err)
	}

	for i := 0; i < branches; i++ {
		b := fmt.Sprintf("client/agent-%02d", i)
		run("checkout", "-q", b)
		write(t, seed, "f.txt", fmt.Sprintf("%s second\n", b))
		run("add", "-A")
		run("commit", "-m", "second "+b)
		run("push", "-q", bare, b)
	}

	cc := &sbGit.Cmd{Dir: clone, Env: sbGit.SessionIdentity("conductor", "gzip02").EnvVars()}
	if err := cc.Run(ctx, "remote", "update", "--prune"); err != nil {
		t.Fatalf("remote update --prune (the conductor's tick): %v", err)
	}
	out, err := sbGit.Output(ctx, clone, "rev-parse", "origin/client/agent-00")
	if err != nil {
		t.Fatal(err)
	}
	if want := revParse(t, ctx, seed, "client/agent-00"); strings.TrimSpace(out) != want {
		t.Fatalf("origin/client/agent-00 = %s, want %s — the fetch did not land", strings.TrimSpace(out), want)
	}
}

func seedRepo(t *testing.T, ctx context.Context, dir, pin string) (bare, seed string) {
	t.Helper()
	bare = filepath.Join(dir, "bare.git")
	if err := sbGit.Run(ctx, "", "init", "--bare", bare); err != nil {
		t.Fatal(err)
	}
	seed = filepath.Join(dir, "seed")
	if err := os.MkdirAll(seed, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := sbGit.Run(ctx, "", "init", "-b", "main", seed); err != nil {
		t.Fatal(err)
	}
	write(t, seed, "README.md", "hi\n")
	c := &sbGit.Cmd{Dir: seed, Env: sbGit.SessionIdentity("host", pin).EnvVars()}
	for _, args := range [][]string{{"add", "-A"}, {"commit", "-m", "seed"}, {"push", "-q", bare, "main"}} {
		if err := c.Run(ctx, args...); err != nil {
			t.Fatalf("%v: %v", args, err)
		}
	}
	return bare, seed
}

func write(t *testing.T, dir, name, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func revParse(t *testing.T, ctx context.Context, dir, rev string) string {
	t.Helper()
	out, err := sbGit.Output(ctx, dir, "rev-parse", rev)
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(out)
}

func pktLine(w io.Writer, s string) {
	fmt.Fprintf(w, "%04x%s", len(s)+4, s)
}

func truncate(b []byte) string {
	if len(b) > 120 {
		return string(b[:120]) + "…"
	}
	return string(b)
}
