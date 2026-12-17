package sessionnet_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nwylynko/clubhouse-cli/relayticket"
	"github.com/nwylynko/clubhouse-cli/sessionnet"
	"github.com/nwylynko/clubhouse-cli/telemetry"
)

type relayIngest struct {
	*httptest.Server
	mu   sync.Mutex
	rows []telemetry.Envelope
}

func startRelayIngest(t *testing.T) *relayIngest {
	t.Helper()
	ing := &relayIngest{}
	ing.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var batch []telemetry.Envelope
		if err := json.NewDecoder(r.Body).Decode(&batch); err != nil {
			http.Error(w, err.Error(), 400)
			return
		}
		ing.mu.Lock()
		ing.rows = append(ing.rows, batch...)
		ing.mu.Unlock()
		w.WriteHeader(202)
	}))
	t.Cleanup(ing.Close)
	return ing
}

func (ing *relayIngest) waitFor(t *testing.T, why string, pred func([]telemetry.Envelope) bool) []telemetry.Envelope {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		ing.mu.Lock()
		got := append([]telemetry.Envelope(nil), ing.rows...)
		ing.mu.Unlock()
		if pred(got) {
			return got
		}
		if time.Now().After(deadline) {
			var names []string
			for _, e := range got {
				names = append(names, e.Name)
			}
			t.Fatalf("%s: never satisfied. %d row(s): %s", why, len(got), strings.Join(names, ", "))
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func named(rows []telemetry.Envelope, name string) []telemetry.Envelope {
	var out []telemetry.Envelope
	for _, e := range rows {
		if e.Name == name {
			out = append(out, e)
		}
	}
	return out
}

func TestTheRelayRecordsRegistersConnectsAndSplices(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	pub, priv, err := relayticket.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	ing := startRelayIngest(t)
	em := telemetry.New(telemetry.Config{
		URL: ing.URL, Key: "k", Service: "relay", Timeout: 2 * time.Second,
	})
	defer em.Close()

	relay := sessionnet.NewRelay()
	relay.TicketPublic = pub
	relay.Telemetry = em
	if err := relay.Start("127.0.0.1:0"); err != nil {
		t.Fatal(err)
	}
	defer relay.Close()

	holderTicket, err := relayticket.Mint(priv, relayticket.Claims{
		PIN: "rly001", Service: "git", MemberID: "m_holder", SessionUID: "uid-rly001",
	})
	if err != nil {
		t.Fatal(err)
	}
	clientTicket, err := relayticket.Mint(priv, relayticket.Claims{
		PIN: "rly001", Service: "git", MemberID: "m_client", SessionUID: "uid-rly001",
	})
	if err != nil {
		t.Fatal(err)
	}

	key := sessionnet.NewKey()
	ln, err := sessionnet.Serve(ctx, sessionnet.HolderConfig{
		Relay: relay.Addr(), PIN: "rly001", Service: "git", Key: key,
		Ticket: func() (string, error) { return holderTicket, nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	echoServer(t, ln)

	rows := ing.waitFor(t, "the register row", func(got []telemetry.Envelope) bool {
		return len(named(got, "relay.register")) >= 1
	})
	reg := named(rows, "relay.register")[0]
	if reg.Service != "relay" {
		t.Fatalf("register row service = %q, want the emitting service", reg.Service)
	}
	if reg.PIN != "rly001" || reg.SessionUID != "uid-rly001" || reg.Member != "m_holder" {
		t.Fatalf("register row does not carry the ticket claims: %+v", reg)
	}
	if got, _ := reg.Data["service"].(string); got != "git" {
		t.Fatalf("register row session service = %v, want git", reg.Data["service"])
	}
	if got, _ := reg.Data["outcome"].(string); got != "ok" {
		t.Fatalf("register outcome = %v, want ok", reg.Data["outcome"])
	}
	if reg.Source == "" {
		t.Fatal("register row has no source")
	}

	d := &sessionnet.Dialer{
		Relay: relay.Addr(), PIN: "rly001", Key: key,
		Ticket: func(string) (string, error) { return clientTicket, nil },
	}
	if err := echo(t, ctx, d, "git", "hello over the relay"); err != nil {
		t.Fatal(err)
	}

	rows = ing.waitFor(t, "the connect row", func(got []telemetry.Envelope) bool {
		return len(named(got, "relay.connect")) >= 1
	})
	conn := named(rows, "relay.connect")[0]
	if conn.Member != "m_client" {
		t.Fatalf("connect row member = %q, want the client's claim", conn.Member)
	}
	if conn.PIN != "rly001" || conn.SessionUID != "uid-rly001" {
		t.Fatalf("connect row claims = %+v", conn)
	}
	if got, _ := conn.Data["outcome"].(string); got != "ok" {
		t.Fatalf("connect outcome = %v, want ok", conn.Data["outcome"])
	}

	rows = ing.waitFor(t, "the splice close row", func(got []telemetry.Envelope) bool {
		return len(named(got, "relay.splice.close")) >= 1
	})
	sp := named(rows, "relay.splice.close")[0]
	if sp.PIN != "rly001" || sp.Member != "m_client" || sp.SessionUID != "uid-rly001" {
		t.Fatalf("splice row claims = %+v", sp)
	}
	if sp.Bytes <= 0 {
		t.Fatalf("splice moved %d bytes — the close row must count the traffic", sp.Bytes)
	}
	if sp.DurationMS < 0 {
		t.Fatalf("splice duration = %d", sp.DurationMS)
	}
	if sp.Body != "" {
		t.Fatalf("the relay recorded a body: %q", sp.Body)
	}
	if strings.Contains(sp.Headers, "hello over the relay") {
		t.Fatal("the relay recorded payload content")
	}
}

func TestARefusedRegisterIsRecordedWithItsReason(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	pub, priv, err := relayticket.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	ing := startRelayIngest(t)
	em := telemetry.New(telemetry.Config{
		URL: ing.URL, Key: "k", Service: "relay", Timeout: 2 * time.Second,
	})
	defer em.Close()

	relay := sessionnet.NewRelay()
	relay.TicketPublic = pub
	relay.Telemetry = em
	if err := relay.Start("127.0.0.1:0"); err != nil {
		t.Fatal(err)
	}
	defer relay.Close()

	ticket, err := relayticket.Mint(priv, relayticket.Claims{
		PIN: "rly002", Service: "git", MemberID: "m_holder", SessionUID: "uid-rly002",
	})
	if err != nil {
		t.Fatal(err)
	}
	key := sessionnet.NewKey()
	ln, err := sessionnet.Serve(ctx, sessionnet.HolderConfig{
		Relay: relay.Addr(), PIN: "rly002", Service: "git", Key: key,
		Ticket: func() (string, error) { return ticket, nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	echoServer(t, ln)
	ing.waitFor(t, "the first register", func(got []telemetry.Envelope) bool {
		return len(named(got, "relay.register")) >= 1
	})

	second, err := sessionnet.Serve(ctx, sessionnet.HolderConfig{
		Relay: relay.Addr(), PIN: "rly002", Service: "git", Key: key,
		Ticket: func() (string, error) { return ticket, nil },
	})
	if err == nil {
		second.Close()
	}

	rows := ing.waitFor(t, "a refused register row", func(got []telemetry.Envelope) bool {
		for _, e := range named(got, "relay.register") {
			if out, _ := e.Data["outcome"].(string); out != "ok" {
				return true
			}
		}
		return false
	})
	var refused telemetry.Envelope
	for _, e := range named(rows, "relay.register") {
		if out, _ := e.Data["outcome"].(string); out != "ok" {
			refused = e
		}
	}
	if refused.PIN != "rly002" || refused.Member != "m_holder" {
		t.Fatalf("the refusal does not identify who was refused: %+v", refused)
	}
	if out, _ := refused.Data["outcome"].(string); out != "busy" {
		t.Fatalf("refusal outcome = %v, want busy", refused.Data["outcome"])
	}
}

func TestTheRelaySplicesNormallyWithTheIngestAbsent(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	dead := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	deadURL := dead.URL + telemetry.IngestPath
	dead.Close()

	em := telemetry.New(telemetry.Config{
		URL: deadURL, Key: "k", Service: "relay", Timeout: 200 * time.Millisecond,
	})
	defer em.Close()

	pub, priv, err := relayticket.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	relay := sessionnet.NewRelay()
	relay.TicketPublic = pub
	relay.Telemetry = em
	if err := relay.Start("127.0.0.1:0"); err != nil {
		t.Fatal(err)
	}
	defer relay.Close()

	tok := func(member string) string {
		s, err := relayticket.Mint(priv, relayticket.Claims{
			PIN: "rly003", Service: "git", MemberID: member, SessionUID: "uid-rly003",
		})
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	key := sessionnet.NewKey()
	ln, err := sessionnet.Serve(ctx, sessionnet.HolderConfig{
		Relay: relay.Addr(), PIN: "rly003", Service: "git", Key: key,
		Ticket: func() (string, error) { return tok("m_holder"), nil },
	})
	if err != nil {
		t.Fatalf("register with a dead ingest: %v", err)
	}
	defer ln.Close()
	echoServer(t, ln)

	d := &sessionnet.Dialer{
		Relay: relay.Addr(), PIN: "rly003", Key: key,
		Ticket: func(string) (string, error) { return tok("m_client"), nil },
	}
	if err := echo(t, ctx, d, "git", "the ingest is down"); err != nil {
		t.Fatalf("splice with a dead ingest: %v", err)
	}
}
