package nextversion

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/nwylynko/clubhouse-cli/git"
	"github.com/nwylynko/clubhouse-cli/internal/releasenotes"
	"github.com/nwylynko/clubhouse-cli/internal/wirechanges"
)

const ChangelogPath = "CHANGELOG.md"

type Release struct {
	LastTag string
	Next    string
	Bump    Bump
	Notes   []releasenotes.Note
	Entries []wirechanges.Entry
}

type ConsumeResult struct {
	Removed  []string
	Appended bool
	Version  string
}

const MaintenanceSentence = "Maintenance release: nothing you'll notice changed."

const InstallLine = "Install or update: `curl -fsSL https://clubhouse.sh | sh`, or run it with `npx clubhouse.sh`."

const CompareURL = "https://github.com/NWylynko/clubhouse-cli/compare/"

var classHeadings = map[string]string{
	wirechanges.ClassBreaking: "Breaking — an already-installed client stops working",
	wirechanges.ClassAdditive: "Additive — an already-installed client is unaffected",
	wirechanges.ClassPatch:    "Patch — nothing an already-installed client can observe changed",
}

var tagPattern = regexp.MustCompile(`^v([0-9]+)\.([0-9]+)\.([0-9]+)$`)

// Cross-repo contract: the services repo parses CHANGELOG bullets by this
// prefix (internal/wirefloor) and a guard there reads this exact line.
const FloorPrefix = "floor "

func floorMark(floor string) string { return FloorPrefix + floor + " —" }

func LastReleaseTag(ctx context.Context, root string) (string, error) {
	out, err := git.Output(ctx, root, "describe", "--tags", "--abbrev=0")
	if err != nil {
		return "", fmt.Errorf("no release tag is reachable from HEAD in %s: %w\n\n"+
			"The next version is derived by bumping the last one, so there has to be a last one.\n"+
			"Tag the first release by hand (`git tag -a v0.1.0 -m v0.1.0`); every release after it\n"+
			"is derived from the ledger.", root, err)
	}
	return strings.TrimSpace(out), nil
}

func PreviousTag(ctx context.Context, root, tag string) string {
	out, err := git.Output(ctx, root, "describe", "--tags", "--abbrev=0", tag+"^")
	if err != nil {
		return ""
	}
	return strings.TrimSpace(out)
}

type Bump struct {
	Minor  bool
	Reason string
}

func DecideBump(notes []releasenotes.Note, entries []wirechanges.Entry) Bump {
	var why []string
	if n := len(releasenotes.ByType(notes, releasenotes.TypeNew)); n > 0 {
		why = append(why, count(n, "New note", "New notes"))
	}
	for _, class := range []string{wirechanges.ClassBreaking, wirechanges.ClassAdditive} {
		if n := len(byClass(entries, class)); n > 0 {
			why = append(why, count(n, class+" wire entry", class+" wire entries"))
		}
	}
	if len(why) == 0 {
		return Bump{Reason: "patch"}
	}
	return Bump{Minor: true, Reason: "minor: " + strings.Join(why, ", ")}
}

func count(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %s", n, many)
}

func DeriveNextVersion(lastTag string, bump Bump) (string, error) {
	if lastTag == "" {
		return "", fmt.Errorf("no last tag to bump — the next version is derived from the one before it, written vX.Y.Z")
	}
	m := tagPattern.FindStringSubmatch(lastTag)
	if m == nil {
		return "", fmt.Errorf("the last tag %q is not a release number this tool can bump — releases are written vX.Y.Z (e.g. v0.2.0).\n\n"+
			"If a tag was cut by hand under another shape, retag it or pick the next number yourself:\n"+
			"the derivation is a suggestion, and the one after it reads whatever tag it finds.", lastTag)
	}
	major, _ := strconv.Atoi(m[1])
	minor, _ := strconv.Atoi(m[2])
	patch, _ := strconv.Atoi(m[3])

	if bump.Minor {
		return fmt.Sprintf("v%d.%d.0", major, minor+1), nil
	}
	return fmt.Sprintf("v%d.%d.%d", major, minor, patch+1), nil
}

func LoadRelease(ctx context.Context, root, lastTag string) (Release, error) {
	entries, err := wirechanges.LoadPending(root)
	if err != nil {
		return Release{}, err
	}
	notes, err := releasenotes.LoadPending(root)
	if err != nil {
		return Release{}, err
	}
	bump := DecideBump(notes, entries)
	next, err := DeriveNextVersion(lastTag, bump)
	if err != nil {
		return Release{}, err
	}
	return Release{LastTag: lastTag, Next: next, Bump: bump, Notes: notes, Entries: entries}, nil
}

func ChangelogBlock(version string, notes []releasenotes.Note, entries []wirechanges.Entry) string {
	var b strings.Builder
	fmt.Fprintf(&b, "## %s\n", version)
	if len(notes) == 0 {
		fmt.Fprintf(&b, "\n%s\n", MaintenanceSentence)
	}
	for _, typ := range releasenotes.Types {
		group := releasenotes.ByType(notes, typ)
		if len(group) == 0 {
			continue
		}
		fmt.Fprintf(&b, "\n### %s\n\n", releasenotes.Headings[typ])
		for _, n := range group {
			fmt.Fprintf(&b, "- %s\n", n.Text)
		}
	}
	for _, class := range wirechanges.Classes {
		group := byClass(entries, class)
		if len(group) == 0 {
			continue
		}
		fmt.Fprintf(&b, "\n### %s\n\n", classHeadings[class])
		for _, e := range group {
			if e.Floor != "" {
				fmt.Fprintf(&b, "- %s %s\n", floorMark(e.Floor), e.Sentence)
				continue
			}
			fmt.Fprintf(&b, "- %s\n", e.Sentence)
		}
	}
	return b.String()
}

func ConsumeLedger(root string, rel Release) (ConsumeResult, error) {
	result := ConsumeResult{Version: rel.Next}
	path := filepath.Join(root, ChangelogPath)
	existing, err := os.ReadFile(path)
	if err != nil {
		return result, fmt.Errorf("%s: %w\n\nThe consumed sentences have nowhere to land. Create it with a header and re-run.", ChangelogPath, err)
	}
	if top := newestRelease(string(existing)); top != "" && newer(top, rel.LastTag) {
		result.Version = top
		return result, nil
	}

	block := ChangelogBlock(rel.Next, rel.Notes, rel.Entries)
	if err := os.WriteFile(path, []byte(insertRelease(string(existing), block)), 0o644); err != nil {
		return result, err
	}
	result.Appended = true

	for _, e := range rel.Entries {
		if err := os.Remove(filepath.Join(root, wirechanges.Dir, e.Slug+".md")); err != nil {
			return result, fmt.Errorf("%s is in CHANGELOG.md but could not be deleted: %w\n\n"+
				"Delete it by hand before committing — an entry that survives its own release is folded in twice.", e.File, err)
		}
		result.Removed = append(result.Removed, e.File)
	}
	for _, n := range rel.Notes {
		if err := os.Remove(filepath.Join(root, releasenotes.Dir, n.Slug+".md")); err != nil {
			return result, fmt.Errorf("%s is in CHANGELOG.md but could not be deleted: %w\n\n"+
				"Delete it by hand before committing: a note that survives its own release is folded in twice.", n.File, err)
		}
		result.Removed = append(result.Removed, n.File)
	}
	return result, nil
}

func ReleaseBody(changelog, version, previous string) (string, error) {
	section, found := releaseSection(changelog, version)
	if !found {
		return "", fmt.Errorf("%s has no `## %s` section, so release %s has no notes.\n\n"+
			"Run `make next-version-consume` and commit before tagging: it writes that section. If you tagged\n"+
			"a different number than it derived, the section's heading has to be renamed to the tag.", ChangelogPath, version, version)
	}
	var b strings.Builder
	for _, line := range strings.Split(section, "\n") {
		if wireHeading(line) {
			break
		}
		if heading, ok := strings.CutPrefix(line, "### "); ok {
			line = "## " + heading
		}
		b.WriteString(line + "\n")
	}
	notes := strings.TrimSpace(b.String())
	if notes == "" {
		notes = MaintenanceSentence
	}
	body := notes + "\n\n" + InstallLine + "\n"
	if previous != "" {
		body += fmt.Sprintf("\nEvery change: [%s...%s](%s%s...%s)\n", previous, version, CompareURL, previous, version)
	}
	return body, nil
}

func newestRelease(changelog string) string {
	for _, line := range strings.Split(changelog, "\n") {
		if heading, ok := strings.CutPrefix(line, "## "); ok {
			return strings.TrimSpace(heading)
		}
	}
	return ""
}

func newer(a, b string) bool {
	pa, pb := tagPattern.FindStringSubmatch(a), tagPattern.FindStringSubmatch(b)
	if pa == nil || pb == nil {
		return false
	}
	for i := 1; i <= 3; i++ {
		x, _ := strconv.Atoi(pa[i])
		y, _ := strconv.Atoi(pb[i])
		if x != y {
			return x > y
		}
	}
	return false
}

func releaseSection(changelog, version string) (string, bool) {
	var b strings.Builder
	in := false
	for _, line := range strings.Split(changelog, "\n") {
		if heading, ok := strings.CutPrefix(line, "## "); ok {
			if in {
				break
			}
			in = strings.TrimSpace(heading) == version
			continue
		}
		if in {
			b.WriteString(line + "\n")
		}
	}
	return b.String(), in
}

func wireHeading(line string) bool {
	heading, ok := strings.CutPrefix(line, "### ")
	if !ok {
		return false
	}
	for _, h := range classHeadings {
		if heading == h {
			return true
		}
	}
	return false
}

func insertRelease(existing, block string) string {
	head, rest := existing, ""
	switch {
	case strings.HasPrefix(existing, "## "):
		head, rest = "", existing
	default:
		if at := strings.Index(existing, "\n## "); at >= 0 {
			head, rest = existing[:at], existing[at+1:]
		}
	}
	out := block
	if head = strings.TrimRight(head, "\n"); head != "" {
		out = head + "\n\n" + block
	}
	if rest = strings.TrimLeft(rest, "\n"); rest != "" {
		out += "\n" + rest
	}
	return out
}

func byClass(entries []wirechanges.Entry, class string) []wirechanges.Entry {
	var out []wirechanges.Entry
	for _, e := range entries {
		if e.Class == class {
			out = append(out, e)
		}
	}
	return out
}
