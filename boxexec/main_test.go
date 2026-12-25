package boxexec_test

import (
	"testing"
	"time"

	"github.com/nwylynko/clubhouse-cli/boxexec"
	"github.com/nwylynko/clubhouse-cli/internal/testhome"
)

func TestMain(m *testing.M) {
	boxexec.SetAlive(100*time.Millisecond, 3*time.Second)
	testhome.Main(m)
}
