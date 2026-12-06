//go:build !unix

package devserver

import (
	"os"
	"os/exec"
)

type guarded struct{}

func guardCommand(*exec.Cmd) (*guarded, error) { return &guarded{}, nil }

func (g *guarded) started() {}

func (g *guarded) release() {}

func stopGroup(p *os.Process) {
	if p != nil {
		_ = p.Kill()
	}
}

func killGroup(p *os.Process) { stopGroup(p) }
