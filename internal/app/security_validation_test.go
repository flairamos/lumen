package app

import (
	"os"
	"path/filepath"
	"testing"
)

func TestIsNetworkPath(t *testing.T) {
	for _, p := range []string{`\\server\share\file.go`, `//server/share/file.go`} {
		if !isNetworkPath(p) {
			t.Errorf("isNetworkPath(%q) = false", p)
		}
	}
	for _, p := range []string{`C:\repo\file.go`, `/tmp/repo/file.go`, `file.go`} {
		if isNetworkPath(p) {
			t.Errorf("isNetworkPath(%q) = true", p)
		}
	}
}

func TestIsReservedDeviceName(t *testing.T) {
	for _, name := range []string{"CON", "con.txt", "NUL", "aux.go", "COM1", "lpt9.log"} {
		if !isReservedDeviceName(name) {
			t.Errorf("isReservedDeviceName(%q) = false", name)
		}
	}
	for _, name := range []string{"console.go", "com0", "com10", "null.go", "main.go"} {
		if isReservedDeviceName(name) {
			t.Errorf("isReservedDeviceName(%q) = true", name)
		}
	}
}

func TestPathInsideRootResolved(t *testing.T) {
	root := t.TempDir()
	a := newHeadlessApp()
	a.root = root
	if err := os.WriteFile(filepath.Join(root, "main.go"), []byte("package main\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if !a.pathInsideRootResolved(filepath.Join(root, "main.go")) {
		t.Fatal("workspace file was rejected")
	}
	if a.pathInsideRootResolved(filepath.Join(filepath.Dir(root), "outside.go")) {
		t.Fatal("outside path was accepted")
	}
}
