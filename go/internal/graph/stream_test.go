package graph

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func sampleStreamStore(t *testing.T) string {
	t.Helper()
	store := NewStore(42)
	store.AddDocument("d1", "s1",
		[]Chunk{{ID: "d1#0000", DocID: "d1", Index: 0, Heading: "Intro", Text: "Alpha uses Beta."}},
		[]DocEntity{{Name: "Alpha", Type: "entity", ChunkIDs: []string{"d1#0000"}}, {Name: "Beta", Type: "entity", ChunkIDs: []string{"d1#0000"}}},
		[]DocRelation{{Source: "Alpha", Type: "USES", Target: "Beta", ChunkID: "d1#0000", Evidence: "Alpha uses Beta."}},
		"offline-rules", "d1.md")
	store.AddDocument("d2", "s2",
		[]Chunk{{ID: "d2#0000", DocID: "d2", Index: 0, Heading: "Ops", Text: "Beta runs in Harbor."}},
		[]DocEntity{{Name: "Beta", Type: "entity", ChunkIDs: []string{"d2#0000"}}},
		[]DocRelation{{Source: "Beta", Type: "RUNS_IN", Target: "Harbor", ChunkID: "d2#0000", Evidence: "Beta runs in Harbor."}},
		"offline-rules", "d2.md")
	path := filepath.Join(t.TempDir(), "store.json")
	if err := store.Save(path); err != nil {
		t.Fatalf("save: %v", err)
	}
	return path
}

func TestLoadForIndexStreamsChunksNodesEdges(t *testing.T) {
	path := sampleStreamStore(t)
	partial, err := LoadForIndex(path)
	if err != nil {
		t.Fatalf("LoadForIndex: %v", err)
	}
	if len(partial.Documents) != 2 {
		t.Fatalf("documents = %d, want 2", len(partial.Documents))
	}
	if got := partial.Documents["d1"].Chunks[0].Text; got != "Alpha uses Beta." {
		t.Errorf("chunk text = %q", got)
	}
	if len(partial.Nodes) != 3 || len(partial.Edges) != 2 || partial.Seed != 42 {
		t.Errorf("nodes=%d edges=%d seed=%d", len(partial.Nodes), len(partial.Edges), partial.Seed)
	}
	// Per-document entity/relation records are skipped, not decoded.
	if len(partial.DocEntities) != 0 || len(partial.DocRelations) != 0 {
		t.Errorf("stream load kept per-document records: %d %d", len(partial.DocEntities), len(partial.DocRelations))
	}
}

func TestLoadForCommunitiesSkipsDocuments(t *testing.T) {
	path := sampleStreamStore(t)
	partial, err := LoadForCommunities(path)
	if err != nil {
		t.Fatalf("LoadForCommunities: %v", err)
	}
	if len(partial.Documents) != 0 {
		t.Errorf("documents = %d, want 0", len(partial.Documents))
	}
	if len(partial.Nodes) != 3 || len(partial.Edges) != 2 {
		t.Errorf("nodes=%d edges=%d", len(partial.Nodes), len(partial.Edges))
	}
}

func TestWriteCommunitiesRewritesStream(t *testing.T) {
	path := sampleStreamStore(t)
	before, err := LoadStore(path)
	if err != nil {
		t.Fatalf("load before: %v", err)
	}
	before.Summaries["0"] = &Summary{Community: 0, Text: "old summary", Method: "offline"}
	if err := before.Save(path); err != nil {
		t.Fatalf("save with summary: %v", err)
	}
	communities := Communities{
		Algorithm: "louvain", Seed: 42, Resolution: 1.0, Modularity: 0.5, Levels: 1,
		Assignments: map[string]int{"alpha": 0, "beta": 0, "harbor": 1},
		Members:     map[string][]string{"0": {"alpha", "beta"}, "1": {"harbor"}},
	}
	if err := WriteCommunities(path, communities); err != nil {
		t.Fatalf("WriteCommunities: %v", err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !json.Valid(raw) {
		t.Fatalf("rewritten store is not valid JSON")
	}
	if strings.Contains(string(raw), "old summary") {
		t.Errorf("old summary survived community rewrite")
	}
	after, err := LoadStore(path)
	if err != nil {
		t.Fatalf("load after: %v", err)
	}
	if len(after.Documents) != len(before.Documents) || len(after.DocEntities) != len(before.DocEntities) || len(after.DocRelations) != len(before.DocRelations) || len(after.Nodes) != len(before.Nodes) || len(after.Edges) != len(before.Edges) {
		t.Errorf("graph records changed during community rewrite")
	}
	if after.Documents["d1"].Chunks[0].Text != "Alpha uses Beta." {
		t.Errorf("chunk text changed: %q", after.Documents["d1"].Chunks[0].Text)
	}
	if after.Communities.Algorithm != "louvain" || after.Communities.Modularity != 0.5 || len(after.Communities.Members["0"]) != 2 {
		t.Errorf("communities not saved: %+v", after.Communities)
	}
	if len(after.Summaries) != 0 {
		t.Errorf("summaries should be cleared: %v", after.Summaries)
	}
}

func TestSkipJSONValue(t *testing.T) {
	decoder := json.NewDecoder(strings.NewReader(`{"skip":{"x":[1,{"y":null},true,"s"]},"keep":7}`))
	if _, err := decoder.Token(); err != nil {
		t.Fatal(err)
	}
	key, err := decoder.Token()
	if err != nil || key != "skip" {
		t.Fatalf("key = %v err = %v", key, err)
	}
	if err := SkipJSONValue(decoder); err != nil {
		t.Fatalf("skip: %v", err)
	}
	key, err = decoder.Token()
	if err != nil || key != "keep" {
		t.Fatalf("next key = %v err = %v", key, err)
	}
	var value int
	if err := decoder.Decode(&value); err != nil || value != 7 {
		t.Fatalf("value = %d err = %v", value, err)
	}
}
