package bashy

import (
	"os"
	"path/filepath"
	"strings"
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

func TestEnvironmentAlwaysSetsOneAgentIdentity(t *testing.T) {
	// Any bashy-executing harness: its process's identity, else "ycode".
	t.Setenv("BASHY_AGENT", "")
	executor := testExecutorWithNames(t, []string{"PATH"})
	if got, ok := envValue(executor.environment(), "BASHY_AGENT"); !ok || got != "ycode" {
		t.Fatalf("non-genie harness BASHY_AGENT = %q, %v; want ycode", got, ok)
	}
	// Identity variables named in a config are never forwarded, in any case,
	// and cannot override the one BASHY_AGENT (Sprint 791 K8 F2).
	t.Setenv("BASHY_AGENT", "owner-genie")
	t.Setenv("BASHY_INSTANCE", "1b48ac73-a409-4eea-8251-b250bb6472ad")
	t.Setenv("BASHY_PRINCIPAL", "dhnt:agent/other")
	t.Setenv("BASHY_AGENT_ID", "other")
	t.Setenv("WEAVE_AGENT", "other")
	t.Setenv("CLAUDECODE", "1")
	names := []string{"BASHY_DELEGATE_CALLER", "bashy_agent", "BASHY_INSTANCE", "bashy_principal",
		"BASHY_AGENT_ID", "WEAVE_AGENT", "CLAUDECODE", "PATH"}
	vars := testExecutorWithNames(t, names).environment()
	for _, v := range vars {
		switch strings.ToUpper(v.Name) {
		case "BASHY_INSTANCE", "BASHY_PRINCIPAL", "BASHY_AGENT_ID", "WEAVE_AGENT", "CLAUDECODE":
			t.Fatalf("identity variable %s forwarded: %+v", v.Name, v)
		case "BASHY_AGENT":
			if v.Name != "BASHY_AGENT" || v.Value != "owner-genie" {
				t.Fatalf("BASHY_AGENT entry %+v, want exactly BASHY_AGENT=owner-genie", v)
			}
		}
	}
}

// Sprint 791 K9 F5: the delegate caller is matched without regard to case and
// always forced, and session/instance identity names are never forwarded.
func TestEnvironmentDelegateCallerAndSessionIdentity(t *testing.T) {
	t.Setenv("BASHY_DELEGATE_CALLER", "other")
	t.Setenv("BASHY_AGENT", "")
	for _, k := range []string{"WEAVE_CONDUCTOR", "BASHY_SESSION_CLAIM", "BASHY_INSTANCE_LABEL", "BASHY_INSTANCE_FAMILY", "CLAUDE_CODE_SESSION_ID"} {
		t.Setenv(k, "x")
	}
	vars := testExecutorWithNames(t, []string{"bashy_delegate_caller", "weave_conductor", "BASHY_SESSION_CLAIM",
		"BASHY_INSTANCE_LABEL", "BASHY_INSTANCE_FAMILY", "CLAUDE_CODE_SESSION_ID"}).environment()
	n := 0
	for _, v := range vars {
		switch strings.ToUpper(v.Name) {
		case "BASHY_DELEGATE_CALLER":
			n++
			if v.Name != "BASHY_DELEGATE_CALLER" || v.Value != "genie" {
				t.Fatalf("delegate caller entry %+v, want BASHY_DELEGATE_CALLER=genie", v)
			}
		case "WEAVE_CONDUCTOR", "BASHY_SESSION_CLAIM", "BASHY_INSTANCE_LABEL", "BASHY_INSTANCE_FAMILY", "CLAUDE_CODE_SESSION_ID":
			t.Fatalf("identity variable forwarded: %+v", v)
		}
	}
	if got, _ := envValue(vars, "BASHY_AGENT"); n != 1 || got != "genie" {
		t.Fatalf("delegate caller entries %d, BASHY_AGENT %q; want 1 and genie", n, got)
	}
}
