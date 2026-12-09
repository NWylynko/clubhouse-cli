package controlplane

import (
	"fmt"
	"strings"
)

const EventMergeRefused = "merge.refused"

type MergeRefusedReason string

const (
	RefusedNoAgent       MergeRefusedReason = "no-agent"
	RefusedAgentFailed   MergeRefusedReason = "agent-failed"
	RefusedMarkersOnMain MergeRefusedReason = "markers-on-main"
	RefusedDemoMode      MergeRefusedReason = "demo-mode"
)

var MergeRefusedReasons = []MergeRefusedReason{RefusedNoAgent, RefusedAgentFailed, RefusedMarkersOnMain, RefusedDemoMode}

func (r MergeRefusedReason) Valid() bool {
	for _, known := range MergeRefusedReasons {
		if r == known {
			return true
		}
	}
	return false
}

const (
	MergeRefusedFilesMax = 20
	MergeRefusedFileMax  = 255
)

type MergeRefusal struct {
	Branch string
	SHA    string
	Reason MergeRefusedReason
	Files  []string
}

func (r MergeRefusal) Payload() map[string]any {
	files := make([]any, 0, len(r.Files))
	for i, f := range r.Files {
		if i == MergeRefusedFilesMax {
			break
		}
		if len(f) > MergeRefusedFileMax {
			f = f[:MergeRefusedFileMax]
		}
		files = append(files, f)
	}
	branch := r.Branch
	if len(branch) > MaxBranchNameLen {
		branch = branch[:MaxBranchNameLen]
	}
	sha := r.SHA
	if len(sha) > EventSHAMax {
		sha = sha[:EventSHAMax]
	}
	return map[string]any{"branch": branch, "sha": sha, "reason": string(r.Reason), "files": files}
}

func MergeRefusalOf(e Event) (MergeRefusal, bool) {
	if e.Kind != EventMergeRefused {
		return MergeRefusal{}, false
	}
	r := MergeRefusal{}
	r.Branch, _ = e.Payload["branch"].(string)
	r.SHA, _ = e.Payload["sha"].(string)
	reason, _ := e.Payload["reason"].(string)
	r.Reason = MergeRefusedReason(reason)
	switch fs := e.Payload["files"].(type) {
	case []any:
		for _, f := range fs {
			if s, ok := f.(string); ok {
				r.Files = append(r.Files, s)
			}
		}
	case []string:
		r.Files = fs
	}
	return r, r.Branch != ""
}

func ValidateMergeRefusedPayload(p map[string]any) error {
	allowed := map[string]bool{"branch": true, "sha": true, "reason": true, "files": true}
	for k := range p {
		if !allowed[k] {
			return fmt.Errorf("%w: %s payload: unknown field %q", ErrBadRequest, EventMergeRefused, k)
		}
	}
	branch, ok := p["branch"].(string)
	if !ok || branch == "" || len(branch) > MaxBranchNameLen {
		return fmt.Errorf("%w: %s payload: branch must be a non-empty string of at most %d bytes", ErrBadRequest, EventMergeRefused, MaxBranchNameLen)
	}
	if sha, ok := p["sha"].(string); !ok || len(sha) > EventSHAMax {
		return fmt.Errorf("%w: %s payload: sha must be a string of at most %d bytes", ErrBadRequest, EventMergeRefused, EventSHAMax)
	}
	if r, ok := p["reason"].(string); !ok || !MergeRefusedReason(r).Valid() {
		return fmt.Errorf("%w: %s payload: reason must be one of %v", ErrBadRequest, EventMergeRefused, MergeRefusedReasons)
	}
	var files []string
	switch fs := p["files"].(type) {
	case []any:
		for _, f := range fs {
			s, ok := f.(string)
			if !ok {
				return fmt.Errorf("%w: %s payload: files must be strings", ErrBadRequest, EventMergeRefused)
			}
			files = append(files, s)
		}
	case []string:
		files = fs
	case nil:
	default:
		return fmt.Errorf("%w: %s payload: files must be a list of paths", ErrBadRequest, EventMergeRefused)
	}
	if len(files) > MergeRefusedFilesMax {
		return fmt.Errorf("%w: %s payload: at most %d files", ErrBadRequest, EventMergeRefused, MergeRefusedFilesMax)
	}
	for _, f := range files {
		if len(f) > MergeRefusedFileMax {
			return fmt.Errorf("%w: %s payload: a file path is longer than %d bytes", ErrBadRequest, EventMergeRefused, MergeRefusedFileMax)
		}
	}
	return nil
}

func (r MergeRefusal) Line() string {
	files := strings.Join(r.Files, ", ")
	if files == "" {
		files = "some files"
	}
	if r.Reason == RefusedMarkersOnMain {
		return fmt.Sprintf("main carries conflict markers in %s — the next member to `club sync` must resolve them", files)
	}
	if r.Reason == RefusedDemoMode {
		return fmt.Sprintf("%s held, not merged: the session is in demo mode — it merges once demo mode is off", r.Branch)
	}
	why := "no merger agent is running"
	if r.Reason == RefusedAgentFailed {
		why = "the merger's agent could not resolve it"
	}
	return fmt.Sprintf("%s NOT merged: it conflicts with main in %s and %s — its member must `club sync`, resolve, and sync again", r.Branch, files, why)
}

func OpenRefusals(events []Event, ahead []string) []MergeRefusal {
	stillAhead := map[string]bool{}
	for _, b := range ahead {
		stillAhead[b] = true
	}
	open := map[string]MergeRefusal{}
	var order []string
	for _, e := range events {
		if r, ok := MergeRefusalOf(e); ok {
			if _, seen := open[r.Branch]; !seen {
				order = append(order, r.Branch)
			}
			open[r.Branch] = r
			continue
		}
		switch e.Kind {
		case EventSyncPushed, EventMergeApplied:
			branch, _ := e.Payload["branch"].(string)
			delete(open, branch)
			if e.Kind == EventMergeApplied {
				delete(open, "main")
			}
		case "main.advanced":
			delete(open, "main")
		}
	}
	var out []MergeRefusal
	listed := map[string]bool{}
	for _, b := range order {
		r, ok := open[b]
		if !ok || listed[b] || (b != "main" && !stillAhead[b]) {
			continue
		}
		listed[b] = true
		out = append(out, r)
	}
	return out
}
