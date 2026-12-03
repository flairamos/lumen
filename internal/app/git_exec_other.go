//go:build !windows

package app

import (
	"errors"
	"time"
)

var errGitUnsupported = errors.New("Git is only supported on Windows builds")

func runGit(root string, args ...string) (string, error) {
	return "", errGitUnsupported
}

func runGitTimeout(root string, timeout time.Duration, args ...string) (string, error) {
	return "", errGitUnsupported
}

func loadGitBranches(root string) (local, remote []gitBranch) {
	return nil, nil
}

func loadGitStatus(root string) (repo bool, repoRoot, branch string, ahead, behind int, changes []gitChange, errText string) {
	return false, "", "", 0, 0, nil, "Git is only supported on Windows builds"
}

func loadGitDiff(root string, paths []string, staged bool) (string, error) {
	return "", nil
}

func gitPathTracked(root, rel string) bool {
	return false
}
