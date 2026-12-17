package lockdown_test

import (
	"context"
	"errors"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/nwylynko/clubhouse-cli/lockdown"
)

// fakeTables keeps one table per binary (iptables, ip6tables) and answers the
// subset of iptables verbs Apply uses, the way the real tool does.
type fakeTables struct {
	mu     sync.Mutex
	chains map[string]map[string][]string
	calls  []string
	refuse func(binary string, args []string) error
}

func newFakeTables() *fakeTables {
	return &fakeTables{chains: map[string]map[string][]string{}}
}

func (f *fakeTables) table(binary string) map[string][]string {
	t, ok := f.chains[binary]
	if !ok {
		t = map[string][]string{"OUTPUT": nil}
		f.chains[binary] = t
	}
	return t
}

func (f *fakeTables) run(_ context.Context, name string, args ...string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, name+" "+strings.Join(args, " "))
	if len(args) == 0 || args[0] != "-w" {
		return "", errors.New("every iptables call must wait for the xtables lock")
	}
	args = args[1:]
	if f.refuse != nil {
		if err := f.refuse(name, args); err != nil {
			return err.Error(), err
		}
	}
	t := f.table(name)
	verb, chain := args[0], args[1]
	rule := strings.Join(args[2:], " ")
	switch verb {
	case "-N":
		if _, ok := t[chain]; ok {
			return "iptables: Chain already exists.", errors.New("exit status 1")
		}
		t[chain] = nil
	case "-F":
		if _, ok := t[chain]; !ok {
			return "iptables: No chain/target/match by that name.", errors.New("exit status 1")
		}
		t[chain] = nil
	case "-A":
		t[chain] = append(t[chain], rule)
	case "-C":
		if !slices.Contains(t[chain], rule) {
			return "iptables: Bad rule (does a matching rule exist in that chain?).", errors.New("exit status 1")
		}
	case "-I":
		rule = strings.Join(args[3:], " ")
		t[chain] = append([]string{rule}, t[chain]...)
	default:
		return "", errors.New("unexpected verb " + verb)
	}
	return "", nil
}

func (f *fakeTables) rules(binary, chain string) []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.table(binary)[chain])
}

func noConntrack(_ string, args []string) error {
	if slices.Contains(args, "conntrack") {
		return errors.New("iptables v1.8.11 (nf_tables): Couldn't load match `conntrack':No such file or directory")
	}
	return nil
}

func TestWithoutConntrackApplyFallsBackToNonSYNTCPInBothFamilies(t *testing.T) {
	fake := newFakeTables()
	fake.refuse = noConntrack
	applied, err := lockdown.Apply(context.Background(), fake.run, nil)
	if err != nil {
		t.Fatalf("a box without conntrack must still be firewalled, got: %v", err)
	}
	if len(applied) != 2 {
		t.Fatalf("want both families applied, got %+v", applied)
	}
	for _, a := range applied {
		if a.Stateful {
			t.Errorf("%s reports stateful, but conntrack was refused", a.Family.Name)
		}
		chain := fake.rules(a.Family.Binary, lockdown.Chain)
		if a.Rules != len(chain) {
			t.Errorf("%s reports %d rules but the chain holds %d", a.Family.Name, a.Rules, len(chain))
		}
		if len(chain) < 3 || chain[1] != "-p tcp ! --syn -j ACCEPT" {
			t.Errorf("%s: replies must be let in by the non-SYN rule, second after loopback:\n%s", a.Family.Name, strings.Join(chain, "\n"))
		}
		if !slices.Contains(chain, "-p tcp -m multiport --dports 25,3333,4444,5555,14444 -j REJECT --reject-with tcp-reset") {
			t.Errorf("%s: the fallback dropped the port block:\n%s", a.Family.Name, strings.Join(chain, "\n"))
		}
		for _, r := range chain {
			if strings.Contains(r, "conntrack") {
				t.Errorf("%s: a refused conntrack rule is in the chain: %s", a.Family.Name, r)
			}
		}
	}
}

func TestConntrackAndItsFallbackBothRefusedIsAnError(t *testing.T) {
	fake := newFakeTables()
	fake.refuse = func(_ string, args []string) error {
		if slices.Contains(args, "conntrack") || slices.Contains(args, "--syn") {
			return errors.New("refused")
		}
		return nil
	}
	if _, err := lockdown.Apply(context.Background(), fake.run, nil); err == nil {
		t.Fatal("with no way to let replies in, Apply must fail rather than leave a half-built chain that drops nothing")
	}
}

func TestReapplyingLeavesOneJumpAndOneCopyOfEveryRule(t *testing.T) {
	fake := newFakeTables()
	allow := []netip.Addr{netip.MustParseAddr("10.9.8.7")}
	if _, err := lockdown.Apply(context.Background(), fake.run, allow); err != nil {
		t.Fatal(err)
	}
	first := map[string][]string{}
	for _, b := range []string{"iptables", "ip6tables"} {
		first[b] = fake.rules(b, lockdown.Chain)
	}
	for i := 0; i < 2; i++ {
		if _, err := lockdown.Apply(context.Background(), fake.run, allow); err != nil {
			t.Fatalf("re-apply %d over an existing chain: %v", i+1, err)
		}
	}
	for _, b := range []string{"iptables", "ip6tables"} {
		if got := fake.rules(b, lockdown.Chain); !slices.Equal(got, first[b]) {
			t.Errorf("%s: re-applying changed the chain:\nfirst:\n%s\nnow:\n%s", b, strings.Join(first[b], "\n"), strings.Join(got, "\n"))
		}
		if out := fake.rules(b, "OUTPUT"); !slices.Equal(out, []string{"-j " + lockdown.Chain}) {
			t.Errorf("%s: OUTPUT must hold exactly one jump to %s, got %q", b, lockdown.Chain, out)
		}
	}
}

func TestTheJumpGoesAheadOfRulesAlreadyInOutput(t *testing.T) {
	fake := newFakeTables()
	fake.table("iptables")["OUTPUT"] = []string{"-j ACCEPT"}
	if _, err := lockdown.Apply(context.Background(), fake.run, nil); err != nil {
		t.Fatal(err)
	}
	if out := fake.rules("iptables", "OUTPUT"); len(out) == 0 || out[0] != "-j "+lockdown.Chain {
		t.Fatalf("an ACCEPT already in OUTPUT would bypass the egress chain unless the jump is first: %q", out)
	}
}

func TestApplyExemptsEachPrivateServiceAddressOnlyInItsOwnFamily(t *testing.T) {
	fake := newFakeTables()
	allow := []netip.Addr{
		netip.MustParseAddr("172.18.0.3"),
		netip.MustParseAddr("::ffff:192.168.4.4"),
		netip.MustParseAddr("fd00::5"),
		netip.MustParseAddr("104.20.23.154"),
		netip.MustParseAddr("2606:4700::1"),
	}
	if _, err := lockdown.Apply(context.Background(), fake.run, allow); err != nil {
		t.Fatal(err)
	}
	v4 := strings.Join(fake.rules("iptables", lockdown.Chain), "\n")
	v6 := strings.Join(fake.rules("ip6tables", lockdown.Chain), "\n")
	for _, want := range []string{"-d 172.18.0.3/32 -j ACCEPT", "-d 192.168.4.4/32 -j ACCEPT"} {
		if !strings.Contains(v4, want) {
			t.Errorf("iptables is missing %q:\n%s", want, v4)
		}
		if strings.Contains(v6, strings.Fields(want)[1]) {
			t.Errorf("an IPv4 exemption leaked into ip6tables:\n%s", v6)
		}
	}
	if !strings.Contains(v6, "-d fd00::5/128 -j ACCEPT") || strings.Contains(v4, "fd00::5") {
		t.Errorf("fd00::5 must be exempt in ip6tables only:\niptables:\n%s\nip6tables:\n%s", v4, v6)
	}
	for _, public := range []string{"104.20.23.154", "2606:4700::1"} {
		if strings.Contains(v4, public) || strings.Contains(v6, public) {
			t.Errorf("public %s got a rule; public addresses are never blocked", public)
		}
	}
}

func TestASecondPassAsTheClubUserTouchesNoFirewall(t *testing.T) {
	t.Setenv("CLUB_BOX_MANAGED", "on")
	fake := newFakeTables()
	err := lockdown.Enter(context.Background(), lockdown.Options{
		Run:  fake.run,
		Euid: func() int { return 1000 },
	})
	if err != nil {
		t.Fatalf("the re-exec'd process runs as club and must carry on hosting, got: %v", err)
	}
	if len(fake.calls) != 0 {
		t.Fatalf("as club the rules are already in place and cannot be changed; it ran:\n%s", strings.Join(fake.calls, "\n"))
	}
}

func TestANonManagedHostNeverTouchesTheFirewallEvenAsRoot(t *testing.T) {
	t.Setenv("CLUB_BOX_MANAGED", "")
	fake := newFakeTables()
	if err := lockdown.Enter(context.Background(), lockdown.Options{Run: fake.run, Euid: func() int { return 0 }}); err != nil {
		t.Fatal(err)
	}
	if len(fake.calls) != 0 {
		t.Fatalf("a laptop or BYO box running as root got firewalled:\n%s", strings.Join(fake.calls, "\n"))
	}
}

func TestAFirewallThatCannotBeAppliedSaysWhyAndRefusesToHost(t *testing.T) {
	t.Setenv("CLUB_BOX_MANAGED", "on")
	fake := newFakeTables()
	fake.refuse = func(binary string, _ []string) error {
		if binary == "ip6tables" {
			return errors.New("ip6tables v1.8.11 (nf_tables): Could not fetch rule set generation id: Permission denied (you must be root)")
		}
		return nil
	}
	err := lockdown.Enter(context.Background(), lockdown.Options{Run: fake.run, Euid: func() int { return 0 }})
	if err == nil {
		t.Fatal("a box whose IPv6 egress could not be firewalled must not host")
	}
	for _, want := range []string{"will not host", "ip6tables", "Permission denied"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("the error must say %q so the creator sees why; got: %v", want, err)
		}
	}
}
