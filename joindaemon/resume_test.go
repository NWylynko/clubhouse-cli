package joindaemon

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nwylynko/clubhouse-cli/controlplane"
	"github.com/nwylynko/clubhouse-cli/session"
)

type resumeControl struct {
	mu       sync.Mutex
	hits     []string
	bodies   []map[string]any
	auth     []string
	claim    func(w http.ResponseWriter)
	redeemed bool
}

func (f *resumeControl) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	f.hits = append(f.hits, r.Method+" "+r.URL.Path)
	f.auth = append(f.auth, r.Header.Get("Authorization"))
	f.mu.Unlock()
	switch {
	case r.Method == http.MethodPost && r.URL.Path == "/v1/sessions":
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		f.mu.Lock()
		f.bodies = append(f.bodies, body)
		f.mu.Unlock()
		f.claim(w)
	case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/redeem"):
		f.mu.Lock()
		f.redeemed = true
		f.mu.Unlock()
		http.Error(w, "unknown or expired pin", http.StatusNotFound)
	case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/v1/sessions/"):
		http.Error(w, "unauthorized", http.StatusUnauthorized)
	default:
		w.WriteHeader(http.StatusNoContent)
	}
}

func (f *resumeControl) calls() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.hits...)
}

func startFake(t *testing.T, f *resumeControl) *controlplane.Client {
	t.Helper()
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	return controlplane.NewClient(srv.URL)
}

func copyHere(t *testing.T, pin string) session.Paths {
	t.Helper()
	p := session.ForPin(pin)
	for _, dir := range []string{filepath.Join(p.Work, ".git"), filepath.Join(p.Main, "objects")} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(p.Main, "HEAD"), []byte("ref: refs/heads/main\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestResumeWithNoCopyHereSaysSoWithoutCallingTheServer(t *testing.T) {
	t.Setenv("CLUB_HOME", t.TempDir())
	f := &resumeControl{claim: func(w http.ResponseWriter) { t.Error("the server was called") }}
	client := startFake(t, f)

	_, err := Resume(context.Background(), Options{PIN: "abc123", Control: client})
	if !errors.Is(err, ErrNoCopyHere) {
		t.Fatalf("resume with no copy = %v, want ErrNoCopyHere", err)
	}
	if want := "can't resume abc123: there's no session with that PIN on this machine"; err.Error() != want {
		t.Fatalf("message = %q, want %q", err, want)
	}
	if calls := f.calls(); len(calls) != 0 {
		t.Fatalf("resume with no copy called the server: %v", calls)
	}
}

func TestResumeOfAPINTheServerDoesNotKnowSaysItDoesNotExist(t *testing.T) {
	t.Setenv("CLUB_HOME", t.TempDir())
	copyHere(t, "abc123")
	f := &resumeControl{claim: func(w http.ResponseWriter) { http.Error(w, "that session doesn't exist", 404) }}
	_, err := Resume(context.Background(), Options{PIN: "abc123", Control: startFake(t, f)})
	if !errors.Is(err, ErrNoSuchSession) || err.Error() != "can't resume abc123: that session doesn't exist" {
		t.Fatalf("resume of an unknown PIN = %v", err)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.bodies) != 1 || f.bodies[0]["revive"] != true || f.bodies[0]["pin"] != "abc123" {
		t.Fatalf("claim bodies = %v, want one revive for abc123", f.bodies)
	}
}

func TestResumeOfALiveSessionAsksToJoinIt(t *testing.T) {
	t.Setenv("CLUB_HOME", t.TempDir())
	copyHere(t, "abc123")
	f := &resumeControl{claim: func(w http.ResponseWriter) {
		http.Error(w, "session abc123 is live — join it instead", http.StatusConflict)
	}}
	res, err := Resume(context.Background(), Options{PIN: "abc123", Control: startFake(t, f)})
	if err != nil || !res.Live {
		t.Fatalf("resume of a live session = %+v, %v, want Live", res, err)
	}
}

func TestAResumeSavesTheNewMembershipAndForgetsTheOldSession(t *testing.T) {
	t.Setenv("CLUB_HOME", t.TempDir())
	p := copyHere(t, "abc123")
	if err := session.WriteMembership("abc123", "old-member", "old-secret"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p.Cursors, []byte(`{"generation":7}`), 0o644); err != nil {
		t.Fatal(err)
	}
	f := &resumeControl{claim: func(w http.ResponseWriter) {
		_ = json.NewEncoder(w).Encode(controlplane.ClaimResponse{
			Session: controlplane.Session{PIN: "abc123", Generation: 1, CreatedAt: time.Now()},
			Created: true, MemberID: "new-member", Secret: "new-secret",
			Message: "session abc123 is back — others can `club join abc123` again",
		})
	}}
	res, err := Resume(context.Background(), Options{PIN: "abc123", Control: startFake(t, f)})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(res.Message, "club join abc123") {
		t.Fatalf("message = %q", res.Message)
	}
	if id, secret := session.ReadMembership("abc123"); id != "new-member" || secret != "new-secret" {
		t.Fatalf("membership = %s/%s, want the revived session's", id, secret)
	}
	if _, err := os.Stat(p.Cursors); !os.IsNotExist(err) {
		t.Fatalf("cursors from the old session survived: %v", err)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.auth[0] != "" {
		t.Fatalf("the revive carried the old session's credentials: %q", f.auth[0])
	}
}

func TestAFormerMemberWithAStaleSecretKnocks(t *testing.T) {
	t.Setenv("CLUB_HOME", t.TempDir())
	copyHere(t, "abc123")
	if err := session.WriteMembership("abc123", "old-member", "old-secret"); err != nil {
		t.Fatal(err)
	}
	f := &resumeControl{claim: func(w http.ResponseWriter) { t.Error("join claimed") }}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_, err := Join(ctx, Options{PIN: "abc123", Control: startFake(t, f)})
	if err == nil {
		t.Fatal("join of an ended session succeeded")
	}
	f.mu.Lock()
	redeemed := f.redeemed
	f.mu.Unlock()
	if !redeemed {
		t.Fatalf("a former member with a stale secret did not knock (calls %v)", f.calls())
	}
	if secret := session.ReadMemberSecret("abc123"); secret != "" {
		t.Fatalf("the stale secret was kept: %q", secret)
	}
	if !strings.Contains(err.Error(), "session has ended") || !strings.Contains(err.Error(), "club resume abc123") {
		t.Fatalf("join of an ended session with a copy here = %q, want it to suggest club resume", err)
	}
}

func TestJoinOfAnEndedSessionWithoutACopyDoesNotSuggestResume(t *testing.T) {
	t.Setenv("CLUB_HOME", t.TempDir())
	meta := session.Session{PIN: "abc123", Role: session.RoleClient, Branch: "client/was-here"}
	if err := meta.Save(); err != nil {
		t.Fatal(err)
	}
	f := &resumeControl{claim: func(w http.ResponseWriter) { t.Error("join claimed") }}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_, err := Join(ctx, Options{PIN: "abc123", Control: startFake(t, f)})
	if err == nil || !strings.Contains(err.Error(), "session has ended") || strings.Contains(err.Error(), "club resume") {
		t.Fatalf("join = %v, want ended with no resume hint", err)
	}
}
