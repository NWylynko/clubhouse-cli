//go:build unix

package devserver

import "testing"

func TestTheMacProcessListIsReadIntoATree(t *testing.T) {
	table := parsePS("    1     0 Ss   Tue Dec 22 10:00:00 2026\n  500     1 S    Tue Dec 22 10:00:01 2026\n  501   500 S+   Tue Dec 22 10:00:02 2026\n  502   501 Z    Tue Dec 22 10:00:03 2026\n  600     1 S    Tue Dec 22 10:00:04 2026\n")
	got := descendantsIn(table, 500)
	if len(got) != 1 || got[0] != (proc{501, "Tue Dec 22 10:00:02 2026"}) {
		t.Fatalf("descendants of 500 = %+v", got)
	}
}
