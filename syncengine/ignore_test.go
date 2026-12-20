package syncengine_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	sbGit "github.com/nwylynko/clubhouse-cli/git"
	"github.com/nwylynko/clubhouse-cli/internal/gittest"
	"github.com/nwylynko/clubhouse-cli/syncengine"
)

func writeTree(t *testing.T, root string, files map[string]string) {
	t.Helper()
	for rel, body := range files {
		p := filepath.Join(root, filepath.FromSlash(rel))
		mustS(t, os.MkdirAll(filepath.Dir(p), 0o755))
		mustS(t, os.WriteFile(p, []byte(body), 0o644))
	}
}

func pushedFiles(t *testing.T, ctx context.Context, work, branch string) map[string]bool {
	t.Helper()
	mustS(t, sbGit.Run(ctx, work, "fetch", "-q", "origin", branch))
	out, err := sbGit.Output(ctx, work, "ls-tree", "-r", "--name-only", "FETCH_HEAD")
	mustS(t, err)
	got := map[string]bool{}
	for _, l := range strings.Split(out, "\n") {
		if l = strings.TrimSpace(l); l != "" {
			got[l] = true
		}
	}
	return got
}

func TestSyncLeavesGameEngineCachesOutOfTheCommit(t *testing.T) {
	gittest.RequireBin(t)
	ctx := context.Background()
	root := t.TempDir()
	t.Setenv("CLUB_HOME", filepath.Join(root, "home"))
	sbGit.ResetResolveForTest()

	bare := seedMain(t, ctx, root)
	work := filepath.Join(root, "work")
	id := sbGit.SessionIdentity("agent", "game01")
	mustS(t, syncengine.CloneClient(ctx, bare, work, "client/agent", id))

	writeTree(t, work, map[string]string{
		"ProjectSettings/ProjectVersion.txt":    "m_EditorVersion: 2022.3.10f1\n",
		"Assets/Scripts/Player.cs":              "class Player {}\n",
		"Library/ArtifactDB":                    "unity cache\n",
		"Library/Artifacts/00/0011aabb":         "unity cache\n",
		"Temp/UnityLockfile":                    "lock\n",
		"Logs/AssetImportWorker0.log":           "log\n",
		"UserSettings/EditorUserSettings.asset": "me\n",
		"godot/project.godot":                   "[application]\n",
		"godot/player.gd":                       "extends Node\n",
		"godot/.godot/imported/icon.png-1.ctex": "godot cache\n",
		"godot/.godot/uid_cache.bin":            "godot cache\n",
	})

	if _, err := syncengine.Sync(ctx, work, "client/agent", "origin", "", "unity and godot project", id); err != nil {
		t.Fatalf("sync: %v", err)
	}

	got := pushedFiles(t, ctx, work, "client/agent")
	for _, want := range []string{"Assets/Scripts/Player.cs", "ProjectSettings/ProjectVersion.txt", "godot/project.godot", "godot/player.gd"} {
		if !got[want] {
			t.Fatalf("sync left out project file %s; pushed: %v", want, got)
		}
	}
	for f := range got {
		for _, cache := range []string{"Library/", "Temp/", "Logs/", "UserSettings/", ".godot/"} {
			if strings.HasPrefix(f, cache) || strings.Contains(f, "/"+cache) {
				t.Fatalf("sync pushed the engine cache file %s", f)
			}
		}
	}
	if _, err := os.Stat(filepath.Join(work, ".gitignore")); !os.IsNotExist(err) {
		t.Fatalf("sync wrote a .gitignore into the work tree (stat err %v); club's ignores belong in .git/info/exclude", err)
	}
}

func TestSyncOfAWebProjectStagesWhatItAlwaysDid(t *testing.T) {
	gittest.RequireBin(t)
	ctx := context.Background()
	root := t.TempDir()
	t.Setenv("CLUB_HOME", filepath.Join(root, "home"))
	sbGit.ResetResolveForTest()

	bare := seedMain(t, ctx, root)
	work := filepath.Join(root, "work")
	id := sbGit.SessionIdentity("agent", "web01")
	mustS(t, syncengine.CloneClient(ctx, bare, work, "client/agent", id))

	writeTree(t, work, map[string]string{
		".gitignore":              "node_modules/\n.next/\n",
		"package.json":            "{}\n",
		"src/index.js":            "console.log(1)\n",
		"src/library/format.js":   "export {}\n",
		"Library/README.md":       "not a unity project\n",
		"logs/.keep":              "",
		"temp/fixture.json":       "{}\n",
		"node_modules/x/index.js": "dep\n",
		".next/cache/x":           "build\n",
	})

	if _, err := syncengine.Sync(ctx, work, "client/agent", "origin", "", "web project", id); err != nil {
		t.Fatalf("sync: %v", err)
	}
	got := pushedFiles(t, ctx, work, "client/agent")
	for _, want := range []string{"package.json", "src/index.js", "src/library/format.js", "Library/README.md", "logs/.keep", "temp/fixture.json"} {
		if !got[want] {
			t.Fatalf("a web project's %s was not synced; pushed: %v", want, got)
		}
	}
	for f := range got {
		if strings.HasPrefix(f, "node_modules/") || strings.HasPrefix(f, ".next/") {
			t.Fatalf("sync pushed dependency/build output %s", f)
		}
	}
	if body, _ := os.ReadFile(filepath.Join(work, ".gitignore")); string(body) != "node_modules/\n.next/\n" {
		t.Fatalf("sync changed the project's .gitignore to %q", body)
	}
}
