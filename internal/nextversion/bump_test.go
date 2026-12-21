package nextversion_test

import (
	"bytes"
	"strings"
	"testing"

	"github.com/nwylynko/clubhouse-cli/internal/nextversion"
	"github.com/nwylynko/clubhouse-cli/internal/releasenotes"
	"github.com/nwylynko/clubhouse-cli/internal/wirechanges"
)

func TestTheBumpIsTheLargerOfTheNotesAndTheWire(t *testing.T) {
	newNote := releasenotes.Note{Slug: "n", Type: releasenotes.TypeNew, Text: "Something new."}
	improved := releasenotes.Note{Slug: "i", Type: releasenotes.TypeImproved, Text: "Something better."}
	fixed := releasenotes.Note{Slug: "f", Type: releasenotes.TypeFixed, Text: "Something fixed."}
	breaking := wirechanges.Entry{Slug: "b", Class: wirechanges.ClassBreaking, Floor: "v1.4.0", Sentence: "An old client is refused."}
	additive := wirechanges.Entry{Slug: "a", Class: wirechanges.ClassAdditive, Sentence: "An old client keeps working."}
	patch := wirechanges.Entry{Slug: "p", Class: wirechanges.ClassPatch, Sentence: "An old client sees no difference."}

	for _, tc := range []struct {
		name    string
		notes   []releasenotes.Note
		entries []wirechanges.Entry
		want    string
		reason  string
	}{
		{"nothing pending is a patch", nil, nil, "v1.17.15", "patch"},
		{"only fixed and improved notes are a patch", []releasenotes.Note{fixed, improved, fixed}, []wirechanges.Entry{patch}, "v1.17.15", "patch"},
		{"a New note is a minor", []releasenotes.Note{fixed, newNote}, nil, "v1.18.0", "minor: 1 New note"},
		{"two New notes are one minor", []releasenotes.Note{newNote, newNote}, nil, "v1.18.0", "minor: 2 New notes"},
		{"additive wire with fixed notes is a minor", []releasenotes.Note{fixed}, []wirechanges.Entry{additive}, "v1.18.0", "minor: 1 additive wire entry"},
		{"a New note with breaking wire is a minor", []releasenotes.Note{newNote}, []wirechanges.Entry{breaking}, "v1.18.0", "minor: 1 New note, 1 breaking wire entry"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			bump := nextversion.DecideBump(tc.notes, tc.entries)
			if bump.Reason != tc.reason {
				t.Errorf("reason %q, want %q", bump.Reason, tc.reason)
			}
			got, err := nextversion.DeriveNextVersion("v1.17.14", bump)
			if err != nil {
				t.Fatalf("derive: %v", err)
			}
			if got != tc.want {
				t.Fatalf("derived %q from v1.17.14, want %q", got, tc.want)
			}
		})
	}
}

func TestANewNoteWithABreakingEntryKeepsTheFloorBullet(t *testing.T) {
	tree := writeTree(t, map[string]string{
		"CHANGELOG.md":            header,
		".changes/thing.md":       "type: new\n\nA new thing.\n",
		".wire-changes/refuse.md": "class: breaking\nfloor: v1.4.0\n\nAn old client is refused.\n",
	})
	rel := loadTree(t, tree, "v1.17.14")
	if rel.Next != "v1.18.0" {
		t.Fatalf("derived %q, want v1.18.0", rel.Next)
	}
	block := nextversion.ChangelogBlock(rel.Next, rel.Notes, rel.Entries)
	if want := "\n- " + nextversion.FloorPrefix + "v1.4.0 — An old client is refused.\n"; !strings.Contains(block, want) {
		t.Fatalf("the breaking bullet lost its floor; want %q in:\n%s", want, block)
	}
}

func TestThePrintedPageSaysWhyItPickedTheBump(t *testing.T) {
	tree := writeTree(t, map[string]string{
		"CHANGELOG.md":      header,
		".changes/thing.md": "type: new\n\nA new thing.\n",
	})
	var out bytes.Buffer
	if err := nextversion.RenderNextVersion(&out, loadTree(t, tree, "v1.17.14")); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"  next version   v1.18.0\n",
		"  bump           minor: 1 New note\n",
		"\n## v1.18.0\n",
	} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("the page has no %q:\n%s", want, out.String())
		}
	}
}
