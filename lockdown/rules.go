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
	}
	privateV6 = []netip.Prefix{
		netip.MustParsePrefix("fc00::/7"),
		netip.MustParsePrefix("fe80::/10"),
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
