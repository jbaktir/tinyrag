package retrieve

import (
	"path/filepath"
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

func TestRetrieveMultiHopUsesGraph(t *testing.T) {
	view := fixtureView(t)
	query := "Which service does the queue that Helios uses for job scheduling depend on?"
	graphResult := Retrieve(view, query, DefaultOptions())
	if len(graphResult.SeedNames) == 0 || graphResult.SeedNames[0] != "Helios" {
		t.Fatalf("seeds = %v, want Helios", graphResult.SeedNames)
	}
	if len(graphResult.Paths) == 0 {
		t.Fatalf("expected focus paths")
	}
	foundSablePath := false
	for _, path := range graphResult.Paths {
		if path.Relevance >= 1 {
			foundSablePath = true
		}
	}
	if !foundSablePath {
		t.Errorf("focus paths have no relevant path: %+v", graphResult.Paths)
	}
	evidenceIDs := map[string]bool{}
	for _, item := range graphResult.Evidence {
		evidenceIDs[item.ChunkID] = true
	}
	if !evidenceIDs["helios_overview#0000"] || !evidenceIDs["orbit#0000"] {
		t.Errorf("expected gold chunks in graph evidence: %v", evidenceIDs)
	}
	if len(graphResult.Evidence) > 4 {
		t.Errorf("evidence exceeds shared budget: %d", len(graphResult.Evidence))
	}

	noGraphOpts := DefaultOptions()
	noGraphOpts.UseGraph = false
	noGraph := Retrieve(view, query, noGraphOpts)
	if len(noGraph.Seeds) != 0 || len(noGraph.Paths) != 0 {
		t.Errorf("no-graph must not traverse: seeds=%v paths=%v", noGraph.Seeds, noGraph.Paths)
	}
	if len(noGraph.Evidence) > 4 {
		t.Errorf("no-graph evidence exceeds shared budget: %d", len(noGraph.Evidence))
	}
	sources := map[string]bool{}
	for _, item := range noGraph.Evidence {
		if len(item.Sources) != 1 || item.Sources[0] != "lexical" {
			t.Errorf("no-graph evidence source = %v", item.Sources)
		}
		sources[item.ChunkID] = true
	}
}

func TestSeedLinkingByAliasAndNameTokens(t *testing.T) {
	view := fixtureView(t)
	seeds := FindSeedNodes(view, "Who runs Sable?", 2)
	if len(seeds) == 0 || view.NodeID(seeds[0]) != "sable" {
		t.Fatalf("seeds = %v", seeds)
	}
	lower := FindSeedNodes(view, "What does kestrel labs own?", 2)
	if len(lower) == 0 || view.NodeID(lower[0]) != "kestrel_labs" {
		t.Fatalf("lowercase name should link: %v", lower)
	}
}
