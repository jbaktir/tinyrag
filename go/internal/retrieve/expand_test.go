package retrieve

import (
	"testing"

	"github.com/jbaktir/tinyrag/internal/graph"
	"github.com/jbaktir/tinyrag/internal/index"
)

func expansionView(t *testing.T, external bool) *index.View {
	t.Helper()
	store := graph.NewStore(42)
	chunks := []graph.Chunk{
		{ID: "doc#0000", DocID: "doc", Index: 0, Heading: "Rule", Text: "Orbit queues tenant jobs every night."},
		{ID: "doc#0001", DocID: "doc", Index: 1, Heading: "Limit", Text: "Orbit tenant jobs are limited to 1000 per night."},
		{ID: "doc#0002", DocID: "doc", Index: 2, Heading: "Exception", Text: "Orbit tenant jobs do not run on a holiday."},
		{ID: "doc#0003", DocID: "doc", Index: 3, Heading: "Condition", Text: "Orbit tenant jobs need a ticket."},
		{ID: "doc#0004", DocID: "doc", Index: 4, Heading: "Reference", Text: "See the appendix for Orbit tenant job labels."},
		{ID: "doc#0005", DocID: "doc", Index: 5, Heading: "Amendment", Text: "Orbit tenant jobs are amended by notice."},
		{ID: "doc#0006", DocID: "doc", Index: 6, Heading: "Other", Text: "Orbit tenant jobs use the red queue."},
	}
	store.AddDocument("doc", "sha", chunks, nil, nil, "offline-rules", "doc.md")
	store.Nodes = map[string]*graph.Node{
		"rule":      {ID: "rule", Name: "Rule", Type: "rule", Chunks: []string{"doc#0000"}},
		"limit":     {ID: "limit", Name: "Limit", Type: "limitation", Chunks: []string{"doc#0001"}},
		"exception": {ID: "exception", Name: "Exception", Type: "exception", Chunks: []string{"doc#0002"}},
		"condition": {ID: "condition", Name: "Condition", Type: "condition", Chunks: []string{"doc#0003"}},
		"reference": {ID: "reference", Name: "Reference", Type: "reference", Chunks: []string{"doc#0004"}},
		"amendment": {ID: "amendment", Name: "Amendment", Type: "amendment", Chunks: []string{"doc#0005"}},
		"other":     {ID: "other", Name: "Other", Type: "other", Chunks: []string{"doc#0006"}},
	}
	edges := []struct{ source, target, rel, targetChunk string }{
		{"rule", "other", "RELATED", "doc#0006"},
		{"rule", "amendment", "AMENDMENT", "doc#0005"},
		{"rule", "reference", "REFERENCE", "doc#0004"},
		{"rule", "condition", "CONDITION", "doc#0003"},
		{"rule", "limit", "LIMITATION", "doc#0001"},
		{"rule", "exception", "EXCEPTION", "doc#0002"},
	}
	store.Edges = map[string]*graph.Edge{}
	for _, e := range edges {
		key := e.source + "|" + e.rel + "|" + e.target
		store.Edges[key] = &graph.Edge{
			Key: key, Source: e.source, Target: e.target, Type: e.rel, Weight: 1,
			Chunks: []string{"doc#0000", e.targetChunk},
		}
	}
	store.ExternalGraph = external
	raw, err := index.BuildBytes(store)
	if err != nil {
		t.Fatal(err)
	}
	view, err := index.OpenBytesForTest(raw)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { view.Close() })
	return view
}

func TestExpansionPullsOneHopByTypePriority(t *testing.T) {
	view := expansionView(t, true)
	if !view.ExternalGraph() {
		t.Fatalf("ExternalGraph flag missing in index")
	}
	opts := DefaultOptions()
	opts.NoExpand = false
	result := Retrieve(view, "Orbit tenant jobs", opts)
	if len(result.Evidence) != MaxPulledChunks {
		t.Fatalf("evidence = %d chunks, want cap %d: %+v", len(result.Evidence), MaxPulledChunks, result.Evidence)
	}
	want := []string{"doc#0002", "doc#0001", "doc#0005", "doc#0003"}
	for i, chunkID := range want {
		if result.Evidence[i].ChunkID != chunkID {
			t.Errorf("evidence[%d] = %s, want %s", i, result.Evidence[i].ChunkID, chunkID)
		}
		if len(result.Evidence[i].PulledBy) == 0 || result.Evidence[i].PulledBy[0].SourceChunk != "doc#0000" {
			t.Errorf("evidence[%d] missing pull source: %+v", i, result.Evidence[i])
		}
	}
	wantTypes := []string{"EXCEPTION", "LIMITATION", "AMENDMENT", "CONDITION"}
	for i, relType := range wantTypes {
		if got := result.Evidence[i].PulledBy[0].RelationType; got != relType {
			t.Errorf("evidence[%d] relation = %s, want %s", i, got, relType)
		}
	}
}

func TestExpansionNoExpandAndFallbackGraph(t *testing.T) {
	view := expansionView(t, true)
	opts := DefaultOptions()
	opts.NoExpand = true
	result := Retrieve(view, "Orbit tenant jobs", opts)
	for _, item := range result.Evidence {
		if len(item.PulledBy) > 0 {
			t.Errorf("no-expand pulled %s: %+v", item.ChunkID, item.PulledBy)
		}
		if item.ChunkID == "doc#0002" && len(item.Sources) == 1 && item.Sources[0] == "expand" {
			t.Errorf("no-expand included an expanded-only chunk: %+v", item)
		}
	}
	fallback := expansionView(t, false)
	plain := Retrieve(fallback, "Orbit tenant jobs", DefaultOptions())
	for _, item := range plain.Evidence {
		if len(item.PulledBy) > 0 {
			t.Errorf("fallback graph must not expand: %s %+v", item.ChunkID, item.PulledBy)
		}
	}
}
