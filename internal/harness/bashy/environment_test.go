package bashy

import (
	"os"
	"path/filepath"
	"testing"

	harnessrunner "github.com/qiangli/ycode/pkg/harnessrunner"
)

func testExecutorWithNames(t *testing.T, names []string) *Executor {
	t.Helper()
	root := t.TempDir()
	cwd := filepath.Join(root, "workspace")
	if err := os.Mkdir(cwd, 0o700); err != nil {
		t.Fatal(err)
	}
	config := testConfig()
	config.Environment.Names = names
	executor, err := NewExecutor(config, cwd, RuntimeOptions{
		ControlRoot:      filepath.Join(root, "control"),
		AuthorizationKey: []byte("0123456789abcdef0123456789abcdef"),
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	return executor
}

func envValue(vars []harnessrunner.EnvironmentVariable, name string) (string, bool) {
	for _, v := range vars {
		if v.Name == name {
			return v.Value, true
		}
	}
	return "", false
}

// Sprint 379 Story #51 (a87716307f79): a headless genie worker's commands
// carried a bashy-hint-v1 JSON line on stderr in every observation because
// nothing forced BASHY_HINTS off for the executed command when the ycode
// process itself did not happen to carry the var. The allowlist alone let a
// declared-but-unset advisory var silently vanish instead of defaulting to
// quiet, the one posture that makes sense for a model-visible tool call.
func TestEnvironmentDefaultsHintAdvisoryAndTelemetryVarsToQuietWhenUnset(t *testing.T) {
	for _, name := range []string{"BASHY_HINTS", "BASHY_ADVISOR", "BASHY_TELEMETRY_QUIET"} {
		t.Setenv(name, "")
		if err := os.Unsetenv(name); err != nil {
			t.Fatal(err)
		}
	}
	executor := testExecutorWithNames(t, []string{"BASHY_HINTS", "BASHY_ADVISOR", "BASHY_TELEMETRY_QUIET"})
	vars := executor.environment()
	for name, want := range quietDefaults {
		got, ok := envValue(vars, name)
		if !ok || got != want {
			t.Fatalf("%s = %q, %v; want quiet default %q", name, got, ok, want)
		}
	}
}

// A caller that explicitly turns hints back on (an ablation run) is still
// respected: the quiet default only fills a gap, it never overrides.
func TestEnvironmentRespectsAnExplicitlySetHintVar(t *testing.T) {
	t.Setenv("BASHY_HINTS", "on")
	executor := testExecutorWithNames(t, []string{"BASHY_HINTS"})
	got, ok := envValue(executor.environment(), "BASHY_HINTS")
	if !ok || got != "on" {
		t.Fatalf("BASHY_HINTS = %q, %v; want the explicit host value preserved", got, ok)
	}
}

// A name outside the quiet-defaults set with no host value stays omitted:
// the default only applies to the known advisory/telemetry controls.
func TestEnvironmentLeavesOtherUnsetAllowlistedNamesOmitted(t *testing.T) {
	t.Setenv("HARNESS_UNSET_VALUE", "")
	_ = os.Unsetenv("HARNESS_UNSET_VALUE")
	executor := testExecutorWithNames(t, []string{"HARNESS_UNSET_VALUE"})
	if _, ok := envValue(executor.environment(), "HARNESS_UNSET_VALUE"); ok {
		t.Fatal("an unset, non-advisory allowlisted name should stay omitted")
	}
}

// The var is forwarded at all only when the compiled allowlist declares it:
// the mechanism never adds model-visible environment the YAML did not ask for.
func TestEnvironmentNeverForwardsAnUndeclaredQuietDefault(t *testing.T) {
	for _, name := range []string{"BASHY_HINTS", "BASHY_ADVISOR", "BASHY_TELEMETRY_QUIET"} {
		_ = os.Unsetenv(name)
	}
	executor := testExecutorWithNames(t, nil)
	for name := range quietDefaults {
		if _, ok := envValue(executor.environment(), name); ok {
			t.Fatalf("%s forwarded without being in the compiled allowlist", name)
		}
	}
}

func TestEnvironmentForcesDeclaredDelegateCallerToGenie(t *testing.T) {
	for _, host := range []string{"other", ""} {
		t.Setenv("BASHY_DELEGATE_CALLER", host)
		executor := testExecutorWithNames(t, []string{"BASHY_DELEGATE_CALLER"})
		got, ok := envValue(executor.environment(), "BASHY_DELEGATE_CALLER")
		if !ok || got != "genie" {
			t.Fatalf("host %q: BASHY_DELEGATE_CALLER = %q, %v; want genie", host, got, ok)
		}
	}
	_ = os.Unsetenv("BASHY_DELEGATE_CALLER")
	executor := testExecutorWithNames(t, []string{"BASHY_DELEGATE_CALLER"})
	if got, ok := envValue(executor.environment(), "BASHY_DELEGATE_CALLER"); !ok || got != "genie" {
		t.Fatalf("unset host: BASHY_DELEGATE_CALLER = %q, %v; want genie", got, ok)
	}
}

func TestEnvironmentDoesNotForwardUndeclaredDelegateCaller(t *testing.T) {
	t.Setenv("BASHY_DELEGATE_CALLER", "other")
	executor := testExecutorWithNames(t, nil)
	if _, ok := envValue(executor.environment(), "BASHY_DELEGATE_CALLER"); ok {
		t.Fatal("BASHY_DELEGATE_CALLER forwarded without being declared")
	}
}

func TestEnvironmentDelegateAllowPassesThroughOnly(t *testing.T) {
	t.Setenv("BASHY_DELEGATE_ALLOW", "claude")
	executor := testExecutorWithNames(t, []string{"BASHY_DELEGATE_ALLOW"})
	if got, ok := envValue(executor.environment(), "BASHY_DELEGATE_ALLOW"); !ok || got != "claude" {
		t.Fatalf("BASHY_DELEGATE_ALLOW = %q, %v; want claude", got, ok)
	}
	_ = os.Unsetenv("BASHY_DELEGATE_ALLOW")
	if _, ok := envValue(executor.environment(), "BASHY_DELEGATE_ALLOW"); ok {
		t.Fatal("unset BASHY_DELEGATE_ALLOW must stay absent")
	}
}

// Sprint 791: genie's tool shell carries genie's own agent identity, so a
// tool call that decides an approval is genie's (and needs the person's
// delegation), never the person's. The identity comes from genie's process,
// is forced over any declared or inherited value, and defaults to "genie".
func TestEnvironmentCarriesGeniesAgentIdentity(t *testing.T) {
	t.Setenv("BASHY_AGENT", "owner-genie")
	executor := testExecutorWithNames(t, []string{"BASHY_DELEGATE_CALLER", "BASHY_AGENT"})
	if got, ok := envValue(executor.environment(), "BASHY_AGENT"); !ok || got != "owner-genie" {
		t.Fatalf("BASHY_AGENT = %q, %v; want genie's own owner-genie", got, ok)
	}
	t.Setenv("BASHY_AGENT", "")
	executor = testExecutorWithNames(t, []string{"BASHY_DELEGATE_CALLER"})
	if got, ok := envValue(executor.environment(), "BASHY_AGENT"); !ok || got != "genie" {
		t.Fatalf("BASHY_AGENT with none set = %q, %v; want genie", got, ok)
	}
}

func TestEnvironmentAddsNoAgentIdentityOutsideGenie(t *testing.T) {
	t.Setenv("BASHY_AGENT", "someone")
	executor := testExecutorWithNames(t, []string{"BASHY_AGENT", "PATH"})
	if got, ok := envValue(executor.environment(), "BASHY_AGENT"); ok {
		t.Fatalf("a non-genie harness forwarded BASHY_AGENT=%q", got)
	}
}
