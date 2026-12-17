package relayticket_test

import (
	"crypto/ed25519"
	"encoding/base64"
	"encoding/binary"
	"testing"
	"time"

	"github.com/nwylynko/clubhouse-cli/relayticket"
)

func TestMintAndVerifyRoundTrip(t *testing.T) {
	pub, priv, err := relayticket.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	tok, err := relayticket.Mint(priv, relayticket.Claims{
		PIN: "abc123", Service: "git", MemberID: "m_1",
	})
	if err != nil {
		t.Fatal(err)
	}
	got, err := relayticket.Verify(pub, tok, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if got.PIN != "abc123" || got.Service != "git" || got.MemberID != "m_1" {
		t.Fatalf("claims = %+v", got)
	}
}

func TestVerifyRejectsWrongKeyAndExpiry(t *testing.T) {
	pub, priv, err := relayticket.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	tok, err := relayticket.Mint(priv, relayticket.Claims{
		PIN: "abc123", Service: "git", MemberID: "m_1",
		Expiry: time.Now().Add(-time.Minute),
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := relayticket.Verify(pub, tok, time.Now()); err == nil {
		t.Fatal("expired ticket verified")
	}
	other, _, _ := relayticket.GenerateKey()
	fresh, _ := relayticket.Mint(priv, relayticket.Claims{
		PIN: "abc123", Service: "git", MemberID: "m_1",
	})
	if _, err := relayticket.Verify(other, fresh, time.Now()); err == nil {
		t.Fatal("foreign public key accepted a ticket")
	}
	if !relayticket.PublicOnly(pub) {
		t.Fatal("public key must not be minting material")
	}
	_ = ed25519.PrivateKey(nil)
}

func TestTicketTTLIsLong(t *testing.T) {
	if relayticket.TicketTTL < time.Hour {
		t.Fatalf("TicketTTL = %v; shortening it breaks merging across a control-plane outage", relayticket.TicketTTL)
	}
}

func TestTicketCarriesTheSessionUID(t *testing.T) {
	pub, priv, err := relayticket.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	tok, err := relayticket.Mint(priv, relayticket.Claims{
		PIN: "abc123", Service: "git", MemberID: "m_1", SessionUID: "9f2c7ab1",
	})
	if err != nil {
		t.Fatal(err)
	}
	got, err := relayticket.Verify(pub, tok, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if got.SessionUID != "9f2c7ab1" {
		t.Fatalf("session uid = %q, want 9f2c7ab1 (claims %+v)", got.SessionUID, got)
	}
	if got.PIN != "abc123" || got.Service != "git" || got.MemberID != "m_1" {
		t.Fatalf("uid displaced the other claims: %+v", got)
	}
}

func TestATicketMintedBeforeTheUIDExistedStillVerifies(t *testing.T) {
	pub, priv, err := relayticket.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	tok := mintPreUIDTicket(t, priv, "abc123", "git", "m_1", time.Now().Add(time.Hour))
	got, err := relayticket.Verify(pub, tok, time.Now())
	if err != nil {
		t.Fatalf("old ticket refused: %v", err)
	}
	if got.SessionUID != "" {
		t.Fatalf("session uid = %q, want empty", got.SessionUID)
	}
	if got.PIN != "abc123" || got.Service != "git" || got.MemberID != "m_1" {
		t.Fatalf("claims = %+v", got)
	}
}

func mintPreUIDTicket(t *testing.T, priv ed25519.PrivateKey, pin, svc, member string, exp time.Time) string {
	t.Helper()
	payload := []byte(pin + "\x00" + svc + "\x00" + member + "\x00")
	e := make([]byte, 8)
	binary.BigEndian.PutUint64(e, uint64(exp.Unix()))
	payload = append(payload, e...)
	sig := ed25519.Sign(priv, payload)
	return "v1." + base64.RawURLEncoding.EncodeToString(payload) + "." +
		base64.RawURLEncoding.EncodeToString(sig)
}
