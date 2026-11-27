package pi

import (
	_ "embed"
	"os"
	"path/filepath"
)

//go:embed baton-tools.ts
var batonTools []byte

func writeExtension(dir string) error {
	return os.WriteFile(filepath.Join(dir, "baton-tools.ts"), batonTools, 0600)
}
