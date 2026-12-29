package spec

import (
	"slices"
	"strings"
	"testing"
)

// YCODE_PERMISSION=read-only puts one refusal before every rule of every
// policy; an unknown value never opens a document that was meant to be locked.
func TestPermissionEnv(t *testing.T) {
	const doc = "../../../examples/genie/agent.yaml"
	t.Setenv(PermissionEnv, "")
	open, err := Load(doc)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv(PermissionEnv, "read-only")
	locked, err := Load(doc)
	if err != nil {
		t.Fatal(err)
	}
	if len(locked.Spec.Policies) == 0 || locked.ConfigDigest == open.ConfigDigest {
		t.Fatal("the lock did not change the compiled document")
	}
	for name, p := range locked.Spec.Policies {
		first := p.Rules[0]
		if len(p.Rules) != len(open.Spec.Policies[name].Rules)+1 || first.Decision != "deny" {
			t.Errorf("policy %s: first rule %+v", name, first)
		}
		for _, effect := range []string{"write", "exec", "destroy"} {
			if !slices.Contains(first.Match.EffectsAny, effect) {
				t.Errorf("policy %s does not refuse %s", name, effect)
			}
		}
	}
	t.Setenv(PermissionEnv, "readonly")
	if _, err := Load(doc); err == nil || !strings.Contains(err.Error(), "use read-only") {
		t.Errorf("unknown value: %v", err)
	}
}
