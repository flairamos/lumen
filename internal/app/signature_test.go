package app

import (
	"strings"
	"testing"

	"lumen/internal/lsp"
)

func TestFormatSignatureHelp(t *testing.T) {
	help := &lsp.SignatureHelp{Signatures: []lsp.SignatureInformation{{
		Label: "func Println(a ...any) (n int, err error)",
	}}}
	text := formatSignatureHelp(help)
	if !strings.Contains(text, "Println") || !strings.Contains(text, "int") {
		t.Fatalf("formatted signature = %q", text)
	}
	if formatSignatureHelp(nil) != "" {
		t.Fatal("nil signature help should format as empty")
	}
}
