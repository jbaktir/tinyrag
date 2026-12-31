package retrieve

import "github.com/jbaktir/tinyrag/internal/index"

// Scorer ranks chunks for a question. BM25 is the default. This interface is
// the seam where an embedding backend can replace or rerank lexical search:
// implement Score and pass it in Options.Scorer. See examples/scorer_test.go.
type Scorer interface {
	Score(view *index.View, queryTerms []string, topK int) []index.BM25Hit
}

// ScorerFunc adapts a function to the Scorer interface.
type ScorerFunc func(view *index.View, queryTerms []string, topK int) []index.BM25Hit

// Score calls the wrapped function.
func (f ScorerFunc) Score(view *index.View, queryTerms []string, topK int) []index.BM25Hit {
	return f(view, queryTerms, topK)
}

// BM25Scorer is the default lexical scorer over the mapped index.
type BM25Scorer struct{}

// Score runs BM25 over the index.
func (BM25Scorer) Score(view *index.View, queryTerms []string, topK int) []index.BM25Hit {
	return view.BM25(queryTerms, topK)
}
