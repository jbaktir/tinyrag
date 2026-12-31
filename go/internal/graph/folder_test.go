package graph

import (
	"reflect"
	"testing"
)

func TestFolderMatchesRecompute(t *testing.T) {
	entities := map[string][]DocEntity{
		"a": {{Name: "Alpha", Type: "entity", ChunkIDs: []string{"a#0000"}}, {Name: "Beta", Type: "ORG", ChunkIDs: []string{"a#0000"}}},
		"b": {{Name: "alpha", Type: "entity", ChunkIDs: []string{"b#0000"}}, {Name: "Beta", Type: "entity", ChunkIDs: []string{"b#0000"}}},
	}
	relations := map[string][]DocRelation{
		"a": {{Source: "Alpha", Type: "USES", Target: "Beta", ChunkID: "a#0000", Evidence: "Alpha uses Beta."}},
		"b": {{Source: "alpha", Type: "USES", Target: "Beta", ChunkID: "b#0000", Evidence: "alpha uses Beta again."}, {Source: "Beta", Type: "RUNS_IN", Target: "Harbor", ChunkID: "b#0000", Evidence: "Beta runs in Harbor."}},
	}
	store := NewStore(42)
	store.DocEntities = entities
	store.DocRelations = relations
	store.Recompute()

	folder := NewFolder()
	for _, docID := range []string{"a", "b"} {
		folder.AddEntities(entities[docID])
		folder.AddRelations(relations[docID])
	}
	nodes, edges := folder.Finish()
	if !reflect.DeepEqual(nodes, store.Nodes) {
		t.Errorf("nodes differ:\n folder=%+v\n store=%+v", nodes, store.Nodes)
	}
	if !reflect.DeepEqual(edges, store.Edges) {
		t.Errorf("edges differ:\n folder=%+v\n store=%+v", edges, store.Edges)
	}
}
