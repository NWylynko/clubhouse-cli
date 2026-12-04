package lockdown

import (
	"context"
	"fmt"
	"net/netip"
	"os/exec"
	"strings"
)

type Runner func(ctx context.Context, name string, args ...string) (string, error)

func ExecRunner(ctx context.Context, name string, args ...string) (string, error) {
	out, err := exec.CommandContext(ctx, name, args...).CombinedOutput()
	return strings.TrimSpace(string(out)), err
}

type Applied struct {
	Family   Family
	Rules    int
	Stateful bool
}

func Apply(ctx context.Context, run Runner, allow []netip.Addr) ([]Applied, error) {
	var done []Applied
	for _, f := range []Family{IPv4, IPv6} {
		a, err := applyFamily(ctx, run, f, allow)
		if err != nil {
			return done, err
		}
		done = append(done, a)
	}
	return done, nil
}

func applyFamily(ctx context.Context, run Runner, f Family, allow []netip.Addr) (Applied, error) {
	ipt := func(args ...string) error {
		out, err := run(ctx, f.Binary, append([]string{"-w"}, args...)...)
		if err != nil {
			return fmt.Errorf("%s %s: %v: %s", f.Binary, strings.Join(args, " "), err, out)
		}
		return nil
	}
	if err := ipt("-N", Chain); err != nil {
		if ferr := ipt("-F", Chain); ferr != nil {
			return Applied{}, fmt.Errorf("%s egress chain: %w (and %v)", f.Name, err, ferr)
		}
	}
	stateful := true
	rules := Rules(f, allow, true)
	if err := ipt(append([]string{"-A", Chain}, rules[0]...)...); err != nil {
		return Applied{}, err
	}
	if err := ipt(append([]string{"-A", Chain}, rules[1]...)...); err != nil {
		stateful = false
		rules = Rules(f, allow, false)
		if ferr := ipt(append([]string{"-A", Chain}, rules[1]...)...); ferr != nil {
			return Applied{}, fmt.Errorf("%w (and the stateless fallback: %v)", err, ferr)
		}
	}
	for _, r := range rules[2:] {
		if err := ipt(append([]string{"-A", Chain}, r...)...); err != nil {
			return Applied{}, err
		}
	}
	if ipt("-C", "OUTPUT", "-j", Chain) != nil {
		if err := ipt("-I", "OUTPUT", "1", "-j", Chain); err != nil {
			return Applied{}, err
		}
	}
	return Applied{Family: f, Rules: len(rules), Stateful: stateful}, nil
}
