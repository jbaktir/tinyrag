package pipeline

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jbaktir/tinyrag/internal/answer"
	"github.com/jbaktir/tinyrag/internal/graph"
	"github.com/jbaktir/tinyrag/internal/index"
	"github.com/jbaktir/tinyrag/internal/retrieve"
)

func TestUnicodeLengthChangingDocIngestAndSearch(t *testing.T) {
	dir := t.TempDir()
	corpus := filepath.Join(dir, "corpus")
	if err := os.MkdirAll(corpus, 0o755); err != nil {
		t.Fatal(err)
	}
	// U+0130 (expands under lowercasing), U+2126 and U+FB01 (shrink), U+01F0
	// (already lowercase with combining mark), all before a late entity in the
	// same paragraph so mixed original/lowercased offsets would panic.
	special := strings.Repeat("İ", 5) + " " + strings.Repeat("Ω", 60) + " " + strings.Repeat("ﬁ", 10) + " ǰǰǰǰǰǰǰ ǰǰǰǰ"
	body := "İstanbul ﬁnance ǰob Ω notes.\n\n" + special + ". Acme Labs uses Orbit for İstanbul ﬁnance. ǰob ﬁnance Ω notes İstanbul.\n"
	if err := os.WriteFile(filepath.Join(corpus, "unicode.md"), []byte("# Unicode notes\n\n"+body), 0o644); err != nil {
		t.Fatal(err)
	}
	storePath := filepath.Join(dir, "store.json")
	report, err := IngestCorpus(corpus, storePath, Options{})
	if err != nil {
		t.Fatalf("ingest: %v", err)
	}
	if report.ChunksAdded == 0 {
		t.Fatalf("no chunks ingested")
	}
	store, err := graph.LoadForIndex(storePath)
	if err != nil {
		t.Fatalf("load store: %v", err)
	}
	expected := []string{
		"İstanbul ﬁnance ǰob Ω notes.",
		"Acme Labs uses Orbit for İstanbul ﬁnance. ǰob ﬁnance Ω notes İstanbul.",
		special + ". Acme Labs uses Orbit for İstanbul ﬁnance.",
	}
	seen := map[string]bool{}
	for _, chunk := range store.AllChunks() {
		for _, text := range expected {
			if chunk.Text == text || strings.Contains(chunk.Text, text) {
				seen[text] = true
			}
		}
	}
	for _, text := range expected {
		if !seen[text] {
			t.Errorf("chunk text changed or missing: %q", text)
		}
	}
	raw, err := index.BuildBytes(store)
	if err != nil {
		t.Fatalf("build bytes: %v", err)
	}
	view, err := index.OpenBytesForTest(raw)
	if err != nil {
		t.Fatalf("open index: %v", err)
	}
	defer view.Close()
	for _, chunk := range store.AllChunks() {
		ci, ok := view.ChunkIndexByID(chunk.ID)
		if !ok {
			t.Fatalf("chunk %s missing from index", chunk.ID)
		}
		if view.ChunkText(ci) != chunk.Text {
			t.Errorf("index chunk text changed for %s:\n got %q\nwant %q", chunk.ID, view.ChunkText(ci), chunk.Text)
		}
	}
	ret := retrieve.Retrieve(view, "Acme Labs uses Orbit finance", retrieve.DefaultOptions())
	if len(ret.Evidence) == 0 {
		t.Fatalf("search returned no evidence")
	}
	found := false
	for _, item := range ret.Evidence {
		if strings.Contains(item.Text, "Acme Labs uses Orbit for İstanbul ﬁnance.") {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("search did not return the unicode chunk: %+v", ret.Evidence)
	}
	result, err := answer.Question(view, "Which labs uses Orbit for finance?", "offline", nil, answer.DefaultOptions())
	if err != nil {
		t.Fatalf("answer: %v", err)
	}
	if result.Abstained {
		t.Fatalf("search abstained on unicode document")
	}
	if !strings.Contains(result.Answer, "İstanbul ﬁnance") {
		t.Errorf("answer = %q, want exact unicode text preserved", result.Answer)
	}
}
