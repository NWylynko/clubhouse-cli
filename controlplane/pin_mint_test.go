package controlplane

import "testing"

func TestMintPINDrawsAgainRatherThanReturnAReservedWord(t *testing.T) {
	draws := []string{"status", "device", "guides", "abc123"}
	prev := drawPIN
	t.Cleanup(func() { drawPIN = prev })
	drawPIN = func() (string, error) {
		p := draws[0]
		draws = draws[1:]
		return p, nil
	}
	got, err := MintPIN()
	if err != nil {
		t.Fatal(err)
	}
	if got != "abc123" {
		t.Fatalf("MintPIN() = %q, want the first draw that is not reserved (abc123)", got)
	}
}

func TestEveryReservedPINIsPINShaped(t *testing.T) {
	for _, p := range reservedPINs {
		if err := ValidatePIN(p); err != nil {
			t.Errorf("reserved PIN %q could never be minted anyway: %v", p, err)
		}
	}
}
