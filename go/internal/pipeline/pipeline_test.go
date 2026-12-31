package pipeline

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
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

// TestFreshFixtureMatchesV02Bytes pins the fixture ingest output to the bytes
// produced before streaming, so the streaming rewrite stays byte-identical.
func TestFreshFixtureMatchesV02Bytes(t *testing.T) {
	dir := t.TempDir()
	storePath := filepath.Join(dir, "store.json")
	corpus := filepath.Join("..", "..", "..", "corpus")
	if _, err := IngestCorpus(corpus, storePath, Options{}); err != nil {
		t.Fatalf("ingest: %v", err)
	}
	raw, err := os.ReadFile(storePath)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(raw)
	got := hex.EncodeToString(sum[:])
	const want = "043c92b28db75136d667c9d4c7790879922147d50fee3a80a88f43fb7dd13aeb"
	if got != want {
		t.Fatalf("fixture store sha256 = %s, want %s", got, want)
	}
	if strings.Contains(string(raw), `"communities": {`) == false {
		t.Fatalf("store missing communities section")
	}
}

func TestUnchangedRerunKeepsCommunities(t *testing.T) {
	dir := t.TempDir()
	corpus := filepath.Join("..", "..", "..", "corpus")
	storePath := filepath.Join(dir, "store.json")
	if _, err := IngestCorpus(corpus, storePath, Options{}); err != nil {
		t.Fatal(err)
	}
	store, err := graph.LoadStore(storePath)
	if err != nil {
		t.Fatal(err)
	}
	store.Communities = graph.Communities{
		Algorithm: "louvain", Seed: 42, Resolution: 1, Modularity: 0.25, Levels: 1,
		Assignments: map[string]int{"orbit": 0}, Members: map[string][]string{"0": {"orbit"}},
	}
	store.Summaries = map[string]*graph.Summary{"0": {Community: 0, Text: "summary", Method: "offline", Nodes: []string{"orbit"}, Chunks: []string{"orbit#0000"}}}
	if err := store.Save(storePath); err != nil {
		t.Fatal(err)
	}
	report, err := IngestCorpus(corpus, storePath, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if len(report.Skipped) != 5 || len(report.Added)+len(report.Updated)+len(report.Removed) != 0 {
		t.Fatalf("report = %+v", report)
	}
	after, err := graph.LoadStore(storePath)
	if err != nil {
		t.Fatal(err)
	}
	if after.Communities.Algorithm != "louvain" || len(after.Summaries) != 1 {
		t.Errorf("unchanged rerun lost meta: communities=%+v summaries=%v", after.Communities, after.Summaries)
	}
}
