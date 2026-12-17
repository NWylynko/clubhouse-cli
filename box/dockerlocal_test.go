//go:build dockerlocal

package box_test

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/nwylynko/clubhouse-cli/box"
)

func TestPullPathAgainstLocalRegistry(t *testing.T) {
	if _, err := exec.LookPath("docker"); err != nil {
		t.Skip("docker not on PATH")
	}
	ctx := context.Background()
	version := "test-" + fmt.Sprintf("%d", time.Now().Unix())
	ref := "localhost:5000/clubhouse-box:" + version

	if out, err := exec.Command("curl", "-sf", "http://127.0.0.1:5000/v2/").CombinedOutput(); err != nil {
		t.Skipf("local registry:2 not reachable on :5000 (%v: %s) — start with: docker run -d -p 5000:5000 registry:2", err, out)
	}

	root, err := repoRoot()
	if err != nil {
		t.Fatal(err)
	}
	arch := runtime.GOARCH
	if arch == "x86_64" {
		arch = "amd64"
	}
	build := exec.Command("docker", "buildx", "build",
		"--platform", "linux/"+arch,
		"-f", "clubhouse-cli/box/Dockerfile.ci",
		"--build-arg", "VERSION="+version,
		"--build-arg", "REVISION=dockerlocal",
		"-t", ref,
		"--push",
		".",
	)
	build.Dir = root
	build.Stdout = os.Stdout
	build.Stderr = os.Stderr
	if err := build.Run(); err != nil {
		t.Fatalf("build+push to local registry: %v", err)
	}

	pin := "dckrlo"
	container := "clubhouse-" + pin
	_ = exec.Command("docker", "rm", "-f", container).Run()
	t.Cleanup(func() {
		_ = exec.Command("docker", "rm", "-f", container).Run()
	})

	r := box.LocalRunner{}
	b, err := box.Provision(ctx, r, box.Options{
		PIN:        pin,
		ImageRef:   ref,
		CLIVersion: version,
		Network:    "host",
		PullPolicy: "always",
		ServeOnly:  true,
	})
	if err != nil {
		t.Fatalf("provision via pull: %v", err)
	}
	if b.GitURL == "" || b.Rendezvous == "" {
		t.Fatalf("missing endpoints: %+v", b)
	}
	if !strings.Contains(b.Image, ref) && b.Image != ref {
		t.Fatalf("Box.Image = %q, want %s", b.Image, ref)
	}
}

func repoRoot() (string, error) {
	wd, err := os.Getwd()
	if err != nil {
		return "", err
	}
	dir := wd
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir, nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", fmt.Errorf("go.mod not found from %s", wd)
		}
		dir = parent
	}
}
