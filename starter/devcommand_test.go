package starter_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/nwylynko/clubhouse-cli/devserver"
	"github.com/nwylynko/clubhouse-cli/starter"
)

var nodeApp = map[string]string{"package.json": `{"scripts":{"dev":"vite"}}`, "package-lock.json": "{}"}
var goApp = map[string]string{"go.mod": "module app\n", "go.sum": "", "main.go": "package main\n\nfunc main() {}\n"}

var scaffolds = map[string]map[string]string{
	"nextjs":       nodeApp,
	"vite-react":   nodeApp,
	"vite-vue":     nodeApp,
	"sveltekit":    nodeApp,
	"astro":        nodeApp,
	"nuxt":         nodeApp,
	"react-router": nodeApp,
	"express":      {"package.json": `{"scripts":{"start":"node ./bin/www"}}`, "bin/www": ""},
	"hono":         {"package.json": `{"scripts":{"dev":"tsx watch src/index.ts"}}`, "src/index.ts": ""},
	"nestjs":       {"package.json": `{"scripts":{"start":"nest start","start:dev":"nest start --watch"}}`, "src/main.ts": ""},
	"node":         {"package.json": `{"scripts":{"dev":"node --watch server.js"}}`, "server.js": ""},

	"bun-hono": {"package.json": `{"scripts":{"dev":"bun run --hot src/index.ts"}}`, "bun.lock": "{}", "src/index.ts": ""},
	"bun":      {"package.json": `{"name":"app","module":"index.ts","type":"module"}`, "bun.lock": "{}", "index.ts": ""},

	"fastapi": {"pyproject.toml": "[project]\nname = \"app\"\n\n[tool.fastapi]\nentrypoint = \"app.main:app\"\n", "uv.lock": "", "src/app/__init__.py": "", "src/app/main.py": "from fastapi import FastAPI\n\napp = FastAPI()\n"},
	"django":  {"requirements.txt": "django\n", "manage.py": "#!/usr/bin/env python\n", "mysite/settings.py": ""},
	"flask":   {"requirements.txt": "flask\n", "app.py": "from flask import Flask\n\napp = Flask(__name__)\n"},
	"python":  {"main.py": "from http.server import HTTPServer\n"},

	"go-nethttp": goApp,
	"gin":        goApp,
	"echo":       goApp,
	"go":         goApp,

	"laravel": {"artisan": "", "composer.json": "{}", "composer.lock": "{}", "package.json": `{"scripts":{"dev":"vite"}}`, "public/index.php": ""},
	"symfony": {"bin/console": "", "composer.json": "{}", "composer.lock": "{}", "public/index.php": ""},
	"php":     {"index.php": "<?php\n"},

	"rails":   {"Gemfile": "gem 'rails'\n", "Gemfile.lock": "", "bin/rails": "", "config.ru": ""},
	"sinatra": {"Gemfile": "gem 'sinatra'\n", "app.rb": "require 'sinatra'\n"},

	"static": {"index.html": "<!doctype html>\n", "style.css": ""},
}

func TestEveryStarterScaffoldGetsADevServer(t *testing.T) {
	for _, s := range starter.Registry {
		t.Run(s.ID, func(t *testing.T) {
			files, ok := scaffolds[s.ID]
			if !ok {
				t.Fatalf("no scaffold shape for starter %q: add the files its official tooling creates to scaffolds", s.ID)
			}
			dir := t.TempDir()
			for rel, body := range files {
				p := filepath.Join(dir, filepath.FromSlash(rel))
				if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			if dev := devserver.DetectDev(dir); len(dev) == 0 {
				t.Errorf("%s scaffold gets no dev command, so `club site` has nothing to serve", s.ID)
			}
		})
	}
}
