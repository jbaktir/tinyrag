package index

import "testing"

func TestBM25Hits(t *testing.T) {
	view, closeView := buildTestView(t)
	defer closeView()

	// BM25 table test.
	if hits := view.BM25([]string{"gamma"}, 2); len(hits) != 2 {
		t.Errorf("BM25 gamma hits = %d, want 2: %+v", len(hits), hits)
	} else if hits[0].Score <= 0 || hits[0].ChunkID == "" {
		t.Errorf("bad hit: %+v", hits[0])
	}
	if hits := view.BM25([]string{"missingterm"}, 4); len(hits) != 0 {
		t.Errorf("missing term should give no hits: %+v", hits)
	}
	if _, ok := view.LookupTerm("alpha"); !ok {
		t.Errorf("term alpha missing")
	}
	if _, ok := view.LookupTerm("zzz"); ok {
		t.Errorf("term zzz should be missing")
	}
	if _, ok := view.LookupTerm("alpha"); !ok {
		t.Errorf("term alpha missing")
	}
	if _, ok := view.LookupTerm("zzz"); ok {
		t.Errorf("term zzz should be missing")
	}
}
