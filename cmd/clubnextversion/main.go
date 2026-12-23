package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"path/filepath"

	"github.com/nwylynko/clubhouse-cli/internal/nextversion"
)

func main() {
	consume := flag.Bool("consume", false, "delete the pending notes and entries and write their release into CHANGELOG.md")
	notes := flag.String("notes", "", "print the GitHub release body for this tag, from its CHANGELOG.md section")
	flag.Parse()

	root := "."
	if args := flag.Args(); len(args) > 0 {
		root = args[0]
	}

	ctx := context.Background()
	if *notes != "" {
		changelog, err := os.ReadFile(filepath.Join(root, nextversion.ChangelogPath))
		if err != nil {
			fail(err)
		}
		body, err := nextversion.ReleaseBody(string(changelog), *notes, nextversion.PreviousTag(ctx, root, *notes))
		if err != nil {
			fail(err)
		}
		fmt.Print(body)
		return
	}

	lastTag, err := nextversion.LastReleaseTag(ctx, root)
	if err != nil {
		fail(err)
	}
	rel, err := nextversion.LoadRelease(ctx, root, lastTag)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}

	if !*consume {
		if err := nextversion.RenderNextVersion(os.Stdout, rel); err != nil {
			fail(err)
		}
		return
	}

	result, err := nextversion.ConsumeLedger(root, rel)
	if err != nil {
		fail(err)
	}
	if !result.Appended {
		fmt.Printf("%s already has a %s section and %s is not tagged yet: nothing consumed, nothing written.\n", nextversion.ChangelogPath, result.Version, result.Version)
		fmt.Printf("commit and tag %s, or delete that section to consume again.\n", result.Version)
		return
	}
	for _, file := range result.Removed {
		fmt.Printf("consumed %s\n", file)
	}
	fmt.Printf("wrote the %s section of %s from %d file(s)\n", result.Version, nextversion.ChangelogPath, len(result.Removed))
	fmt.Printf("now commit the tree and open the release PR. %s is tagged later, on its merge commit: `make next-version` printed the steps.\n", result.Version)
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, "next version:", err)
	os.Exit(1)
}
