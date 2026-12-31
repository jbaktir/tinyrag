package examples

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/jbaktir/tinyrag/internal/graph"
	"github.com/jbaktir/tinyrag/internal/index"
	"github.com/jbaktir/tinyrag/internal/pipeline"
	"github.com/jbaktir/tinyrag/internal/retrieve"
)

// countingScorer wraps BM25 and counts calls. An embedding scorer implements
// the same retrieve.Scorer interface and is passed in retrieve.Options.Scorer.
type countingScorer struct {
	calls int
}

func (s *countingScorer) Score(view *index.View, queryTerms []string, topK int) []index.BM25Hit {
	s.calls++
	return view.BM25(queryTerms, topK)
}

// Example_scorer replaces the default scorer through the Options.Scorer seam.
func Example_scorer() {
	dir, err := os.MkdirTemp("", "tinyrag-scorer-")
	if err != nil {
		panic(err)
	}
	defer os.RemoveAll(dir)
	storePath := filepath.Join(dir, "store.json")
	if _, err := pipeline.IngestCorpus("../../corpus", storePath, pipeline.Options{}); err != nil {
		panic(err)
	}
	store, err := graph.LoadStore(storePath)
	if err != nil {
		panic(err)
	}
	indexPath := filepath.Join(dir, "graph.idx")
	if _, _, err := index.BuildIndex(store, indexPath); err != nil {
		panic(err)
	}
	view, err := index.Open(indexPath)
	if err != nil {
		panic(err)
	}
	defer view.Close()
	scorer := &countingScorer{}
	opts := retrieve.DefaultOptions()
	opts.Scorer = scorer
	result := retrieve.Retrieve(view, "Who maintains Orbit?", opts)
	fmt.Println(scorer.calls, result.Evidence[0].ChunkID)
	// Output: 1 orbit#0000
}
