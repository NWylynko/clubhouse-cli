package controlplane_test

import (
	"strings"
	"testing"

	"github.com/nwylynko/clubhouse-cli/controlplane"
)

func TestEmptyBudgetIsRefused(t *testing.T) {
	if _, err := controlplane.ParseBudgetEnv(""); err == nil {
		t.Fatal("empty budget must be refused")
	} else if !strings.Contains(err.Error(), controlplane.BudgetEnv) {
		t.Fatalf("refusal %q does not name the variable", err)
	}
}

func TestResolveBudgetUnconfiguredKeepsTodaysDefaults(t *testing.T) {
	b, err := controlplane.ResolveBudget(0, false)
	if err != nil {
		t.Fatal(err)
	}
	if !b.Unset {
		t.Fatal("unconfigured must be Unset")
	}
	if b.BoxConcurrent != 8 || b.HeldConnections != 256 {
		t.Fatalf("defaults = box %d held %d, want 8 and 256", b.BoxConcurrent, b.HeldConnections)
	}
}

func TestBudgetCeilingDerivesBoxAndHeldCeilings(t *testing.T) {
	b, err := controlplane.ParseBudgetEnv("4")
	if err != nil {
		t.Fatal(err)
	}
	if b.Unset || b.Ceiling != 4 {
		t.Fatalf("ceiling = %+v", b)
	}
	if b.BoxConcurrent != 4 {
		t.Fatalf("box concurrent = %d, want 4 (equals the ceiling)", b.BoxConcurrent)
	}
	wantHeld := 4 * controlplane.HeldConnectionsPerBoxSlot
	if b.HeldConnections != wantHeld {
		t.Fatalf("held = %d, want %d (ceiling × %d)", b.HeldConnections, wantHeld, controlplane.HeldConnectionsPerBoxSlot)
	}
	line := b.LogLine()
	if !strings.Contains(line, "4") || !strings.Contains(line, controlplane.BudgetUnit) {
		t.Fatalf("log must name ceiling and unit: %s", line)
	}
}

func TestDoublingTheCeilingDoublesBothBounds(t *testing.T) {
	a, err := controlplane.ResolveBudget(8, true)
	if err != nil {
		t.Fatal(err)
	}
	b, err := controlplane.ResolveBudget(16, true)
	if err != nil {
		t.Fatal(err)
	}
	if b.BoxConcurrent != 2*a.BoxConcurrent || b.HeldConnections != 2*a.HeldConnections {
		t.Fatalf("8 → %+v; 16 → %+v — derived bounds must scale with the ceiling", a, b)
	}
}

func TestZeroBudgetMeansNoConcurrentBoxes(t *testing.T) {
	b, err := controlplane.ParseBudgetEnv("0")
	if err != nil {
		t.Fatal(err)
	}
	if b.Unset || b.BoxConcurrent != 0 || b.HeldConnections != 0 {
		t.Fatalf("explicit 0 must mean zero slots, got %+v", b)
	}
}

func TestNegativeBudgetIsRefused(t *testing.T) {
	if _, err := controlplane.ParseBudgetEnv("-1"); err == nil {
		t.Fatal("negative ceiling must be refused")
	}
}
