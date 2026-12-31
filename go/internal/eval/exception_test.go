package eval

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/jbaktir/tinyrag/internal/answer"
	"github.com/jbaktir/tinyrag/internal/graph"
	"github.com/jbaktir/tinyrag/internal/index"
	"github.com/jbaktir/tinyrag/internal/pipeline"
	"github.com/jbaktir/tinyrag/internal/retrieve"
)

func exceptionView(t *testing.T) (*index.View, map[string]bool) {
	t.Helper()
	dir := t.TempDir()
	storePath := filepath.Join(dir, "store.json")
	corpus := filepath.Join("..", "..", "..", "examples", "exception-corpus")
	if _, err := pipeline.IngestCorpus(corpus, storePath, pipeline.Options{}); err != nil {
		t.Fatalf("ingest: %v", err)
	}
	store, err := graph.LoadForIndex(storePath)
	if err != nil {
		t.Fatalf("load store: %v", err)
	}
	graphPath := filepath.Join("..", "..", "..", "examples", "exception-graph.jsonl")
	if err := graph.LoadGraphFile(graphPath, store); err != nil {
		t.Fatalf("load graph file: %v", err)
	}
	ruleChunks := map[string]bool{}
	for _, node := range store.Nodes {
		if node.Type == "rule" {
			for _, chunkID := range node.Chunks {
				ruleChunks[chunkID] = true
			}
		}
	}
	indexPath := filepath.Join(dir, "graph.idx")
	if _, _, err := index.BuildIndex(store, indexPath); err != nil {
		t.Fatalf("build index: %v", err)
	}
	view, err := index.Open(indexPath)
	if err != nil {
		t.Fatalf("open index: %v", err)
	}
	t.Cleanup(func() { view.Close() })
	return view, ruleChunks
}

func TestExceptionFixtureExpansionBeatsKeywordOnly(t *testing.T) {
	view, ruleChunks := exceptionView(t)
	gold := filepath.Join("..", "..", "..", "examples", "exception-gold.jsonl")
	opts := retrieve.DefaultOptions()
	report, err := RunComparison(view, gold, "offline", nil, opts, 120)
	if err != nil {
		t.Fatalf("eval: %v", err)
	}
	graphAgg := report.Graph.Aggregate
	noGraphAgg := report.NoGraph.Aggregate
	if graphAgg.N != 10 {
		t.Fatalf("n = %d, want 10", graphAgg.N)
	}
	if graphAgg.Accuracy != 1.0 {
		t.Errorf("expand accuracy = %v, want 1.0", graphAgg.Accuracy)
	}
	if noGraphAgg.Accuracy != 0.0 {
		t.Errorf("keyword-only accuracy = %v, want 0.0", noGraphAgg.Accuracy)
	}
	noExpandOpts := opts
	noExpandOpts.NoExpand = true
	noExpandReport, err := RunEval(view, gold, "offline", nil, noExpandOpts, 120)
	if err != nil {
		t.Fatalf("no-expand eval: %v", err)
	}
	if noExpandReport.Aggregate.Accuracy != 0.0 {
		t.Errorf("no-expand accuracy = %v, want 0.0", noExpandReport.Aggregate.Accuracy)
	}

	items, err := LoadGold(gold)
	if err != nil {
		t.Fatalf("gold: %v", err)
	}
	noGraphOpts := opts
	noGraphOpts.UseGraph = false
	for _, item := range items {
		lexical := retrieve.Retrieve(view, item.Question, noGraphOpts)
		if len(lexical.Evidence) == 0 {
			t.Errorf("%s: no lexical hit", item.ID)
			continue
		}
		top := lexical.Evidence[0].ChunkID
		if !ruleChunks[top] {
			t.Errorf("%s: top lexical hit %s is not a rule chunk", item.ID, top)
		}
		for _, goldChunk := range item.GoldChunks {
			if top == goldChunk {
				t.Errorf("%s: top lexical hit is already the gold chunk %s", item.ID, top)
			}
		}
		result, err := answer.Question(view, item.Question, "offline", nil, answer.Options{Retrieve: opts, MaxTokens: 120})
		if err != nil {
			t.Fatalf("%s: answer: %v", item.ID, err)
		}
		found := false
		for _, detail := range result.CitationDetails {
			if strings.Contains(strings.Join(item.GoldChunks, " "), detail.ChunkID) && detail.RelationType != "" && detail.SourceChunk == top {
				found = true
			}
		}
		if !found {
			t.Errorf("%s: citation detail missing relation type and source chunk (top %s): %+v", item.ID, top, result.CitationDetails)
		}
	}
}
