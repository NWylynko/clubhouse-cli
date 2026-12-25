package testhome

import (
	"net/http"
	"os"
	"os/exec"
	"strings"
	"testing"
)

const contactEnv = "CLUB_TESTHOME_CONTACT"

func TestARunThatContactsTheLiveSiteFails(t *testing.T) {
	if address := os.Getenv(contactEnv); address != "" {
		res, err := http.Get(address)
		if err == nil {
			_ = res.Body.Close()
			t.Fatalf("%s answered %s", address, res.Status)
		}
		return
	}
	for _, address := range []string{"https://clubhouse.sh/version", "https://any.clubhouse.sh/"} {
		cmd := exec.Command(os.Args[0], "-test.run=^TestARunThatContactsTheLiveSiteFails$")
		cmd.Env = append(os.Environ(), contactEnv+"="+address, markerEnv+"=")
		out, err := cmd.CombinedOutput()
		if err == nil || !strings.Contains(string(out), "tried to contact the live site") {
			t.Errorf("a run that asked for %s: %v\n%s", address, err, out)
		}
		if strings.Contains(string(out), "--- FAIL") {
			t.Errorf("%s was reached:\n%s", address, out)
		}
	}
}
