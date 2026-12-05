package firstrun

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/nwylynko/clubhouse-cli/starter"
)

// PublishedBoxImage mirrors the toolchain box/Dockerfile.ci installs.
var PublishedBoxImage = starter.Set{"node": true, "npm": true}

func ToolchainFor(p Plan) starter.Toolchain {
	switch {
	case p.BoxTarget != "":
		return PublishedBoxImage
	case p.Box:
		return starter.Everything{}
	case p.Toolchain != nil:
		return p.Toolchain
	}
	return starter.Local{}
}

func languageUnavailable(lang string, tc starter.Toolchain) string {
	var reason string
	for _, s := range starter.ForLanguage(lang) {
		r := s.Unavailable(tc)
		if r == "" {
			return ""
		}
		if reason == "" {
			reason = r
		}
	}
	return reason
}

func (q *prompter) pickStarter(p *Plan, tc starter.Toolchain) {
	fmt.Fprintf(q.out, "\n  what are we building?\n")
	for i, l := range starter.Languages {
		row := fmt.Sprintf("   [%d] %s", i+1, l.Label)
		if r := languageUnavailable(l.Key, tc); r != "" {
			row = fmt.Sprintf("%-42s ✗ %s", row, r)
		}
		fmt.Fprintln(q.out, row)
	}
	fmt.Fprintf(q.out, "   [d] describe it yourself\n   [e] empty project\n")

	hint := p.Starter
	if hint == "" {
		hint = p.Brief
	}
	for {
		ans := q.line(fmt.Sprintf("  >%s ", defaultHint(hint)), "")
		switch strings.ToLower(ans) {
		case "":
			return
		case "e", starter.Empty:
			p.Starter, p.Brief = "", ""
			return
		case "d":
			p.Starter = ""
			p.Brief = q.line("  describe it > ", p.Brief)
			return
		}
		if s, ok := starter.Lookup(ans); ok {
			if r := s.Unavailable(tc); r != "" {
				fmt.Fprintf(q.out, "  %s needs %s — pick another\n", s.Label, r)
				continue
			}
			p.Starter = s.ID
			q.askPrompt(p)
			return
		}
		lang, ok := languageByAnswer(ans)
		if !ok {
			p.Starter, p.Brief = "", ans
			return
		}
		if r := languageUnavailable(lang.Key, tc); r != "" {
			fmt.Fprintf(q.out, "  %s: %s on %s — pick another\n", lang.Label, r, where(tc))
			continue
		}
		if s, ok := q.pickFramework(lang, tc); ok {
			p.Starter = s.ID
			q.askPrompt(p)
			return
		}
	}
}

func where(tc starter.Toolchain) string {
	if _, ok := tc.(starter.Local); ok {
		return "this machine"
	}
	return "the box"
}

func languageByAnswer(ans string) (starter.Language, bool) {
	if n, err := strconv.Atoi(ans); err == nil && n >= 1 && n <= len(starter.Languages) {
		return starter.Languages[n-1], true
	}
	for _, l := range starter.Languages {
		if strings.EqualFold(ans, l.Key) || strings.EqualFold(ans, l.Label) {
			return l, true
		}
	}
	return starter.Language{}, false
}

func (q *prompter) pickFramework(lang starter.Language, tc starter.Toolchain) (starter.Starter, bool) {
	options := starter.ForLanguage(lang.Key)
	if len(options) == 1 && options[0].Unavailable(tc) == "" {
		return options[0], true
	}
	fmt.Fprintf(q.out, "  %s:\n", lang.Label)
	for i, s := range options {
		row := fmt.Sprintf("   [%d] %s", i+1, s.Label)
		if r := s.Unavailable(tc); r != "" {
			row = fmt.Sprintf("%-42s ✗ %s", row, r)
		}
		fmt.Fprintln(q.out, row)
	}
	for {
		ans := q.line("  > (blank = back) ", "")
		if ans == "" {
			return starter.Starter{}, false
		}
		var chosen *starter.Starter
		if n, err := strconv.Atoi(ans); err == nil && n >= 1 && n <= len(options) {
			chosen = &options[n-1]
		} else {
			for i := range options {
				if strings.EqualFold(ans, options[i].ID) || strings.EqualFold(ans, options[i].Label) {
					chosen = &options[i]
				}
			}
		}
		if chosen == nil {
			fmt.Fprintf(q.out, "  %q is not one of the %s starters\n", ans, lang.Label)
			continue
		}
		if r := chosen.Unavailable(tc); r != "" {
			fmt.Fprintf(q.out, "  %s needs %s — pick another\n", chosen.Label, r)
			continue
		}
		return *chosen, true
	}
}

func (q *prompter) askPrompt(p *Plan) {
	fmt.Fprintf(q.out, "  anything to build on top?  (blank = just the starter)\n")
	p.Brief = q.line("  > ", "")
}
