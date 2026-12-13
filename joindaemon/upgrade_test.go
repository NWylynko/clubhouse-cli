package joindaemon

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nwylynko/clubhouse-cli/controlplane"
	sbGit "github.com/nwylynko/clubhouse-cli/git"
	"github.com/nwylynko/clubhouse-cli/session"
)

type memberJoinRefuser struct {
	sess        controlplane.Session
	memberPosts atomic.Int32
}

func (f *memberJoinRefuser) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	pin := f.sess.PIN
	switch {
	case r.Method == http.MethodPost && r.URL.Path == "/v1/sessions/"+pin+"/redeem":
		b, _ := json.Marshal(controlplane.RedeemResult{
			Decision: "accepted", MemberID: "m-alice", Secret: "s3cret", Session: f.sess,
		})
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte("event: accepted\ndata: " + string(b) + "\n\n"))
	case r.Method == http.MethodGet && r.URL.Path == "/v1/sessions/"+pin:
		_ = json.NewEncoder(w).Encode(f.sess)
	case r.Method == http.MethodPost && r.URL.Path == "/v1/sessions/"+pin+"/members":
		f.memberPosts.Add(1)
		http.Error(w, "client version 0.0.0-dev is below this control plane's floor v999.0.0", http.StatusUpgradeRequired)
	default:
		http.NotFound(w, r)
	}
}

func seedCanonical(t *testing.T) string {
	t.Helper()
	ctx := context.Background()
	dir := t.TempDir()
	seed := filepath.Join(dir, "seed")
	bare := filepath.Join(dir, "canonical.git")
	id := []string{"-c", "user.name=seed", "-c", "user.email=seed@example.invalid"}
	steps := [][]string{
		{"init", "-q", "-b", "main", seed},
		append(append([]string{"-C", seed}, id...), "commit", "-q", "--allow-empty", "-m", "seed"),
		{"clone", "-q", "--bare", seed, bare},
	}
	for _, s := range steps {
		if err := sbGit.Run(ctx, "", s...); err != nil {
			t.Fatalf("git %v: %v", s, err)
		}
	}
	return bare
}

func refusingControlPlane(t *testing.T, pin string) (*memberJoinRefuser, *controlplane.Client) {
	t.Helper()
	t.Setenv("CLUB_HOME", t.TempDir())
	f := &memberJoinRefuser{sess: controlplane.Session{
		PIN: pin, Generation: 1, Status: "active",
		Endpoints: map[string]controlplane.Endpoint{controlplane.EndpointGit: {URL: seedCanonical(t)}},
		Leases: map[string]controlplane.Lease{controlplane.ServiceGit: {
			Service: controlplane.ServiceGit, Owner: "m-host", Generation: 1, ExpiresAt: time.Now().Add(time.Hour),
		}},
	}}
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	return f, controlplane.NewClient(srv.URL)
}

func assertOnlyTheUpgradeSentence(t *testing.T, j *Joined, err error) {
	t.Helper()
	if j != nil {
		j.Close()
		t.Fatal("Join returned a running daemon after the member join was refused as too old")
	}
	if !errors.Is(err, controlplane.ErrUpgradeRequired) {
		t.Fatalf("Join error = %v, want ErrUpgradeRequired", err)
	}
	if err.Error() != controlplane.ErrUpgradeRequired.Error() {
		t.Fatalf("Join error = %q, want only the upgrade sentence %q", err, controlplane.ErrUpgradeRequired)
	}
}

func TestAFirstJoinRefusedAtMemberJoinStopsAndCleansUp(t *testing.T) {
	const pin = "upg426"
	f, client := refusingControlPlane(t, pin)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	j, err := Join(ctx, Options{PIN: pin, Name: "alice", Control: client})
	assertOnlyTheUpgradeSentence(t, j, err)
	if n := f.memberPosts.Load(); n != 1 {
		t.Fatalf("POST /members calls = %d, want 1", n)
	}
	if _, serr := os.Stat(session.ForPin(pin).Root); !os.IsNotExist(serr) {
		t.Fatalf("a refused first join left %s behind (stat err %v)", session.ForPin(pin).Root, serr)
	}
}

func TestARejoinRefusedAtMemberJoinStopsAndKeepsTheWorkTree(t *testing.T) {
	const pin = "upg427"
	_, client := refusingControlPlane(t, pin)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := session.WriteMembership(pin, "m-alice", "s3cret"); err != nil {
		t.Fatal(err)
	}

	j, err := Join(ctx, Options{PIN: pin, Name: "alice", Control: client})
	assertOnlyTheUpgradeSentence(t, j, err)
	if session.ReadMemberSecret(pin) == "" {
		t.Fatal("a refused rejoin threw away this machine's membership")
	}
	if !isRepo(session.ForPin(pin).Work) {
		t.Fatal("a refused rejoin removed the work tree")
	}
}
