package convert

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestBriefDocumentCreatesMinimumBundle(t *testing.T) {
	dir := t.TempDir()
	r, err := BuildMarkdownBundle("solo contenido", "brief.md", dir, time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Units) != 1 || r.Units[0].Filename != "documento.md" {
		t.Fatalf("unexpected units: %#v", r.Units)
	}
	if _, err := ValidateBundle(dir); err != nil {
		t.Fatalf("bundle should be valid: %v", err)
	}
}
func TestStructuredDocumentPreservesOrder(t *testing.T) {
	dir := t.TempDir()
	r, err := BuildMarkdownBundle("# Inicio\nuno\n## Detalle\ndos\n# Cierre\ntres", "structured.md", dir, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Units) != 3 {
		t.Fatalf("got %d units", len(r.Units))
	}
	index, err := os.ReadFile(filepath.Join(dir, "index.md"))
	if err != nil {
		t.Fatal(err)
	}
	text := string(index)
	if strings.Index(text, "Inicio") > strings.Index(text, "Detalle") || strings.Index(text, "Detalle") > strings.Index(text, "Cierre") {
		t.Fatalf("index order changed: %s", text)
	}
	if _, err := ValidateBundle(dir); err != nil {
		t.Fatal(err)
	}
}
func TestMissingRequiredFileInvalidatesBundle(t *testing.T) {
	dir := t.TempDir()
	if _, err := BuildMarkdownBundle("# A\ncontenido", "x.md", dir, time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(dir, "log.md")); err != nil {
		t.Fatal(err)
	}
	if _, err := ValidateBundle(dir); err == nil {
		t.Fatal("expected validation failure")
	}
}
