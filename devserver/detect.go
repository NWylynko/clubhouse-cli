package devserver

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

var portRef = regexp.MustCompile(`\$\{PORT\}|\$PORT\b`)

func expandPort(args []string, port int) []string {
	p := "3000"
	if port > 0 {
		p = strconv.Itoa(port)
	}
	out := make([]string, len(args))
	for i, a := range args {
		out[i] = portRef.ReplaceAllLiteralString(a, p)
	}
	return out
}

type ecosystem int

const (
	ecoNone ecosystem = iota
	ecoNode
	ecoGo
	ecoRust
	ecoPython
	ecoRuby
	ecoPHP
)

func DetectInstall(workDir string) []string {
	if eco, _ := detect(workDir); eco != ecoNone {
		if cmd := installFor(workDir, eco); cmd != nil {
			return cmd
		}
	}
	for _, eco := range []ecosystem{ecoNode, ecoGo, ecoRust, ecoPython, ecoRuby, ecoPHP} {
		if cmd := installFor(workDir, eco); cmd != nil {
			return cmd
		}
	}
	return nil
}

func DetectDev(workDir string) []string {
	_, dev := detect(workDir)
	return dev
}

func installFor(dir string, eco ecosystem) []string {
	switch eco {
	case ecoNode:
		switch {
		case exists(dir, "pnpm-lock.yaml"):
			return []string{"pnpm", "install"}
		case exists(dir, "yarn.lock"):
			return []string{"yarn", "install"}
		case exists(dir, "bun.lock"), exists(dir, "bun.lockb"):
			return []string{"bun", "install"}
		case exists(dir, "package-lock.json"), exists(dir, "package.json"):
			return []string{"npm", "install"}
		}
	case ecoGo:
		if exists(dir, "go.mod") {
			return []string{"go", "mod", "download"}
		}
	case ecoRust:
		if exists(dir, "Cargo.lock") || exists(dir, "Cargo.toml") {
			return []string{"cargo", "fetch"}
		}
	case ecoPython:
		switch {
		case exists(dir, "uv.lock"):
			return []string{"uv", "sync"}
		case exists(dir, "poetry.lock"):
			return []string{"poetry", "install"}
		case exists(dir, "requirements.txt"):
			return []string{"python3", "-m", "pip", "install", "-r", "requirements.txt"}
		}
	case ecoRuby:
		if exists(dir, "Gemfile") {
			return []string{"bundle", "install"}
		}
	case ecoPHP:
		if exists(dir, "composer.json") {
			return []string{"composer", "install"}
		}
	}
	return nil
}

func detect(dir string) (ecosystem, []string) {
	switch {
	case exists(dir, "artisan"):
		return ecoPHP, []string{"php", "artisan", "serve", "--host", "0.0.0.0", "--port", "$PORT"}
	case exists(dir, "bin/rails"):
		return ecoRuby, []string{"bin/rails", "server", "-b", "0.0.0.0", "-p", "$PORT"}
	case exists(dir, "manage.py"):
		return ecoPython, python(dir, "manage.py", "runserver", "0.0.0.0:$PORT")
	}
	if dev := nodeDev(dir); dev != nil {
		return ecoNode, dev
	}
	if exists(dir, "go.mod") && hasGoMainPackage(dir) {
		return ecoGo, []string{"go", "run", "."}
	}
	if exists(dir, "Cargo.toml") && (exists(dir, "src/main.rs") || fileHas(dir, "Cargo.toml", "[[bin]]")) {
		return ecoRust, []string{"cargo", "run"}
	}
	if dev := pythonDev(dir); dev != nil {
		return ecoPython, dev
	}
	switch {
	case exists(dir, "app.rb"):
		return ecoRuby, ruby(dir, "ruby", "app.rb", "-o", "0.0.0.0", "-p", "$PORT")
	case exists(dir, "config.ru"):
		return ecoRuby, ruby(dir, "rackup", "-o", "0.0.0.0", "-p", "$PORT")
	case exists(dir, "public/index.php"):
		return ecoPHP, []string{"php", "-S", "0.0.0.0:$PORT", "-t", "public"}
	case exists(dir, "index.php"):
		return ecoPHP, []string{"php", "-S", "0.0.0.0:$PORT"}
	case exists(dir, "index.html"):
		return ecoNone, []string{"python3", "-m", "http.server", "$PORT", "--bind", "0.0.0.0"}
	}
	return ecoNone, nil
}

type packageJSON struct {
	Scripts         map[string]string `json:"scripts"`
	Dependencies    map[string]string `json:"dependencies"`
	DevDependencies map[string]string `json:"devDependencies"`
	Module          string            `json:"module"`
}

func (p packageJSON) has(script string) bool { return strings.TrimSpace(p.Scripts[script]) != "" }

func (p packageJSON) dependsOn(name string) bool {
	_, a := p.Dependencies[name]
	_, b := p.DevDependencies[name]
	return a || b
}

func nodeDev(dir string) []string {
	data, err := os.ReadFile(filepath.Join(dir, "package.json"))
	if err != nil {
		return nil
	}
	var pkg packageJSON
	if err := json.Unmarshal(data, &pkg); err != nil {
		return nil
	}
	bun := exists(dir, "bun.lock") || exists(dir, "bun.lockb")
	run := []string{"npm", "run"}
	switch {
	case exists(dir, "pnpm-lock.yaml"):
		run = []string{"pnpm", "run"}
	case exists(dir, "yarn.lock"):
		run = []string{"yarn", "run"}
	case bun:
		run = []string{"bun", "run"}
	}
	switch {
	case pkg.has("dev"):
		return append(run, "dev")
	case pkg.has("start:dev"):
		return append(run, "start:dev")
	case pkg.dependsOn("expo"):
		return []string{"npx", "expo", "start", "--port", "$PORT"}
	case pkg.dependsOn("react-native"):
		return []string{"npx", "react-native", "start", "--port", "$PORT"}
	case pkg.has("start"):
		return append(run, "start")
	case bun && pkg.Module != "":
		return []string{"bun", "run", pkg.Module}
	}
	return nil
}

var (
	fastAPIApp        = regexp.MustCompile(`(?m)^(\w+)\s*=\s*(?:fastapi\.)?FastAPI\(`)
	flaskApp          = regexp.MustCompile(`(?m)^(\w+)\s*=\s*(?:flask\.)?Flask\(`)
	fastAPIEntrypoint = regexp.MustCompile(`(?m)^\[tool\.fastapi\][^\[]*?^entrypoint\s*=\s*"([\w.]+:\w+)"`)
)

var pythonEntries = []string{"main.py", "app.py", "server.py", "app/main.py", "src/main.py", "src/app.py", "src/*/main.py", "src/*/app.py"}

func pythonDev(dir string) []string {
	if data, err := os.ReadFile(filepath.Join(dir, "pyproject.toml")); err == nil {
		if m := fastAPIEntrypoint.FindSubmatch(data); m != nil {
			target := string(m[1])
			pkg := target[:strings.IndexAny(target, ".:")]
			return uvicorn(dir, target, exists(dir, "src/"+pkg) || exists(dir, "src/"+pkg+".py"))
		}
	}
	for _, pattern := range pythonEntries {
		matches, _ := filepath.Glob(filepath.Join(dir, filepath.FromSlash(pattern)))
		for _, path := range matches {
			data, err := os.ReadFile(path)
			if err != nil {
				continue
			}
			rel, _ := filepath.Rel(dir, path)
			rel = filepath.ToSlash(rel)
			inSrc := strings.HasPrefix(rel, "src/")
			mod := strings.ReplaceAll(strings.TrimSuffix(strings.TrimPrefix(rel, "src/"), ".py"), "/", ".")
			if m := fastAPIApp.FindSubmatch(data); m != nil {
				return uvicorn(dir, mod+":"+string(m[1]), inSrc)
			}
			if m := flaskApp.FindSubmatch(data); m != nil {
				if inSrc {
					mod = "src." + mod
				}
				return python(dir, "-m", "flask", "--app", mod+":"+string(m[1]), "run", "--host", "0.0.0.0", "--port", "$PORT")
			}
		}
	}
	for _, rel := range pythonEntries[:3] {
		if exists(dir, rel) {
			return python(dir, rel)
		}
	}
	return nil
}

func uvicorn(dir, target string, inSrc bool) []string {
	args := []string{"-m", "uvicorn", target}
	if inSrc {
		args = append(args, "--app-dir", "src")
	}
	return python(dir, append(args, "--host", "0.0.0.0", "--port", "$PORT")...)
}

func python(dir string, args ...string) []string {
	switch {
	case exists(dir, "uv.lock"):
		return append([]string{"uv", "run", "python"}, args...)
	case exists(dir, "poetry.lock"):
		return append([]string{"poetry", "run", "python"}, args...)
	}
	return append([]string{"python3"}, args...)
}

func ruby(dir string, args ...string) []string {
	if exists(dir, "Gemfile") {
		return append([]string{"bundle", "exec"}, args...)
	}
	return args
}

func hasGoMainPackage(workDir string) bool {
	entries, err := os.ReadDir(workDir)
	if err != nil {
		return false
	}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".go") {
			continue
		}
		data, err := os.ReadFile(filepath.Join(workDir, e.Name()))
		if err != nil {
			continue
		}
		for _, line := range strings.Split(string(data), "\n") {
			if strings.TrimSpace(line) == "package main" {
				return true
			}
		}
	}
	return false
}

func fileHas(dir, name, needle string) bool {
	data, err := os.ReadFile(filepath.Join(dir, name))
	return err == nil && strings.Contains(string(data), needle)
}

func exists(dir, name string) bool {
	_, err := os.Stat(filepath.Join(dir, filepath.FromSlash(name)))
	return err == nil
}

var commandRuntimes = map[string]string{
	"node": "node", "npm": "node", "npx": "node", "pnpm": "node", "pnpx": "node", "yarn": "node", "corepack": "node",
	"bun": "bun", "bunx": "bun",
	"python": "python", "python3": "python", "uv": "python", "uvx": "python", "poetry": "python", "pipenv": "python",
	"uvicorn": "python", "gunicorn": "python", "flask": "python", "fastapi": "python",
	"go": "go",
	"cargo": "rust",
	"php": "php", "composer": "php",
	"ruby": "ruby", "bundle": "ruby", "rails": "ruby", "rackup": "ruby", "rake": "ruby",
}

func CommandRuntime(cmd []string) string {
	f := strings.Fields(CommandText(cmd))
	if len(f) == 0 {
		return ""
	}
	return commandRuntimes[filepath.Base(f[0])]
}
