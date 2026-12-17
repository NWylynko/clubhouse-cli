package clientaddr_test

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/nwylynko/clubhouse-cli/clientaddr"
)

func TestResolveIgnoresForgedHeaderAtZeroHops(t *testing.T) {
	got := clientaddr.Resolve("127.0.0.1", "203.0.113.1, 198.51.100.1", 0)
	if got != "127.0.0.1" {
		t.Fatalf("hops=0 clientaddr.Resolve = %q, want the peer — a forged X-Forwarded-For must not mint a source", got)
	}
}

func TestResolveTakesNthFromTheRight(t *testing.T) {
	xff := "203.0.113.9, 198.51.100.50, 192.0.2.10"
	if got := clientaddr.Resolve("10.0.0.1", xff, 2); got != "198.51.100.50" {
		t.Fatalf("hops=2 = %q, want the second-from-right (real client behind one attacker prefix)", got)
	}
	if got := clientaddr.Resolve("10.0.0.1", "203.0.113.9, "+xff, 2); got != "198.51.100.50" {
		t.Fatalf("extra left prefix shifted the subject to %q", got)
	}
	if got := clientaddr.Resolve("10.0.0.1", xff, 1); got != "192.0.2.10" {
		t.Fatalf("hops=1 = %q, want the immediate prior hop", got)
	}
}

func TestResolveFailsClosedWhenHopsExceedChain(t *testing.T) {
	got := clientaddr.Resolve("10.0.0.1", "198.51.100.50", 3)
	if got != "10.0.0.1" {
		t.Fatalf("oversized hops = %q, want peer (fail closed, not the leftmost claim)", got)
	}
}

func TestFromRequest(t *testing.T) {
	r := httptest.NewRequest(http.MethodGet, "/", nil)
	r.RemoteAddr = "10.0.0.9:12345"
	r.Header.Set("X-Forwarded-For", "203.0.113.1, 198.51.100.2")
	if got := clientaddr.FromRequest(r, 0); got != "10.0.0.9" {
		t.Fatalf("hops=0 clientaddr.FromRequest = %q", got)
	}
	if got := clientaddr.FromRequest(r, 1); got != "198.51.100.2" {
		t.Fatalf("hops=1 clientaddr.FromRequest = %q", got)
	}
	if got := clientaddr.FromRequest(r, 2); got != "203.0.113.1" {
		t.Fatalf("hops=2 clientaddr.FromRequest = %q", got)
	}
}

func TestHopsFromEnvDefaultsClosed(t *testing.T) {
	t.Setenv(clientaddr.EnvHops, "")
	if clientaddr.HopsFromEnv() != 0 {
		t.Fatal("empty env must be hops=0")
	}
	t.Setenv(clientaddr.EnvHops, "nope")
	if clientaddr.HopsFromEnv() != 0 {
		t.Fatal("garbage env must be hops=0")
	}
	t.Setenv(clientaddr.EnvHops, "2")
	if clientaddr.HopsFromEnv() != 2 {
		t.Fatal("want hops=2")
	}
}
