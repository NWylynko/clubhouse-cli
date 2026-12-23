package conductor

import (
	"context"
	"sync"
	"time"

	"github.com/nwylynko/clubhouse-cli/canonical"
	sbGit "github.com/nwylynko/clubhouse-cli/git"
)

func ResetSetupNotes() { setupNotes.reset() }

func SetTextTimeout(d time.Duration) func() {
	old := textTimeout
	textTimeout = d
	return func() { textTimeout = old }
}

func ResetJobSweep() { sweepJobs = sync.Once{} }

func SetAgentTimeout(d time.Duration) (restore func()) {
	prev := agentTimeout
	agentTimeout = d
	return func() { agentTimeout = prev }
}

const SummaryFile = summaryFile

func JobGitAfterPlanting(ctx context.Context, host *canonical.Host, id sbGit.Identity, plant func(dir string) error) (before, after string, err error) {
	j, err := newJob(ctx, host, id, mergerLog)
	if err != nil {
		return "", "", err
	}
	defer j.Close()
	if before, err = j.rev(ctx, "HEAD"); err != nil {
		return "", "", err
	}
	if err := plant(j.Dir); err != nil {
		return "", "", err
	}
	after, err = j.rev(ctx, "HEAD")
	return before, after, err
}

var FixPrompt = fixPrompt
