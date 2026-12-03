package app

import (
	"os"
	"path/filepath"
	"testing"
)

func TestRotateCrashLog(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "crash.log")
	if err := os.WriteFile(path, make([]byte, crashLogMaxSize+1), 0o600); err != nil {
		t.Fatal(err)
	}
	rotateCrashLog(path)
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("oversized log was not renamed: %v", err)
	}
	if info, err := os.Stat(path + ".old"); err != nil || info.Size() != crashLogMaxSize+1 {
		t.Fatalf("rotated log = %v, %v", info, err)
	}
	if err := os.WriteFile(path, []byte("small"), 0o600); err != nil {
		t.Fatal(err)
	}
	rotateCrashLog(path)
	if info, err := os.Stat(path); err != nil || info.Size() != 5 {
		t.Fatalf("small log rotated unexpectedly: %v, %v", info, err)
	}
}
