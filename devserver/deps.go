package devserver

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
)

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
	return hex.EncodeToString(h.Sum(nil))
}

func DepsMissing(workDir string) bool {
	if _, err := os.Stat(filepath.Join(workDir, "package.json")); err != nil {
		return false
	}
	_, err := os.Stat(filepath.Join(workDir, "node_modules"))
	return err != nil
}
