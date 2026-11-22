// Package fonts embeds open-licensed caption fonts (Liberation Sans/Mono under
// the SIL OFL, Anton under the OFL) so burned captions look the same on any
// machine; the VM has none of the template fonts (Arial, Impact, ...).
package fonts

import (
	"embed"
	"io/fs"
	"os"
	"path/filepath"
)

//go:embed files
var files embed.FS

// Extract writes the bundled fonts into dir, skipping files already present
// with the same size.
func Extract(dir string) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	return fs.WalkDir(files, "files", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := files.ReadFile(path)
		if err != nil {
			return err
		}
		dst := filepath.Join(dir, d.Name())
		if st, err := os.Stat(dst); err == nil && st.Size() == int64(len(b)) {
			return nil
		}
		return os.WriteFile(dst, b, 0o644)
	})
}
