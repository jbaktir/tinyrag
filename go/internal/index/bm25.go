package index

import (
	"math"
	"sort"
)

// BM25Hit is one lexical search hit.
type BM25Hit struct {
	ChunkIdx uint32
	ChunkID  string
	Score    float64
}

const (
	bm25K1 = 1.2
	bm25B  = 0.75
)

// BM25 scores chunks for the given query terms. Terms with no postings are
// skipped. Results are sorted by (-score, chunk id) and kept above zero.
func (v *View) BM25(queryTerms []string, topK int) []BM25Hit {
	n := float64(v.ChunkCount())
	if n == 0 {
		return nil
	}
	totalTokens := 0.0
	for i := 0; i < v.ChunkCount(); i++ {
		totalTokens += float64(v.ChunkTokens(uint32(i)))
	}
	avgdl := 1.0
	if totalTokens > 0 {
		avgdl = totalTokens / n
	}
	scores := make([]float64, v.ChunkCount())
	postingsBase := int(v.header.PostingsOff)
	for _, term := range queryTerms {
		ti, ok := v.LookupTerm(term)
		if !ok {
			continue
		}
		first, count := v.termPostingInfo(ti)
		df := float64(count)
		idf := math.Log(1.0 + (n-df+0.5)/(df+0.5))
		for p := uint32(0); p < count; p++ {
			base := postingsBase + int(first+p)*postingSize
			chunkIdx := getU32(v.data, base)
			tf := float64(getU32(v.data, base+4))
			dl := float64(v.ChunkTokens(chunkIdx))
			denom := tf + bm25K1*(1.0-bm25B+bm25B*dl/avgdl)
			scores[chunkIdx] += idf * tf * (bm25K1 + 1.0) / denom
		}
	}
	hits := make([]BM25Hit, 0, 32)
	for chunkIdx, score := range scores {
		if score <= 0 {
			continue
		}
		hits = append(hits, BM25Hit{ChunkIdx: uint32(chunkIdx), Score: score})
	}
	// Chunks are stored sorted by id, so a smaller chunk index means a smaller
	// chunk id. Sort on the index for the tie break and resolve ids only for
	// the top hits.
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
		hits[i].ChunkID = v.ChunkID(hits[i].ChunkIdx)
	}
	return hits
}
