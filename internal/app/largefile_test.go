package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/oligo/gvcode"
)

func TestInspectTextShape(t *testing.T) {
	shape := inspectText("a\nbb\nccc\n")
	if shape.lines != 4 || shape.longest != 3 || shape.bytes != 9 {
		t.Fatalf("shape = %+v, want lines=4 longest=3 bytes=9", shape)
	}
	if needsLargeFileView(shape, shape.bytes) {
		t.Fatal("small text should not need the virtual viewer")
	}

	var b strings.Builder
	for i := 0; i < maxEditorLines+10; i++ {
		b.WriteString("func f() {}\n")
	}
	big := inspectText(b.String())
	if !needsLargeFileView(big, big.bytes) {
		t.Fatal("line limit did not trigger the virtual viewer")
	}
	if !needsLargeFileView(textShape{lines: 1, longest: maxEditorLineRunes + 1}, 10) {
		t.Fatal("long-line limit did not trigger the virtual viewer")
	}
}

func TestLargeFileIndexReadAndCopy(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "crlf.txt")
	if err := os.WriteFile(path, []byte("one\r\ntwo\nthree"), 0o644); err != nil {
		t.Fatal(err)
	}
	lf, err := openLargeFile(path)
	if err != nil {
		t.Fatal(err)
	}
	defer lf.Close()
	if got := lf.LineCount(); got != 3 {
		t.Fatalf("LineCount = %d, want 3", got)
	}
	if got := lf.lineAt(0); got != "one" {
		t.Fatalf("lineAt(0) = %q, want one", got)
	}
	if got := lf.lineAt(2); got != "three" {
		t.Fatalf("lineAt(2) = %q, want three", got)
	}
	text, lines, err := lf.copyLines(0, 1)
	if err != nil || lines != 2 {
		t.Fatalf("copyLines = %q, %d, %v", text, lines, err)
	}
	if text != "one\ntwo\n" {
		t.Fatalf("copyLines text = %q", text)
	}
}

func TestLargeFileTruncatesDisplayLine(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "long.txt")
	long := strings.Repeat("x", 5000)
	if err := os.WriteFile(path, []byte(long+"\nshort\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	lf, err := openLargeFile(path)
	if err != nil {
		t.Fatal(err)
	}
	defer lf.Close()
	if got := lf.lineAt(0); len([]rune(got)) > largeDisplayRunes+1 || !strings.HasSuffix(got, "…") {
		t.Fatalf("display line not capped: runes=%d suffix=%q", len([]rune(got)), got[len(got)-3:])
	}
	if got := lf.lineAt(1); got != "short" {
		t.Fatalf("lineAt(1) = %q", got)
	}
}

func TestLargeFileDisplayLineCacheIsBounded(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "cache.txt")
	var b strings.Builder
	for i := 0; i < largeLineCache+200; i++ {
		b.WriteString("line\n")
	}
	if err := os.WriteFile(path, []byte(b.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	lf, err := openLargeFile(path)
	if err != nil {
		t.Fatal(err)
	}
	defer lf.Close()
	for i := 0; i < lf.LineCount(); i++ {
		if got := lf.lineAt(i); got != "line" {
			t.Fatalf("lineAt(%d) = %q", i, got)
		}
	}
	if len(lf.lines) > largeLineCache {
		t.Fatalf("line cache grew to %d, cap %d", len(lf.lines), largeLineCache)
	}
}

func TestLargeFileBackgroundIndex(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "huge.txt")
	line := strings.Repeat("x", 62) + "\n"
	content := strings.Repeat(line, (largeAsyncIndexBytes/len(line))+1024)
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	a := newHeadlessApp()
	a.settings = defaultSettings()
	a.root = dir
	tab := a.openFile(path)
	if tab == nil || tab.Large == nil {
		t.Fatal("large file did not open")
	}
	defer tab.Large.Close()
	if !tab.Large.indexing {
		t.Fatal("huge file should index in the background")
	}
	select {
	case res := <-a.largeCh:
		a.handleLargeIndexResult(res)
	case <-time.After(10 * time.Second):
		t.Fatal("timed out waiting for background index")
	}
	if tab.Large.indexing || tab.Large.indexErr != nil {
		t.Fatalf("indexing=%v err=%v", tab.Large.indexing, tab.Large.indexErr)
	}
	if tab.TotalLines == 0 || tab.Large.file.LineCount() != tab.TotalLines {
		t.Fatalf("lines=%d viewer=%d", tab.TotalLines, tab.Large.file.LineCount())
	}
}

func TestOpenLargeFileUsesVirtualViewer(t *testing.T) {
	dir := t.TempDir()
	var b strings.Builder
	for i := 0; i < maxEditorLines+500; i++ {
		b.WriteString("func f() {}\n")
	}
	path := filepath.Join(dir, "big.go")
	if err := os.WriteFile(path, []byte(b.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	before, _ := os.ReadFile(path)

	a := newHeadlessApp()
	a.settings = defaultSettings()
	a.root = dir
	tab := a.openFile(path)
	if tab == nil {
		t.Fatal("openFile returned nil")
	}
	defer tab.Large.Close()
	if tab.Large == nil || !tab.Preview {
		t.Fatalf("Large=%v Preview=%v, want a virtual viewer", tab.Large, tab.Preview)
	}
	if tab.Editor.Mode() != gvcode.ModeReadOnly {
		t.Fatal("virtual viewer tab should also be read-only")
	}
	if tab.TotalLines != maxEditorLines+500 {
		t.Fatalf("TotalLines = %d, want %d", tab.TotalLines, maxEditorLines+500)
	}
	if tab.Large.file.LineCount() != tab.TotalLines {
		t.Fatalf("viewer LineCount = %d", tab.Large.file.LineCount())
	}
	if tab.Markers != nil || tab.Scan != nil {
		t.Fatal("virtual viewer should not expose run markers or parser diagnostics")
	}

	a.saveActive()
	after, _ := os.ReadFile(path)
	if string(after) != string(before) {
		t.Fatal("saving a virtual viewer modified the original file")
	}
	if got := tab.Large.file.lineAt(10); got != "func f() {}" {
		t.Fatalf("viewer line 10 = %q", got)
	}
}
