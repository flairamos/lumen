package searchfiles

import (
	"context"
	"os/exec"
	"reflect"
	"runtime"
	"testing"
)

// The search sidebar starts a child per debounced keystroke. Lumen is a
// windowsgui process, so a helper launched without the hidden-console flags
// made Windows create a command window that vanished again right away.
func TestSearchHelpersHideConsoleWindow(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("console window flags only exist on Windows")
	}
	root := t.TempDir()
	cmds := map[string]*exec.Cmd{
		"ripgrep": ripgrepCommand(context.Background(), `C:\tools\rg.exe`, root, "needle", Options{}),
		"git ls-files": gitHelperCommand(context.Background(), `C:\Program Files\Git\cmd\git.exe`, root,
			"ls-files", "-z", "--cached", "--others", "--exclude-standard"),
		"is-inside-work-tree": gitHelperCommand(context.Background(), "git", root,
			"rev-parse", "--is-inside-work-tree"),
	}
	for name, cmd := range cmds {
		if !hidesConsole(cmd) {
			t.Errorf("%s: child would show a console window (SysProcAttr = %+v)", name, cmd.SysProcAttr)
		}
	}
}

// A plain exec.Command is the control: the test above must be able to fail.
func TestHidesConsoleRejectsPlainCommand(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("console window flags only exist on Windows")
	}
	if hidesConsole(exec.Command("git", "--version")) {
		t.Fatal("hidesConsole accepted a command without the hidden-console flags")
	}
}

func TestRipgrepCommandArgs(t *testing.T) {
	root := t.TempDir()
	cases := []struct {
		name string
		opts Options
		want []string
	}{
		{
			name: "literal, case-insensitive",
			opts: Options{},
			want: []string{"rg", "--json", "--no-messages", "--no-require-git", "-n", "--column", "--color", "never",
				"-i", "-F", "--", "needle", root},
		},
		{
			name: "regex, case-sensitive",
			opts: Options{CaseSensitive: true, Regex: true},
			want: []string{"rg", "--json", "--no-messages", "--no-require-git", "-n", "--column", "--color", "never",
				"--", "needle", root},
		},
	}
	for _, tc := range cases {
		cmd := ripgrepCommand(context.Background(), "rg", root, "needle", tc.opts)
		if !reflect.DeepEqual(cmd.Args, tc.want) {
			t.Errorf("%s: Args = %q, want %q", tc.name, cmd.Args, tc.want)
		}
	}
}

func TestGitHelperCommandArgs(t *testing.T) {
	root := t.TempDir()
	cmd := gitHelperCommand(context.Background(), "git", root, "rev-parse", "--is-inside-work-tree")
	want := []string{"git", "-C", root, "-c", "core.fsmonitor=false", "-c", "diff.external=",
		"rev-parse", "--is-inside-work-tree"}
	if !reflect.DeepEqual(cmd.Args, want) {
		t.Fatalf("Args = %q, want %q", cmd.Args, want)
	}
	if cmd.Stderr == nil {
		t.Fatal("stderr is not discarded")
	}
	env := map[string]bool{}
	for _, kv := range cmd.Env {
		env[kv] = true
	}
	for _, kv := range []string{"GIT_TERMINAL_PROMPT=0", "GIT_OPTIONAL_LOCKS=0"} {
		if !env[kv] {
			t.Errorf("environment lacks %q: %q", kv, cmd.Env)
		}
	}
}
