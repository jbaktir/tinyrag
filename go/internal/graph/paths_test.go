package graph

import "testing"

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
