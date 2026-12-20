package contracts_test

import (
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nwylynko/clubhouse-cli/contracts"
)

var updateGolden = flag.Bool("update", false, "rewrite contracts/testdata/AGENTS.md.golden from the contract")

func freshContract(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if err := contracts.Install(dir, "gold01"); err != nil {
		t.Fatal(err)
	}
	return read(t, dir, "AGENTS.md")
}

func TestTheContractMatchesItsGolden(t *testing.T) {
	body := freshContract(t)
	golden := filepath.Join("testdata", "AGENTS.md.golden")
	if *updateGolden {
		if err := os.WriteFile(golden, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(golden)
	if err != nil {
		t.Fatal(err)
	}
	if body != string(want) {
		t.Fatalf("the contract drifted from %s; review the change and rerun with -update:\n%s", golden, body)
	}
}

func TestTheContractSaysWhatToDoWhenTheProjectHasNoDevServer(t *testing.T) {
	body := freshContract(t)
	for _, want := range []string{
		"no dev command",
		"the way it normally runs",
		"a local build, the simulator or the editor",
		"what changed",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("the contract does not say %q, so an agent on a game or mobile app is sent to a site that never exists:\n%s", want, body)
		}
	}
	if strings.Contains(body, "the route renders with fake data") {
		t.Errorf("the steel-thread line still assumes a route:\n%s", body)
	}
}

func TestTheContractOnlyGivesABranchPort3000WhenThereIsADevServer(t *testing.T) {
	body := freshContract(t)
	for _, l := range strings.Split(body, "\n") {
		if strings.Contains(l, "Your branch runs on 3000") {
			t.Errorf("the contract tells every agent its branch runs on 3000, dev server or not:\n%s", l)
		}
	}
	if !strings.Contains(body, "If the project has a dev server, your branch runs on 3000") {
		t.Errorf("the contract lost the port-3000 rule for projects that do have a dev server:\n%s", body)
	}
}

func TestTheContractAsksForWhatNowWorksNotOnlyWhatIsOnTheSite(t *testing.T) {
	body := freshContract(t)
	flat := strings.Join(strings.Fields(body), " ")
	if strings.Contains(flat, "tell them what is now visible on the site.") {
		t.Errorf("after each sync the contract asks every agent what is visible on the site, dev server or not:\n%s", body)
	}
	if !strings.Contains(flat, "what now works, on the site if the project has one") {
		t.Errorf("the contract does not ask what now works, on the site if there is one:\n%s", body)
	}
}
