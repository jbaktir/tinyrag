package eval

import (
	"path/filepath"
	"testing"

	"github.com/jbaktir/tinyrag/internal/answer"
	"github.com/jbaktir/tinyrag/internal/graph"
	"github.com/jbaktir/tinyrag/internal/index"
	"github.com/jbaktir/tinyrag/internal/pipeline"
	"github.com/jbaktir/tinyrag/internal/retrieve"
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

func TestFixtureEvalGraphBeatsNoGraph(t *testing.T) {
	view := fixtureView(t)
	gold := filepath.Join("..", "..", "..", "eval", "gold.jsonl")
	report, err := RunComparison(view, gold, "offline", nil, retrieve.DefaultOptions(), 120)
	if err != nil {
		t.Fatalf("eval: %v", err)
	}
	graph := report.Graph.Aggregate
	noGraph := report.NoGraph.Aggregate
	if graph.N != 18 || noGraph.N != 18 {
		t.Fatalf("n = %d/%d, want 18", graph.N, noGraph.N)
	}
	if graph.Accuracy != 1.0 {
		t.Errorf("graph accuracy = %v, want 1.0", graph.Accuracy)
	}
	if noGraph.Accuracy < 0.6 || noGraph.Accuracy > 0.72 {
		t.Errorf("no-graph accuracy = %v, want about 0.67", noGraph.Accuracy)
	}
	if graph.Accuracy <= noGraph.Accuracy {
		t.Errorf("graph must beat no-graph")
	}
	if report.Graph.Config != report.NoGraph.Config {
		t.Errorf("both modes must share the evidence budget: %+v vs %+v", report.Graph.Config, report.NoGraph.Config)
	}
	if report.Graph.Config.KChunks != 4 || report.Graph.Config.MaxChunks != 4 || report.Graph.Config.Hops != 2 {
		t.Errorf("unexpected budget: %+v", report.Graph.Config)
	}
	multi := report.NoGraph.Aggregate.ByType["multi-hop"]
	if multi.N != 6 || multi.Correct != 0 {
		t.Errorf("no-graph multi-hop = %+v, want 0/6", multi)
	}
	single := report.Graph.Aggregate.ByType["single-hop"]
	if single.N != 12 || single.Correct != 12 {
		t.Errorf("graph single-hop = %+v, want 12/12", single)
	}
}

func TestScoreAnswerTable(t *testing.T) {
	item := GoldItem{ID: "q1", Type: "multi-hop", Question: "Q", AnswerContains: []string{"Kestrel Labs", "employs"}, GoldChunks: []string{"a#0000", "b#0000"}}
	cases := []struct {
		name         string
		result       answer.Result
		wantCorrect  bool
		wantComplete bool
		wantRecall   float64
	}{
		{"perfect", answer.Result{Answer: "Kestrel Labs employs Tessa Ward.", Citations: []string{"a#0000", "b#0000"}}, true, true, 1.0},
		{"wrong order extra citation", answer.Result{Answer: "Kestrel Labs employs her.", Citations: []string{"x#0000", "b#0000", "a#0000"}}, true, true, 1.0},
		{"missing citation", answer.Result{Answer: "Kestrel Labs employs her.", Citations: []string{"a#0000"}}, false, false, 0.5},
		{"missing answer text", answer.Result{Answer: "Kestrel Labs hires her.", Citations: []string{"a#0000", "b#0000"}}, false, true, 1.0},
		{"abstained", answer.Result{Answer: "Kestrel Labs employs her.", Citations: []string{"a#0000", "b#0000"}, Abstained: true}, false, true, 1.0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			row := ScoreAnswer(item, tc.result)
			if row.Correct != tc.wantCorrect || row.EvidenceComplete != tc.wantComplete || row.EvidenceRecall != tc.wantRecall {
				t.Errorf("row = %+v", row)
			}
		})
	}
}

func TestSummarizeScoresEmpty(t *testing.T) {
	agg := SummarizeScores(nil)
	if agg.N != 0 || agg.Accuracy != 0 {
		t.Errorf("empty aggregate = %+v", agg)
	}
}
