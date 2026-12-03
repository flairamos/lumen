package app

import (
	"fmt"
	"strings"
	"testing"
)

// BenchmarkGoSyntaxTokens gives the syntax pass a baseline at editor-scale and
// large-file-scale line counts. The editor must stay under a few milliseconds
// per keystroke; keeping this benchmark visible makes regressions obvious.
func BenchmarkGoSyntaxTokens(b *testing.B) {
	for _, lines := range []int{1000, 10000} {
		lines := lines
		b.Run(fmt.Sprintf("%d_lines", lines), func(b *testing.B) {
			var src strings.Builder
			src.WriteString("package main\n\nimport \"fmt\"\n\n")
			for i := 0; i < lines; i++ {
				fmt.Fprintf(&src, "func f%d(x int) int { y := x + %d; fmt.Println(y); return y }\n", i, i)
			}
			text := src.String()
			b.SetBytes(int64(len(text)))
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				_ = goSyntaxTokens(text)
			}
		})
	}
}
