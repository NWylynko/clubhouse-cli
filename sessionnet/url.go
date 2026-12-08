package sessionnet

import (
	"context"
	"fmt"
	"hash/fnv"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"

	"github.com/nwylynko/clubhouse-cli/session"
)

const Scheme = "club"

func FormatURL(pin, service, path string) string {
	u := Scheme + "://" + pin + "/" + service
	if p := strings.TrimPrefix(path, "/"); p != "" {
		u += "/" + p
	}
	return u
}

func IsSessionURL(raw string) bool {
	return strings.HasPrefix(raw, Scheme+"://")
}

func ParseURL(raw string) (pin, service, path string, err error) {
	u, err := url.Parse(raw)
	if err != nil {
		return "", "", "", err
	}
	if u.Scheme != Scheme {
		return "", "", "", fmt.Errorf("sessionnet: %q is not a %s:// address", raw, Scheme)
	}
	pin = u.Host
	parts := strings.SplitN(strings.TrimPrefix(u.Path, "/"), "/", 2)
	if pin == "" || parts[0] == "" {
		return "", "", "", fmt.Errorf("sessionnet: %q names no session service", raw)
	}
	service = parts[0]
	if len(parts) == 2 {
		path = parts[1]
	}
	return pin, service, path, nil
}

var (
	fwdMu    sync.Mutex
	fwdCache = map[string]*Forwarder{}
)

func LocalURL(ctx context.Context, raw, relay string, key Key, direct func(service string) string, ticket func(service string) (string, error)) (string, error) {
	pin, service, path, err := ParseURL(raw)
	if err != nil {
		return "", err
	}
	if key.Zero() {
		return "", fmt.Errorf("sessionnet: %s needs the session key — resolve the PIN through the control plane", raw)
	}
	cacheKey := pin + "/" + service
	fwdMu.Lock()
	f, ok := fwdCache[cacheKey]
	fwdMu.Unlock()
	if !ok {
		nf, err := forwardFor(context.WithoutCancel(ctx), pin, service, relay, key, direct, ticket)
		if err != nil {
			return "", err
		}
		fwdMu.Lock()
		if existing, raced := fwdCache[cacheKey]; raced {
			fwdMu.Unlock()
			_ = nf.Close()
			f = existing
		} else {
			fwdCache[cacheKey] = nf
			fwdMu.Unlock()
			f = nf
		}
	}
	out := "http://" + f.LocalHost()
	if path != "" {
		out += "/" + path
	}
	return out, nil
}

const localDomain = "club.localhost"

func DevLocalHost(pin string) string { return pin + "." + localDomain }

const devPortAttempts = 8

func devLocalPort(pin string, attempt int) int {
	h := fnv.New32a()
	_, _ = fmt.Fprintf(h, "devlocal:%s:%d", pin, attempt)
	return 20000 + int(h.Sum32()%40000)
}

var (
	localMu      sync.Mutex
	localTargets = map[string]func() string{}
	localConns   = map[string]map[net.Conn]struct{}{}
)

func ServeLocally(pin, service string, target func() string) {
	key := routeKey(pin, service)
	localMu.Lock()
	localTargets[key] = target
	stale := localConns[key]
	delete(localConns, key)
	localMu.Unlock()
	closeAll(stale)
}

func StopServingLocally(pin, service string) {
	key := routeKey(pin, service)
	localMu.Lock()
	delete(localTargets, key)
	stale := localConns[key]
	delete(localConns, key)
	localMu.Unlock()
	closeAll(stale)
}

func closeAll(conns map[net.Conn]struct{}) {
	for c := range conns {
		_ = c.Close()
	}
}

func dialLocal(ctx context.Context, pin, service string) (net.Conn, bool, error) {
	key := routeKey(pin, service)
	localMu.Lock()
	target := localTargets[key]
	localMu.Unlock()
	if target == nil {
		return nil, false, nil
	}
	addr := target()
	if addr == "" {
		return nil, true, fmt.Errorf("sessionnet: %s's %s runs on this machine but has no port yet", pin, service)
	}
	var d net.Dialer
	c, err := d.DialContext(ctx, "tcp", addr)
	if err != nil {
		return nil, true, err
	}
	localMu.Lock()
	if localTargets[key] == nil {
		localMu.Unlock()
		_ = c.Close()
		return nil, false, nil
	}
	if localConns[key] == nil {
		localConns[key] = map[net.Conn]struct{}{}
	}
	localConns[key][c] = struct{}{}
	localMu.Unlock()
	return &localConn{Conn: c, key: key}, true, nil
}

type localConn struct {
	net.Conn
	key  string
	once sync.Once
}

func (c *localConn) Close() error {
	c.once.Do(func() {
		localMu.Lock()
		delete(localConns[c.key], c.Conn)
		localMu.Unlock()
	})
	return c.Conn.Close()
}

const sitePortFile = "site-port"

func rememberedSitePort(pin string) int {
	b, err := os.ReadFile(filepath.Join(session.ForPin(pin).Root, sitePortFile))
	if err != nil {
		return 0
	}
	n, err := strconv.Atoi(strings.TrimSpace(string(b)))
	if err != nil || n <= 0 || n > 65535 {
		return 0
	}
	return n
}

func rememberSitePort(pin string, port int) {
	root := session.ForPin(pin).Root
	if err := os.MkdirAll(root, 0o755); err != nil {
		return
	}
	_ = os.WriteFile(filepath.Join(root, sitePortFile), []byte(strconv.Itoa(port)+"\n"), 0o644)
}

func forwardFor(ctx context.Context, pin, service, relay string, key Key, direct func(string) string, ticket func(string) (string, error)) (*Forwarder, error) {
	cfg := ForwarderConfig{Relay: relay, PIN: pin, Service: service, Key: key, Direct: direct, Ticket: ticket}
	if service != "dev" {
		return Forward(ctx, cfg)
	}
	var err error
	candidates := make([]int, 0, devPortAttempts+1)
	if p := rememberedSitePort(pin); p > 0 {
		candidates = append(candidates, p)
	}
	for attempt := 0; attempt < devPortAttempts; attempt++ {
		candidates = append(candidates, devLocalPort(pin, attempt))
	}
	for _, port := range candidates {
		cfg.Addr = net.JoinHostPort("127.0.0.1", strconv.Itoa(port))
		cfg.AlsoAddr = []string{net.JoinHostPort("::1", strconv.Itoa(port))}
		cfg.LocalHost = net.JoinHostPort(DevLocalHost(pin), strconv.Itoa(port))
		var f *Forwarder
		if f, err = Forward(ctx, cfg); err == nil {
			rememberSitePort(pin, port)
			return f, nil
		}
	}
	return nil, fmt.Errorf("sessionnet: no free local port for %s's dev server: %w", pin, err)
}

func CloseForwarders() {
	fwdMu.Lock()
	all := fwdCache
	fwdCache = map[string]*Forwarder{}
	fwdMu.Unlock()
	for _, f := range all {
		_ = f.Close()
	}
}
