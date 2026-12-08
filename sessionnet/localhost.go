package sessionnet

import (
	"context"
	"net"
	"net/http"
	"net/url"
	"strings"
)

func IsLocalhostName(host string) bool {
	h := strings.ToLower(strings.TrimSuffix(host, "."))
	return h == "localhost" || strings.HasSuffix(h, ".localhost")
}

func DialLocalhostAware(ctx context.Context, network, addr string) (net.Conn, error) {
	var d net.Dialer
	host, port, err := net.SplitHostPort(addr)
	if err != nil || !IsLocalhostName(host) {
		return d.DialContext(ctx, network, addr)
	}
	c, err := d.DialContext(ctx, network, net.JoinHostPort("127.0.0.1", port))
	if err == nil {
		return c, nil
	}
	if c6, err6 := d.DialContext(ctx, network, net.JoinHostPort("::1", port)); err6 == nil {
		return c6, nil
	}
	return nil, err
}

func LocalhostAwareClient() *http.Client {
	t := http.DefaultTransport.(*http.Transport).Clone()
	t.DialContext = DialLocalhostAware
	return &http.Client{Transport: t}
}

func LoopbackURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || !IsLocalhostName(u.Hostname()) {
		return raw
	}
	if port := u.Port(); port != "" {
		u.Host = net.JoinHostPort("localhost", port)
	} else {
		u.Host = "localhost"
	}
	return u.String()
}
