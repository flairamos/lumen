package app

import "testing"

func TestTrustedReleaseAssetURL(t *testing.T) {
	good := []string{
		"https://github.com/BurntSushi/ripgrep/releases/download/14.1.1/ripgrep-14.1.1-x86_64-pc-windows-msvc.zip",
		"https://objects.githubusercontent.com/github-production-release-asset/ripgrep.zip",
	}
	for _, u := range good {
		if !trustedReleaseAssetURL(u) {
			t.Errorf("rejected %q", u)
		}
	}
	bad := []string{
		"http://github.com/BurntSushi/ripgrep/releases/download/x/rg.zip",
		"https://evil.example/rg.zip",
		"https://github.com/attacker/repo/releases/download/x/rg.zip",
		"https://api.github.com/repos/BurntSushi/ripgrep",
	}
	for _, u := range bad {
		if trustedReleaseAssetURL(u) {
			t.Errorf("accepted %q", u)
		}
	}
}
