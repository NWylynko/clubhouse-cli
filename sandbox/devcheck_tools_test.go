package sandbox_test

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/md5"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/nwylynko/clubhouse-cli/devserver"
)

func (c *checker) write(dir string, files map[string]string) error {
	for name, body := range files {
		p := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			return err
		}
	}
	return nil
}

func (c *checker) install(dir string, args []string) error {
	var out strings.Builder
	if err := devserver.Install(context.Background(), dir, args, &out); err != nil {
		return fmt.Errorf("%v\n%s", err, out.String())
	}
	return nil
}

func waitForBody(port int, want string, within time.Duration) error {
	deadline := time.Now().Add(within)
	last := ""
	for time.Now().Before(deadline) {
		if r, err := http.Get("http://127.0.0.1:" + strconv.Itoa(port) + "/"); err == nil {
			b, _ := io.ReadAll(r.Body)
			_ = r.Body.Close()
			last = string(b)
			if strings.Contains(last, want) {
				return nil
			}
		}
		time.Sleep(200 * time.Millisecond)
	}
	return fmt.Errorf("the page never said %q (last: %.200q)", want, last)
}

func (c *checker) setenv(k, v string) (restore func()) {
	prev, had := os.LookupEnv(k)
	c.t.Setenv(k, v)
	return func() {
		if had {
			c.t.Setenv(k, prev)
		} else {
			_ = os.Unsetenv(k)
		}
	}
}

const tsxServer = `import http from 'node:http'
const msg = 'tsx-one'
http.createServer((_, r) => r.end(msg)).listen(Number(process.env.PORT), '127.0.0.1')
`

const goServer = `package main

import "net/http"

func main() {
	http.ListenAndServe(":8080", http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.Write([]byte("compose-ok")) }))
}
`

const goHTTPS = `package main

import (
	"net/http"
	"os"
)

func main() {
	r, err := http.Get("https://registry.npmjs.org/")
	if err != nil {
		os.Stderr.WriteString(err.Error() + "\n")
		os.Exit(1)
	}
	if r.StatusCode != 200 {
		os.Exit(1)
	}
}
`

func (c *checker) needsLogin(dir string, install []string, hint string, vars map[string]string) error {
	if err := c.install(dir, install); err == nil || !strings.Contains(err.Error(), hint) {
		return fmt.Errorf("without the variable: want a failure naming %s, got %v", hint, err)
	}
	for k, v := range vars {
		defer c.setenv(k, v)()
	}
	if err := c.install(dir, install); err != nil {
		return fmt.Errorf("with the variable: %v", err)
	}
	return nil
}

func withLogin(serve http.HandlerFunc) *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if user, pass, _ := r.BasicAuth(); user != "user" || pass != "good" {
			w.Header().Set("WWW-Authenticate", `Basic realm="dummy"`)
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		serve(w, r)
	}))
}

// privateGems is a gem server with a login that knows one gem, foo.
func privateGems() *httptest.Server {
	info := fmt.Sprintf("---\n1.0.0 |checksum:%064d\n", 0)
	versions := fmt.Sprintf("created_at: 2026-01-01T00:00:00Z\n---\nfoo 1.0.0 %x\n", md5.Sum([]byte(info)))
	// Bundler 1.17, which macOS ships, refuses a body whose ETag isn't its MD5.
	send := func(w http.ResponseWriter, body string) {
		w.Header().Set("ETag", fmt.Sprintf(`"%x"`, md5.Sum([]byte(body))))
		_, _ = io.WriteString(w, body)
	}
	return withLogin(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/versions":
			send(w, versions)
		case "/info/foo":
			send(w, info)
		default:
			http.NotFound(w, r)
		}
	})
}

// privatePython is a Python package index with a login that has one wheel, foo.
func privatePython() *httptest.Server {
	const name = "foo-1.0-py3-none-any.whl"
	var wheel bytes.Buffer
	z := zip.NewWriter(&wheel)
	for _, f := range [][2]string{
		{"foo.py", ""},
		{"foo-1.0.dist-info/METADATA", "Metadata-Version: 2.1\nName: foo\nVersion: 1.0\n"},
		{"foo-1.0.dist-info/WHEEL", "Wheel-Version: 1.0\nGenerator: club\nRoot-Is-Purelib: true\nTag: py3-none-any\n"},
		{"foo-1.0.dist-info/RECORD", "foo.py,,\nfoo-1.0.dist-info/METADATA,,\nfoo-1.0.dist-info/WHEEL,,\nfoo-1.0.dist-info/RECORD,,\n"},
	} {
		w, _ := z.Create(f[0])
		_, _ = io.WriteString(w, f[1])
	}
	_ = z.Close()
	return withLogin(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/simple/foo/":
			w.Header().Set("Content-Type", "text/html")
			fmt.Fprintf(w, `<!DOCTYPE html><a href="/%s#sha256=%x">%s</a>`, name, sha256.Sum256(wheel.Bytes()), name)
		case "/" + name:
			_, _ = w.Write(wheel.Bytes())
		default:
			http.NotFound(w, r)
		}
	})
}

// privateRegistry is a cargo registry that answers only the token "good".
func privateRegistry() *httptest.Server {
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "good" {
			w.Header().Set("WWW-Authenticate", `Cargo login_url="`+srv.URL+`/me"`)
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		switch r.URL.Path {
		case "/config.json":
			fmt.Fprintf(w, `{"dl":"%s/dl","auth-required":true}`, srv.URL)
		case "/3/f/foo":
			fmt.Fprintf(w, `{"name":"foo","vers":"1.0.0","deps":[],"cksum":"%064d","features":{},"yanked":false}`+"\n", 0)
		default:
			http.NotFound(w, r)
		}
	}))
	return srv
}

func (c *checker) moreChecks(realHome string) {
	c.check("9 tsx watch (it talks over a Unix socket) restarts after an edit", func() error {
		dir := c.project("tsx")
		if err := c.write(dir, map[string]string{
			"package.json": `{"name":"t","private":true,"type":"module","devDependencies":{"tsx":"*"}}`,
			"server.ts":    tsxServer,
		}); err != nil {
			return err
		}
		if err := c.install(dir, nil); err != nil {
			return err
		}
		s, port, _, err := startDev(dir, []string{"npx", "tsx", "watch", "server.ts"})
		if err != nil {
			return err
		}
		defer s.Stop() //nolint:errcheck
		if err := c.write(dir, map[string]string{"server.ts": strings.Replace(tsxServer, "tsx-one", "tsx-two", 1)}); err != nil {
			return err
		}
		if err := waitForBody(port, "tsx-two", 30*time.Second); err != nil {
			return fmt.Errorf("%v\n%s", err, s.Logs.String())
		}
		return nil
	})

	c.check("10a pip install without a venv, into a Python the member can write to", func() error {
		if _, err := exec.LookPath("python3"); err != nil {
			return skip("python3 isn't installed")
		}
		py := filepath.Join(c.home, "python")
		if o, err := c.shell(c.home, nil, "python3 -m venv "+py); err != nil {
			return skip("python3 can't make a throwaway Python here: " + strings.TrimSpace(o))
		}
		defer c.setenv("PATH", filepath.Join(py, "bin")+string(os.PathListSeparator)+os.Getenv("PATH"))()
		dir := c.project("pip")
		if err := c.write(dir, map[string]string{"requirements.txt": "six\n"}); err != nil {
			return err
		}
		o, err := c.inSandbox(dir, `python3 -m pip install -q --disable-pip-version-check -r requirements.txt && python3 -c "import six, sys; print(six.__file__.startswith(sys.prefix))"`)
		if err != nil || !strings.Contains(o, "True") {
			return fmt.Errorf("%v\n%s", err, o)
		}
		return nil
	})

	c.check("10b pip install --user without a venv, a package with a command, into a throwaway user folder", func() error {
		if _, err := exec.LookPath("python3"); err != nil {
			return skip("python3 isn't installed")
		}
		if _, err := c.shell(c.home, nil, `python3 -c "import os, sys, sysconfig; sys.exit(0 if os.path.exists(os.path.join(sysconfig.get_path('stdlib'), 'EXTERNALLY-MANAGED')) else 1)"`); err == nil {
			return skip("this python3 is managed by the system, so pip refuses outside a venv, sandbox or not")
		}
		user := filepath.Join(c.home, "pyuser")
		defer c.setenv("PYTHONUSERBASE", user)()
		dir := c.project("pipuser")
		if err := c.write(dir, map[string]string{"requirements.txt": "bottle\n"}); err != nil {
			return err
		}
		o, err := c.inSandbox(dir, `python3 -m pip install -q --user --disable-pip-version-check -r requirements.txt && cd / && python3 -c "import bottle; print(bottle.__file__)"`)
		if err != nil || !strings.Contains(o, user) {
			return fmt.Errorf("%v\n%s", err, o)
		}
		if m, _ := filepath.Glob(filepath.Join(user, "*", "bottle.py")); len(m) == 0 {
			return errors.New("the package's command wasn't installed in the user folder's bin")
		}
		return nil
	})

	c.check("11 docker compose up as the dev command", func() error {
		if _, err := exec.LookPath("docker"); err != nil {
			return skip("docker isn't installed")
		}
		if os.Getenv("DOCKER_CONFIG") == "" {
			if _, err := os.Stat(filepath.Join(realHome, ".docker")); err == nil {
				defer c.setenv("DOCKER_CONFIG", filepath.Join(realHome, ".docker"))()
			}
		}
		if _, err := c.shell(c.home, nil, "docker info >/dev/null 2>&1"); err != nil {
			return skip("Docker isn't running")
		}
		dir := c.project("compose")
		src := filepath.Join(c.home, "composesrc")
		name := "club-devcheck-" + strconv.Itoa(os.Getpid())
		if err := c.write(src, map[string]string{"main.go": goServer}); err != nil {
			return err
		}
		if o, err := c.shell(src, []string{"GOOS=linux", "GOARCH=" + runtime.GOARCH, "CGO_ENABLED=0", "GOFLAGS=", "GO111MODULE=off"}, "go build -o "+filepath.Join(dir, "srv")+" main.go"); err != nil {
			return fmt.Errorf("building the test server: %v %s", err, o)
		}
		if err := c.write(dir, map[string]string{
			"Dockerfile":   "FROM scratch\nCOPY srv /srv\nENTRYPOINT [\"/srv\"]\n",
			"compose.yaml": "services:\n  web:\n    build: .\n    image: " + name + ":latest\n    ports:\n      - \"127.0.0.1:${PORT}:8080\"\n",
		}); err != nil {
			return err
		}
		defer func() {
			if o, err := c.shell(dir, nil, "docker compose -p "+name+" down --rmi all --volumes --remove-orphans"); err != nil {
				c.say("FAIL 11 removing the test container and image")
				c.t.Errorf("docker compose down: %v %s", err, o)
			}
		}()
		s, port, _, err := startDev(dir, []string{"docker", "compose", "-p", name, "up", "--build"})
		if err != nil {
			return err
		}
		defer s.Stop() //nolint:errcheck
		return waitForBody(port, "compose-ok", 30*time.Second)
	})

	c.check("14 cargo with a hidden login: a public crate, then a private registry fails with the fix line and works with its variable", func() error {
		if _, err := exec.LookPath("cargo"); err != nil {
			return skip("cargo isn't installed")
		}
		// The throwaway HOME hides rustup's toolchains from cargo's shim.
		if os.Getenv("RUSTUP_HOME") == "" {
			defer c.setenv("RUSTUP_HOME", filepath.Join(realHome, ".rustup"))()
		}
		srv := privateRegistry()
		defer srv.Close()
		if err := c.write(filepath.Join(c.home, ".cargo"), map[string]string{
			"config.toml": "[registry]\nglobal-credential-providers = [\"cargo:token\"]\n[registries.acme]\nindex = \"sparse+" + srv.URL + "/\"\n",
		}); err != nil {
			return err
		}
		crate := func(name, dep string) string {
			dir := c.project(name)
			_ = c.write(dir, map[string]string{"src/lib.rs": "", "Cargo.toml": "[package]\nname = \"p\"\nversion = \"0.1.0\"\nedition = \"2021\"\n[dependencies]\n" + dep + "\n"})
			return dir
		}
		lock := []string{"cargo", "generate-lockfile"}
		if err := c.install(crate("cargo-public", `itoa = "1"`), []string{"cargo", "fetch"}); err != nil {
			return err
		}
		private := crate("cargo-private", `foo = { version = "1", registry = "acme" }`)
		if err := c.install(private, lock); err == nil || !strings.Contains(err.Error(), "CARGO_REGISTRIES_<NAME>_TOKEN") {
			return fmt.Errorf("without the variable: %v", err)
		}
		defer c.setenv("CARGO_REGISTRIES_ACME_TOKEN", "good")()
		if err := c.install(private, lock); err != nil {
			return fmt.Errorf("with the variable: %v", err)
		}
		return nil
	})

	c.check("15 Composer with a hidden login: a public package installs, and a failed install prints the fix line", func() error {
		if _, err := exec.LookPath("composer"); err != nil {
			return skip("composer isn't installed")
		}
		dir := c.project("composer")
		if err := c.write(dir, map[string]string{"composer.json": `{"require":{"psr/log":"^3"}}`}); err != nil {
			return err
		}
		if err := c.install(dir, []string{"composer", "install", "--no-interaction"}); err != nil {
			return err
		}
		bad := c.project("composer-fails")
		if err := c.write(bad, map[string]string{"composer.json": `{"require":{"club-check/does-not-exist":"^1"}}`}); err != nil {
			return err
		}
		if err := c.install(bad, []string{"composer", "install", "--no-interaction"}); err == nil || !strings.Contains(err.Error(), "COMPOSER_AUTH") {
			return fmt.Errorf("no fix line: %v", err)
		}
		return nil
	})

	c.check("16 Bundler with a hidden login: a public gem, then a private server fails with the fix line and works with its variable", func() error {
		if _, err := exec.LookPath("bundle"); err != nil {
			return skip("bundler isn't installed")
		}
		dir := c.project("bundler")
		if err := c.write(dir, map[string]string{"Gemfile": "source 'https://rubygems.org'\ngem 'rainbow'\n"}); err != nil {
			return err
		}
		if err := c.install(dir, []string{"sh", "-c", "BUNDLE_PATH=vendor/bundle bundle install"}); err != nil {
			return err
		}
		srv := privateGems()
		defer srv.Close()
		private := c.project("bundler-private")
		if err := c.write(private, map[string]string{"Gemfile": "source '" + srv.URL + "'\ngem 'foo'\n"}); err != nil {
			return err
		}
		return c.needsLogin(private, []string{"bundle", "lock"}, "BUNDLE_GEMS__EXAMPLE__COM", map[string]string{"BUNDLE_127__0__0__1": "user:good"})
	})

	pypi := privatePython()
	defer pypi.Close()

	c.check("17 Poetry with a hidden login: a public package, then a private index fails with the fix line and works with its variables", func() error {
		if _, err := exec.LookPath("poetry"); err != nil {
			return skip("poetry isn't installed")
		}
		project := func(name, dep, source string) string {
			dir := c.project(name)
			_ = c.write(dir, map[string]string{"pyproject.toml": "[tool.poetry]\npackage-mode = false\n[tool.poetry.dependencies]\npython = \">=3.9\"\n" + dep + "\n" + source})
			return dir
		}
		install := []string{"poetry", "install", "--no-interaction"}
		if err := c.install(project("poetry", `bottle = "*"`, ""), install); err != nil {
			return err
		}
		private := project("poetry-private", `foo = { version = "*", source = "acme" }`, "[[tool.poetry.source]]\nname = \"acme\"\nurl = \""+pypi.URL+"/simple/\"\npriority = \"explicit\"\n")
		return c.needsLogin(private, install, "POETRY_HTTP_BASIC_<NAME>_USERNAME", map[string]string{"POETRY_HTTP_BASIC_ACME_USERNAME": "user", "POETRY_HTTP_BASIC_ACME_PASSWORD": "good"})
	})

	c.check("18 uv with a hidden login: a public package, then a private index fails with the fix line and works with its variables", func() error {
		if _, err := exec.LookPath("uv"); err != nil {
			return skip("uv isn't installed")
		}
		project := func(name, dep, extra string) string {
			dir := c.project(name)
			_ = c.write(dir, map[string]string{"pyproject.toml": "[project]\nname = \"p\"\nversion = \"0.1.0\"\nrequires-python = \">=3.9\"\ndependencies = [\"" + dep + "\"]\n" + extra})
			return dir
		}
		if err := c.install(project("uv", "bottle", ""), []string{"uv", "sync"}); err != nil {
			return err
		}
		private := project("uv-private", "foo", "[[tool.uv.index]]\nname = \"acme\"\nurl = \""+pypi.URL+"/simple/\"\nexplicit = true\n[tool.uv.sources]\nfoo = { index = \"acme\" }\n")
		return c.needsLogin(private, []string{"uv", "sync"}, "UV_INDEX_<NAME>_USERNAME", map[string]string{"UV_INDEX_ACME_USERNAME": "user", "UV_INDEX_ACME_PASSWORD": "good"})
	})

	c.check("19 pip still reads the settings in pip.conf", func() error {
		if _, err := exec.LookPath("python3"); err != nil {
			return skip("python3 isn't installed")
		}
		if o, err := c.inSandbox(c.project("pipconf"), "python3 -m pip config list"); err != nil || !strings.Contains(o, "global.timeout='30'") {
			return fmt.Errorf("%v\n%s", err, o)
		}
		return nil
	})

	c.check("12 wrangler dev", func() error {
		dir := c.project("wrangler")
		if err := c.write(dir, map[string]string{
			"package.json":  `{"name":"w","private":true,"devDependencies":{"wrangler":"^4"}}`,
			"src/index.js":  `export default { fetch() { return new Response("wrangler-ok") } }`,
			"wrangler.toml": "name = \"w\"\nmain = \"src/index.js\"\ncompatibility_date = \"2025-01-01\"\n",
		}); err != nil {
			return err
		}
		if err := c.install(dir, nil); err != nil {
			return err
		}
		defer c.setenv("WRANGLER_SEND_METRICS", "false")()
		s, port, _, err := startDev(dir, []string{"npx", "wrangler", "dev", "--port", "$PORT", "--ip", "127.0.0.1"})
		if err != nil {
			return err
		}
		defer s.Stop() //nolint:errcheck
		return waitForBody(port, "wrangler-ok", 30*time.Second)
	})

	c.check("13 expo start --web", func() error {
		dir := c.project("expo")
		parent := filepath.Dir(dir)
		if err := os.RemoveAll(dir); err != nil {
			return err
		}
		if o, err := c.shell(parent, nil, "npx -y create-expo-app@latest work --template blank --yes </dev/null && cd work && npx expo install react-dom react-native-web @expo/metro-runtime </dev/null"); err != nil {
			return fmt.Errorf("create-expo-app: %v\n%s", err, o)
		}
		defer c.setenv("CI", "1")()
		s, port, _, err := startDev(dir, []string{"npx", "expo", "start", "--web", "--port", "$PORT"})
		if err != nil {
			return err
		}
		defer s.Stop() //nolint:errcheck
		if _, err := reach(port, time.Minute); err != nil {
			return errors.Join(err, errors.New(s.Logs.String()))
		}
		return nil
	})
}
