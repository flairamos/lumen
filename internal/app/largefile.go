package app

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"unicode/utf8"
)

// Very large files are opened in a virtual, read-only viewer. gvcode lays out
// every paragraph eagerly (it needs the full height for scrolling), and each
// laid-out line keeps its glyph slice alive. Memory grows by roughly
// 25-30 KB per line, so a 2 MB/60k-line generated file used >1.3 GB.
//
// The virtual viewer keeps only a line index and a small chunk cache, and asks
// for a line only when it is visible. Memory is therefore bounded by the index
// plus a few hundred KB of file data instead of the document's layout.
const (
	maxEditorLines     = 4000
	maxEditorBytes     = 512 << 10
	maxEditorLineRunes = 4000

	maxLargeFileBytes = 512 << 20 // refuse to index absurdly large files
	maxLargeLines     = 2 << 20   // 2M offsets ≈ 16 MB index
	largeChunkSize    = 256 << 10
	largeChunkCache   = 16
	largeLineCache    = 1024
	largeDisplayRunes = 600
	largeCopyLimit    = 8 << 20

	// Files above this size are indexed on a worker goroutine. Smaller files
	// are cheap to index synchronously and keep openFile simple for tests.
	largeAsyncIndexBytes = 4 << 20
)

var errLargeCopy = errors.New("selection is too large to copy")

// textShape is the cheap one-pass metadata used to decide whether a file can be
// opened in the normal editor.
type textShape struct {
	lines   int
	longest int // longest line in runes
	bytes   int
}

func inspectText(text string) textShape {
	shape := textShape{lines: 1, bytes: len(text)}
	lineRunes := 0
	for _, r := range text {
		if r == '\n' {
			shape.lines++
			if lineRunes > shape.longest {
				shape.longest = lineRunes
			}
			lineRunes = 0
			continue
		}
		lineRunes++
	}
	if lineRunes > shape.longest {
		shape.longest = lineRunes
	}
	return shape
}

func needsLargeFileView(shape textShape, size int) bool {
	return shape.lines > maxEditorLines ||
		size > maxEditorBytes ||
		shape.longest > maxEditorLineRunes
}

// largeFile is a lazily-read text file: a line-start index plus a bounded
// chunk cache. It is owned by the UI goroutine.
type largeFile struct {
	path    string
	f       *os.File
	size    int64
	offsets []int64
	chunks  map[int64][]byte
	order   []int64

	lines     map[int]string
	lineOrder []int
}

func openLargeFile(path string) (*largeFile, error) {
	lf, err := openLargeFileShell(path)
	if err != nil {
		return nil, err
	}
	if err := lf.index(); err != nil {
		lf.Close()
		return nil, err
	}
	return lf, nil
}

// openLargeFileShell opens the file and applies the size limit without reading
// or indexing it. The caller either indexes synchronously or hands the file to
// the background indexer.
func openLargeFileShell(path string) (*largeFile, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	st, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return nil, err
	}
	if st.Size() > maxLargeFileBytes {
		_ = f.Close()
		return nil, errors.New("文件超过 512 MB，暂不支持预览")
	}
	return &largeFile{
		path:      path,
		f:         f,
		size:      st.Size(),
		chunks:    make(map[int64][]byte, largeChunkCache),
		lines:     make(map[int]string, largeLineCache),
		lineOrder: make([]int, 0, largeLineCache),
	}, nil
}

// index scans the file once. It keeps only one int64 per line, which is far
// cheaper than retaining the text or a shaped layout.
func (lf *largeFile) index() error {
	f := lf.f
	offsets, err := lf.scanOffsets(f)
	if err != nil {
		return err
	}
	lf.offsets = offsets
	return nil
}

func (lf *largeFile) scanOffsets(f *os.File) ([]int64, error) {
	capHint := int(lf.size/64) + 1
	if capHint < 1 {
		capHint = 1
	}
	if capHint > maxLargeLines {
		capHint = maxLargeLines
	}
	offsets := make([]int64, 1, capHint)
	offsets[0] = 0
	reader := bufio.NewReaderSize(f, 64<<10)
	buf := make([]byte, 64<<10)
	var off int64
	for {
		n, err := reader.Read(buf)
		for i := 0; i < n; i++ {
			if buf[i] == '\n' {
				offsets = append(offsets, off+int64(i)+1)
				if len(offsets) > maxLargeLines {
					return nil, fmt.Errorf("文件超过 %d 行，暂不支持虚拟滚动", maxLargeLines)
				}
			}
		}
		off += int64(n)
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
	}
	// A trailing newline does not create a second empty logical line.
	if len(offsets) > 1 && offsets[len(offsets)-1] == lf.size {
		offsets = offsets[:len(offsets)-1]
	}
	return offsets, nil
}

type largeIndexResult struct {
	file    *largeFile
	offsets []int64
	err     error
}

func (lf *largeFile) LineCount() int { return len(lf.offsets) }

// lineAt returns a display-safe line, capped so a pathological single line
// cannot create an enormous label. Display lines are cached because the virtual
// viewer asks for the same visible rows on every frame while scrolling.
func (lf *largeFile) lineAt(i int) string {
	if i < 0 || i >= len(lf.offsets) {
		return ""
	}
	if s, ok := lf.lines[i]; ok {
		return s
	}
	s := lf.readLineAt(i)
	if len(lf.lineOrder) >= largeLineCache {
		oldest := lf.lineOrder[0]
		// Copy down instead of re-slicing: repeated re-slices walk the backing
		// array until append forces an allocation and old entries leak along
		// the way.
		copy(lf.lineOrder, lf.lineOrder[1:])
		lf.lineOrder = lf.lineOrder[:len(lf.lineOrder)-1]
		delete(lf.lines, oldest)
	}
	lf.lines[i] = s
	lf.lineOrder = append(lf.lineOrder, i)
	return s
}

func (lf *largeFile) readLineAt(i int) string {
	start := lf.offsets[i]
	end := lf.size
	if i+1 < len(lf.offsets) {
		end = lf.offsets[i+1] - 1 // drop the newline
	}
	if end <= start {
		return ""
	}
	// Read enough for the display cap plus some UTF-8 headroom.
	n := min(end-start, int64(largeDisplayRunes*4))
	data, err := lf.readRange(start, n)
	if err != nil {
		return ""
	}
	text := string(data)
	text = strings.TrimSuffix(text, "\n")
	text = strings.TrimSuffix(text, "\r")
	if utf8.RuneCountInString(text) > largeDisplayRunes {
		count := 0
		for idx := range text {
			if count == largeDisplayRunes {
				text = text[:idx] + "…"
				break
			}
			count++
		}
	}
	return text
}

// copyLines returns the exact text of lines [from,to] (inclusive), with CRLF
// normalized to LF. The size is bounded so Ctrl+C cannot allocate a gigabyte.
func (lf *largeFile) copyLines(from, to int) (string, int, error) {
	if from < 0 {
		from = 0
	}
	if to >= len(lf.offsets) {
		to = len(lf.offsets) - 1
	}
	if to < from {
		return "", 0, nil
	}
	start := lf.offsets[from]
	end := lf.size
	if to+1 < len(lf.offsets) {
		end = lf.offsets[to+1]
	}
	if end-start > largeCopyLimit {
		return "", 0, errLargeCopy
	}
	buf := make([]byte, end-start)
	if _, err := lf.f.ReadAt(buf, start); err != nil && err != io.EOF {
		return "", 0, err
	}
	text := strings.ReplaceAll(string(buf), "\r\n", "\n")
	return text, to - from + 1, nil
}

func (lf *largeFile) readRange(off, n int64) ([]byte, error) {
	if n <= 0 {
		return nil, nil
	}
	out := make([]byte, 0, n)
	for n > 0 {
		chunkID := off / largeChunkSize
		chunk, err := lf.chunk(chunkID)
		if err != nil {
			return nil, err
		}
		begin := int(off - chunkID*largeChunkSize)
		if begin >= len(chunk) {
			return out, nil
		}
		take := min(int(n), len(chunk)-begin)
		out = append(out, chunk[begin:begin+take]...)
		off += int64(take)
		n -= int64(take)
	}
	return out, nil
}

func (lf *largeFile) chunk(id int64) ([]byte, error) {
	if data, ok := lf.chunks[id]; ok {
		return data, nil
	}
	buf := make([]byte, largeChunkSize)
	n, err := lf.f.ReadAt(buf, id*largeChunkSize)
	if err != nil && err != io.EOF {
		return nil, err
	}
	data := buf[:n]
	if len(lf.order) >= largeChunkCache {
		oldest := lf.order[0]
		// Copy down instead of re-slicing: repeated re-slices walk the backing
		// array until append forces an allocation and old entries leak along
		// the way.
		copy(lf.order, lf.order[1:])
		lf.order = lf.order[:len(lf.order)-1]
		delete(lf.chunks, oldest)
	}
	lf.chunks[id] = data
	lf.order = append(lf.order, id)
	return data, nil
}

func (lf *largeFile) Close() {
	if lf.f != nil {
		_ = lf.f.Close()
		lf.f = nil
	}
}
