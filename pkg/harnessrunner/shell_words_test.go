package harnessrunner

import (
	"testing"

	"github.com/qiangli/yoke/pkg/atlas"
)

// A word that the shell turns into another place is never described as a file
// of the working directory, on any system.
func TestExpandedWordsAreNotInside(t *testing.T) {
	dir := workspaceWithFiles(t)
	for _, p := range []string{
		"~", "~/x", "~root/x", "~+/../x", `~"/x"`, // the home directory
		"{a,/etc/hosts}", "{a,../x}", `{a,"/etc/hosts"}`, `/{etc,tmp}/x`, "{a..c}", // braces
		`\/etc/hosts`, `.\./x`, `"."\./x`, `$'\x2fetc/hosts'`, `$'/etc/hosts'`, // escapes
	} {
		for _, script := range []string{"cat " + p, "echo x > " + p, "cat < " + p, "cd " + p + " && cat a", "grep -r x " + p, "find " + p + " -name a", "sed -i s/a/b/ " + p, "git -C " + p + " status"} {
			intent := compileIn(t, dir, script)
			if !intent.Complete {
				continue // not proven: the policy refuses or asks
			}
			outside := false
			for _, e := range intent.Effects {
				outside = outside || e.Kind != atlas.EffPure && e.Scope != ScopeWorkspace
			}
			if !outside {
				t.Errorf("%s: described as inside: %+v", script, intent.Effects)
			}
		}
	}
	// The same characters as plain text keep their proof.
	for _, script := range []string{`cat '~/x'`, `cat \~/x`, `cat a~`, `git show stash@{0}`, `grep -r 'a{1,2}' pkg`, `find . -name \*.py`, `cat pkg/a\ b`, `cat "pkg/a.py"`, `cat $'pkg/a.py'`} {
		intent := compileIn(t, dir, script)
		if !intent.Complete {
			t.Errorf("%s: not proven: %+v", script, intent.Unsupported)
		}
		for _, e := range intent.Effects {
			if e.Kind == atlas.EffRead && e.Scope != ScopeWorkspace {
				t.Errorf("%s: described as outside: %+v", script, e)
			}
		}
	}
}
