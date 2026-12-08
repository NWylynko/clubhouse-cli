package starter

import (
	"fmt"
	"os/exec"
	"sort"
	"strings"
)

const Empty = "empty"

type Language struct{ Key, Label string }

type Starter struct {
	ID    string
	Lang  string
	Label string
	Hint  string
	Needs []string
}

func Lookup(id string) (Starter, bool) {
	id = strings.ToLower(strings.TrimSpace(id))
	for _, s := range Registry {
		if s.ID == id {
			return s, true
		}
	}
	return Starter{}, false
}

func ForLanguage(lang string) []Starter {
	var out []Starter
	for _, s := range Registry {
		if s.Lang == lang {
			out = append(out, s)
		}
	}
	return out
}

func LanguageLabel(key string) string {
	for _, l := range Languages {
		if l.Key == key {
			return l.Label
		}
	}
	return key
}

func IDs() []string {
	out := make([]string, 0, len(Registry)+1)
	for _, s := range Registry {
		out = append(out, s.ID)
	}
	return append(out, Empty)
}

func Resolve(id string) (Starter, error) {
	id = strings.ToLower(strings.TrimSpace(id))
	if id == "" || id == Empty {
		return Starter{}, nil
	}
	if s, ok := Lookup(id); ok {
		return s, nil
	}
	return Starter{}, fmt.Errorf("no starter called %q — pick one of: %s (`club stacks` lists them)",
		id, strings.Join(IDs(), ", "))
}

func KnownID(id string) string {
	s, _ := Lookup(id)
	return s.ID
}

func Brief(s Starter, prompt string) string {
	prompt = strings.Join(strings.Fields(prompt), " ")
	if s.ID == "" {
		return prompt
	}
	b := fmt.Sprintf("Starter: %s (%s)", s.Label, LanguageLabel(s.Lang))
	if s.Hint != "" {
		b += ": " + s.Hint
	}
	b += "."
	b += " Scaffold it with the framework's current official tooling, non-interactively." +
		" The dev server must listen on 0.0.0.0, on the port in PORT, defaulting to 3000 when PORT is unset."
	if prompt != "" {
		b += " Then: " + prompt
	}
	return b
}

type Toolchain interface{ Has(bin string) bool }

type Set map[string]bool

func (s Set) Has(bin string) bool { return s[bin] }

type Everything struct{}

func (Everything) Has(string) bool { return true }

type Local struct{}

func (Local) Has(bin string) bool {
	_, err := exec.LookPath(bin)
	return err == nil
}

func (s Starter) Missing(tc Toolchain) []string {
	var out []string
	for _, bin := range s.Needs {
		if !tc.Has(bin) {
			out = append(out, bin)
		}
	}
	return out
}

func (s Starter) Unavailable(tc Toolchain) string {
	missing := s.Missing(tc)
	if len(missing) == 0 {
		return ""
	}
	return strings.Join(missing, ", ") + " not found"
}

func AllTools() []string {
	seen := map[string]bool{}
	var out []string
	for _, s := range Registry {
		for _, bin := range s.Needs {
			if !seen[bin] {
				seen[bin] = true
				out = append(out, bin)
			}
		}
	}
	sort.Strings(out)
	return out
}
