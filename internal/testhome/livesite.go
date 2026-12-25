package testhome

import (
	"bufio"
	"cmp"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"sort"
	"strings"
	"sync"
	"time"
)

const liveSite = "clubhouse.sh"

func isLive(host string) bool {
	host = strings.ToLower(strings.TrimSuffix(host, "."))
	return host == liveSite || strings.HasSuffix(host, "."+liveSite)
}

type liveSiteGuard struct {
	ln       net.Listener
	upstream *url.URL

	mu      sync.Mutex
	refused map[string]int
}

func startLiveSiteGuard() (*liveSiteGuard, error) {
	var upstream *url.URL
	if set := cmp.Or(os.Getenv("HTTPS_PROXY"), os.Getenv("https_proxy")); set != "" {
		var err error
		if upstream, err = url.Parse(set); err != nil {
			return nil, err
		}
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	g := &liveSiteGuard{ln: ln, upstream: upstream, refused: map[string]int{}}
	go g.serve()
	return g, nil
}

func (g *liveSiteGuard) url() string { return "http://" + g.ln.Addr().String() }

func (g *liveSiteGuard) serve() {
	for {
		conn, err := g.ln.Accept()
		if err != nil {
			return
		}
		go g.handle(conn)
	}
}

func (g *liveSiteGuard) handle(conn net.Conn) {
	defer func() { _ = conn.Close() }()
	r := bufio.NewReader(conn)
	req, err := http.ReadRequest(r)
	if err != nil {
		return
	}
	if req.Method != http.MethodConnect {
		_, _ = io.WriteString(conn, "HTTP/1.1 405 Method Not Allowed\r\n\r\n")
		return
	}
	if isLive(req.URL.Hostname()) {
		g.mu.Lock()
		g.refused[req.Host]++
		g.mu.Unlock()
		_, _ = io.WriteString(conn, "HTTP/1.1 403 Tests may not contact the live site\r\n\r\n")
		return
	}

	target := req.Host
	if g.upstream != nil {
		target = g.upstream.Host
	}
	out, err := net.DialTimeout("tcp", target, 30*time.Second)
	if err != nil {
		_, _ = io.WriteString(conn, "HTTP/1.1 502 Bad Gateway\r\n\r\n")
		return
	}
	defer func() { _ = out.Close() }()
	if g.upstream != nil {
		err = req.Write(out)
	} else {
		_, err = io.WriteString(conn, "HTTP/1.1 200 Connection established\r\n\r\n")
	}
	if err != nil {
		return
	}
	go func() {
		_, _ = io.Copy(out, r)
		_ = out.Close()
	}()
	_, _ = io.Copy(conn, out)
}

func (g *liveSiteGuard) stop() string {
	_ = g.ln.Close()
	g.mu.Lock()
	defer g.mu.Unlock()
	var lines []string
	for host, n := range g.refused {
		lines = append(lines, fmt.Sprintf("  %s (%d times)", host, n))
	}
	sort.Strings(lines)
	return strings.Join(lines, "\n")
}

func (g *liveSiteGuard) setenv() error {
	for _, k := range []string{"HTTPS_PROXY", "https_proxy"} {
		if err := os.Setenv(k, g.url()); err != nil {
			return err
		}
	}
	return nil
}
