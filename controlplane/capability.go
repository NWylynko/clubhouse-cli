package controlplane

import (
	"slices"
	"strings"

	"github.com/nwylynko/clubhouse-cli/detect"
)

func CapFromProfile(p detect.Profile) *MemberCapability {
	s := p.DefaultStack()
	c := &MemberCapability{
		Runtime: s.Runtime,
		Version: s.Version,
		PkgMgr:  s.PkgMgr,
		Score:   p.Score,
	}
	for _, rt := range append([]string{s.Runtime}, stackRuntimes(p.Stacks)...) {
		if !slices.Contains(c.Runtimes, rt) {
			c.Runtimes = append(c.Runtimes, rt)
		}
	}
	return c
}

func stackRuntimes(stacks []detect.Stack) []string {
	out := make([]string, 0, len(stacks))
	for _, st := range stacks {
		out = append(out, st.Runtime)
	}
	return out
}

func (c *MemberCapability) Has(runtime string) bool {
	if c == nil {
		return false
	}
	if strings.EqualFold(c.Runtime, runtime) {
		return true
	}
	for _, rt := range c.Runtimes {
		if strings.EqualFold(rt, runtime) {
			return true
		}
	}
	return false
}

func LocalGeneration(cursorsPath string, load func(string) struct{ Generation int }) int {
	if load == nil {
		return 0
	}
	return load(cursorsPath).Generation
}
