package lockdown_test

import (
	"net/netip"
	"strconv"
	"strings"
	"testing"

	"github.com/nwylynko/clubhouse-cli/lockdown"
)

func render(rules [][]string) []string {
	out := make([]string, len(rules))
	for i, r := range rules {
		out[i] = strings.Join(r, " ")
	}
	return out
}

func index(rules []string, sub string) int {
	for i, r := range rules {
		if strings.Contains(r, sub) {
			return i
		}
	}
	return -1
}

func TestOnlyPrivateServiceAddressesAreExemptAndOnlyInTheirOwnFamily(t *testing.T) {
	allow := []netip.Addr{
		netip.MustParseAddr("172.18.0.3"),
		netip.MustParseAddr("104.20.23.154"),
		netip.MustParseAddr("fd00::5"),
		netip.MustParseAddr("2606:4700::1"),
	}
	v4 := render(lockdown.Rules(lockdown.IPv4, allow, true))
	v6 := render(lockdown.Rules(lockdown.IPv6, allow, true))

	if index(v4, "-d 172.18.0.3/32 -j ACCEPT") < 0 {
		t.Errorf("a private control plane is not exempt:\n%s", strings.Join(v4, "\n"))
	}
	if index(v6, "-d fd00::5/128 -j ACCEPT") < 0 {
		t.Errorf("a private IPv6 relay is not exempt:\n%s", strings.Join(v6, "\n"))
	}
	for _, public := range []string{"104.20.23.154", "2606:4700::1"} {
		if index(v4, public) >= 0 || index(v6, public) >= 0 {
			t.Errorf("public %s got a rule of its own — public addresses are never blocked, so an exemption is noise", public)
		}
	}
	if index(v4, "fd00::5") >= 0 || index(v6, "172.18.0.3") >= 0 {
		t.Error("an address leaked into the other family's table")
	}
}

func TestEveryFamilyRejectsMailMiningAndPrivateRangesAfterItsExemptions(t *testing.T) {
	allow := []netip.Addr{netip.MustParseAddr("10.1.2.3"), netip.MustParseAddr("fd00::9")}
	for _, tc := range []struct {
		f       lockdown.Family
		exempt  string
		private []string
	}{
		{lockdown.IPv4, "10.1.2.3/32", []string{
			"10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16", "169.254.0.0/16",
			"100.64.0.0/10", "198.18.0.0/15", "0.0.0.0/8", "240.0.0.0/4", "224.0.0.0/4",
		}},
		{lockdown.IPv6, "fd00::9/128", []string{"fc00::/7", "fe80::/10", "64:ff9b::/96", "64:ff9b:1::/48", "ff00::/8"}},
	} {
		rules := render(lockdown.Rules(tc.f, allow, true))
		if rules[0] != "-o lo -j ACCEPT" || !strings.Contains(rules[1], "ESTABLISHED,RELATED") {
			t.Errorf("%s: loopback and replies must be accepted before anything is rejected:\n%s", tc.f.Name, strings.Join(rules, "\n"))
		}
		exempt := index(rules, "-d "+tc.exempt+" -j ACCEPT")
		ports := index(rules, "--dports 25,3333,4444,5555,14444 -j REJECT --reject-with tcp-reset")
		if exempt < 0 || ports < 0 || exempt > ports {
			t.Errorf("%s: the exemption must precede the port block:\n%s", tc.f.Name, strings.Join(rules, "\n"))
		}
		for _, p := range tc.private {
			tcp := index(rules, "-d "+p+" -p tcp -j REJECT --reject-with tcp-reset")
			if tcp < 0 || tcp < exempt {
				t.Errorf("%s: %s is not rejected with a reset after the exemption:\n%s", tc.f.Name, p, strings.Join(rules, "\n"))
			}
		}
	}
}

func TestWithoutConntrackOnlyNonSYNTCPIsLetThrough(t *testing.T) {
	rules := render(lockdown.Rules(lockdown.IPv4, nil, false))
	if rules[1] != "-p tcp ! --syn -j ACCEPT" || index(rules, "conntrack") >= 0 {
		t.Errorf("the stateless fallback must accept only TCP that is not opening a connection:\n%s", strings.Join(rules, "\n"))
	}
}

func TestPrivateMeansTheBlockedRanges(t *testing.T) {
	for addr, want := range map[string]bool{
		"10.0.0.1": true, "172.31.255.255": true, "172.32.0.1": false, "192.168.1.1": true,
		"169.254.169.254": true, "1.1.1.1": false, "fd00::22": true, "fe80::1": true,
		"2606:4700:4700::1111": false, "::ffff:10.0.0.1": true,
		"100.64.0.1": true, "100.127.255.255": true, "100.128.0.1": false,
		"198.18.0.1": true, "198.19.255.255": true, "198.20.0.1": false,
		"0.1.2.3": true, "240.0.0.1": true, "255.255.255.255": true, "224.0.0.251": true, "239.255.255.250": true,
		"64:ff9b::a9fe:a9fe": true, "64:ff9b:1::a00:1": true, "ff02::fb": true,
		"2606:4700:4700::1001": false, "8.8.8.8": false,
	} {
		if got := lockdown.IsPrivate(netip.MustParseAddr(addr)); got != want {
			t.Errorf("IsPrivate(%s) = %v, want %v", addr, got, want)
		}
	}
}

func TestThePolicyNoteNamesEveryBlockedPortAndRangeAndTheWayToSendMail(t *testing.T) {
	note := lockdown.PolicyNote()
	var want []string
	for _, p := range lockdown.BlockedTCPPorts {
		want = append(want, strconv.Itoa(p))
	}
	for _, r := range lockdown.Rules(lockdown.IPv4, nil, true) {
		if len(r) > 1 && r[0] == "-d" {
			want = append(want, r[1])
		}
	}
	for _, r := range lockdown.Rules(lockdown.IPv6, nil, true) {
		if len(r) > 1 && r[0] == "-d" {
			want = append(want, r[1])
		}
	}
	want = append(want, "465", "587", "email API")
	for _, w := range want {
		if !strings.Contains(note, w) {
			t.Errorf("the egress policy note does not mention %q:\n%s", w, note)
		}
	}
}
