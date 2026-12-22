package conductor

import (
	"context"
	"strings"

	sbGit "github.com/nwylynko/clubhouse-cli/git"
	"github.com/nwylynko/clubhouse-cli/projectfs"
)

func writeFileOS(root, rel, body string) error {
	return projectfs.WriteFile(root, rel, []byte(body))
}

func conflictMarkerFiles(ctx context.Context, dir string) []string {
	out, _ := sbGit.Output(ctx, dir, "grep", "-lI", "--no-color", "-e", "^<<<<<<< ", "-e", "^>>>>>>> ")
	seen := map[string]bool{}
	var files []string
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		if line != "" && !seen[line] {
			seen[line] = true
			files = append(files, line)
		}
	}
	return files
}
