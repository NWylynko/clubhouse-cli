package harness

import (
	"bytes"
	"context"
	"encoding/json"
	"os/exec"
	"sort"
	"strings"
	"sync"
	"time"
)

const modelListTimeout = 15 * time.Second

func ListModels(ctx context.Context, avail []Availability) map[Name][]string {
	out := map[Name][]string{}
	var mu sync.Mutex
	var wg sync.WaitGroup
	for _, a := range avail {
		if !a.Present {
			continue
		}
		wg.Add(1)
		go func(a Availability) {
			defer wg.Done()
			models := accountModels(ctx, a.Name, a.Bin)
			if len(models) == 0 {
				return
			}
			mu.Lock()
			out[a.Name] = models
			mu.Unlock()
		}(a)
	}
	wg.Wait()
	return out
}

func accountModels(ctx context.Context, n Name, bin string) []string {
	var args []string
	switch n {
	case Codex:
		args = []string{"debug", "models"}
	case Grok:
		args = []string{"models"}
	default:
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, modelListTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, args...)
	var stdout bytes.Buffer
	cmd.Stdout = &stdout
	if cmd.Run() != nil {
		return nil
	}
	if n == Codex {
		return codexModels(stdout.Bytes())
	}
	return grokModels(stdout.String())
}

func codexModels(raw []byte) []string {
	var cat struct {
		Models []struct {
			Slug       string `json:"slug"`
			Visibility string `json:"visibility"`
			Priority   int    `json:"priority"`
		} `json:"models"`
	}
	if json.Unmarshal(raw, &cat) != nil {
		return nil
	}
	sort.SliceStable(cat.Models, func(i, j int) bool { return cat.Models[i].Priority < cat.Models[j].Priority })
	var out []string
	for _, m := range cat.Models {
		if m.Visibility == "list" && m.Slug != "" {
			out = append(out, m.Slug)
		}
	}
	return out
}

func grokModels(text string) []string {
	var def string
	var rest []string
	for _, line := range strings.Split(text, "\n") {
		f := strings.Fields(line)
		if len(f) < 2 || (f[0] != "*" && f[0] != "-") {
			continue
		}
		if f[0] == "*" || strings.Contains(line, "(default)") {
			def = f[1]
			continue
		}
		rest = append(rest, f[1])
	}
	if def != "" {
		return append([]string{def}, rest...)
	}
	return rest
}
