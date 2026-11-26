//go:build !windows

package main

func loadGitStatus(root string) (repo bool, repoRoot, branch string, changes []gitChange, errText string) {
	return false, "", "", nil, "Git is only supported on Windows builds"
}
