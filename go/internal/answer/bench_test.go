package answer

import (
	"path/filepath"
	"testing"

	"github.com/jbaktir/tinyrag/internal/graph"
	"github.com/jbaktir/tinyrag/internal/index"
	"github.com/jbaktir/tinyrag/internal/pipeline"
	"github.com/jbaktir/tinyrag/internal/retrieve"
)

var benchQuestions = []string{
	"Who maintains Orbit?",
	"Which queue does Helios use for job scheduling?",
	"Which company employs the engineer who maintains Orbit?",
	"Which service does the queue that Helios uses for job scheduling depend on?",
	"Which office does the engineer who maintains Orbit work from?",
	"Which cluster does the access control service that Helios depends on run on?",
}

func benchView(b *testing.B) *index.View {
	b.Helper()
	dir := b.TempDir()
	storePath := filepath.Join(dir, "store.json")
	corpus := filepath.Join("..", "..", "..", "corpus")
	if _, err := pipeline.IngestCorpus(corpus, storePath, pipeline.Options{}); err != nil {
		b.Fatalf("ingest: %v", err)
	}
	store, err := graph.LoadStore(storePath)
	if err != nil {
		b.Fatalf("load store: %v", err)
	}
	indexPath := filepath.Join(dir, "graph.idx")
	if _, _, err := index.BuildIndex(store, indexPath); err != nil {
		b.Fatalf("build index: %v", err)
	}
	view, err := index.Open(indexPath)
	if err != nil {
		b.Fatalf("open index: %v", err)
	}
	b.Cleanup(func() { view.Close() })
	return view
}

func BenchmarkRetrieve(b *testing.B) {
	view := benchView(b)
	opts := retrieve.DefaultOptions()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = retrieve.Retrieve(view, benchQuestions[i%len(benchQuestions)], opts)
	}
}

func BenchmarkAsk(b *testing.B) {
	view := benchView(b)
	opts := DefaultOptions()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_, _ = Question(view, benchQuestions[i%len(benchQuestions)], "offline", nil, opts)
	}
}

func BenchmarkAskNoGraph(b *testing.B) {
	view := benchView(b)
	opts := DefaultOptions()
	opts.Retrieve.UseGraph = false
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_, _ = Question(view, benchQuestions[i%len(benchQuestions)], "offline", nil, opts)
	}
}
