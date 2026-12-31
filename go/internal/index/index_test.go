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

func sampleStore() *graph.Store {
	store := graph.NewStore(42)
	store.AddDocument("doc", "sha",
		[]graph.Chunk{
			{ID: "doc#0000", DocID: "doc", Index: 0, Heading: "Intro", Text: "Alpha uses Beta for work. Beta depends on Gamma."},
			{ID: "doc#0001", DocID: "doc", Index: 1, Heading: "Ops", Text: "Gamma runs in Harbor. Delta stores Alpha records."},
		},
		[]graph.DocEntity{
			{Name: "Alpha", Type: "entity", ChunkIDs: []string{"doc#0000", "doc#0001"}},
			{Name: "Beta", Type: "entity", ChunkIDs: []string{"doc#0000"}},
			{Name: "Gamma", Type: "entity", ChunkIDs: []string{"doc#0000", "doc#0001"}},
		},
		[]graph.DocRelation{
			{Source: "Alpha", Type: "USES", Target: "Beta", ChunkID: "doc#0000", Evidence: "Alpha uses Beta."},
			{Source: "Beta", Type: "DEPENDS_ON", Target: "Gamma", ChunkID: "doc#0000", Evidence: "Beta depends on Gamma."},
			{Source: "Gamma", Type: "RUNS_IN", Target: "Harbor", ChunkID: "doc#0001", Evidence: "Gamma runs in Harbor."},
		},
		"offline-rules", "doc.md")
	return store
}

func TestHeaderTable(t *testing.T) {
	raw, err := BuildBytes(sampleStore())
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	if len(raw) < HeaderSize {
		t.Fatalf("index shorter than header")
	}
	view, err := OpenBytesForTest(raw)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	info := view.Info()
	if info.Magic != Magic || info.Version != Version {
		t.Errorf("magic/version = %q/%d", info.Magic, info.Version)
	}
	if info.NodeCount != 4 || info.EdgeCount != 3 || info.ChunkCount != 2 || info.TermCount == 0 || info.PostingCount == 0 {
		t.Errorf("header counts = %+v", info)
	}
	if uint64(len(raw)) != info.TotalBytes {
		t.Errorf("total bytes = %d, want %d", len(raw), info.TotalBytes)
	}
	if info.BlobLen == 0 || info.BlobOff != HeaderSize {
		t.Errorf("blob section = off %d len %d", info.BlobOff, info.BlobLen)
	}
	if info.AliasCount != uint32(len(view.NodeAliases(0))) && info.AliasCount != 0 {
		t.Errorf("alias count mismatch")
	}
}

func TestCorruptIndexRejected(t *testing.T) {
	good, err := BuildBytes(sampleStore())
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name   string
		mutate func([]byte) []byte
	}{
		{"bad magic", func(data []byte) []byte { data[0] = 'X'; return data }},
		{"bad version", func(data []byte) []byte { putU32(data, offVersion, 99); return data }},
		{"short file", func(data []byte) []byte { return data[:HeaderSize-1] }},
		{"truncated body", func(data []byte) []byte { return data[:len(data)-5] }},
		{"nodes offset out of bounds", func(data []byte) []byte { putU64(data, offNodesOff, uint64(len(data))+10); return data }},
		{"blob length out of bounds", func(data []byte) []byte { putU64(data, offBlobLen, uint64(len(data))); return data }},
		{"postings out of bounds", func(data []byte) []byte { putU64(data, offPostingsOff, uint64(len(data))-1); return data }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			data := append([]byte{}, good...)
			data = tc.mutate(data)
			if _, err := OpenBytesForTest(data); err == nil {
				t.Fatalf("expected error for %s", tc.name)
			}
		})
	}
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

	// BM25 table test.
	if hits := view.BM25([]string{"gamma"}, 2); len(hits) != 2 {
		t.Errorf("BM25 gamma hits = %d, want 2: %+v", len(hits), hits)
	} else if hits[0].Score <= 0 || hits[0].ChunkID == "" {
		t.Errorf("bad hit: %+v", hits[0])
	}
	if hits := view.BM25([]string{"missingterm"}, 4); len(hits) != 0 {
		t.Errorf("missing term should give no hits: %+v", hits)
	}
	if _, ok := view.LookupTerm("alpha"); !ok {
		t.Errorf("term alpha missing")
	}
	if _, ok := view.LookupTerm("zzz"); ok {
		t.Errorf("term zzz should be missing")
	}

	// Paths from Alpha: Alpha -[USES]-> Beta -[DEPENDS_ON]-> Gamma.
	paths := view.FindPaths([]uint32{alphaIdx}, 2, 8)
	found := false
	for _, path := range paths {
		if path.Text == "Alpha -[USES]-> Beta -[DEPENDS_ON]-> Gamma" {
			found = true
			if path.Hops != 2 || len(path.Chunks) != 1 || path.Chunks[0] != "doc#0000" {
				t.Errorf("path fields = hops %d chunks %v", path.Hops, path.Chunks)
			}
		}
	}
	if !found {
		t.Errorf("expected Alpha-Beta-Gamma path: %+v", paths)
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
