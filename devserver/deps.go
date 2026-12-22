package devserver

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
)

var packageDepFields = []string{"dependencies", "devDependencies", "optionalDependencies", "peerDependencies"}

func DepsDigest(workDir string, install []string) string {
	h := sha256.New()
	h.Write([]byte(CommandText(install)))
	for _, lf := range lockfiles {
		b, err := os.ReadFile(filepath.Join(workDir, lf))
		if err != nil {
			continue
		}
		h.Write([]byte{0})
		h.Write([]byte(lf))
		h.Write([]byte{0})
		h.Write(b)
	}
	if deps := packageDeps(workDir); len(deps) > 0 {
		b, _ := json.Marshal(deps)
		h.Write([]byte{0})
		h.Write([]byte("package.json"))
		h.Write([]byte{0})
		h.Write(b)
	}
	return hex.EncodeToString(h.Sum(nil))
}

func DepsMissing(workDir string) bool {
	if len(packageDeps(workDir)) == 0 {
		return false
	}
	_, err := os.Stat(filepath.Join(workDir, "node_modules"))
	return err != nil
}

func packageDeps(workDir string) map[string]map[string]any {
	b, err := os.ReadFile(filepath.Join(workDir, "package.json"))
	if err != nil {
		return nil
	}
	var pkg map[string]json.RawMessage
	if json.Unmarshal(b, &pkg) != nil {
		return nil
	}
	out := map[string]map[string]any{}
	for _, f := range packageDepFields {
		var deps map[string]any
		if json.Unmarshal(pkg[f], &deps) == nil && len(deps) > 0 {
			out[f] = deps
		}
	}
	return out
}
