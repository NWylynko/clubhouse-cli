package cli

import (
	"bytes"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nwylynko/clubhouse-cli/logx"
	"github.com/nwylynko/clubhouse-cli/session"
)

const wrongPinWords = "the PIN is wrong, expired, or the session isn't letting people in"

func outsideAnySession(t *testing.T) {
	t.Helper()
	t.Setenv("CLUB_HOME", t.TempDir())
	t.Setenv("CLUB_PIN", "")
	t.Chdir(t.TempDir())
}

func TestAWrongPinJoinSaysSoPlainlyAndLeavesNoSessionDirBehind(t *testing.T) {
	outsideAnySession(t)
	srv, _ := redeemServer(t, "bad123", func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "unknown or expired pin", http.StatusNotFound)
	})

	code, out, errb := run("join", "bad123", "--no-console", "--control", srv.URL)
	if code == 0 {
		t.Fatal("a wrong-PIN join exited 0")
	}
	errb = out + errb
	if !strings.Contains(errb, wrongPinWords) {
		t.Fatalf("a wrong-PIN join should say %q, said:\n%s", wrongPinWords, errb)
	}
	if _, err := os.Stat(session.ForPin("bad123").Root); !os.IsNotExist(err) {
		ents, _ := os.ReadDir(session.ForPin("bad123").Root)
		t.Fatalf("a wrong-PIN join left %s behind (%v): %v", session.ForPin("bad123").Root, err, ents)
	}
}

func TestAFailedJoinPrintsItsErrorOnce(t *testing.T) {
	outsideAnySession(t)
	srv, _ := redeemServer(t, "dcl123", func(w http.ResponseWriter, r *http.Request) {
		sse(w, "declined", `{"decision":"declined","message":"not today, thanks"}`)
	})

	var logged bytes.Buffer
	prev := logx.SetOutput(&logged)
	defer logx.SetOutput(prev)
	code, _, errb := run("join", "dcl123", "--no-console", "--control", srv.URL)
	errb = logged.String() + errb
	if code == 0 {
		t.Fatal("a declined join exited 0")
	}
	if n := strings.Count(errb, "not today, thanks"); n != 1 {
		t.Fatalf("the decline was printed %d times, want once:\n%s", n, errb)
	}
}

func TestEveryVerbOutsideASessionSaysTheSamePlainThingAndExits(t *testing.T) {
	outsideAnySession(t)
	for _, args := range [][]string{
		{"sync", "--intent", "x"},
		{"pull"},
		{"members"},
		{"site"},
		{"access"},
		{"brief"},
		{"open"},
		{"monitor"},
		{"monitor", "--json"},
		{"box", "logs"},
		{"leave"},
		{"end", "--yes"},
	} {
		done := make(chan struct{})
		var code int
		var errb string
		go func() {
			defer close(done)
			code, _, errb = run(args...)
		}()
		select {
		case <-done:
		case <-time.After(10 * time.Second):
			t.Fatalf("club %s outside a session is still running after 10s", strings.Join(args, " "))
		}
		if code == 0 || !strings.Contains(errb, notInSession) {
			t.Errorf("club %s outside a session: exit %d, stderr %q; want it to say %q",
				strings.Join(args, " "), code, errb, notInSession)
		}
		if strings.Contains(errb, "no session pin") {
			t.Errorf("club %s still says the jargon \"no session pin\"", strings.Join(args, " "))
		}
	}
}

func TestFeedbackSendsNothingWhenEveryQuestionIsAnsweredWithEnter(t *testing.T) {
	outsideAnySession(t)
	var posts atomic.Int32
	srv, _ := redeemServer(t, "none00", nil)
	srv.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		posts.Add(1)
		w.WriteHeader(http.StatusOK)
	})

	root := NewRootCmd()
	root.SetArgs([]string{"feedback", "--interactive", "--control", srv.URL})
	root.SetIn(strings.NewReader("the sync button is hard to find\n\n\n\n\n"))
	var out bytes.Buffer
	root.SetOut(&out)
	root.SetErr(&out)
	if err := root.Execute(); err != nil {
		t.Fatalf("club feedback: %v\n%s", err, out.String())
	}
	if posts.Load() != 0 {
		t.Fatalf("pressing Enter at every question sent the feedback:\n%s", out.String())
	}
	if !strings.Contains(out.String(), "Send? [y/N]") {
		t.Fatalf("the send question should default to no, like the diagnostics one:\n%s", out.String())
	}
}

func TestStackFlagHelpNamesItsValueAnID(t *testing.T) {
	outsideAnySession(t)
	_, out, _ := run("--help")
	if !strings.Contains(out, "--stack <id>") {
		t.Fatalf("club --help does not show --stack <id>:\n%s", out)
	}
	if strings.Contains(out, "--stack club") {
		t.Fatalf("club --help still reads --stack club:\n%s", out)
	}
}

func TestTheDefaultMemberNameIsNeverTheGenericAgent(t *testing.T) {
	t.Setenv("USER", "")
	name := clientName()
	if name == "" || name == "agent" {
		t.Fatalf("with $USER unset the default member name is %q", name)
	}
	if strings.ContainsAny(name, " /:@~^") {
		t.Fatalf("default member name %q is not safe in a branch name", name)
	}
	t.Setenv("USER", "Nick Smith")
	if got := clientName(); got != "nick-smith" {
		t.Fatalf("$USER \"Nick Smith\" gives %q, want a branch-safe nick-smith", got)
	}
	_ = filepath.Separator
}
