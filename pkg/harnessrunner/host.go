package harnessrunner

import (
	"os"
	"os/exec"

	"github.com/bashsharp/bashsharp/cli"
)

// SessionWireExec and SessionPreamble are the two things a shell session
// needs from bashy. This package cannot import bashy (bashy imports ycode),
// so the host sets them: bashy does, at start-up, when it runs ycode in
// process. SessionPreamble receives whether the session is in agent mode.
//
// Both are nil in a ycode started on its own. The runner then starts the
// installed bashy program for each script, and falls back to the plain
// in-process shell only when no bashy is on the path.
var (
	SessionWireExec cli.SessionWireExec
	SessionPreamble func(agentMode bool) string
)

// lookBashy finds the bashy program to start: the one BASHY_SELF names when
// that file exists (bashy's own rule for "myself"), otherwise the one on the
// path. A variable so a test can stand in for it.
var lookBashy = func() (string, error) {
	if self := os.Getenv("BASHY_SELF"); self != "" {
		if info, err := os.Stat(self); err == nil && !info.IsDir() {
			return self, nil
		}
	}
	return exec.LookPath("bashy")
}
