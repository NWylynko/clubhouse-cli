package joindaemon

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nwylynko/clubhouse-cli/controlplane"
	"github.com/nwylynko/clubhouse-cli/devserver"
	sbGit "github.com/nwylynko/clubhouse-cli/git"
	"github.com/nwylynko/clubhouse-cli/internal/testhome"
	"github.com/nwylynko/clubhouse-cli/logx"
	"github.com/nwylynko/clubhouse-cli/session"
)

const listenMode = "CLUB_JOINTEST_LISTEN"

func TestMain(m *testing.M) {
	if os.Getenv(listenMode) != "" {
		ln, err := net.Listen("tcp", "127.0.0.1:"+os.Getenv("PORT"))
		if err != nil {
			os.Exit(3)
		}
		for {
			c, err := ln.Accept()
			if err != nil {
				os.Exit(0)
			}
			c.Close()
		}
	}
	testhome.Main(m)
}

type fakeControl struct {
	mu   sync.Mutex
	sess controlplane.Session
	puts []string
}

func (f *fakeControl) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	base := "/v1/sessions/" + f.sess.PIN
	switch {
	case r.Method == http.MethodGet && r.URL.Path == base:
		_ = json.NewEncoder(w).Encode(f.sess)
	case r.Method == http.MethodPut && strings.HasPrefix(r.URL.Path, base+"/endpoints/"):
		var put controlplane.EndpointPut
		_ = json.NewDecoder(r.Body).Decode(&put)
		kind := strings.TrimPrefix(r.URL.Path, base+"/endpoints/")
		f.puts = append(f.puts, kind+"="+put.URL)
		_ = json.NewEncoder(w).Encode(f.sess)
	default:
		http.NotFound(w, r)
	}
}

func (f *fakeControl) devAnnounced() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, p := range f.puts {
		if strings.HasPrefix(p, controlplane.EndpointDev+"=") && p != controlplane.EndpointDev+"=" {
			return true
		}
	}
	return false
}

func TestTheNewDevHolderStartsDevOnceTheOldHoldersOrphanLetsGoOfThePort(t *testing.T) {
	t.Setenv("CLUB_HOME", t.TempDir())
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	orphan := ln
	defer orphan.Close()
	defer devserver.SetTestLocalPort(port)()

	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv(listenMode, "1")
	work := t.TempDir()
	if err := os.MkdirAll(filepath.Join(work, ".club"), 0o755); err != nil {
		t.Fatal(err)
	}
	run, _ := json.Marshal(map[string]string{"dev": self})
	if err := os.WriteFile(filepath.Join(work, ".club", "run.json"), run, 0o644); err != nil {
		t.Fatal(err)
	}
	paths := session.ForPin("devhnd")
	gc := &sbGit.Cmd{Dir: work, Env: sbGit.SessionIdentity("bo", "devhnd").EnvVars()}
	for _, args := range [][]string{{"init", "-q", "-b", "main"}, {"add", "-A"}, {"commit", "-q", "-m", "run"}} {
		if err := gc.Run(context.Background(), args...); err != nil {
			t.Fatal(err)
		}
	}
	if err := sbGit.Run(context.Background(), "", "clone", "-q", "--bare", work, paths.Main); err != nil {
		t.Fatal(err)
	}

	cp := &fakeControl{sess: controlplane.Session{PIN: "devhnd", Generation: 3, Status: "live"}}
	srv := httptest.NewServer(cp)
	defer srv.Close()
	j := &Joined{
		Session: session.Session{PIN: "devhnd", Branch: "client/bo"},
		Paths:   paths,
		Control: controlplane.NewClient(srv.URL),
		stop:    make(chan struct{}), log: logx.New("join"),
	}
	defer j.stopService(context.Background(), controlplane.ServiceDev)

	ctx := context.Background()
	if err := j.startService(ctx, controlplane.ServiceDev); err != nil {
		t.Fatalf("taking the dev lease: %v", err)
	}
	for range 10 {
		j.keepDevPublished(ctx)
		time.Sleep(300 * time.Millisecond)
	}
	if cp.devAnnounced() {
		t.Fatalf("while the old holder's orphan held :%d, this member announced it as the session's dev server", port)
	}

	orphan.Close()
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		j.keepDevPublished(ctx)
		j.mu.Lock()
		sup := j.dev
		j.mu.Unlock()
		if sup != nil && sup.Running() && cp.devAnnounced() {
			c, err := net.Dial("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)))
			if err == nil {
				c.Close()
				return
			}
		}
		time.Sleep(300 * time.Millisecond)
	}
	t.Fatalf("the old holder's dev server went away, but this member, the new dev holder, never started and announced its own on :%d (announced: %v)", port, cp.puts)
}
