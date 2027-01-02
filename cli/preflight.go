package cli

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"github.com/nwylynko/clubhouse-cli/firstrun"
	"github.com/nwylynko/clubhouse-cli/harness"
)

func preflightHarnessLogin(ctx context.Context, plan firstrun.Plan) error {
	out := firstrun.MissingLogins(plan, func(avail []harness.Availability) map[harness.Name]harness.Login {
		return harness.CheckLogins(ctx, avail)
	})
	if len(out) == 0 {
		return nil
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Harness < out[j].Harness })
	var lines []string
	for _, l := range out {
		lines = append(lines, (&harness.LoginError{Harness: l.Harness, Bin: l.Bin}).Error())
	}
	return fmt.Errorf("%s\n       then run club again — the session was not started", strings.Join(lines, "\n       "))
}
