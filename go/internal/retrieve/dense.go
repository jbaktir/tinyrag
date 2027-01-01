package retrieve

import (
	"sort"
	"strings"

	"github.com/jbaktir/tinyrag/internal/index"
)

// DefaultHybridWeight is the BM25 weight in min-max fused hybrid scoring.
const DefaultHybridWeight = 0.5

// QueryEmbedder turns a question into an L2-normalized dense query vector.
// embed.Model implements it; tests can pass a small stub.
type QueryEmbedder interface {
	EmbedQuery(question string) []float32
}

// DenseScorer ranks chunks by dot product with a query vector.
type DenseScorer struct {
	QueryVector []float32
}

// Score runs dense retrieval over the index vectors.
func (s DenseScorer) Score(view *index.View, queryTerms []string, topK int) []index.BM25Hit {
	if !view.HasEmbeddings() || len(s.QueryVector) != view.EmbedDim() {
		return nil
	}
	n := view.ChunkCount()
	hits := make([]index.BM25Hit, 0, n)
	for i := 0; i < n; i++ {
		score := float64(view.ChunkDot(s.QueryVector, uint32(i)))
		hits = append(hits, index.BM25Hit{ChunkIdx: uint32(i), Score: score})
	}
	sort.Slice(hits, func(i, j int) bool {
		if hits[i].Score != hits[j].Score {
			return hits[i].Score > hits[j].Score
		}
		return hits[i].ChunkIdx < hits[j].ChunkIdx
	})
	if topK >= 0 && len(hits) > topK {
		hits = hits[:topK]
	}
	for i := range hits {
		hits[i].ChunkID = view.ChunkID(hits[i].ChunkIdx)
	}
	return hits
}

// HybridScorer fuses BM25 and dense scores with a simple weighted sum after
// per-query min-max normalization. Weight is the BM25 weight (default 0.5).
type HybridScorer struct {
	QueryVector []float32
	Weight      float64
}

// Score runs BM25 plus dense retrieval and returns fused top hits.
func (s HybridScorer) Score(view *index.View, queryTerms []string, topK int) []index.BM25Hit {
	if !view.HasEmbeddings() || len(s.QueryVector) != view.EmbedDim() {
		return view.BM25(queryTerms, topK)
	}
	weight := s.Weight
	if weight <= 0 {
		weight = DefaultHybridWeight
	}
	if weight > 1 {
		weight = 1
	}
	n := view.ChunkCount()
	bm25Scores := make([]float64, n)
	bm25Hits := view.BM25(queryTerms, -1)
	maxBM25 := 0.0
	for _, hit := range bm25Hits {
		if hit.Score > maxBM25 {
			maxBM25 = hit.Score
		}
		bm25Scores[hit.ChunkIdx] = hit.Score
	}
	denseScores := make([]float64, n)
	minDense := 0.0
	maxDense := 0.0
	for i := 0; i < n; i++ {
		score := float64(view.ChunkDot(s.QueryVector, uint32(i)))
		denseScores[i] = score
		if i == 0 || score < minDense {
			minDense = score
		}
		if i == 0 || score > maxDense {
			maxDense = score
		}
	}
	denseRange := maxDense - minDense
	hits := make([]index.BM25Hit, 0, n)
	for i := 0; i < n; i++ {
		bm := 0.0
		if maxBM25 > 0 {
			bm = bm25Scores[i] / maxBM25
		}
		dn := 0.0
		if denseRange > 0 {
			dn = (denseScores[i] - minDense) / denseRange
		}
		fused := weight*bm + (1-weight)*dn
		if fused <= 0 {
			continue
		}
		hits = append(hits, index.BM25Hit{ChunkIdx: uint32(i), Score: fused})
	}
	sort.Slice(hits, func(i, j int) bool {
		if hits[i].Score != hits[j].Score {
			return hits[i].Score > hits[j].Score
		}
		return hits[i].ChunkIdx < hits[j].ChunkIdx
	})
	if topK >= 0 && len(hits) > topK {
		hits = hits[:topK]
	}
	for i := range hits {
		hits[i].ChunkID = view.ChunkID(hits[i].ChunkIdx)
	}
	return hits
}

// normalizeRetrievalMode maps a retrieval flag to bm25, dense or hybrid.
func normalizeRetrievalMode(mode string) string {
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case "", "bm25", "lexical":
		return "bm25"
	case "dense", "embedding", "embeddings":
		return "dense"
	case "hybrid":
		return "hybrid"
	default:
		return "bm25"
	}
}

// scorerForQuery picks the configured scorer for one question.
func scorerForQuery(view *index.View, query string, queryTerms []string, opts Options) Scorer {
	if opts.Scorer != nil {
		return opts.Scorer
	}
	mode := normalizeRetrievalMode(opts.RetrievalMode)
	if opts.QueryEmbedder != nil && view.HasEmbeddings() && mode != "bm25" {
		vector := opts.QueryEmbedder.EmbedQuery(query)
		if mode == "dense" {
			return DenseScorer{QueryVector: vector}
		}
		return HybridScorer{QueryVector: vector, Weight: opts.HybridWeight}
	}
	return BM25Scorer{}
}
