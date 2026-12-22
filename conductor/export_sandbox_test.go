package conductor

import (
	"sync"
	"time"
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
