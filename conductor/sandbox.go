package conductor

import (
	"sync"

	"github.com/nwylynko/clubhouse-cli/harness"
	"github.com/nwylynko/clubhouse-cli/session"
)

type noteSet struct {
	mu   sync.Mutex
	seen map[string]bool
}

func (n *noteSet) first(key string) bool {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.seen[key] {
		return false
	}
	if n.seen == nil {
		n.seen = map[string]bool{}
	}
	n.seen[key] = true
	return true
}

func (n *noteSet) reset() {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.seen = nil
}

var setupNotes = &noteSet{}

func setupAgent(c *harness.Client) *harness.Client {
	cp := *c
	cp.DenyRead = append(cp.DenyRead, session.Home())
	cp.Notice = func(msg string) {
		if setupNotes.first(msg) {
			setupLog.Warnf("%s", msg)
		}
	}
	return &cp
}
