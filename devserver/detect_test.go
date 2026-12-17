package devserver_test

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/nwylynko/clubhouse-cli/devserver"
)

func writeTree(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	for rel, body := range files {
		p := filepath.Join(dir, filepath.FromSlash(rel))
		must(t, os.MkdirAll(filepath.Dir(p), 0o755))
		must(t, os.WriteFile(p, []byte(body), 0o644))
	}
}

func TestDetectCoversEveryStackWeOffer(t *testing.T) {
	cases := []struct {
		name    string
		files   map[string]string
		dev     string
		install string
	}{
		{
			name:    "fastapi with requirements.txt",
			files:   map[string]string{"requirements.txt": "fastapi\nuvicorn\n", "main.py": "from fastapi import FastAPI\n\napp = FastAPI()\n"},
			dev:     "python3 -m uvicorn main:app --host 0.0.0.0 --port $PORT",
			install: "python3 -m pip install -r requirements.txt",
		},
		{
			name:    "fastapi in an app package, managed by uv",
			files:   map[string]string{"pyproject.toml": "[project]\nname='x'\n", "uv.lock": "version = 1\n", "app/__init__.py": "", "app/main.py": "import fastapi\napi = fastapi.FastAPI()\n"},
			dev:     "uv run python -m uvicorn app.main:api --host 0.0.0.0 --port $PORT",
			install: "uv sync",
		},
		{
			name:    "fastapi from uv init --package, found by [tool.fastapi]",
			files:   map[string]string{"pyproject.toml": "[project]\nname = \"hello-api\"\n\n[tool.fastapi]\nentrypoint = \"hello_api.main:app\"\n", "uv.lock": "version = 1\n", "src/hello_api/__init__.py": "", "src/hello_api/main.py": "from fastapi import FastAPI\n\napp = FastAPI(title=\"hello-api\")\n"},
			dev:     "uv run python -m uvicorn hello_api.main:app --app-dir src --host 0.0.0.0 --port $PORT",
			install: "uv sync",
		},
		{
			name:    "fastapi in a src package without [tool.fastapi]",
			files:   map[string]string{"requirements.txt": "fastapi\n", "src/api/__init__.py": "", "src/api/main.py": "from fastapi import FastAPI\napp = FastAPI()\n"},
			dev:     "python3 -m uvicorn api.main:app --app-dir src --host 0.0.0.0 --port $PORT",
			install: "python3 -m pip install -r requirements.txt",
		},
		{
			name:    "django",
			files:   map[string]string{"requirements.txt": "django\n", "manage.py": "#!/usr/bin/env python\n", "mysite/settings.py": ""},
			dev:     "python3 manage.py runserver 0.0.0.0:$PORT",
			install: "python3 -m pip install -r requirements.txt",
		},
		{
			name:    "flask managed by poetry",
			files:   map[string]string{"pyproject.toml": "[tool.poetry]\n", "poetry.lock": "", "app.py": "from flask import Flask\napp = Flask(__name__)\n"},
			dev:     "poetry run python -m flask --app app:app run --host 0.0.0.0 --port $PORT",
			install: "poetry install",
		},
		{
			name:  "plain python",
			files: map[string]string{"main.py": "import http.server\n"},
			dev:   "python3 main.py",
		},
		{
			name:    "laravel, whose package.json dev script is only vite",
			files:   map[string]string{"artisan": "#!/usr/bin/env php\n", "composer.json": "{}", "composer.lock": "{}", "package.json": `{"scripts":{"dev":"vite"}}`, "public/index.php": "<?php\n"},
			dev:     "php artisan serve --host 0.0.0.0 --port $PORT",
			install: "composer install",
		},
		{
			name:    "symfony",
			files:   map[string]string{"bin/console": "#!/usr/bin/env php\n", "composer.json": "{}", "public/index.php": "<?php\n"},
			dev:     "php -S 0.0.0.0:$PORT -t public",
			install: "composer install",
		},
		{
			name:  "plain php",
			files: map[string]string{"index.php": "<?php echo 'hi';\n"},
			dev:   "php -S 0.0.0.0:$PORT",
		},
		{
			name:    "rails",
			files:   map[string]string{"Gemfile": "gem 'rails'\n", "Gemfile.lock": "", "bin/rails": "#!/usr/bin/env ruby\n", "config.ru": "run Rails.application\n", "package.json": `{"scripts":{"build":"esbuild"}}`},
			dev:     "bin/rails server -b 0.0.0.0 -p $PORT",
			install: "bundle install",
		},
		{
			name:    "sinatra",
			files:   map[string]string{"Gemfile": "gem 'sinatra'\n", "app.rb": "require 'sinatra'\n"},
			dev:     "bundle exec ruby app.rb -o 0.0.0.0 -p $PORT",
			install: "bundle install",
		},
		{
			name:    "rack app",
			files:   map[string]string{"Gemfile": "gem 'rack'\n", "config.ru": "run App\n"},
			dev:     "bundle exec rackup -o 0.0.0.0 -p $PORT",
			install: "bundle install",
		},
		{
			name:    "rust with a binary",
			files:   map[string]string{"Cargo.toml": "[package]\nname='x'\n", "src/main.rs": "fn main() {}\n"},
			dev:     "cargo run",
			install: "cargo fetch",
		},
		{
			name:    "rust library only",
			files:   map[string]string{"Cargo.toml": "[package]\nname='x'\n", "src/lib.rs": ""},
			install: "cargo fetch",
		},
		{
			name:    "expo",
			files:   map[string]string{"package.json": `{"scripts":{"start":"expo start"},"dependencies":{"expo":"~52.0.0"}}`, "package-lock.json": "{}"},
			dev:     "npx expo start --port $PORT",
			install: "npm install",
		},
		{
			name:    "bare react native",
			files:   map[string]string{"package.json": `{"scripts":{"start":"react-native start"},"dependencies":{"react-native":"0.76.0"}}`, "yarn.lock": ""},
			dev:     "npx react-native start --port $PORT",
			install: "yarn install",
		},
		{
			name:    "nestjs start:dev",
			files:   map[string]string{"package.json": `{"scripts":{"start":"nest start","start:dev":"nest start --watch"}}`},
			dev:     "npm run start:dev",
			install: "npm install",
		},
		{
			name:    "express-generator start",
			files:   map[string]string{"package.json": `{"scripts":{"start":"node ./bin/www"}}`},
			dev:     "npm run start",
			install: "npm install",
		},
		{
			name:    "bun with a dev script",
			files:   map[string]string{"package.json": `{"scripts":{"dev":"bun run --hot src/index.ts"}}`, "bun.lock": "{}"},
			dev:     "bun run dev",
			install: "bun install",
		},
		{
			name:    "bun init",
			files:   map[string]string{"package.json": `{"name":"x","module":"index.ts","type":"module"}`, "bun.lockb": ""},
			dev:     "bun run index.ts",
			install: "bun install",
		},
		{
			name:  "static html",
			files: map[string]string{"index.html": "<!doctype html>\n"},
			dev:   "python3 -m http.server $PORT --bind 0.0.0.0",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			writeTree(t, dir, tc.files)
			if got := strings.Join(devserver.DetectDev(dir), " "); got != tc.dev {
				t.Errorf("DetectDev = %q, want %q", got, tc.dev)
			}
			if got := strings.Join(devserver.DetectInstall(dir), " "); got != tc.install {
				t.Errorf("DetectInstall = %q, want %q", got, tc.install)
			}
		})
	}
}

func TestDevCommandGetsThePortWithoutAShell(t *testing.T) {
	dir := t.TempDir()
	s := &devserver.Supervisor{
		WorkDir: dir,
		Command: []string{"sh", "-c", `printf '%s %s %s' "$1" "$2" "$3" > port.out`, "sh", "$PORT", "0.0.0.0:${PORT}", "$PORTAL"},
		Logs:    &devserver.LogBuffer{},
	}
	if err := s.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(dir, "port.out")
	waitFor(t, 2*time.Second, func() bool {
		b, err := os.ReadFile(out)
		return err == nil && len(b) > 0
	}, "child never wrote its arguments")
	b, _ := os.ReadFile(out)
	p := s.Port()
	want := strconv.Itoa(p) + " 0.0.0.0:" + strconv.Itoa(p) + " $PORTAL"
	if string(b) != want {
		t.Fatalf("child got %q, want %q", b, want)
	}
}
