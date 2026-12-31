package index

import (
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
