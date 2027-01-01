package retrieve

import (
	"testing"

	"github.com/jbaktir/tinyrag/internal/graph"
	"github.com/jbaktir/tinyrag/internal/index"
)

type stubEmbedder struct {
	vec []float32
}

func (s stubEmbedder) EmbedQuery(string) []float32 { return s.vec }

func denseFixtureView(t *testing.T) *index.View {
	t.Helper()
	store := graph.NewStore(42)
	store.AddDocument("doc", "sha",
		[]graph.Chunk{
			{ID: "doc#0000", DocID: "doc", Index: 0, Heading: "Orbit", Text: "Orbit queue keeps tenant jobs at 1000 per night."},
			{ID: "doc#0001", DocID: "doc", Index: 1, Heading: "Harbor", Text: "Harbor stores cedar audit logs."},
			{ID: "doc#0002", DocID: "doc", Index: 2, Heading: "Ledger", Text: "Ledger stores financial records."},
		},
		[]graph.DocEntity{{Name: "Orbit", Type: "entity", ChunkIDs: []string{"doc#0000"}}},
		[]graph.DocRelation{},
		"offline-rules", "doc.md")
	vectors := map[string][]float32{
		"doc#0000": {1, 0, 0},
		"doc#0001": {0, 1, 0},
		"doc#0002": {0, 0, 1},
	}
	raw, err := index.BuildBytesWithVectors(store, vectors)
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	view, err := index.OpenBytesForTest(raw)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	return view
}

func TestDenseScorerRanksByVector(t *testing.T) {
	view := denseFixtureView(t)
	hits := DenseScorer{QueryVector: []float32{0.9, 0.1, 0}}.Score(view, nil, 3)
	if len(hits) != 3 || hits[0].ChunkID != "doc#0000" {
		t.Fatalf("hits = %+v", hits)
	}
}

func TestHybridScorerFusesBM25AndDense(t *testing.T) {
	view := denseFixtureView(t)
	query := "cedar audit logs"
	terms := index.QueryTerms(query)
	// Dense points at doc#0000 while BM25 points at doc#0001.
	scorer := HybridScorer{QueryVector: []float32{1, 0, 0}, Weight: 0.5}
	hits := scorer.Score(view, terms, 3)
	if len(hits) < 2 {
		t.Fatalf("hits = %+v", hits)
	}
	foundLexical, foundDense := false, false
	for _, hit := range hits {
		if hit.ChunkID == "doc#0001" {
			foundLexical = true
		}
		if hit.ChunkID == "doc#0000" {
			foundDense = true
		}
	}
	if !foundLexical || !foundDense {
		t.Fatalf("hybrid hits missing candidates: %+v", hits)
	}
}

func TestRetrieveUsesQueryEmbedderSeam(t *testing.T) {
	view := denseFixtureView(t)
	opts := DefaultOptions()
	opts.UseGraph = false
	opts.QueryEmbedder = stubEmbedder{vec: []float32{0, 1, 0}}
	opts.RetrievalMode = "dense"
	result := Retrieve(view, "anything", opts)
	if len(result.Evidence) == 0 || result.Evidence[0].ChunkID != "doc#0001" {
		t.Fatalf("dense evidence = %+v", result.Evidence)
	}
}
