package app

import (
	"context"
	"strings"
	"testing"
)

func TestRunQualityToolsCancelled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, note := runQualityTools(ctx, t.TempDir(), "")
	if !strings.Contains(note, "超时或已取消") {
		t.Fatalf("note = %q, want cancellation note", note)
	}
}
