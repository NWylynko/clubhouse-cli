package conductor

import (
	"context"
	"os"
	"path/filepath"
	"strings"

	sbGit "github.com/nwylynko/clubhouse-cli/git"
)

func writeFileOS(root, rel, body string) error {
	path := filepath.Join(root, rel)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, []byte(body), 0o644)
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
