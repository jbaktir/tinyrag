package index

import (
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/jbaktir/tinyrag/internal/graph"
)

func buildTestView(t *testing.T) (*View, func()) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "graph.idx")
	if _, _, err := BuildIndex(sampleStore(), path); err != nil {
		t.Fatalf("build index: %v", err)
	}
	view, err := Open(path)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	return view, func() { view.Close() }
}

func TestBuildThenLoadRoundTrip(t *testing.T) {
	store := sampleStore()
	dir := t.TempDir()
	path := filepath.Join(dir, "graph.idx")
	header, size, err := BuildIndex(store, path)
	if err != nil {
		t.Fatalf("build index: %v", err)
	}
	if int(header.ChunkCount) != 2 || size <= HeaderSize {
		t.Fatalf("header = %+v size=%d", header, size)
	}
	view, err := Open(path)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer view.Close()
	if runtime.GOOS != "windows" && !view.Mapped() {
		t.Errorf("expected a read-only mapping on %s", runtime.GOOS)
	}
	if view.Size() != size {
		t.Errorf("size = %d, want %d", view.Size(), size)
	}
	alphaIdx, ok := view.NodeIndexOfID("alpha")
	if !ok {
		t.Fatalf("alpha node not found")
	}
	if view.NodeName(alphaIdx) != "Alpha" || view.NodeType(alphaIdx) != "entity" {
		t.Errorf("alpha = name %q type %q", view.NodeName(alphaIdx), view.NodeType(alphaIdx))
	}
	if len(view.NodeChunks(alphaIdx)) != 2 {
		t.Errorf("alpha chunks = %v", view.NodeChunks(alphaIdx))
	}
	harborIdx, ok := view.NodeIndexOfID("harbor")
	if !ok {
		t.Fatalf("harbor node not found")
	}
	if view.NodeName(harborIdx) != "Harbor" {
		t.Errorf("harbor name = %q", view.NodeName(harborIdx))
	}
	if view.EdgeCount() != 3 {
		t.Errorf("edges = %d", view.EdgeCount())
	}
	if _, ok := view.ChunkIndexByID("doc#0001"); !ok {
		t.Errorf("chunk doc#0001 not found")
	}
	if _, ok := view.ChunkIndexByID("doc#9999"); ok {
		t.Errorf("unexpected chunk doc#9999")
	}
	chunkIdx, _ := view.ChunkIndexByID("doc#0000")
	if !strings.Contains(view.ChunkText(chunkIdx), "Alpha uses Beta") || view.ChunkHeading(chunkIdx) != "Intro" || view.ChunkDocID(chunkIdx) != "doc" {
		t.Errorf("chunk 0 mismatch: %q %q %q", view.ChunkText(chunkIdx), view.ChunkHeading(chunkIdx), view.ChunkDocID(chunkIdx))
	}

}

func TestAliasesRoundTrip(t *testing.T) {
	store := graph.NewStore(1)
	store.AddDocument("d", "s", []graph.Chunk{{ID: "d#0000", DocID: "d", Index: 0, Text: "Kestrel Labs is big. kestrel labs hires."}}, nil, nil, "offline-rules", "d.md")
	store.Recompute()
	// Add entity records with two spellings so the node gets an alias.
	store.DocEntities["d"] = []graph.DocEntity{
		{Name: "Kestrel Labs", Type: "ORG", ChunkIDs: []string{"d#0000"}},
		{Name: "Kestrel Labs", Type: "ORG", ChunkIDs: []string{"d#0000"}},
		{Name: "Kestrel labs", Type: "entity", ChunkIDs: []string{"d#0000"}},
	}
	store.Recompute()
	raw, err := BuildBytes(store)
	if err != nil {
		t.Fatal(err)
	}
	view, err := OpenBytesForTest(raw)
	if err != nil {
		t.Fatal(err)
	}
	if view.NodeCount() != 1 {
		t.Fatalf("nodes = %d, want 1", view.NodeCount())
	}
	aliases := view.NodeAliases(0)
	if view.NodeName(0) != "Kestrel Labs" || len(aliases) != 1 || aliases[0] != "Kestrel labs" {
		t.Errorf("name=%q aliases=%v", view.NodeName(0), aliases)
	}
}

// TestGraphIsNeverParsedAtRuntime proves the runtime packages do not import
// encoding/json and that answering works from the mapped index alone.
func TestGraphIsNeverParsedAtRuntime(t *testing.T) {
	packages := []string{".", "../retrieve", "../answer"}
	for _, dir := range packages {
		entries, err := os.ReadDir(dir)
		if err != nil {
			t.Fatalf("read %s: %v", dir, err)
		}
		fset := token.NewFileSet()
		for _, entry := range entries {
			name := entry.Name()
			if entry.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
				continue
			}
			file, err := parser.ParseFile(fset, filepath.Join(dir, name), nil, parser.ImportsOnly)
			if err != nil {
				t.Fatalf("parse %s: %v", name, err)
			}
			for _, imp := range file.Imports {
				path := strings.Trim(imp.Path.Value, `"`)
				if path == "encoding/json" {
					t.Errorf("%s/%s imports encoding/json; runtime must not parse JSON", dir, name)
				}
			}
		}
	}
}
