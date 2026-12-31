package graph

import "testing"

func TestRecomputeFoldsNodesEdgesAndAliases(t *testing.T) {
	store := NewStore(42)
	store.AddDocument("doc1", "sha1",
		[]Chunk{{ID: "doc1#0000", DocID: "doc1", Index: 0, Heading: "H", Text: "Alpha uses Beta."}},
		[]DocEntity{{Name: "Alpha", Type: "entity", ChunkIDs: []string{"doc1#0000"}}, {Name: "Beta", Type: "entity", ChunkIDs: []string{"doc1#0000"}}},
		[]DocRelation{{Source: "Alpha", Type: "USES", Target: "Beta", ChunkID: "doc1#0000", Evidence: "Alpha uses Beta."}},
		"offline-rules", "doc1.md")
	store.AddDocument("doc2", "sha2",
		[]Chunk{{ID: "doc2#0000", DocID: "doc2", Index: 0, Heading: "H", Text: "alpha uses Beta again."}},
		[]DocEntity{{Name: "alpha", Type: "entity", ChunkIDs: []string{"doc2#0000"}}},
		[]DocRelation{{Source: "alpha", Type: "USES", Target: "Beta", ChunkID: "doc2#0000", Evidence: "alpha uses Beta again."}},
		"offline-rules", "doc2.md")
	if len(store.Nodes) != 2 {
		t.Fatalf("nodes = %d, want 2", len(store.Nodes))
	}
	alpha := store.Nodes["alpha"]
	if alpha == nil {
		t.Fatalf("missing node alpha: %v", store.Nodes)
	}
	if alpha.Name != "Alpha" {
		t.Errorf("canonical name = %q, want Alpha (most frequent)", alpha.Name)
	}
	if len(alpha.Aliases) != 1 || alpha.Aliases[0] != "alpha" {
		t.Errorf("aliases = %v", alpha.Aliases)
	}
	if alpha.Mentions != 2 {
		t.Errorf("mentions = %d, want 2", alpha.Mentions)
	}
	edge := store.Edges["alpha|USES|beta"]
	if edge == nil {
		t.Fatalf("missing edge: %v", store.Edges)
	}
	if edge.Weight != 2 {
		t.Errorf("weight = %d, want 2", edge.Weight)
	}
	if len(edge.Chunks) != 2 {
		t.Errorf("edge chunks = %v", edge.Chunks)
	}
	if got := store.Degree("alpha"); got != 2 {
		t.Errorf("degree = %v, want 2", got)
	}
}

func TestIncrementalAddAndRemove(t *testing.T) {
	store := NewStore(42)
	store.AddDocument("a", "s1",
		[]Chunk{{ID: "a#0000", DocID: "a", Index: 0, Text: "Alice leads Bob."}},
		[]DocEntity{{Name: "Alice", Type: "entity", ChunkIDs: []string{"a#0000"}}, {Name: "Bob", Type: "entity", ChunkIDs: []string{"a#0000"}}},
		[]DocRelation{{Source: "Alice", Type: "LEADS", Target: "Bob", ChunkID: "a#0000", Evidence: "Alice leads Bob."}},
		"offline-rules", "a.md")
	store.AddDocument("b", "s2",
		[]Chunk{{ID: "b#0000", DocID: "b", Index: 0, Text: "Bob leads Carol."}},
		[]DocEntity{{Name: "Bob", Type: "entity", ChunkIDs: []string{"b#0000"}}, {Name: "Carol", Type: "entity", ChunkIDs: []string{"b#0000"}}},
		[]DocRelation{{Source: "Bob", Type: "LEADS", Target: "Carol", ChunkID: "b#0000", Evidence: "Bob leads Carol."}},
		"offline-rules", "b.md")
	if len(store.Nodes) != 3 || len(store.Edges) != 2 {
		t.Fatalf("after two docs: nodes=%d edges=%d", len(store.Nodes), len(store.Edges))
	}
	if !store.RemoveDocument("b") || store.RemoveDocument("b") {
		t.Errorf("remove existing should return true once, then false")
	}
	if len(store.Nodes) != 2 || len(store.Edges) != 1 {
		t.Fatalf("after remove: nodes=%d edges=%d", len(store.Nodes), len(store.Edges))
	}
	if store.Nodes["carol"] != nil {
		t.Errorf("carol should be gone")
	}
	if store.DocumentSHA("a") != "s1" || store.DocumentSHA("b") != "" {
		t.Errorf("document sha bookkeeping is wrong")
	}
	store.AddDocument("a", "s1b", []Chunk{}, []DocEntity{}, []DocRelation{}, "offline-rules", "a.md")
	if len(store.Nodes) != 0 || len(store.Edges) != 0 {
		t.Errorf("replacing a with empty document should clear graph")
	}
}

func TestFindPathsDeterministic(t *testing.T) {
	store := NewStore(42)
	store.AddDocument("d", "s",
		[]Chunk{{ID: "d#0000", DocID: "d", Index: 0, Text: "text"}},
		nil,
		[]DocRelation{
			{Source: "Alice", Type: "LEADS", Target: "Bob", ChunkID: "d#0000", Evidence: "e"},
			{Source: "Bob", Type: "WORKS_AT", Target: "Acme", ChunkID: "d#0000", Evidence: "e"},
			{Source: "Alice", Type: "KNOWS", Target: "Bob", ChunkID: "d#0000", Evidence: "e"},
		}, "offline-rules", "d.md")
	paths := store.FindPaths([]string{"alice"}, 2, 8)
	if len(paths) != 4 {
		t.Fatalf("paths = %d, want 4: %+v", len(paths), paths)
	}
	found := false
	for _, path := range paths {
		if path.Text == "Alice -[LEADS]-> Bob -[WORKS_AT]-> Acme" {
			found = true
			if len(path.Chunks) != 1 || path.Chunks[0] != "d#0000" {
				t.Errorf("path chunks = %v", path.Chunks)
			}
		}
	}
	if !found {
		t.Errorf("expected Alice-Bob-Acme path: %+v", paths)
	}
	again := store.FindPaths([]string{"alice"}, 2, 8)
	for i := range paths {
		if paths[i].Text != again[i].Text {
			t.Fatalf("FindPaths is not deterministic")
		}
	}
}
