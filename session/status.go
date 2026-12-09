package session

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

type JoinState string

const (
	StateWaiting    JoinState = "waiting"
	StateAdmitted   JoinState = "admitted"
	StateDeclined   JoinState = "declined"
	StateNotRunning JoinState = "not running"
)

type Status struct {
	PIN      string    `json:"pin"`
	State    JoinState `json:"state"`
	WorkTree string    `json:"workTree,omitempty"`
	Role     Role      `json:"role,omitempty"`
	PID      int       `json:"pid,omitempty"`
	Message  string    `json:"message,omitempty"`
}

type declinedRecord struct {
	Message string    `json:"message,omitempty"`
	At      time.Time `json:"at"`
}

func (p Paths) Declined() string { return filepath.Join(p.Root, "declined.json") }

func RecordDeclined(pin, message string) error {
	p := ForPin(pin)
	if err := os.MkdirAll(p.Root, 0o755); err != nil {
		return err
	}
	b, err := json.Marshal(declinedRecord{Message: message, At: time.Now().UTC()})
	if err != nil {
		return err
	}
	return os.WriteFile(p.Declined(), b, 0o644)
}

func ClearDeclined(pin string) error {
	err := os.Remove(ForPin(pin).Declined())
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

func StatusOf(pin string) Status {
	st := Status{PIN: pin, State: StateNotRunning}
	if m, ok := LiveHere(pin); ok {
		st.Role, st.PID = m.Role, m.PID
		if m.State == StateAdmitted || !m.ReadyAt.IsZero() {
			st.State = StateAdmitted
			st.WorkTree = m.WorkTree
			if st.WorkTree == "" {
				st.WorkTree = ForPin(pin).Work
			}
		} else {
			st.State = StateWaiting
		}
		return st
	}
	b, err := os.ReadFile(ForPin(pin).Declined())
	if err != nil {
		return st
	}
	var d declinedRecord
	_ = json.Unmarshal(b, &d)
	st.State, st.Message = StateDeclined, strings.TrimSpace(d.Message)
	return st
}

func KnownStatuses() []Status {
	ents, err := os.ReadDir(filepath.Join(Home(), "sessions"))
	if err != nil {
		return nil
	}
	var out []Status
	for _, e := range ents {
		if !e.IsDir() {
			continue
		}
		st := StatusOf(e.Name())
		if st.State == StateNotRunning {
			continue
		}
		out = append(out, st)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].PIN < out[j].PIN })
	return out
}
