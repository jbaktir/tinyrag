package answer

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/jbaktir/tinyrag/internal/graph"
	"github.com/jbaktir/tinyrag/internal/index"
	"github.com/jbaktir/tinyrag/internal/pipeline"
)

func fixtureView(t *testing.T) *index.View {
	t.Helper()
	dir := t.TempDir()
	storePath := filepath.Join(dir, "store.json")
	corpus := filepath.Join("..", "..", "..", "corpus")
	if _, err := pipeline.IngestCorpus(corpus, storePath, pipeline.Options{}); err != nil {
		t.Fatalf("ingest: %v", err)
	}
	store, err := graph.LoadStore(storePath)
	if err != nil {
		t.Fatalf("load store: %v", err)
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
	return view
}

func TestOfflineAnswerCitesChunksAndPaths(t *testing.T) {
	view := fixtureView(t)
	result, err := Question(view, "Which company employs the engineer who maintains Orbit?", "offline", nil, DefaultOptions())
	if err != nil {
		t.Fatalf("answer: %v", err)
	}
	if result.Abstained {
		t.Fatalf("unexpected abstain: %+v", result)
	}
	if !strings.Contains(result.Answer, "Kestrel Labs") || !strings.Contains(result.Answer, "employs") {
		t.Errorf("answer = %q", result.Answer)
	}
	for _, chunkID := range []string{"orbit#0000", "people#0000"} {
		found := false
		for _, citation := range result.Citations {
			if citation == chunkID {
				found = true
			}
		}
		if !found {
			t.Errorf("citation %s missing: %v", chunkID, result.Citations)
		}
	}
	if len(result.Paths) == 0 {
		t.Errorf("expected graph paths in answer")
	}
	if result.Tokens.Prompt != 0 || result.Tokens.Completion != 0 || result.Tokens.Estimated {
		t.Errorf("offline answer must not report model tokens: %+v", result.Tokens)
	}
	if result.Mode != "offline-extractive" {
		t.Errorf("mode = %q", result.Mode)
	}
}

func TestOfflineAnswerAbstainsWithoutEvidence(t *testing.T) {
	view := fixtureView(t)
	result, err := Question(view, "What is the capital of France?", "offline", nil, DefaultOptions())
	if err != nil {
		t.Fatalf("answer: %v", err)
	}
	if !result.Abstained {
		t.Fatalf("expected abstain, got %q", result.Answer)
	}
	if result.Answer != AbstainText {
		t.Errorf("answer = %q", result.Answer)
	}
	if len(result.Citations) != 0 || len(result.Paths) != 0 {
		t.Errorf("abstain must not cite: citations=%v paths=%v", result.Citations, result.Paths)
	}
}

func TestNoGraphAnswerCannotCiteTwoHops(t *testing.T) {
	view := fixtureView(t)
	opts := DefaultOptions()
	opts.Retrieve.UseGraph = false
	result, err := Question(view, "Which company employs the engineer who maintains Orbit?", "offline", nil, opts)
	if err != nil {
		t.Fatalf("answer: %v", err)
	}
	if !result.Abstained && len(result.Citations) >= 2 {
		t.Errorf("no-graph should not cite two gold chunks: %v", result.Citations)
	}
	if len(result.Paths) != 0 {
		t.Errorf("no-graph answer has paths: %v", result.Paths)
	}
}
