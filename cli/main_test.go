package cli

import (
	"os"
	"testing"

	"github.com/nwylynko/clubhouse-cli/internal/testhome"
)

const asClubEnv = "CLUB_CLI_TEST_AS_CLUB"

func TestMain(m *testing.M) {
	if os.Getenv(asClubEnv) == "1" {
		os.Exit(Run(os.Args[1:], os.Stdout, os.Stderr))
	}
	testhome.Main(m)
}
