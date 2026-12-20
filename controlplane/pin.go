package controlplane

import (
	"crypto/rand"
	"fmt"
	"math/big"
	"slices"
	"unicode"
)

const (
	pinLen      = 6
	pinAlphabet = "abcdefghijklmnopqrstuvwxyz0123456789"
)

func ValidatePIN(pin string) error {
	if len(pin) != pinLen {
		return fmt.Errorf("pin must be exactly %d characters", pinLen)
	}
	for _, r := range pin {
		if r > unicode.MaxASCII || (!unicode.IsLower(r) && !unicode.IsDigit(r)) {
			return fmt.Errorf("pin must be lowercase alphanumeric [a-z0-9]")
		}
	}
	return nil
}

// Every root `club` command and site page (the services repo's site/app) that
// is PIN-shaped, so `club <pin>` and clubhouse.sh/<pin> always reach a session.
var reservedPINs = []string{
	"access", "claude", "export", "logout", "report", "resume", "stacks", "status", "update", "whoami",
	"device", "guides", "doctor",
}

func IsReservedPIN(pin string) bool {
	return slices.Contains(reservedPINs, pin)
}

var drawPIN = randomPIN

func MintPIN() (string, error) {
	for {
		pin, err := drawPIN()
		if err != nil || !IsReservedPIN(pin) {
			return pin, err
		}
	}
}

func randomPIN() (string, error) {
	out := make([]byte, pinLen)
	for i := range out {
		v, err := rand.Int(rand.Reader, big.NewInt(int64(len(pinAlphabet))))
		if err != nil {
			return "", err
		}
		out[i] = pinAlphabet[v.Int64()]
	}
	return string(out), nil
}
