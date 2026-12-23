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
	p("  bump           %s", rel.Bump.Reason)
	first, second := whyLines(rel.Bump)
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
	p("A tag publishes at once and can't be undone, so it goes last, on the release PR's")
	p("merge commit. Push only the tag, never main.")
	p("")
	p("1. Open the release PR from a branch off the latest main:")
	p("")
	p("```sh")
	p("make next-version-consume")
	p("git add -A && git commit -m %q", "release "+rel.Next)
	p("```")
	p("")
	p("2. Run the private services repo's full suite against the PR's head. It must be green.")
	p("3. The manager bot squash-merges the PR.")
	p("4. Check that the merge commit's tree is the tested one (this prints nothing):")
	p("")
	p("```sh")
	p("git fetch origin")
	p("git diff --exit-code <tested-commit> <merge-commit>")
	p("```")
	p("")
	p("5. Wait for the manager bot's go-ahead.")
	p("6. Tag the merge commit and push the tag:")
	p("")
	p("```sh")
	p("git tag -a %s -m %q <merge-commit>", rel.Next, rel.Next)
	p("git push origin %s", rel.Next)
	p("```")
	p("")
	p("The number is derived, not decided: a `type: new` note or an additive or breaking")
	p("wire entry moves the minor, anything else the patch, and the major stays at 1. It")
	p("is still a suggestion — tag something else if a release needs a number for a")
	p("reason the ledgers cannot see, and the next derivation reads whatever tag it finds.")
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

func whyLines(bump Bump) (string, string) {
	if bump.Minor {
		return "something new for users, or a wire change an old client can see,",
			"moves the minor. The major stays at 1."
	}
	return "only Improved/Fixed notes and patch-class wire entries, if any,",
		"so the patch moves."
}
