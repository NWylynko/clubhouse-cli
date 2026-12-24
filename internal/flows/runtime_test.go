package flows_test

import (
	"testing"

	"github.com/nwylynko/clubhouse-cli/internal/fakecontrol"
)

func sessionRuntime(t *testing.T, files map[string]string) string {
	t.Helper()
	cp := fakecontrol.Start(t)
	host := newMachine(t, cp, "host")
	pin, _ := share(t, host, newRepo(t, files))
	s, ok := cp.Session(pin)
	if !ok {
		t.Fatalf("session %s is not on the control plane", pin)
	}
	if s.Stack == nil {
		return ""
	}
	return s.Stack.Runtime
}

func TestASharedPythonProjectAsksForPythonWhateverTheSharersLaptopHas(t *testing.T) {
	t.Parallel()
	got := sessionRuntime(t, map[string]string{
		"main.py":          "from fastapi import FastAPI\napp = FastAPI()\n",
		"requirements.txt": "fastapi\nuvicorn\n",
	})
	if got != "python" {
		t.Fatalf("the session for a FastAPI project asks for runtime %q, want python", got)
	}
}

func TestASharedProjectWithNoDevCommandAsksForNoRuntime(t *testing.T) {
	t.Parallel()
	got := sessionRuntime(t, map[string]string{
		"project.godot": "[application]\nconfig/name=\"game\"\n",
	})
	if got != "" {
		t.Fatalf("the session for a Godot project asks for runtime %q, want none", got)
	}
}
