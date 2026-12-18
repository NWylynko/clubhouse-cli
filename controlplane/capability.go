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
	for _, st := range p.Stacks {
		if !slices.Contains(c.Runtimes, st.Runtime) {
			c.Runtimes = append(c.Runtimes, st.Runtime)
		}
	}
	return c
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
