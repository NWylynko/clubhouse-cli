package controlplane_test

import (
	"testing"

	"github.com/nwylynko/clubhouse-cli/controlplane"
)

func TestValidatePINRefusesWrongShapes(t *testing.T) {
	cases := []struct {
		pin string
		ok  bool
	}{
		{"abcdef", true},
		{"abc123", true},
		{"000000", true},
		{"abcde", false},
		{"abcdefg", false},
		{"Abcdef", false},
		{"abcde!", false},
		{"abcdéf", false},
		{"", false},
	}
	for _, tc := range cases {
		err := controlplane.ValidatePIN(tc.pin)
		if tc.ok && err != nil {
			t.Errorf("ValidatePIN(%q) = %v, want nil", tc.pin, err)
		}
		if !tc.ok && err == nil {
			t.Errorf("ValidatePIN(%q) = nil, want error", tc.pin)
		}
	}
}
