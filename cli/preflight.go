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
	chosen := map[harness.Name]bool{}
	for _, a := range plan.Agents() {
		if n := harness.Name(strings.ToLower(strings.TrimSpace(a.Harness))); n != "" && harness.IsAvailable(string(n)) {
			chosen[n] = true
		}
	}
	needsBuilder := len(chosen) == 0 && plan.Brief != ""
	if len(chosen) == 0 && !needsBuilder {
		return nil
	}
	var avail []harness.Availability
	for _, a := range harness.Available() {
		if chosen[a.Name] || needsBuilder {
			avail = append(avail, a)
		}
	}
	logins := harness.CheckLogins(ctx, avail)

	var out []harness.Login
	usable := false
	for _, l := range logins {
		if l.State == harness.LoggedOut {
			out = append(out, l)
		} else {
			usable = true
		}
	}
	if len(out) == 0 || (needsBuilder && usable) {
		return nil
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Harness < out[j].Harness })
	var lines []string
	for _, l := range out {
		lines = append(lines, (&harness.LoginError{Harness: l.Harness, Bin: l.Bin}).Error())
	}
	return fmt.Errorf("%s\n       then run club again — the session was not started", strings.Join(lines, "\n       "))
}
