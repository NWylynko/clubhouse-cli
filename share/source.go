package share

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
)

const SourceFile = "source.json"

type Source struct {
	Dir    string `json:"dir"`
	Branch string `json:"branch"`
	TwoWay bool   `json:"two_way"`
	Base   string `json:"base,omitempty"`

	Snapshot string `json:"snapshot,omitempty"`
}

func SaveSource(sessionRoot string, s Source) error {
	if err := os.MkdirAll(sessionRoot, 0o755); err != nil {
		return err
	}
	b, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(sessionRoot, SourceFile), append(b, '\n'), 0o644)
}

func LoadSource(sessionRoot string) (Source, error) {
	var s Source
	b, err := os.ReadFile(filepath.Join(sessionRoot, SourceFile))
	if err != nil {
		return s, err
	}
	return s, json.Unmarshal(b, &s)
}

func FindSource(sessionsRoot, dir string) (string, Source, bool) {
	want := realPath(dir)
	ents, err := os.ReadDir(sessionsRoot)
	if err != nil {
		return "", Source{}, false
	}
	type hit struct {
		pin string
		src Source
		mod int64
	}
	var hits []hit
	for _, e := range ents {
		if !e.IsDir() {
			continue
		}
		root := filepath.Join(sessionsRoot, e.Name())
		src, err := LoadSource(root)
		if err != nil || src.Dir == "" {
			continue
		}
		if realPath(src.Dir) != want {
			continue
		}
		st, err := os.Stat(filepath.Join(root, SourceFile))
		if err != nil {
			continue
		}
		hits = append(hits, hit{e.Name(), src, st.ModTime().UnixNano()})
	}
	if len(hits) == 0 {
		return "", Source{}, false
	}
	sort.Slice(hits, func(i, j int) bool { return hits[i].mod > hits[j].mod })
	return hits[0].pin, hits[0].src, true
}

func realPath(p string) string {
	abs, err := filepath.Abs(p)
	if err != nil {
		return filepath.Clean(p)
	}
	if r, err := filepath.EvalSymlinks(abs); err == nil {
		return r
	}
	return abs
}

var ErrNoSource = errors.New("no source folder recorded")

func IsNotExist(err error) bool { return errors.Is(err, fs.ErrNotExist) }
