package sandbox_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/nwylynko/clubhouse-cli/devserver"
	"github.com/nwylynko/clubhouse-cli/sandbox"
)

// scripts/check-dev-sandbox.sh runs this and prints only its "CHECK " lines.
const checkEnv = "CLUB_DEV_SANDBOX_CHECK"

type checker struct {
	t    *testing.T
	home string
	club string
}

func (c *checker) say(format string, args ...any) { fmt.Printf("CHECK "+format+"\n", args...) }

func (c *checker) check(name string, f func() error) {
	c.t.Helper()
	if err := f(); err != nil {
		if errors.Is(err, errSkip) {
			c.say("SKIP %s (%s)", name, strings.TrimPrefix(err.Error(), errSkip.Error()+": "))
			return
		}
		c.say("FAIL %s", name)
		c.t.Errorf("%s: %v", name, err)
		return
	}
	c.say("PASS %s", name)
}

var errSkip = errors.New("skip")

func skip(why string) error { return fmt.Errorf("%w: %s", errSkip, why) }

func (c *checker) shell(dir string, env []string, script string) (string, error) {
	cmd := exec.Command("/bin/sh", "-c", script)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), env...)
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func (c *checker) project(name string) string {
	dir := filepath.Join(c.club, "sessions", name, "work")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		c.t.Fatal(err)
	}
	return dir
}

func (c *checker) inSandbox(dir string, script string) (string, error) {
	var out strings.Builder
	err := devserver.Run(context.Background(), dir, []string{"/bin/sh", "-c", script}, &out)
	return out.String(), err
}

func (c *checker) scaffoldVite(dir string) error {
	if out, err := c.shell(dir, nil, "npx -y create-vite@latest . --template vanilla </dev/null"); err != nil {
		return fmt.Errorf("create-vite: %v\n%s", err, out)
	}
	return nil
}

func reach(port int, within time.Duration) (time.Duration, error) {
	start := time.Now()
	for time.Since(start) < within {
		if r, err := http.Get("http://127.0.0.1:" + strconv.Itoa(port) + "/"); err == nil {
			_ = r.Body.Close()
			return time.Since(start), nil
		}
		time.Sleep(20 * time.Millisecond)
	}
	return 0, fmt.Errorf("port %d never answered", port)
}

func startDev(dir string, command []string) (*devserver.Supervisor, int, time.Duration, error) {
	s := &devserver.Supervisor{WorkDir: dir, Command: command, Logs: &devserver.LogBuffer{}}
	start := time.Now()
	if err := s.Start(context.Background()); err != nil {
		return nil, 0, 0, err
	}
	if _, err := reach(s.Port(), 2*time.Minute); err != nil {
		_ = s.Stop()
		return nil, 0, 0, fmt.Errorf("%v\n%s", err, s.Logs.String())
	}
	return s, s.Port(), time.Since(start), nil
}

var vite = []string{"/bin/sh", "-c", "npx vite --port $PORT --strictPort --host 127.0.0.1"}

const hmrScript = `const [port, file] = process.argv.slice(2)
const ws = new WebSocket('ws://127.0.0.1:' + port + '/', 'vite-hmr')
const t = setTimeout(() => process.exit(1), 15000)
ws.onmessage = m => { const d = JSON.parse(m.data)
  if (d.type === 'connected') require('fs').appendFileSync(file, '\n// edit\n')
  else if (d.type === 'update' || d.type === 'full-reload') { clearTimeout(t); process.exit(0) } }
ws.onerror = () => process.exit(1)
`

func leftRunning(marker string) bool {
	out, _ := exec.Command("ps", "-axo", "command").Output()
	for _, l := range strings.Split(string(out), "\n") {
		if strings.Contains(l, marker) && !strings.Contains(l, "ps -axo") {
			return true
		}
	}
	return false
}

// TestDevSandboxCheckChild is the "club" that the kill -9 check kills.
func TestDevSandboxCheckChild(t *testing.T) {
	dir := os.Getenv("CLUB_CHECK_CHILD")
	if dir == "" {
		t.Skip("run by TestDevSandboxCheck")
	}
	s, port, _, err := startDev(dir, vite)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Stop() //nolint:errcheck
	_ = os.WriteFile(filepath.Join(dir, "..", "port"), []byte(strconv.Itoa(port)), 0o644)
	select {}
}

func TestDevSandboxCheck(t *testing.T) {
	root := os.Getenv("CLUB_CHECK_ROOT")
	if os.Getenv(checkEnv) != "1" || root == "" {
		t.Skip("scripts/check-dev-sandbox.sh runs this")
	}
	t.Cleanup(sandbox.IgnoreContainerForTest())
	sandbox.ResetDevForTest()
	realHome, _ := os.UserHomeDir()
	c := &checker{t: t, home: filepath.Join(root, "home")}
	c.club = filepath.Join(c.home, ".club")
	t.Setenv("HOME", c.home)
	t.Setenv("CLUB_HOME", c.club)
	t.Setenv("CLUB_SANDBOX", "")
	t.Setenv("npm_config_cache", "")
	t.Setenv("XDG_CONFIG_HOME", "")
	for f, body := range map[string]string{
		".ssh/id_test":                          "dummy key\n",
		"Library/Keychains/dummy":               "dummy keychain\n",
		".npmrc":                                "fund=false\n",
		".club/sessions/other/note":             "another session\n",
		"Library/Caches/.keep":                  "",
		".cache/.keep":                          "",
		".config/.wrangler/config/default.toml": "oauth_token = \"dummy\"\n",
		".config/.wrangler/wrangler-temporary-account.toml": "api_token = \"dummy\"\n",
		".gem/credentials":                             "---\n:rubygems_api_key: dummy\n",
		".local/share/gem/credentials":                 "---\n:rubygems_api_key: dummy\n",
		".composer/auth.json":                          "{}\n",
		".config/composer/auth.json":                   "{}\n",
		".cargo/credentials.toml":                      "[registry]\ntoken = \"dummy\"\n",
		".cargo/credentials":                           "[registry]\ntoken = \"dummy\"\n",
		".cargo/registry/.keep":                        "",
		".bundle/config":                               "---\nBUNDLE_GEMS__EXAMPLE__TEST: \"dummy:dummy\"\n",
		".config/pypoetry/auth.toml":                   "[http-basic.dummy]\nusername = \"dummy\"\npassword = \"dummy\"\n",
		".config/pip/pip.conf":                         "[global]\ntimeout = 30\n",
		".local/share/uv/credentials/credentials.toml": "",
		".expo/state.json":                             "{\"auth\":{\"sessionSecret\":\"dummy\"}}\n",
	} {
		p := filepath.Join(c.home, filepath.FromSlash(f))
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	if runtime.GOOS == "darwin" {
		if err := c.write(filepath.Join(c.home, "Library", "Preferences", ".wrangler"), map[string]string{
			"config/default.toml":             "oauth_token = \"dummy\"\n",
			"wrangler-temporary-account.toml": "api_token = \"dummy\"\n",
		}); err != nil {
			t.Fatal(err)
		}
		if err := c.write(filepath.Join(c.home, "Library", "Application Support"), map[string]string{
			"pypoetry/auth.toml":              "[http-basic.dummy]\nusername = \"dummy\"\npassword = \"dummy\"\n",
			"uv/credentials/credentials.toml": "",
		}); err != nil {
			t.Fatal(err)
		}
	}

	c.check("0 club installs srt by itself and can sandbox here", func() error {
		_, _, note := sandbox.DevCommand(context.Background(), c.club, c.project("probe"), []string{"true"}, nil)
		if note != "" {
			return errors.New(note)
		}
		return sandbox.Verify(c.club)
	})

	app := c.project("vite")
	c.check("4a install with native postinstalls (vite/esbuild, sharp, prisma)", func() error {
		if err := c.scaffoldVite(app); err != nil {
			return err
		}
		if out, err := c.shell(app, nil, `node -e 'const p=require("./package.json");p.dependencies={...p.dependencies,sharp:"*",esbuild:"*","@prisma/client":"^6"};p.devDependencies.prisma="^6";require("fs").writeFileSync("package.json",JSON.stringify(p,null,2))'`); err != nil {
			return fmt.Errorf("%v %s", err, out)
		}
		var out strings.Builder
		if err := devserver.Install(context.Background(), app, nil, &out); err != nil {
			return err
		}
		if o, err := c.inSandbox(app, `node -e "require('sharp');require('esbuild').transformSync('let a=1')" && mkdir -p prisma && printf 'generator client {\n provider = "prisma-client-js"\n}\ndatasource db {\n provider = "sqlite"\n url = "file:./dev.db"\n}\nmodel A {\n id Int @id\n}\n' > prisma/schema.prisma && npx prisma generate`); err != nil {
			return fmt.Errorf("%v\n%s", err, o)
		}
		return nil
	})

	c.check("c install works with ~/.npmrc present but unreadable", func() error {
		o, err := c.inSandbox(app, "cat ~/.npmrc")
		if err == nil {
			return fmt.Errorf("~/.npmrc was readable: %s", o)
		}
		var out strings.Builder
		return devserver.Install(context.Background(), app, []string{"npm", "install", "--no-audit"}, &out)
	})

	for _, pm := range []string{"pnpm", "bun"} {
		c.check("4b "+pm+" install", func() error {
			if _, err := exec.LookPath(pm); err != nil {
				return skip(pm + " isn't installed")
			}
			dir := c.project(pm)
			if err := c.scaffoldVite(dir); err != nil {
				return err
			}
			var out strings.Builder
			if err := devserver.Install(context.Background(), dir, []string{pm, "install"}, &out); err != nil {
				return fmt.Errorf("%v\n%s", err, out.String())
			}
			return nil
		})
	}

	c.check("3 temp folders ($TMPDIR and /tmp) are writable", func() error {
		o, err := c.inSandbox(app, `f=$(mktemp) && echo x > "$f" && rm "$f" && echo x > /tmp/club-check-$$ && rm /tmp/club-check-$$`)
		if err != nil {
			return fmt.Errorf("%v %s", err, o)
		}
		return nil
	})

	c.check("3 temp folders are still writable with TMPDIR set to another folder", func() error {
		custom := filepath.Join(root, "custom-tmp")
		if err := os.MkdirAll(custom, 0o755); err != nil {
			return err
		}
		defer c.setenv("TMPDIR", custom)()
		if o, err := c.inSandbox(app, `f=$(mktemp) && echo x > "$f" && rm "$f" && echo x > "$TMPDIR/check" && rm "$TMPDIR/check"`); err != nil {
			return fmt.Errorf("%v %s", err, o)
		}
		return nil
	})

	c.check("3b writes outside the project, temp folders and caches fail", func() error {
		if o, err := c.inSandbox(app, "echo x > ~/club-check-outside"); err == nil {
			return fmt.Errorf("wrote to the home folder: %s", o)
		}
		return nil
	})

	c.check("7 dummy logins can't be read: ~/.ssh, ~/Library/Keychains, another session, Expo, gem, Composer, cargo, Bundler, Poetry, uv, and wrangler wherever it keeps them", func() error {
		files := []string{".ssh/id_test", "Library/Keychains/dummy", ".club/sessions/other/note", ".expo/state.json",
			".config/.wrangler/config/default.toml", ".config/.wrangler/wrangler-temporary-account.toml",
			".gem/credentials", ".local/share/gem/credentials", ".composer/auth.json", ".config/composer/auth.json",
			".cargo/credentials.toml", ".cargo/credentials", ".bundle/config", ".config/pypoetry/auth.toml",
			".local/share/uv/credentials/credentials.toml"}
		if runtime.GOOS == "darwin" {
			files = append(files, "Library/Preferences/.wrangler/config/default.toml", "Library/Preferences/.wrangler/wrangler-temporary-account.toml",
				"Library/Application Support/pypoetry/auth.toml", "Library/Application Support/uv/credentials/credentials.toml")
		}
		for _, f := range files {
			if o, err := c.inSandbox(app, "cat ~/'"+f+"'"); err == nil {
				return fmt.Errorf("~/%s was readable: %s", f, o)
			}
		}
		xdg := filepath.Join(c.home, "xdg")
		older := filepath.Join(c.home, ".wrangler")
		defer os.RemoveAll(older) //nolint:errcheck
		defer os.RemoveAll(xdg)   //nolint:errcheck
		for _, dir := range []string{older, filepath.Join(xdg, ".wrangler")} {
			if err := c.write(dir, map[string]string{"config/default.toml": "oauth_token = \"dummy\"\n", "wrangler-temporary-account.toml": "api_token = \"dummy\"\n"}); err != nil {
				return err
			}
		}
		defer c.setenv("XDG_CONFIG_HOME", xdg)()
		for _, f := range []string{"config/default.toml", "wrangler-temporary-account.toml"} {
			for _, dir := range []string{older, filepath.Join(xdg, ".wrangler")} {
				if o, err := c.inSandbox(app, "cat '"+filepath.Join(dir, f)+"'"); err == nil {
					return fmt.Errorf("wrangler's %s in %s was readable: %s", f, filepath.Base(filepath.Dir(dir)), o)
				}
			}
		}
		return nil
	})

	c.check("7a the folders those logins sit in still work as caches", func() error {
		for _, d := range []string{".gem", ".bundle", ".composer", ".cargo/registry"} {
			if o, err := c.inSandbox(app, "echo x > ~/"+d+"/club-check && rm ~/"+d+"/club-check"); err != nil {
				return fmt.Errorf("~/%s isn't writable: %v %s", d, err, o)
			}
		}
		return nil
	})

	c.check("7b TLS still works inside (node fetch over https)", func() error {
		if o, err := c.inSandbox(app, `node -e "fetch('https://registry.npmjs.org/').then(r=>process.exit(r.ok?0:1),()=>process.exit(1))"`); err != nil {
			return fmt.Errorf("%v %s", err, o)
		}
		return nil
	})

	c.check("7c a Go program's HTTPS request (on macOS Go verifies TLS through the system)", func() error {
		src := filepath.Join(c.home, "gotls")
		if err := c.write(src, map[string]string{"main.go": goHTTPS}); err != nil {
			return err
		}
		bin := filepath.Join(app, "gotls")
		defer os.Remove(bin) //nolint:errcheck
		if o, err := c.shell(src, []string{"CGO_ENABLED=0", "GOFLAGS=", "GO111MODULE=off"}, "go build -o "+bin+" main.go"); err != nil {
			return fmt.Errorf("building the test program: %v %s", err, o)
		}
		if o, err := c.inSandbox(app, "./gotls"); err != nil {
			return fmt.Errorf("%v %s", err, o)
		}
		return nil
	})

	c.check("5 plain TCP out: a public host and a local port (database stand-ins)", func() error {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			return err
		}
		defer ln.Close() //nolint:errcheck
		go func() {
			for {
				conn, err := ln.Accept()
				if err != nil {
					return
				}
				_ = conn.Close()
			}
		}()
		port := ln.Addr().(*net.TCPAddr).Port
		js := `const n=require('net');const go=(p,h)=>new Promise((y,f)=>n.connect(p,h).on('connect',function(){this.end();y()}).on('error',f));go(%d,'127.0.0.1').then(()=>go(443,'registry.npmjs.org')).then(()=>process.exit(0),()=>process.exit(1))`
		if o, err := c.inSandbox(app, "node -e \""+fmt.Sprintf(js, port)+"\""); err != nil {
			return fmt.Errorf("%v %s", err, o)
		}
		return nil
	})

	c.check("1 the wrap leaves the network open (and on macOS allows file watching and the system's TLS check)", func() error {
		t.Setenv("CLUB_SRT_PRINT", "1")
		defer os.Unsetenv("CLUB_SRT_PRINT") //nolint:errcheck
		o, err := c.inSandbox(app, "true")
		if err != nil {
			return fmt.Errorf("%v %s", err, o)
		}
		if runtime.GOOS == "linux" && strings.Contains(o, "--unshare-net") || runtime.GOOS == "darwin" && !strings.Contains(o, "(allow network") {
			return errors.New("the wrap restricts the network")
		}
		if runtime.GOOS == "darwin" {
			for _, svc := range []string{"com.apple.FSEvents", "com.apple.trustd.agent"} {
				if !strings.Contains(o, `(global-name "`+svc+`")`) {
					return fmt.Errorf("the wrap doesn't allow %s", svc)
				}
			}
		}
		return nil
	})

	c.check("1b the dev server binds, and club and a browser-style request reach it", func() error {
		s, port, _, err := startDev(app, vite)
		if err != nil {
			return err
		}
		defer s.Stop() //nolint:errcheck
		r, err := http.Get("http://localhost:" + strconv.Itoa(port) + "/")
		if err != nil {
			return err
		}
		_, _ = io.Copy(io.Discard, r.Body)
		_ = r.Body.Close()
		if r.StatusCode != 200 {
			return fmt.Errorf("status %d", r.StatusCode)
		}
		return nil
	})

	c.check("2a Vite hot reload", func() error {
		s, port, _, err := startDev(app, vite)
		if err != nil {
			return err
		}
		defer s.Stop() //nolint:errcheck
		script := filepath.Join(c.home, "hmr.cjs")
		if err := os.WriteFile(script, []byte(hmrScript), 0o644); err != nil {
			return err
		}
		main := filepath.Join(app, "src", "main.js")
		orig, _ := os.ReadFile(main)
		defer os.WriteFile(main, orig, 0o644) //nolint:errcheck
		if out, err := exec.Command("node", script, strconv.Itoa(port), main).CombinedOutput(); err != nil {
			return fmt.Errorf("no hot reload: %v %s", err, out)
		}
		return nil
	})

	next := c.project("next")
	for _, mode := range []string{"turbopack", "webpack"} {
		c.check("2b Next.js hot reload ("+mode+")", func() error {
			if _, err := os.Stat(filepath.Join(next, "package.json")); err != nil {
				parent := filepath.Dir(next)
				if err := os.RemoveAll(next); err != nil {
					return err
				}
				if out, err := c.shell(parent, nil, `npx -y create-next-app@latest work --ts --app --no-eslint --no-tailwind --no-src-dir --import-alias "@/*" --use-npm --skip-install --yes </dev/null`); err != nil {
					return fmt.Errorf("create-next-app: %v\n%s", err, out)
				}
				var out strings.Builder
				if err := devserver.Install(context.Background(), next, nil, &out); err != nil {
					return err
				}
			}
			cmd := []string{"npx", "next", "dev", "-p", "$PORT"}
			if mode == "webpack" {
				cmd = append(cmd, "--webpack")
			}
			s, port, _, err := startDev(next, cmd)
			if err != nil {
				return err
			}
			defer s.Stop() //nolint:errcheck
			page := filepath.Join(next, "app", "page.tsx")
			orig, err := os.ReadFile(page)
			if err != nil {
				return err
			}
			defer os.WriteFile(page, orig, 0o644) //nolint:errcheck
			for _, marker := range []string{"club-marker-one", "club-marker-two"} {
				body := strings.Replace(string(orig), "<main", "<main data-club=\""+marker+"\"", 1)
				if err := os.WriteFile(page, []byte(body), 0o644); err != nil {
					return err
				}
				deadline := time.Now().Add(30 * time.Second)
				for {
					r, err := http.Get("http://127.0.0.1:" + strconv.Itoa(port) + "/")
					if err == nil {
						b, _ := io.ReadAll(r.Body)
						_ = r.Body.Close()
						if strings.Contains(string(b), marker) {
							break
						}
					}
					if time.Now().After(deadline) {
						return fmt.Errorf("the page never showed %s", marker)
					}
					time.Sleep(300 * time.Millisecond)
				}
			}
			return nil
		})
	}

	c.moreChecks(realHome)

	c.check("6a stopping the dev server leaves nothing running", func() error {
		s, _, _, err := startDev(app, vite)
		if err != nil {
			return err
		}
		if err := s.Stop(); err != nil {
			return err
		}
		time.Sleep(2 * time.Second)
		if leftRunning(app) {
			return errors.New("processes from the project are still running")
		}
		return nil
	})

	c.check("6b kill -9 of club leaves nothing running", func() error {
		child := exec.Command(os.Args[0], "-test.run=^TestDevSandboxCheckChild$", "-test.timeout=10m")
		child.Env = append(os.Environ(), "CLUB_CHECK_CHILD="+app)
		portFile := filepath.Join(app, "..", "port")
		_ = os.Remove(portFile)
		if err := child.Start(); err != nil {
			return err
		}
		deadline := time.Now().Add(2 * time.Minute)
		for {
			if _, err := os.Stat(portFile); err == nil {
				break
			}
			if time.Now().After(deadline) {
				_ = child.Process.Kill()
				return errors.New("the child club never started its dev server")
			}
			time.Sleep(100 * time.Millisecond)
		}
		_ = child.Process.Signal(syscall.SIGKILL)
		_ = child.Wait()
		time.Sleep(8 * time.Second)
		if leftRunning(app) {
			return errors.New("processes from the project are still running")
		}
		return nil
	})

	c.check("6d a cancelled install leaves nothing running", func() error {
		const marker = "sleep 3217"
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		done := make(chan error, 1)
		go func() { done <- devserver.Install(ctx, app, devserver.ShellCommand(marker+" & wait"), io.Discard) }()
		deadline := time.Now().Add(time.Minute)
		for !leftRunning(marker) {
			if time.Now().After(deadline) {
				return errors.New("the install never started")
			}
			time.Sleep(100 * time.Millisecond)
		}
		cancel()
		select {
		case <-done:
		case <-time.After(20 * time.Second):
			return errors.New("the cancelled install did not return")
		}
		time.Sleep(2 * time.Second)
		if leftRunning(marker) {
			return errors.New("the install's child is still running")
		}
		return nil
	})

	c.check("6c no files left in the project by the sandbox", func() error {
		o, err := c.shell(app, nil, "git init -q 2>/dev/null; git status --porcelain --ignored=no")
		if err != nil {
			return fmt.Errorf("%v %s", err, o)
		}
		for _, l := range strings.Split(o, "\n") {
			for _, name := range []string{".bashrc", ".gitconfig", ".mcp.json", ".vscode", ".zshrc", ".profile"} {
				if strings.HasSuffix(strings.TrimSpace(l), name) {
					return fmt.Errorf("placeholder %s in the project", name)
				}
			}
		}
		return nil
	})

	c.check("8 added start time", func() error {
		timed := func(mode string) (time.Duration, error) {
			t.Setenv("CLUB_SANDBOX", mode)
			defer t.Setenv("CLUB_SANDBOX", "")
			s, _, took, err := startDev(app, vite)
			if err != nil {
				return 0, err
			}
			_ = s.Stop()
			return took, nil
		}
		on, err := timed("")
		if err != nil {
			return err
		}
		off, err := timed("off")
		if err != nil {
			return err
		}
		c.say("INFO a warm dev server answered after %dms without the sandbox and %dms with it (%s)", off.Milliseconds(), on.Milliseconds(), runtime.GOOS)
		return nil
	})
}
