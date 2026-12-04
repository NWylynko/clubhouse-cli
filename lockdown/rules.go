package lockdown

import (
	"net/netip"
	"strconv"
	"strings"
)

const Chain = "CLUB-EGRESS"

var BlockedTCPPorts = []int{25, 3333, 4444, 5555, 14444}

var (
	privateV4 = []netip.Prefix{
		netip.MustParsePrefix("10.0.0.0/8"),
		netip.MustParsePrefix("172.16.0.0/12"),
		netip.MustParsePrefix("192.168.0.0/16"),
		netip.MustParsePrefix("169.254.0.0/16"),
		netip.MustParsePrefix("100.64.0.0/10"),
		netip.MustParsePrefix("198.18.0.0/15"),
		netip.MustParsePrefix("0.0.0.0/8"),
		netip.MustParsePrefix("224.0.0.0/4"),
		netip.MustParsePrefix("240.0.0.0/4"),
	}
	privateV6 = []netip.Prefix{
		netip.MustParsePrefix("fc00::/7"),
		netip.MustParsePrefix("fe80::/10"),
		netip.MustParsePrefix("64:ff9b::/96"),
		netip.MustParsePrefix("64:ff9b:1::/48"),
		netip.MustParsePrefix("ff00::/8"),
	}
)

type Family struct {
	Name     string
	Binary   string
	V6       bool
	rejectIP string
	private  []netip.Prefix
}

var (
	IPv4 = Family{Name: "IPv4", Binary: "iptables", rejectIP: "icmp-admin-prohibited", private: privateV4}
	IPv6 = Family{Name: "IPv6", Binary: "ip6tables", V6: true, rejectIP: "icmp6-adm-prohibited", private: privateV6}
)

func IsPrivate(a netip.Addr) bool {
	a = a.Unmap()
	for _, p := range append(append([]netip.Prefix{}, privateV4...), privateV6...) {
		if p.Contains(a) {
			return true
		}
	}
	return false
}

func Rules(f Family, allow []netip.Addr, stateful bool) [][]string {
	var rules [][]string
	add := func(args ...string) { rules = append(rules, args) }

	add("-o", "lo", "-j", "ACCEPT")
	if stateful {
		add("-m", "conntrack", "--ctstate", "ESTABLISHED,RELATED", "-j", "ACCEPT")
	} else {
		add("-p", "tcp", "!", "--syn", "-j", "ACCEPT")
	}
	if f.V6 {
		add("-p", "ipv6-icmp", "-j", "ACCEPT")
	}
	for _, a := range allow {
		a = a.Unmap()
		if a.Is6() != f.V6 || !IsPrivate(a) {
			continue
		}
		add("-d", netip.PrefixFrom(a, a.BitLen()).String(), "-j", "ACCEPT")
	}
	ports := make([]string, len(BlockedTCPPorts))
	for i, p := range BlockedTCPPorts {
		ports[i] = strconv.Itoa(p)
	}
	add("-p", "tcp", "-m", "multiport", "--dports", strings.Join(ports, ","), "-j", "REJECT", "--reject-with", "tcp-reset")
	for _, p := range f.private {
		add("-d", p.String(), "-p", "tcp", "-j", "REJECT", "--reject-with", "tcp-reset")
		add("-d", p.String(), "-j", "REJECT", "--reject-with", f.rejectIP)
	}
	return rules
}

const PolicyPath = "/usr/local/lib/clubhouse/egress-policy"

func PolicyNote() string {
	var ranges []string
	for _, p := range append(append([]netip.Prefix{}, privateV4...), privateV6...) {
		ranges = append(ranges, p.String())
	}
	ports := make([]string, len(BlockedTCPPorts))
	for i, p := range BlockedTCPPorts {
		ports[i] = strconv.Itoa(p)
	}
	return "Outbound traffic from this Clubhouse box is filtered, and a blocked connection\n" +
		"is refused at once (connection refused), not timed out.\n\n" +
		"Refused:\n" +
		"  TCP ports " + strings.Join(ports, ", ") + " to any address (25 is SMTP; the rest are\n" +
		"  common mining-pool ports)\n" +
		"  private, link-local, shared (CGNAT), NAT64, benchmarking, reserved and\n" +
		"  multicast ranges: " + strings.Join(ranges, ", ") + "\n\n" +
		"Everything else is allowed, including HTTPS and the package registries.\n\n" +
		"To send email, use an email API over HTTPS (Resend, Postmark, SendGrid, SES and\n" +
		"the like) or SMTP submission on port 465 or 587, never port 25.\n\n" +
		"The rules are set by the box before your code runs, and nothing on the box can\n" +
		"change them.\n"
}
