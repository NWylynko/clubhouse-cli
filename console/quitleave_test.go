package console_test

import (
	"context"
	"io"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/nwylynko/clubhouse-cli/console"
	"github.com/nwylynko/clubhouse-cli/logx"
)

func TestConfirmedQuitLeavesWhileTheQuitActionNarrates(t *testing.T) {
	left := make(chan struct{}, 1)
	m := console.New(console.Options{
		PIN: "kx7m2p", Me: "nick",
		Quit: func(context.Context) error {
			logx.New("join").Infof("stopping")
			left <- struct{}{}
			return nil
		},
	})

	p := tea.NewProgram(m, tea.WithInput(nil), tea.WithOutput(io.Discard), tea.WithoutSignals())
	restore := console.DivertTo(func(component, text string) {
		p.Send(console.LogMsg{Component: component, Text: text})
	})
	defer restore()

	done := make(chan error, 1)
	go func() { _, err := p.Run(); done <- err }()
	go func() {
		p.Send(tea.WindowSizeMsg{Width: 100, Height: 30})
		p.Send(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("q")})
		p.Send(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("y")})
	}()

	deadline := time.After(5 * time.Second)
	select {
	case <-left:
	case <-deadline:
		p.Kill()
		t.Fatal("confirming the quit never ran the quit action — the console is wedged (TASK-15)")
	}
	select {
	case <-done:
	case <-deadline:
		p.Kill()
		t.Fatal("the quit action ran but the console never came down")
	}
	if !m.Quitting() {
		t.Fatal("the console came down without recording that it accepted the quit")
	}
}

func TestConsoleWaitsForTheQuitActionBeforeComingDown(t *testing.T) {
	release := make(chan struct{})
	returned := make(chan struct{})
	m := console.New(console.Options{
		PIN: "kx7m2p", Me: "nick",
		Quit: func(context.Context) error {
			<-release
			close(returned)
			return nil
		},
	})

	p := tea.NewProgram(m, tea.WithInput(nil), tea.WithOutput(io.Discard), tea.WithoutSignals())
	done := make(chan error, 1)
	go func() { _, err := p.Run(); done <- err }()
	go func() {
		p.Send(tea.WindowSizeMsg{Width: 100, Height: 30})
		p.Send(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("q")})
		p.Send(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("y")})
	}()

	select {
	case <-done:
		t.Fatal("the console came down before the quit action returned")
	case <-time.After(250 * time.Millisecond):
	}

	close(release)
	select {
	case <-returned:
	case <-time.After(5 * time.Second):
		p.Kill()
		t.Fatal("the quit action never returned")
	}
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		p.Kill()
		t.Fatal("the console never came down after the quit action returned")
	}
}
