package nextversion

import (
	"fmt"
	"io"
	"strings"

	"github.com/nwylynko/clubhouse-cli/internal/releasenotes"
	"github.com/nwylynko/clubhouse-cli/internal/wirechanges"
)

func RenderNextVersion(w io.Writer, rel Release) error {
	p := func(format string, a ...any) { fmt.Fprintf(w, format+"\n", a...) }

	p("# club — next version")
	p("")
	p("DERIVED by `make next-version` from .changes/, .wire-changes/ and the last tag.")
	p("Nothing here ran: this tool never tags and never pushes, the same way")
	p("`make deploy-checklist` never runs wrangler. Cutting the release is yours.")
	p("")
	p("  last tag       %s", rel.LastTag)
	p("  release notes  %s", notesSummary(rel.Notes))
	p("  pending        %s", pendingSummary(rel.Entries))
	p("  next version   %s", rel.Next)
	first, second := whyLines(rel.Entries)
	p("  why            %s", first)
	p("                 %s", second)
	p("")

	p("## The changelog")
	p("")
	p("The release notes from .changes/, then the wire entries' own sentences, verbatim.")
	p("`make next-version-consume` writes exactly these bytes into CHANGELOG.md and")
	p("deletes the files they came from. The GitHub release shows the notes, without")
	p("the wire sentences, plus the install line.")
	if len(rel.Notes) == 0 {
		p("")
		p("No release note is pending, so the release says nothing you'll notice changed.")
		p("If that's wrong, add the missing .changes/ notes before consuming.")
	}
	p("")
	p("```markdown")
	fmt.Fprint(w, ChangelogBlock(rel.Next, rel.Notes, rel.Entries))
	p("```")
	p("")
	p("## The sequence")
	p("")
	p("Consume, then commit, then tag — in that order, so the tag points at a tree")
	p("whose CHANGELOG.md already says what shipped and whose ledgers are empty.")
	p("")
	p("```sh")
	p("make next-version-consume")
	p("git add -A && git commit -m %q", "release "+rel.Next)
	p("git tag -a %s -m %q", rel.Next, rel.Next)
	p("git push origin main --follow-tags")
	p("```")
	p("")
	p("The number is derived, not decided: it is max(class) over the pending entries,")
	p("and an empty ledger is a patch because a release changes more than the wire. It")
	p("is still a suggestion — tag something else if a release needs a number for a")
	p("reason the wire cannot see, and the next derivation reads whatever tag it finds.")
	p("If you do, rename the `## %s` heading in CHANGELOG.md to that tag before you", rel.Next)
	p("commit: the GitHub release text is read from the section named after the tag.")
	return nil
}

func notesSummary(notes []releasenotes.Note) string {
	if len(notes) == 0 {
		return "none"
	}
	var parts []string
	for _, typ := range releasenotes.Types {
		if n := len(releasenotes.ByType(notes, typ)); n > 0 {
			parts = append(parts, fmt.Sprintf("%d %s", n, typ))
		}
	}
	return fmt.Sprintf("%d — %s", len(notes), strings.Join(parts, ", "))
}

func pendingSummary(entries []wirechanges.Entry) string {
	if len(entries) == 0 {
		return "nothing"
	}
	var parts []string
	for _, class := range wirechanges.Classes {
		if n := len(byClass(entries, class)); n > 0 {
			parts = append(parts, fmt.Sprintf("%d %s", n, class))
		}
	}
	noun := "entries"
	if len(entries) == 1 {
		noun = "entry"
	}
	return fmt.Sprintf("%d %s — %s", len(entries), noun, strings.Join(parts, ", "))
}

func whyLines(entries []wirechanges.Entry) (string, string) {
	if len(entries) == 0 {
		return "the ledger is empty — the wire did not move, and a release",
			"changes more than the wire, so the patch moves."
	}
	switch LargestClass(entries) {
	case wirechanges.ClassBreaking:
		return "a `breaking` entry is pending — an already-installed client",
			"stops working, so the major moves."
	case wirechanges.ClassAdditive:
		return "the largest pending class is `additive` — no already-installed",
			"client breaks, so the minor moves."
	default:
		return "every pending entry is `patch` — nothing an already-installed",
			"client can observe changed, so the patch moves."
	}
}
