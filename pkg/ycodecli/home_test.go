package ycodecli

import (
	"bytes"
	"context"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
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

// waitForKBAdapter joins the asynchronous KB adapter build started by these
// harness tests before their isolated HOME is removed. The normal adapter
// command waits for the same build on every supported platform.
func waitForKBAdapter(t *testing.T) {
	t.Helper()
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		for {
			cmd := exec.CommandContext(ctx, "bashy", "kb", "context", "--help")
			cmd.WaitDelay = 10 * time.Second
			// The genie fixture does not pass these cache overrides to its Bashy child. Join that child's cache, not the
			// invoking user's potentially different cache.
			for _, entry := range os.Environ() {
				key, _, _ := strings.Cut(entry, "=")
				key = strings.ToUpper(key)
				if key != "XDG_CACHE_HOME" && key != "BASHY_ADAPTER_CACHE" && key != "BASHY_ADAPTER_BUILD_NOWAIT" {
					cmd.Env = append(cmd.Env, entry)
				}
			}
			cmd.Env = append(cmd.Env, "BASHY_ADAPTER_BUILD_NOWAIT=")
			out, err := cmd.CombinedOutput()
			if ctx.Err() != nil {
				t.Errorf("waiting for KB adapter: %v", ctx.Err())
				return
			}
			if exit, ok := err.(*exec.ExitError); ok && exit.ExitCode() == 75 {
				continue // the adapter command still reports a build in progress
			}
			if err != nil {
				t.Errorf("waiting for KB adapter: %v\n%s", err, out)
			}
			return
		}
	})
}
