package harnessrunner

import (
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/qiangli/yoke/pkg/atlas"
)

func TestWindowsRooted(t *testing.T) {
	for in, want := range map[string]string{
		"/c/Users/a/x": `C:\Users/a/x`, "/d": `D:\`, `\c\x`: `\c\x`, `/c\x`: `/c\x`, "/c//x": `C:\x`,
		"/etc/hosts": "/etc/hosts", "/": "/", "/tmp/x": "/tmp/x", "/mnt/c/x": "/mnt/c/x", "//srv/share/x": "//srv/share/x",
		`\xy`: `\xy`, "C:/x": "C:/x", "c:x": "c:x",
	} {
		if got, ok := windowsRooted(in, false); !ok || got != want {
			t.Errorf("%q = %q %v, want %q", in, got, ok, want)
		}
	}
	for _, in := range []string{"", "a", "a/b", "./a", "../a", "cd/x", "ab:c", ".", "-"} {
		if got, ok := windowsRooted(in, false); ok {
			t.Errorf("%q is relative, got %q", in, got)
		}
	}
}

// Under a mount table /c/x may be any place, so it is not a drive path.
func TestWindowsRootedMounted(t *testing.T) {
	if got, ok := windowsRooted("/c/x", true); !ok || got != "/c/x" {
		t.Errorf("mounted /c/x = %q %v", got, ok)
	}
	for _, c := range []Command{
		{Script: "BASHY_MOUNTS='D:\\x=/c' cat /c/a"}, {Script: "export bashy_root=D:/x"},
		{Argv: []string{"env", "BASHY_ROOT=D:/x", "cat", "/c/a"}},
		{Script: "cat a", Environment: []EnvironmentVariable{{Name: "BASHY_ROOT", Value: "x"}}},
	} {
		if !mayMount(c) {
			t.Errorf("mount table not seen in %+v", c)
		}
	}
}

// Every way to write a place outside the working directory counts as outside,
// and the working directory in the shell's spelling still counts as inside.
func TestShellPathsKeepTheirScope(t *testing.T) {
	dir := workspaceWithFiles(t)
	outside := []string{"/etc/hosts", "/tmp/escape.txt", "../escape.txt"}
	inside := []string{"pkg/a.py", "./notes.txt"}
	if runtime.GOOS == "windows" {
		outside = append(outside, "/c/Windows/win.ini", "/C/Windows/win.ini", "/mnt/c/Windows/win.ini", `'\Windows\win.ini'`, `'\c\Windows\win.ini'`, `'C:\Windows\win.ini'`, "C:/Windows/win.ini", "c:win.ini", `"//localhost/c/x"`)
		full, err := filepath.EvalSymlinks(dir)
		if err != nil {
			t.Fatal(err)
		}
		drive := "/" + strings.ToLower(full[:1]) + filepath.ToSlash(full[2:]) + "/pkg/a.py"
		inside = append(inside, drive)
		// Into the workspace under one reading only: a program that gets these
		// words opens another place.
		outside = append(outside, "'"+strings.ReplaceAll(drive, "/", `\`)+"'", "'/c"+strings.ReplaceAll(drive[2:], "/", `\`)+"'")
		t.Run("mounted", func(t *testing.T) {
			t.Setenv("BASHY_MOUNTS", `D:\elsewhere=/c`)
			for _, e := range compileIn(t, dir, "cat "+drive).Effects {
				if e.Kind == atlas.EffRead && e.Scope == ScopeWorkspace {
					t.Errorf("inside under a mount table: %+v", e)
				}
			}
		})
	}
	check := func(script string, want bool) {
		t.Helper()
		out, seen := false, false
		intent := compileIn(t, dir, script)
		if want && !intent.Complete { // not proven: the policy refuses or asks
			return
		}
		for _, e := range intent.Effects {
			if e.Kind == atlas.EffPure {
				continue
			}
			seen = true
			out = out || e.Scope != ScopeWorkspace
		}
		if !seen || out != want {
			t.Errorf("%q: outside %v, want %v: %+v", script, out, want, intent.Effects)
		}
	}
	for _, p := range outside {
		for _, script := range []string{"cat " + p, "echo x > " + p, "echo x >> " + p, "cat < " + p, "cd " + p + " && cat a", "grep -r x " + p, "find " + p + " -name a", "sed -i s/a/b/ " + p} {
			check(script, true)
		}
	}
	for _, p := range inside {
		check("cat "+p, false)
		check("echo x > "+p, false)
	}
}
