package eval

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/jbaktir/tinyrag/internal/graph"
	"github.com/jbaktir/tinyrag/internal/index"
	"github.com/jbaktir/tinyrag/internal/pipeline"
	"github.com/jbaktir/tinyrag/internal/retrieve"
)

func folderView(t *testing.T) *index.View {
	t.Helper()
	dir := t.TempDir()
	storePath := filepath.Join(dir, "store.json")
	docs := filepath.Join("..", "..", "..", "examples", "docs")
	if _, err := pipeline.IngestCorpus(docs, storePath, pipeline.Options{}); err != nil {
		t.Fatalf("ingest: %v", err)
	}
	store, err := graph.LoadForIndex(storePath)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	indexPath := filepath.Join(dir, "graph.idx")
	if _, _, err := index.BuildIndex(store, indexPath); err != nil {
		t.Fatalf("build: %v", err)
	}
	view, err := index.Open(indexPath)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	t.Cleanup(func() { view.Close() })
	return view
}

func TestRunRetrievalOnCheckedInGold(t *testing.T) {
	view := folderView(t)
	goldPath := filepath.Join("..", "..", "..", "examples", "eval-retrieval.jsonl")
	items, err := LoadRetrievalGold(goldPath)
	if err != nil {
		t.Fatalf("load gold: %v", err)
	}
	opts := retrieve.DefaultOptions()
	report := RunRetrieval(view, items, opts)
	if report.Questions != 3 || report.Unresolved != 0 {
		t.Fatalf("report = %+v", report)
	}
	if report.RecallAt1 != 1.0 || report.RecallAt3 != 1.0 || report.RecallAt5 != 1.0 || report.MRR != 1.0 {
		t.Errorf("metrics = %+v", report)
	}
	// Item c3 uses answer_span and must resolve to the cedar chunk.
	found := false
	for _, row := range report.Rows {
		if row.ID == "c3" {
			if !row.Resolved || len(row.GoldChunks) != 1 || row.GoldChunks[0] != "cedar#0000" {
				t.Errorf("c3 row = %+v", row)
			}
			found = true
		}
	}
	if !found {
		t.Fatalf("c3 missing from rows")
	}
	// A labelled chunk that is not retrieved counts as a miss.
	extra := append(items, RetrievalItem{ID: "c4", Question: "Which system stores Cedar audit logs?", GoldChunks: []string{"missing#9999"}})
	miss := RunRetrieval(view, extra, opts)
	if miss.RecallAt1 != 0.75 || miss.RecallAt3 != 0.75 || miss.RecallAt5 != 0.75 || miss.MRR != 0.75 {
		t.Errorf("miss metrics = %+v", miss)
	}
	noGraph := opts
	noGraph.UseGraph = false
	baseline := RunRetrieval(view, items, noGraph)
	if baseline.Graph || baseline.RecallAt5 != 1.0 {
		t.Errorf("no-graph report = %+v", baseline)
	}
}

func TestLoadRetrievalGoldTable(t *testing.T) {
	dir := t.TempDir()
	cases := []struct {
		name    string
		body    string
		wantErr bool
		wantN   int
	}{
		{"valid with default id", "# comment\n\n{\"question\":\"q?\",\"gold_chunks\":[\"a#0000\"]}\n{\"id\":\"x\",\"question\":\"q2?\",\"answer_span\":\"span\"}\n", false, 2},
		{"missing question", "{\"id\":\"a\",\"gold_chunks\":[\"a#0000\"]}\n", true, 0},
		{"missing labels", "{\"id\":\"a\",\"question\":\"q?\"}\n", true, 0},
		{"bad json", "{\n", true, 0},
		{"empty", "# only comments\n", true, 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(dir, tc.name+".jsonl")
			if err := os.WriteFile(path, []byte(tc.body), 0o644); err != nil {
				t.Fatal(err)
			}
			items, err := LoadRetrievalGold(path)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("expected error")
				}
				return
			}
			if err != nil {
				t.Fatalf("load: %v", err)
			}
			if len(items) != tc.wantN {
				t.Fatalf("items = %d, want %d", len(items), tc.wantN)
			}
			if items[0].ID != "q01" || items[1].ID != "x" {
				t.Errorf("ids = %q %q", items[0].ID, items[1].ID)
			}
		})
	}
}
