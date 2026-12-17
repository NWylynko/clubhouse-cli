package releasenotes

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

const Dir = ".changes"

const FormatDoc = ".changes/README.md"

const NoneLine = "Release note: none"

const (
	TypeNew      = "new"
	TypeImproved = "improved"
	TypeFixed    = "fixed"
)

var Types = []string{TypeNew, TypeImproved, TypeFixed}

var Headings = map[string]string{
	TypeNew:      "New",
	TypeImproved: "Improved",
	TypeFixed:    "Fixed",
}

type Note struct {
	File string
	Slug string
	Type string
	Text string
}

var slugPattern = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)

func LoadPending(root string) ([]Note, error) {
	dir := filepath.Join(root, Dir)
	items, err := os.ReadDir(dir)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("reading %s: %w", Dir, err)
	}
	var notes []Note
	for _, item := range items {
		name := item.Name()
		if item.IsDir() || name == "README.md" {
			continue
		}
		data, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			return nil, err
		}
		note, err := ParseNote(name, string(data))
		if err != nil {
			return nil, err
		}
		notes = append(notes, note)
	}
	sort.Slice(notes, func(i, j int) bool { return notes[i].Slug < notes[j].Slug })
	return notes, nil
}

func ParseNote(name, body string) (Note, error) {
	path := Dir + "/" + name
	slug := strings.TrimSuffix(name, ".md")
	if !strings.HasSuffix(name, ".md") {
		return Note{}, fmt.Errorf("%s: a release note must be a .md file. Rename it %s.md. See %s", path, slug, FormatDoc)
	}
	if !slugPattern.MatchString(slug) {
		return Note{}, fmt.Errorf("%s: %q is not a slug. Use lowercase-words-with-dashes, e.g. club-resume. See %s", path, slug, FormatDoc)
	}

	note := Note{File: path, Slug: slug}
	lines := strings.Split(strings.ReplaceAll(body, "\r\n", "\n"), "\n")
	i := 0
	for ; i < len(lines); i++ {
		line := strings.TrimSpace(lines[i])
		if line == "" {
			break
		}
		key, value, ok := strings.Cut(line, ":")
		if !ok || strings.TrimSpace(strings.ToLower(key)) != "type" {
			return Note{}, fmt.Errorf("%s: %q is not a `type:` line. A note starts with `type: new | improved | fixed`, then a blank line, then the note. See %s", path, line, FormatDoc)
		}
		value, _, _ = strings.Cut(value, "#")
		note.Type = strings.TrimSpace(strings.ToLower(value))
	}

	var prose []string
	for ; i < len(lines); i++ {
		if line := strings.TrimSpace(lines[i]); line != "" {
			prose = append(prose, line)
		}
	}
	note.Text = strings.Join(prose, " ")

	if err := note.Validate(); err != nil {
		return Note{}, err
	}
	return note, nil
}

func (n Note) Validate() error {
	switch n.Type {
	case TypeNew, TypeImproved, TypeFixed:
	case "":
		return fmt.Errorf("%s: no `type:` line. Start the file with `type: %s`. See %s", n.File, strings.Join(Types, " | "), FormatDoc)
	default:
		return fmt.Errorf("%s: type %q is not one of %s. See %s", n.File, n.Type, strings.Join(Types, " | "), FormatDoc)
	}
	if n.Text == "" {
		return fmt.Errorf("%s: no note. After the `type:` line and a blank line, write one or two plain sentences for the people using club. See %s", n.File, FormatDoc)
	}
	// The services repo's internal/wirefloor reads any CHANGELOG bullet starting
	// "floor " as a breaking wire entry.
	if strings.HasPrefix(n.Text, "floor ") {
		return fmt.Errorf("%s: a note can't start with \"floor \": CHANGELOG.md bullets that do are read as wire floors. Reword the start. See %s", n.File, FormatDoc)
	}
	return nil
}

func ByType(notes []Note, typ string) []Note {
	var out []Note
	for _, n := range notes {
		if n.Type == typ {
			out = append(out, n)
		}
	}
	return out
}

func ShippedPath(path string) bool {
	switch {
	case strings.Contains(path, "/testdata/") || strings.HasPrefix(path, "testdata/"):
		return false
	case path == "scripts/install.sh", path == "scripts/update.sh":
		return true
	case strings.HasPrefix(path, "npm/bin/"), strings.HasPrefix(path, "npm/lib/"):
		return true
	case strings.HasPrefix(path, "plugin/"):
		return !strings.HasPrefix(path, "plugin/test/")
	case strings.HasSuffix(path, ".go"):
		if strings.HasSuffix(path, "_test.go") || strings.HasPrefix(path, "internal/") {
			return false
		}
		if strings.HasPrefix(path, "cmd/") {
			return strings.HasPrefix(path, "cmd/club/")
		}
		return true
	}
	return false
}

func CheckPR(changed []string, prBody string) error {
	var shipped []string
	for _, path := range changed {
		if strings.HasPrefix(path, Dir+"/") && path != FormatDoc {
			return nil
		}
		if ShippedPath(path) {
			shipped = append(shipped, path)
		}
	}
	if len(shipped) == 0 || HasNoneLine(prBody) {
		return nil
	}
	return fmt.Errorf("this PR changes what people using club get, but adds no release note.\n\n"+
		"Changed:\n  %s\n\n"+
		"Add a file to %s/ saying in one or two plain sentences what changed for them (see %s).\n"+
		"If nobody would notice, put this line in the PR description instead:\n\n  %s",
		strings.Join(shipped, "\n  "), Dir, FormatDoc, NoneLine)
}

func HasNoneLine(body string) bool {
	for _, line := range strings.Split(strings.ReplaceAll(body, "\r\n", "\n"), "\n") {
		if strings.EqualFold(strings.TrimSpace(line), NoneLine) {
			return true
		}
	}
	return false
}
