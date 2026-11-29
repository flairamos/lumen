//go:build !windows

package main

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
