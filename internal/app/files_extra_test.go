package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestWriteFileAtomic(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "main.go")
	if err := writeFileAtomic(path, []byte("package main\n")); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil || string(data) != "package main\n" {
		t.Fatalf("read = %q, %v", data, err)
	}
	entries, _ := os.ReadDir(dir)
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), ".lumen-save-") {
			t.Fatalf("temporary save file left behind: %s", entry.Name())
		}
	}
}

func TestLooksBinary(t *testing.T) {
	if looksBinary([]byte("package main\n")) {
		t.Fatal("text was classified as binary")
	}
	if !looksBinary([]byte("GIF89a\x00\x01")) {
		t.Fatal("NUL-containing data was not classified as binary")
	}
	// GBK text has no NUL and must remain openable.
	if looksBinary([]byte{0xc4, 0xe3, 0xba, 0xc3}) {
		t.Fatal("non-UTF-8 text was classified as binary")
	}
}
