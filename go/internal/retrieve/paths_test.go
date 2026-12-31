package retrieve

import (
	"testing"

	"github.com/jbaktir/tinyrag/internal/index"
)

func TestPathRelevanceCountsQueryTerms(t *testing.T) {
	path := index.Path{
		NodeNames: []string{"Alpha", "Beta", "Harbor"},
		Edges: []index.PathEdge{
			{Type: "USES"}, {Type: "RUNS_IN"},
		},
	}
	if got := PathRelevance(path, []string{"beta", "harbor"}); got != 2 {
		t.Errorf("relevance = %d, want 2", got)
	}
	if got := PathRelevance(path, []string{"gamma"}); got != 0 {
		t.Errorf("relevance for missing term = %d, want 0", got)
	}
}
