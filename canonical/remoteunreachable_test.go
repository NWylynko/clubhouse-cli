package canonical_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/nwylynko/clubhouse-cli/canonical"
)

func TestARemoteCanonicalFailureIsOneSentenceAHumanCanActOn(t *testing.T) {
	const pin = "2lmymb"
	slop := "club://" + pin + "/git/canonical.git"
	machine := "http://192.168.1.9:41000/canonical.git"

	refused := errors.New("mirror canonical from http://127.0.0.1:59297/canonical.git: " +
		"git clone --mirror http://127.0.0.1:59297/canonical.git /home/ada/.club/sessions/2lmymb/replica/bare.git: " +
		"Cloning into bare repository '/home/ada/.club/sessions/2lmymb/replica/bare.git'...\n" +
		"warning: templates not found in /usr/local/share/git-core/templates\n" +
		"fatal: unable to access 'http://127.0.0.1:59297/canonical.git/': " +
		"Failed to connect to 127.0.0.1 port 59297 after 0 ms: Could not connect to server")
	notFound := errors.New("mirror canonical from " + machine + ": git clone --mirror: Cloning into bare repository...\n" +
		"fatal: repository 'http://192.168.1.9:41000/canonical.git/' not found")

	for _, tc := range []struct {
		name     string
		endpoint string
		err      error
		want     []string
		absent   []string
	}{
		{
			name: "the session connection on this machine is not up", endpoint: slop, err: refused,
			want: []string{
				slop,
				"no live connection to the session",
				"`club join " + pin + "`",
			},
			absent: []string{"127.0.0.1", "59297", "unable to access"},
		},
		{
			name: "nothing is serving the published address", endpoint: machine, err: refused,
			want: []string{
				machine,
				"nothing is listening at that address",
				"`club monitor --pin " + pin + "`",
			},
		},
		{
			name: "git's own words, with somewhere to go next", endpoint: machine, err: notFound,
			want: []string{
				machine,
				"fatal: repository 'http://192.168.1.9:41000/canonical.git/' not found",
				"`club join " + pin + "`",
				"`club monitor --pin " + pin + "`",
			},
			absent: []string{"Cloning into"},
		},
		{
			name: "no endpoint to name", endpoint: "", err: notFound,
			want: []string{"the address the control plane published for it"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := canonical.ExplainRemoteOpenFailure(pin, tc.endpoint, tc.err)
			got := err.Error()
			if !strings.HasPrefix(got, "can't reach session "+pin+"'s git at ") {
				t.Errorf("the sentence does not open by naming what it tried: %q", got)
			}
			if strings.Contains(got, "\n") {
				t.Errorf("the sentence is more than one line — it has to fit a console cell and a lease field:\n%s", got)
			}
			for _, want := range tc.want {
				if !strings.Contains(got, want) {
					t.Errorf("missing %q:\n%s", want, got)
				}
			}
			for _, absent := range tc.absent {
				if strings.Contains(got, absent) {
					t.Errorf("carries %q, which is not something a human can act on:\n%s", absent, got)
				}
			}
			if !errors.Is(errors.Unwrap(err), tc.err) {
				t.Errorf("the underlying error was dropped: %v", errors.Unwrap(err))
			}
		})
	}

	if canonical.ExplainRemoteOpenFailure(pin, slop, nil) != nil {
		t.Error("a nil failure must stay nil — wrapping success is how a no-op becomes an error")
	}
}
