package gittest

import (
	"encoding/pem"
	"net/http"
	"net/http/cgi"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	sbGit "github.com/nwylynko/clubhouse-cli/git"
)

type HTTPSRemote struct {
	URL   string
	Bare  string
	Token string
	Cert  []byte

	authedPushes atomic.Int32
	authedFetch  atomic.Int32
	refused      atomic.Int32
	failNext     atomic.Int32
}

func (r *HTTPSRemote) AuthedPushes() int  { return int(r.authedPushes.Load()) }
func (r *HTTPSRemote) AuthedFetches() int { return int(r.authedFetch.Load()) }
func (r *HTTPSRemote) Refused() int       { return int(r.refused.Load()) }

func (r *HTTPSRemote) FailNext(n int) { r.failNext.Store(int32(n)) }

func StartHTTPSRemote(t *testing.T, token string) *HTTPSRemote {
	t.Helper()
	bin := RequireBin(t)
	served := t.TempDir()
	bare := filepath.Join(served, "org", "repo.git")
	if err := sbGit.Run(t.Context(), "", "init", "--bare", bare); err != nil {
		t.Fatal(err)
	}
	if err := sbGit.Run(t.Context(), bare, "config", "http.receivepack", "true"); err != nil {
		t.Fatal(err)
	}
	r := &HTTPSRemote{Bare: bare, Token: token}
	backend := &cgi.Handler{
		Path: bin,
		Args: []string{"http-backend"},
		Env:  []string{"GIT_PROJECT_ROOT=" + served, "GIT_HTTP_EXPORT_ALL=1"},
	}
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if r.failNext.Load() > 0 {
			r.failNext.Add(-1)
			http.Error(w, "unavailable", http.StatusServiceUnavailable)
			return
		}
		user, pass, ok := req.BasicAuth()
		if !ok || user != "x-access-token" || pass != token {
			r.refused.Add(1)
			w.Header().Set("WWW-Authenticate", `Basic realm="mirror"`)
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		if req.TLS != nil {
			switch {
			case req.Method == http.MethodPost && strings.HasSuffix(req.URL.Path, "/git-receive-pack"):
				r.authedPushes.Add(1)
			case req.Method == http.MethodPost && strings.HasSuffix(req.URL.Path, "/git-upload-pack"):
				r.authedFetch.Add(1)
			}
		}
		backend.ServeHTTP(w, req)
	}))
	t.Cleanup(srv.Close)
	r.Cert = pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw})
	trustInTheBundledGit(t, r.Cert)
	r.URL = srv.URL + "/org/repo.git"
	return r
}

var bundleMu sync.Mutex

func trustInTheBundledGit(t *testing.T, certPEM []byte) {
	t.Helper()
	home := os.Getenv("CLUB_HOME")
	if home == "" || !strings.HasPrefix(filepath.Clean(home), filepath.Clean(os.TempDir())+string(filepath.Separator)) {
		t.Fatalf("StartHTTPSRemote edits the bundled git's CA bundle, so CLUB_HOME must be a test directory, not %q", home)
	}
	prefix, err := sbGit.Prefix()
	if err != nil {
		t.Fatal(err)
	}
	bundle := filepath.Join(prefix, "share", "git-minimal", "curl-ca-bundle.crt")
	bundleMu.Lock()
	defer bundleMu.Unlock()
	trusted, err := os.ReadFile(bundle)
	if err != nil {
		t.Fatalf("the bundled git's CA bundle is not at %s, so this test cannot trust its TLS remote: %v", bundle, err)
	}
	// Replaced, not appended to: parallel tests read it, and flows links it into
	// other club homes.
	next := bundle + ".next"
	if err := os.WriteFile(next, append(append(trusted, '\n'), certPEM...), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(next, bundle); err != nil {
		t.Fatal(err)
	}
}
