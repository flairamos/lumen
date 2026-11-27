//go:build !windows

package main

func loadGitStatus(root string) (repo bool, repoRoot, branch string, ahead, behind int, changes []gitChange, errText string) {
	return false, "", "", 0, 0, nil, "Git is only supported on Windows builds"
}
