package app

import (
	"fmt"
	"os"
	"time"
)

// gitWaitDelay bounds how long exec waits for inherited stdout/stderr handles
// after git itself has exited. Hooks and credential helpers can spawn children
// that keep those handles open; without this the command would hang past its
// context deadline.
const gitWaitDelay = 2 * time.Second

// gitEnv returns the environment for git children. A windowless GUI must never
// let git open an interactive credential prompt: the prompt would either block
// until the timeout or steal keyboard focus from the editor.
func gitEnv() []string {
	return append(append([]string{}, os.Environ()...),
		"GIT_TERMINAL_PROMPT=0",
		"GCM_INTERACTIVE=never",
		// A hidden GUI process must never launch an editor: `cherry-pick
		// --continue`, `revert --continue` and `merge --continue` would block
		// until the timeout waiting for one to close.
		"GIT_EDITOR=true",
		"GIT_SEQUENCE_EDITOR=true",
		"GIT_MERGE_AUTOEDIT=no",
	)
}

// gitBaseArgs are the config overrides applied to every git invocation.
// .git/config is part of the checkout, so a cloned repository can point
// core.fsmonitor or diff.external at an executable and have it run the moment
// Lumen refreshes status. Lumen renders diffs itself and never wants a
// filesystem monitor, so both are switched off unconditionally.
func gitBaseArgs() []string {
	return []string{
		"-c", "core.fsmonitor=false",
		"-c", "diff.external=",
	}
}

// gitArgs builds the full argument list for one git call in root: the fixed
// isolation flags, the filter overrides an untrusted repository needs (see
// git_sanitize.go) and finally the caller's own arguments.
func gitArgs(root string, args ...string) ([]string, error) {
	full := append([]string{"-C", root}, gitBaseArgs()...)
	overrides, err := gitFilterOverrides(root)
	if err != nil {
		return nil, fmt.Errorf("无法校验仓库过滤器配置: %w", err)
	}
	full = append(full, overrides...)
	return append(full, args...), nil
}
