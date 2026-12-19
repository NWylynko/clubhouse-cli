package hoststart_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nwylynko/clubhouse-cli/hoststart"
)

func laptopWithNodeAndPython(t *testing.T) {
	t.Helper()
	bin := t.TempDir()
	for name, version := range map[string]string{"node": "v22.1.0", "python3": "Python 3.12.4"} {
		script := "#!/bin/sh\necho '" + version + "'\n"
		if err := os.WriteFile(filepath.Join(bin, name), []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", bin)
}

func firstLine(s string) string {
	line, _, _ := strings.Cut(s, "\n")
	return line
}

func TestTheHostsFirstLineNamesTheProjectsRuntimeNotTheLaptopsDefault(t *testing.T) {
	laptopWithNodeAndPython(t)
	dir := project(t, map[string]string{"main.py": "from fastapi import FastAPI\napp = FastAPI()\n"})
	r := &hoststart.Running{PIN: "abc123", Stack: hoststart.ProjectStack(hoststart.ProjectRuntime("", nil, dir))}
	got := firstLine(r.PrintJoin())
	if !strings.Contains(got, "python 3.12.4") || strings.Contains(got, "node") {
		t.Fatalf("first line for a FastAPI project on a laptop with node and python = %q, want the project's python and no node", got)
	}
	if strings.Contains(got, "change?") {
		t.Fatalf("first line offers a change nobody can make: %q", got)
	}
}

func TestTheHostsFirstLineNamesNoRuntimeForAProjectWithoutOne(t *testing.T) {
	laptopWithNodeAndPython(t)
	dir := project(t, map[string]string{"project.godot": ""})
	r := &hoststart.Running{PIN: "abc123", Stack: hoststart.ProjectStack(hoststart.ProjectRuntime("", nil, dir))}
	if got := firstLine(r.PrintJoin()); got != "starting session" {
		t.Fatalf("first line for a project with no runtime = %q, want %q", got, "starting session")
	}
}
