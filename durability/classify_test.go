package durability

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/nwylynko/clubhouse-cli/controlplane"
)

func TestGitErrorsMapToAFixedReason(t *testing.T) {
	cases := map[string]controlplane.MirrorReason{
		"git push: remote: Invalid username or password.\nfatal: Authentication failed for 'https://github.com/o/r.git/'":                                          controlplane.MirrorAuthFailed,
		"git push: remote: Permission to o/r.git denied to someone.\nfatal: unable to access 'https://github.com/o/r.git/': The requested URL returned error: 403": controlplane.MirrorAuthFailed,
		"git push: remote: Repository not found.\nfatal: repository 'https://github.com/o/r.git/' not found":                                                       controlplane.MirrorAuthFailed,
		"git push: fatal: could not read Username for 'https://github.com': terminal prompts disabled":                                                             controlplane.MirrorAuthFailed,
		"git push: ! [remote rejected] main -> main (protected branch hook declined)":                                                                              controlplane.MirrorRejected,
		"git push: fatal: unable to access 'https://github.com/o/r.git/': Could not resolve host: github.com":                                                      controlplane.MirrorNetwork,
		"git push: fatal: unable to access 'https://github.com/o/r.git/': The requested URL returned error: 503":                                                   controlplane.MirrorNetwork,
		"git push: fatal: something nobody expected":                                                                                                               controlplane.MirrorUnknown,
	}
	for msg, want := range cases {
		if got := Classify(errors.New(msg)); got != want {
			t.Errorf("Classify(%q) = %q, want %q", msg, got, want)
		}
	}
	if got := Classify(fmt.Errorf("push: %w", ErrNoToken)); got != controlplane.MirrorNoToken {
		t.Errorf("a missing token classified as %q, want no_token", got)
	}
}

func TestATokenOrUserinfoURLInTheGitErrorNeverReachesTheEvent(t *testing.T) {
	const token = "ghp_0123456789abcdefABCDEF0123456789abcd"
	errs := []error{
		fmt.Errorf("git push: fatal: Authentication failed for 'https://x-access-token:%s@github.com/org/repo.git/'", token),
		fmt.Errorf("git push: fatal: unable to access 'https://nick:%s@github.com/org/repo.git/': Could not resolve host: github.com", token),
		fmt.Errorf("git push: remote: %s rejected\n ! [remote rejected] main -> main", token),
		fmt.Errorf("git push: password=%s\nfatal: %s", token, "the helper said too much"),
	}
	var got []map[string]any
	m := &Mirror{OnStatus: func(kind string, p map[string]any) {
		if err := controlplane.ValidateMirrorPayload(kind, p); err != nil {
			t.Errorf("published a payload outside the schema: %v", err)
		}
		got = append(got, p)
	}}
	for _, err := range errs {
		m.failed(Classify(err), err)
		m.recovered()
	}
	if len(got) != 2*len(errs) {
		t.Fatalf("published %d events, want a failed and a recovered for each of %d errors", len(got), len(errs))
	}
	for _, p := range got {
		b, _ := json.Marshal(p)
		for _, leak := range []string{token, "x-access-token", "nick", "github.com", "https://", "org/repo", "fatal", "password"} {
			if strings.Contains(string(b), leak) {
				t.Errorf("the event payload %s carries %q", b, leak)
			}
		}
	}
}

func TestTheLocalMirrorLogRedactsUserinfo(t *testing.T) {
	path := t.TempDir() + "/mirror.log"
	m := &Mirror{LogPath: path}
	m.writeLocalLog(controlplane.MirrorAuthFailed, errors.New("fatal: Authentication failed for 'https://nick:ghp_secret@github.com/o/r.git/'"))
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	b := string(raw)
	if strings.Contains(b, "ghp_secret") || strings.Contains(b, "nick:") {
		t.Fatalf("the local mirror log kept the URL's userinfo: %q", b)
	}
	if !strings.Contains(b, "auth_failed") || !strings.Contains(b, "https://[redacted]@github.com/o/r.git") {
		t.Fatalf("the local mirror log lost the reason or the redacted URL: %q", b)
	}
}
