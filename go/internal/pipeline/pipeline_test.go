package pipeline

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/jbaktir/tinyrag/internal/graph"
)

func TestIncrementalIngest(t *testing.T) {
	dir := t.TempDir()
	corpusDir := filepath.Join(dir, "corpus")
	if err := os.MkdirAll(corpusDir, 0o755); err != nil {
		t.Fatal(err)
	}
	storePath := filepath.Join(dir, "store.json")
	write := func(name, text string) {
		if err := os.WriteFile(filepath.Join(corpusDir, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("a.md", "# A\n\nAlpha uses Beta.\n")
	write("b.md", "# B\n\nBeta leads Gamma.\n")

	report, err := IngestCorpus(corpusDir, storePath, Options{})
	if err != nil {
		t.Fatalf("first ingest: %v", err)
	}
	if len(report.Added) != 2 || len(report.Skipped) != 0 {
		t.Fatalf("first ingest added=%v skipped=%v", report.Added, report.Skipped)
	}
	store, err := graph.LoadStore(storePath)
	if err != nil {
		t.Fatal(err)
	}
	if len(store.Documents) != 2 || len(store.Nodes) != 3 || len(store.Edges) != 2 {
		t.Fatalf("store stats: %+v", store.Stats())
	}

	report, err = IngestCorpus(corpusDir, storePath, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if len(report.Skipped) != 2 || len(report.Added) != 0 || report.ChunksAdded != 0 {
		t.Fatalf("second ingest should skip all: %+v", report)
	}

	write("a.md", "# A\n\nAlpha uses Beta and Delta.\n")
	report, err = IngestCorpus(corpusDir, storePath, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if len(report.Updated) != 1 || report.Updated[0] != "a" || len(report.Skipped) != 1 || report.Skipped[0] != "b" {
		t.Fatalf("third ingest: updated=%v skipped=%v", report.Updated, report.Skipped)
	}

	if err := os.Remove(filepath.Join(corpusDir, "b.md")); err != nil {
		t.Fatal(err)
	}
	report, err = IngestCorpus(corpusDir, storePath, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if len(report.Removed) != 1 || report.Removed[0] != "b" {
		t.Fatalf("fourth ingest removed=%v", report.Removed)
	}
	store, err = graph.LoadStore(storePath)
	if err != nil {
		t.Fatal(err)
	}
	if len(store.Documents) != 1 || store.Documents["a"] == nil {
		t.Fatalf("documents after remove: %v", store.Documents)
	}
	if store.Nodes["gamma"] != nil {
		t.Errorf("gamma from removed document should be gone")
	}
}
