package main

import (
	"bufio"
	"fmt"
	"os"
	"strings"

	"github.com/nwylynko/clubhouse-cli/internal/releasenotes"
)

func main() {
	var changed []string
	scanner := bufio.NewScanner(os.Stdin)
	for scanner.Scan() {
		if line := strings.TrimSpace(scanner.Text()); line != "" {
			changed = append(changed, line)
		}
	}
	if err := scanner.Err(); err != nil {
		fmt.Fprintln(os.Stderr, "release note check:", err)
		os.Exit(1)
	}
	if err := releasenotes.CheckPR(changed, os.Getenv("PR_BODY")); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	fmt.Println("release note check: ok")
}
