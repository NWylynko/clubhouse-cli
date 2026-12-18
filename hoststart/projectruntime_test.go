package hoststart_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/nwylynko/clubhouse-cli/hoststart"
)

func project(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for rel, body := range files {
		path := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func TestTheSessionRuntimeComesFromTheProject(t *testing.T) {
	cases := []struct {
		name    string
		starter string
		dev     []string
		files   map[string]string
		want    string
	}{
		{name: "a python starter", starter: "fastapi", want: "python"},
		{name: "a go starter", starter: "gin", want: "go"},
		{name: "the static starter needs nothing", starter: "static", want: ""},
		{name: "an empty project needs nothing", want: ""},
		{name: "a starter wins over what the folder holds", starter: "django", files: map[string]string{"package.json": `{"scripts":{"dev":"vite"}}`}, want: "python"},
		{name: "a dev command given at start", dev: []string{"cargo", "run"}, want: "rust"},
		{name: "run.json wins over detection", files: map[string]string{
			".club/run.json": `{"dev":"bun run server.ts"}`, "package.json": `{"scripts":{"dev":"vite"}}`,
		}, want: "bun"},
		{name: "a node project", files: map[string]string{"package.json": `{"scripts":{"dev":"vite"}}`}, want: "node"},
		{name: "an expo project", files: map[string]string{"package.json": `{"dependencies":{"expo":"*"}}`}, want: "node"},
		{name: "a fastapi project", files: map[string]string{"main.py": "from fastapi import FastAPI\napp = FastAPI()\n"}, want: "python"},
		{name: "a uv project", files: map[string]string{"uv.lock": "", "app.py": "print(1)\n"}, want: "python"},
		{name: "a go module", files: map[string]string{"go.mod": "module x\n", "main.go": "package main\nfunc main() {}\n"}, want: "go"},
		{name: "a rails app", files: map[string]string{"bin/rails": "", "Gemfile": ""}, want: "ruby"},
		{name: "a laravel app", files: map[string]string{"artisan": ""}, want: "php"},
		{name: "a godot game has no dev command", files: map[string]string{"project.godot": ""}, want: ""},
		{name: "an unknown dev command asks for nothing", files: map[string]string{".club/run.json": `{"dev":"./serve.sh"}`}, want: ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			dir := ""
			if c.files != nil {
				dir = project(t, c.files)
			}
			if got := hoststart.ProjectRuntime(c.starter, c.dev, dir); got != c.want {
				t.Fatalf("ProjectRuntime = %q, want %q", got, c.want)
			}
		})
	}
}

func TestNoRuntimeMeansNoStackRequirement(t *testing.T) {
	if s := hoststart.ProjectStack(""); s != nil {
		t.Fatalf("ProjectStack(\"\") = %+v, want nil so placement asks for no runtime", s)
	}
	if s := hoststart.ProjectStack("python"); s == nil || s.Runtime != "python" {
		t.Fatalf("ProjectStack(python) = %+v", s)
	}
}
