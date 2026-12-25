package ycodecli

import (
	"bytes"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// isolateHome points HOME at a fresh TempDir for one test. Opening a harness
// can build bashy adapters with real Go, and Go derives its module cache from
// HOME and leaves it read-only, which TempDir cleanup cannot remove. So the
// caller's module cache is pinned first, and the temp HOME is made writable
// before TempDir removes it (cleanups run last-registered first).
func isolateHome(t *testing.T) string {
	t.Helper()
	if out, err := exec.Command("go", "env", "GOMODCACHE").Output(); err == nil && len(bytes.TrimSpace(out)) > 0 {
		t.Setenv("GOMODCACHE", string(bytes.TrimSpace(out)))
	}
	home := t.TempDir()
	t.Cleanup(func() {
		_ = filepath.WalkDir(home, func(path string, d fs.DirEntry, err error) error {
			if err == nil && d.IsDir() {
				_ = os.Chmod(path, 0o755)
			}
			return nil
		})
	})
	t.Setenv("HOME", home)
	t.Setenv("BASHY_HOME", filepath.Join(home, ".bashy")) // sessions live here
	return home
}
