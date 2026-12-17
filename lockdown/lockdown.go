package lockdown

import (
	"bufio"
	"context"
	"fmt"
	"net"
	"net/netip"
	"net/url"
	"os"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/nwylynko/clubhouse-cli/controlplane"
	"github.com/nwylynko/clubhouse-cli/logx"
	"github.com/nwylynko/clubhouse-cli/telemetry"
)

const User = "club"

type Options struct {
	PIN     string
	Control *controlplane.Client
	Run     Runner
	Euid    func() int
}

func Enter(ctx context.Context, opt Options) error {
	if !telemetry.BoxManaged() {
		return nil
	}
	log := logx.New("lockdown")
	euid := os.Geteuid
	if opt.Euid != nil {
		euid = opt.Euid
	}
	if uid := euid(); uid != 0 {
		log.Infof("managed box running as uid %d (%s)", uid, processStatus())
		return nil
	}
	run := opt.Run
	if run == nil {
		run = ExecRunner
	}

	allow := allowedAddrs(ctx, opt, log)
	applied, err := Apply(ctx, run, allow)
	if err != nil {
		return fmt.Errorf("egress firewall could not be applied, so this managed box will not host: %w", err)
	}
	for _, a := range applied {
		mode := "stateful"
		if !a.Stateful {
			mode = "stateless: conntrack unavailable, non-SYN TCP accepted"
		}
		log.Infof("egress firewall on (%s, %d rules, %s): tcp/%s and private ranges rejected",
			a.Family.Name, a.Rules, mode, joinInts(BlockedTCPPorts))
	}
	if len(allow) > 0 {
		log.Infof("egress firewall lets this box reach its own services at %v", allow)
	}
	if err := writePolicy(); err != nil {
		log.Warnf("egress firewall is on, but its policy note could not be written to %s: %v", PolicyPath, err)
	} else {
		log.Infof("egress policy for agents: %s", PolicyPath)
	}
	if err := setUnprivilegedPortStart(); err != nil {
		log.Warnf("a dev server will not be able to bind a port below 1024: %v", err)
	}

	u, err := user.Lookup(User)
	if err != nil {
		return fmt.Errorf("this managed box has no %q user to drop to, so it will not host as root: %w", User, err)
	}
	uid, uerr := strconv.Atoi(u.Uid)
	gid, gerr := strconv.Atoi(u.Gid)
	if uerr != nil || gerr != nil || uid == 0 {
		return fmt.Errorf("user %q has uid %q gid %q — not an unprivileged user", User, u.Uid, u.Gid)
	}
	log.Infof("dropping to %s (uid %d) with no_new_privs and an empty bounding set", User, uid)
	env := withEnv(os.Environ(), "HOME="+u.HomeDir, "USER="+User, "LOGNAME="+User)
	if err := dropAndExec(uid, gid, env); err != nil {
		return fmt.Errorf("drop to %s: %w", User, err)
	}
	return nil
}

func allowedAddrs(ctx context.Context, opt Options, log *logx.Logger) []netip.Addr {
	if opt.Control == nil {
		return nil
	}
	hosts := []string{opt.Control.Base}
	if opt.PIN != "" {
		sctx, cancel := context.WithTimeout(ctx, 10*time.Second)
		s, err := opt.Control.Session(sctx, opt.PIN)
		cancel()
		if err != nil {
			log.Warnf("egress firewall: could not read session %s (%v) — only the control plane is exempt from the private-range block", opt.PIN, err)
		} else {
			hosts = append(hosts, s.RelayAddr, s.TelemetryURL)
		}
	}
	var out []netip.Addr
	seen := map[netip.Addr]bool{}
	for _, raw := range hosts {
		for _, a := range resolve(ctx, raw) {
			if IsPrivate(a) && !seen[a] {
				seen[a] = true
				out = append(out, a)
			}
		}
	}
	return out
}

func resolve(ctx context.Context, raw string) []netip.Addr {
	if raw == "" {
		return nil
	}
	host := raw
	if u, err := url.Parse(raw); err == nil && u.Host != "" {
		host = u.Hostname()
	}
	if a, err := netip.ParseAddr(host); err == nil {
		return []netip.Addr{a.Unmap()}
	}
	rctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	addrs, err := net.DefaultResolver.LookupNetIP(rctx, "ip", host)
	if err != nil {
		return nil
	}
	for i := range addrs {
		addrs[i] = addrs[i].Unmap()
	}
	return addrs
}

func processStatus() string {
	f, err := os.Open("/proc/self/status")
	if err != nil {
		return "status unreadable"
	}
	defer f.Close() //nolint:errcheck // read-only file
	var parts []string
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		k, v, ok := strings.Cut(sc.Text(), ":")
		if ok && (k == "NoNewPrivs" || k == "CapEff" || k == "CapBnd") {
			parts = append(parts, k+"="+strings.TrimSpace(v))
		}
	}
	return strings.Join(parts, " ")
}

func withEnv(env []string, set ...string) []string {
	out := make([]string, 0, len(env)+len(set))
	for _, e := range env {
		k, _, _ := strings.Cut(e, "=")
		keep := true
		for _, s := range set {
			if sk, _, _ := strings.Cut(s, "="); sk == k {
				keep = false
			}
		}
		if keep {
			out = append(out, e)
		}
	}
	return append(out, set...)
}

func joinInts(v []int) string {
	s := make([]string, len(v))
	for i, n := range v {
		s[i] = strconv.Itoa(n)
	}
	return strings.Join(s, ",")
}

func writePolicy() error {
	if err := os.MkdirAll(filepath.Dir(PolicyPath), 0o755); err != nil {
		return err
	}
	tmp := PolicyPath + ".tmp"
	if err := os.WriteFile(tmp, []byte(PolicyNote()), 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, PolicyPath)
}
