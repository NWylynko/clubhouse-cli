package scripts_test

import "testing"

func TestDejaVuTrialFailsOnPurpose(t *testing.T) {
	t.Fatal("this trial branch fails on purpose and is never merged")
}
