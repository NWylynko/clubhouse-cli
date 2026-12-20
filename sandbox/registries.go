package sandbox

import (
	"os"
	"path/filepath"
	"strings"
)

var (
	npmHosts  = []string{"registry.npmjs.org"}
	yarnHosts = []string{"registry.npmjs.org", "registry.yarnpkg.com"}
	pyHosts   = []string{"pypi.org", "files.pythonhosted.org"}
	goHosts   = []string{"proxy.golang.org", "sum.golang.org"}
	rustHosts = []string{"crates.io", "index.crates.io", "static.crates.io"}
	rubyHosts = []string{"rubygems.org", "index.rubygems.org"}
)

var manifests = map[string][]string{
	"package.json": npmHosts, "package-lock.json": npmHosts, "npm-shrinkwrap.json": npmHosts,
	"pnpm-lock.yaml": npmHosts, "bun.lock": npmHosts, "bun.lockb": npmHosts,
	"yarn.lock":      yarnHosts,
	"pyproject.toml": pyHosts, "setup.py": pyHosts, "Pipfile": pyHosts, "uv.lock": pyHosts, "poetry.lock": pyHosts,
	"go.mod":     goHosts,
	"Cargo.toml": rustHosts, "Cargo.lock": rustHosts,
	"Gemfile": rubyHosts, "Gemfile.lock": rubyHosts,
}

func Registries(dir string) []string {
	var hosts []string
	scan := func(d string) {
		entries, err := os.ReadDir(d)
		if err != nil {
			return
		}
		for _, e := range entries {
			if e.IsDir() {
				continue
			}
			hosts = append(hosts, manifestHosts(e.Name())...)
		}
	}
	if dir != "" {
		scan(dir)
		if entries, err := os.ReadDir(dir); err == nil {
			for _, e := range entries {
				n := e.Name()
				if e.IsDir() && !strings.HasPrefix(n, ".") && n != "node_modules" && n != "vendor" {
					scan(filepath.Join(dir, n))
				}
			}
		}
	}
	if len(hosts) == 0 {
		return nil
	}
	return uniqueSorted(hosts)
}

func AllRegistries() []string {
	var hosts []string
	for _, h := range [][]string{yarnHosts, pyHosts, goHosts, rustHosts, rubyHosts} {
		hosts = append(hosts, h...)
	}
	return uniqueSorted(hosts)
}

func manifestHosts(name string) []string {
	if h, ok := manifests[name]; ok {
		return h
	}
	if strings.HasPrefix(name, "requirements") && strings.HasSuffix(name, ".txt") {
		return pyHosts
	}
	return nil
}
