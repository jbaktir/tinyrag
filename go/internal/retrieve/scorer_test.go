package retrieve

import (
	"testing"

	"github.com/jbaktir/tinyrag/internal/index"
)

func TestDefaultAndCustomScorer(t *testing.T) {
	view := fixtureView(t)
	query := "Who maintains Orbit?"
	terms := index.QueryTerms(query)
	defaultHits := BM25Scorer{}.Score(view, terms, 4)
	if len(defaultHits) == 0 || defaultHits[0].ChunkID != view.BM25(terms, 4)[0].ChunkID {
		t.Fatalf("default scorer differs from view.BM25: %+v", defaultHits)
	}
	calls := 0
	opts := DefaultOptions()
	opts.Scorer = ScorerFunc(func(v *index.View, q []string, topK int) []index.BM25Hit {
		calls++
		return v.BM25(q, topK)
	})
	result := Retrieve(view, query, opts)
	if calls != 1 {
		t.Fatalf("custom scorer calls = %d, want 1", calls)
	}
	if len(result.Evidence) == 0 {
		t.Fatalf("custom scorer gave no evidence")
	}
}
