package firstrun

import (
	"context"
	"io"

	tea "github.com/charmbracelet/bubbletea"
)

type (
	RepoChecked   = repoChecked
	LoginsChecked = loginsChecked
	ServerChecked = serverChecked
)

// NewFormForTest is the setup screen with nothing asked yet.
func NewFormForTest(p Plan, asked map[string]bool, remembered Remembered, checks Checks) tea.Model {
	f := newForm(p, asked, remembered)
	f.ctx, f.checks = context.Background(), checks
	return f
}

// SettledFormForTest is the setup screen once every check has answered.
func SettledFormForTest(p Plan, asked map[string]bool, remembered Remembered) tea.Model {
	m := NewFormForTest(p, asked, remembered, Checks{})
	for _, msg := range AnswersForTest(m.Init()) {
		m, _ = m.Update(msg)
	}
	return m
}

// FormAfterChecks is Form for someone who presses nothing until every check has answered.
func FormAfterChecks(in io.Reader, out io.Writer, p Plan, asked map[string]bool, remembered Remembered) (Plan, error) {
	return SettledFormForTest(p, asked, remembered).(*form).ask(in, out)
}

// AnswersForTest runs every check a command holds and returns what they found.
func AnswersForTest(cmd tea.Cmd) []tea.Msg {
	if cmd == nil {
		return nil
	}
	msg := cmd()
	batch, ok := msg.(tea.BatchMsg)
	if !ok {
		return []tea.Msg{msg}
	}
	var out []tea.Msg
	for _, c := range batch {
		out = append(out, AnswersForTest(c)...)
	}
	return out
}

func ResultForTest(m tea.Model) (Plan, bool) {
	f := m.(*form)
	return f.result(), f.done
}
