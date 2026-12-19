package joindaemon_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nwylynko/clubhouse-cli/controlplane"
	"github.com/nwylynko/clubhouse-cli/internal/fakecontrol"
	"github.com/nwylynko/clubhouse-cli/internal/gittest"
	"github.com/nwylynko/clubhouse-cli/joindaemon"
	"github.com/nwylynko/clubhouse-cli/placement"
)

func TestASessionCreatedOnAPythonLaptopPlacesDevOnItsCreatorFromTheFirstPass(t *testing.T) {
	gittest.RequireBin(t)
	t.Setenv("CLUB_HOME", t.TempDir())
	t.Setenv("HOME", t.TempDir())
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "python3"), []byte("#!/bin/sh\necho 'Python 3.12.4'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)
	seed := t.TempDir()
	if err := os.WriteFile(filepath.Join(seed, "main.py"), []byte("from fastapi import FastAPI\napp = FastAPI()\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	cp := fakecontrol.Start(t)
	created, err := joindaemon.Create(context.Background(), joindaemon.CreateOptions{
		Name: "sharer", SeedDir: seed, Control: controlplane.NewClient(cp.URL),
	})
	if err != nil {
		t.Fatal(err)
	}
	s, ok := cp.Session(created.PIN)
	if !ok {
		t.Fatalf("session %s is not on the control plane", created.PIN)
	}
	if s.Stack == nil || s.Stack.Runtime != "python" {
		t.Fatalf("session stack = %+v, want python", s.Stack)
	}
	var creator controlplane.Member
	for _, m := range s.Members {
		if m.ID == created.MemberID {
			creator = m
		}
	}
	if !creator.Capability.Has("python") {
		t.Fatalf("the creator's capability on the server right after create = %+v, want one that has python", creator.Capability)
	}
	got := placement.Rank(s, controlplane.ServiceDev)
	if best, ok := got.Best(); !ok || best.ID != created.MemberID {
		t.Fatalf("first placement pass did not place dev on the creator: %s", got.Reason)
	}
	if strings.Contains(got.Reason, "no python") {
		t.Fatalf("first placement pass says the creator has no python: %s", got.Reason)
	}
}
