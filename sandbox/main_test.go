package sandbox

import (
	"os"
	"testing"

	"github.com/nwylynko/clubhouse-cli/internal/testhome"
)

func TestMain(m *testing.M) {
	_ = os.Unsetenv("XDG_CONFIG_HOME")
	testhome.Main(m)
}
