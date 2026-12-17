package sessionnet_test

import (
	"context"
	"crypto/ed25519"
	"testing"
	"time"

	"github.com/nwylynko/clubhouse-cli/relayticket"
	"github.com/nwylynko/clubhouse-cli/sessionnet"
)

func TestPINAloneCannotRegisterWhenTicketsAreRequired(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	pub, _, err := relayticket.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	relay := sessionnet.NewRelay()
	relay.TicketPublic = pub
	if err := relay.Start("127.0.0.1:0"); err != nil {
		t.Fatal(err)
	}
	defer relay.Close()

	ln, err := sessionnet.Serve(ctx, sessionnet.HolderConfig{
		Relay: relay.Addr(), PIN: "notkt1", Service: "git", Key: sessionnet.NewKey(),
	})
	if err == nil {
		_ = ln.Close()
		t.Fatal("register without a ticket succeeded against a ticket-requiring relay")
	}
}

func TestRelayHoldsOnlyAPublicKey(t *testing.T) {
	pub, priv, err := relayticket.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	relay := sessionnet.NewRelay()
	relay.TicketPublic = pub
	if err := relay.Start("127.0.0.1:0"); err != nil {
		t.Fatal(err)
	}
	defer relay.Close()
	if !relayticket.PublicOnly(relay.TicketPublic) {
		t.Fatal("relay TicketPublic is not public-only material")
	}
	if _, err := relayticket.Mint(priv, relayticket.Claims{
		PIN: "x", Service: "git", MemberID: "m",
	}); err != nil {
		t.Fatal(err)
	}
	fakePriv := ed25519.PrivateKey(append([]byte(nil), relay.TicketPublic...))
	if _, err := relayticket.Mint(fakePriv, relayticket.Claims{
		PIN: "x", Service: "git", MemberID: "m",
	}); err == nil {
		t.Fatal("minting with the relay's public key succeeded")
	}
}

func TestAValidTicketWorksWithoutTheControlPlane(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	pub, priv, err := relayticket.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	relay := sessionnet.NewRelay()
	relay.TicketPublic = pub
	if err := relay.Start("127.0.0.1:0"); err != nil {
		t.Fatal(err)
	}
	defer relay.Close()

	gitTicket, err := relayticket.Mint(priv, relayticket.Claims{
		PIN: "offcp1", Service: "git", MemberID: "m_holder",
	})
	if err != nil {
		t.Fatal(err)
	}
	clientTok, err := relayticket.Mint(priv, relayticket.Claims{
		PIN: "offcp1", Service: "git", MemberID: "m_client",
	})
	if err != nil {
		t.Fatal(err)
	}

	key := sessionnet.NewKey()
	ln, err := sessionnet.Serve(ctx, sessionnet.HolderConfig{
		Relay: relay.Addr(), PIN: "offcp1", Service: "git", Key: key,
		Ticket: func() (string, error) { return gitTicket, nil },
	})
	if err != nil {
		t.Fatalf("register with a pre-minted ticket: %v", err)
	}
	defer ln.Close()
	echoServer(t, ln)

	d := &sessionnet.Dialer{
		Relay: relay.Addr(), PIN: "offcp1", Key: key,
		Ticket: func(string) (string, error) { return clientTok, nil },
	}
	if err := echo(t, ctx, d, "git", "offline"); err != nil {
		t.Fatalf("connect with a pre-minted ticket must work with no control plane: %v", err)
	}
}

func TestAValidTicketDoesNotDisplaceALiveHolder(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	pub, priv, err := relayticket.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	relay := sessionnet.NewRelay()
	relay.TicketPublic = pub
	if err := relay.Start("127.0.0.1:0"); err != nil {
		t.Fatal(err)
	}
	defer relay.Close()

	mint := func(member string) func() (string, error) {
		return func() (string, error) {
			return relayticket.Mint(priv, relayticket.Claims{
				PIN: "tktdsp", Service: "git", MemberID: member,
			})
		}
	}
	key := sessionnet.NewKey()
	ln, err := sessionnet.Serve(ctx, sessionnet.HolderConfig{
		Relay: relay.Addr(), PIN: "tktdsp", Service: "git", Key: key,
		Ticket: mint("m_incumbent"),
	})
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	echoServer(t, ln)

	squat, err := sessionnet.Serve(ctx, sessionnet.HolderConfig{
		Relay: relay.Addr(), PIN: "tktdsp", Service: "git", Key: sessionnet.NewKey(),
		Ticket: mint("m_squatter"),
	})
	if err == nil {
		_ = squat.Close()
		t.Fatal("a valid ticket displaced a ping-alive holder")
	}
	d := &sessionnet.Dialer{
		Relay: relay.Addr(), PIN: "tktdsp", Key: key,
		Ticket: func(string) (string, error) {
			return relayticket.Mint(priv, relayticket.Claims{
				PIN: "tktdsp", Service: "git", MemberID: "m_client",
			})
		},
	}
	if err := echo(t, ctx, d, "git", "still"); err != nil {
		t.Fatalf("incumbent stopped serving: %v", err)
	}
}
