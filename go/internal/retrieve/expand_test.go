package retrieve

import (
	"testing"

	"github.com/jbaktir/tinyrag/internal/graph"
	"github.com/jbaktir/tinyrag/internal/index"
)

func expansionView(t *testing.T, external bool) *index.View {
	t.Helper()
	store := graph.NewStore(42)
	chunks := []graph.Chunk{
		{ID: "doc#0000", DocID: "doc", Index: 0, Heading: "Rule", Text: "Orbit queues tenant jobs every night."},
		{ID: "doc#0001", DocID: "doc", Index: 1, Heading: "Limit", Text: "Orbit tenant jobs are limited to 1000 per night."},
		{ID: "doc#0002", DocID: "doc", Index: 2, Heading: "Exception", Text: "Orbit tenant jobs do not run on a holiday."},
		{ID: "doc#0003", DocID: "doc", Index: 3, Heading: "Condition", Text: "Orbit tenant jobs need a ticket."},
		{ID: "doc#0004", DocID: "doc", Index: 4, Heading: "Reference", Text: "See the appendix for Orbit tenant job labels."},
		{ID: "doc#0005", DocID: "doc", Index: 5, Heading: "Amendment", Text: "Orbit tenant jobs are amended by notice."},
		{ID: "doc#0006", DocID: "doc", Index: 6, Heading: "Other", Text: "Orbit tenant jobs use the red queue."},
	}
	store.AddDocument("doc", "sha", chunks, nil, nil, "offline-rules", "doc.md")
	store.Nodes = map[string]*graph.Node{
		"rule":      {ID: "rule", Name: "Rule", Type: "rule", Chunks: []string{"doc#0000"}},
		"limit":     {ID: "limit", Name: "Limit", Type: "limitation", Chunks: []string{"doc#0001"}},
		"exception": {ID: "exception", Name: "Exception", Type: "exception", Chunks: []string{"doc#0002"}},
		"condition": {ID: "condition", Name: "Condition", Type: "condition", Chunks: []string{"doc#0003"}},
		"reference": {ID: "reference", Name: "Reference", Type: "reference", Chunks: []string{"doc#0004"}},
		"amendment": {ID: "amendment", Name: "Amendment", Type: "amendment", Chunks: []string{"doc#0005"}},
		"other":     {ID: "other", Name: "Other", Type: "other", Chunks: []string{"doc#0006"}},
	}
	edges := []struct{ source, target, rel, targetChunk string }{
		{"rule", "other", "RELATED", "doc#0006"},
		{"rule", "amendment", "AMENDMENT", "doc#0005"},
		{"rule", "reference", "REFERENCE", "doc#0004"},
		{"rule", "condition", "CONDITION", "doc#0003"},
		{"rule", "limit", "LIMITATION", "doc#0001"},
		{"rule", "exception", "EXCEPTION", "doc#0002"},
	}
	store.Edges = map[string]*graph.Edge{}
	for _, e := range edges {
		key := e.source + "|" + e.rel + "|" + e.target
		store.Edges[key] = &graph.Edge{
			Key: key, Source: e.source, Target: e.target, Type: e.rel, Weight: 1,
			Chunks: []string{"doc#0000", e.targetChunk},
		}
	}
	store.ExternalGraph = external
	raw, err := index.BuildBytes(store)
	if err != nil {
		t.Fatal(err)
	}
	view, err := index.OpenBytesForTest(raw)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { view.Close() })
	return view
}

func TestExpansionPullsOneHopByTypePriority(t *testing.T) {
	view := expansionView(t, true)
	if !view.ExternalGraph() {
		t.Fatalf("ExternalGraph flag missing in index")
	}
	opts := DefaultOptions()
	opts.KChunks = 1
	opts.MaxChunks = 5
	opts.NoExpand = false
	result := Retrieve(view, "Orbit tenant jobs", opts)
	if len(result.Evidence) != 1+MaxPulledPerHitException {
		t.Fatalf("evidence = %d chunks, want 1 lexical plus exception per-hit cap %d: %+v", len(result.Evidence), MaxPulledPerHitException, result.Evidence)
	}
	if result.Evidence[0].ChunkID != "doc#0000" || result.Evidence[0].Kind != "lexical" {
		t.Fatalf("evidence[0] = %+v, want lexical hit doc#0000", result.Evidence[0])
	}
	want := []string{"doc#0002", "doc#0001", "doc#0003"}
	wantTypes := []string{"EXCEPTION", "LIMITATION", "CONDITION"}
	for i := range want {
		item := result.Evidence[1+i]
		if item.ChunkID != want[i] {
			t.Errorf("pulled[%d] = %s, want %s", i, item.ChunkID, want[i])
		}
		if item.Kind != "pulled" {
			t.Errorf("pulled[%d] kind = %s, want pulled", i, item.Kind)
		}
		if len(item.PulledBy) == 0 || item.PulledBy[0].SourceChunk != "doc#0000" {
			t.Errorf("pulled[%d] missing pull source: %+v", i, item)
		}
		if got := item.PulledBy[0].RelationType; got != wantTypes[i] {
			t.Errorf("pulled[%d] relation = %s, want %s", i, got, wantTypes[i])
		}
	}
}

func TestExpansionNoExpandAndFallbackGraph(t *testing.T) {
	view := expansionView(t, true)
	opts := DefaultOptions()
	opts.NoExpand = true
	result := Retrieve(view, "Orbit tenant jobs", opts)
	for _, item := range result.Evidence {
		if len(item.PulledBy) > 0 {
			t.Errorf("no-expand pulled %s: %+v", item.ChunkID, item.PulledBy)
		}
		if item.Kind == "pulled" {
			t.Errorf("no-expand included a pulled chunk: %+v", item)
		}
	}
	fallback := expansionView(t, false)
	plain := Retrieve(fallback, "Orbit tenant jobs", DefaultOptions())
	for _, item := range plain.Evidence {
		if len(item.PulledBy) > 0 {
			t.Errorf("fallback graph must not expand: %s %+v", item.ChunkID, item.PulledBy)
		}
	}
}

func TestPulledExceptionNeverRanksAboveLexicalHit(t *testing.T) {
	view := expansionView(t, true)
	opts := DefaultOptions()
	opts.KChunks = 1
	opts.MaxChunks = 5
	result := Retrieve(view, "Orbit tenant jobs", opts)
	if len(result.Evidence) < 2 {
		t.Fatalf("expected lexical hit plus pulled exception: %+v", result.Evidence)
	}
	if result.Evidence[0].Kind != "lexical" || result.Evidence[0].ChunkID != result.LexicalHits[0].ChunkID {
		t.Fatalf("first evidence must be the lexical hit: %+v", result.Evidence)
	}
	exceptionPos := -1
	for i, item := range result.Evidence {
		if item.ChunkID == "doc#0002" {
			exceptionPos = i
		}
	}
	if exceptionPos <= 0 {
		t.Fatalf("pulled exception missing or ranked first: %+v", result.Evidence)
	}
	if exceptionPos <= 0 || result.Evidence[exceptionPos].Kind != "pulled" {
		t.Fatalf("exception must be tagged pulled: %+v", result.Evidence[exceptionPos])
	}
	for i := 0; i < exceptionPos; i++ {
		if result.Evidence[i].Kind != "lexical" {
			t.Fatalf("pulled chunk %s ranked above lexical hit", result.Evidence[i].ChunkID)
		}
	}
	// At most MaxPulledPerHit chunks come from the single top hit.
	pulled := 0
	for _, item := range result.Evidence {
		if item.Kind == "pulled" {
			pulled++
		}
	}
	if pulled > MaxPulledPerHitException {
		t.Fatalf("pulled %d from one hit, want <= %d", pulled, MaxPulledPerHitException)
	}
	wantTypes := []string{"EXCEPTION", "LIMITATION", "CONDITION"}
	pi := 0
	for _, item := range result.Evidence {
		if item.Kind != "pulled" {
			continue
		}
		if item.PulledBy[0].RelationType != wantTypes[pi] {
			t.Errorf("pulled[%d] relation = %s, want %s", pi, item.PulledBy[0].RelationType, wantTypes[pi])
		}
		pi++
	}
}

func TestExpansionCapsPerHitAndTotalAndSkipsLexical(t *testing.T) {
	store := graph.NewStore(42)
	chunks := []graph.Chunk{
		{ID: "cap#0000", DocID: "cap", Index: 0, Heading: "Hit one", Text: "Orbit queues tenant jobs every night."},
		{ID: "cap#0001", DocID: "cap", Index: 1, Heading: "Hit two", Text: "Orbit tenant jobs run in queues."},
		{ID: "cap#0002", DocID: "cap", Index: 2, Heading: "Exception one", Text: "Orbit tenant jobs stop on holidays."},
		{ID: "cap#0003", DocID: "cap", Index: 3, Heading: "Limit one", Text: "Orbit tenant jobs cap at ten."},
		{ID: "cap#0004", DocID: "cap", Index: 4, Heading: "Condition one", Text: "Orbit tenant jobs need a ticket."},
		{ID: "cap#0005", DocID: "cap", Index: 5, Heading: "Exception two", Text: "Orbit tenant jobs skip maintenance."},
		{ID: "cap#0006", DocID: "cap", Index: 6, Heading: "Limit two", Text: "Orbit tenant jobs cap at five."},
		{ID: "cap#0007", DocID: "cap", Index: 7, Heading: "Condition two", Text: "Orbit tenant jobs need a badge."},
	}
	store.AddDocument("cap", "sha", chunks, nil, nil, "rules", "cap.md")
	store.Nodes = map[string]*graph.Node{
		"hit1": {ID: "hit1", Name: "Hit one", Type: "rule", Chunks: []string{"cap#0000"}},
		"hit2": {ID: "hit2", Name: "Hit two", Type: "rule", Chunks: []string{"cap#0001"}},
		"exc1": {ID: "exc1", Name: "Exception one", Type: "exception", Chunks: []string{"cap#0002"}},
		"lim1": {ID: "lim1", Name: "Limit one", Type: "limitation", Chunks: []string{"cap#0003"}},
		"con1": {ID: "con1", Name: "Condition one", Type: "condition", Chunks: []string{"cap#0004"}},
		"exc2": {ID: "exc2", Name: "Exception two", Type: "exception", Chunks: []string{"cap#0005"}},
		"lim2": {ID: "lim2", Name: "Limit two", Type: "limitation", Chunks: []string{"cap#0006"}},
		"con2": {ID: "con2", Name: "Condition two", Type: "condition", Chunks: []string{"cap#0007"}},
	}
	edges := []struct{ source, target, rel, chunk string }{
		{"hit1", "exc1", "EXCEPTION", "cap#0002"},
		{"hit1", "lim1", "LIMITATION", "cap#0003"},
		{"hit1", "con1", "CONDITION", "cap#0004"},
		{"hit2", "exc2", "EXCEPTION", "cap#0005"},
		{"hit2", "lim2", "LIMITATION", "cap#0006"},
		{"hit2", "con2", "CONDITION", "cap#0007"},
	}
	store.Edges = map[string]*graph.Edge{}
	for _, e := range edges {
		key := e.source + "|" + e.rel + "|" + e.target
		chunksForEdge := []string{e.chunk}
		if e.source == "hit1" {
			chunksForEdge = append([]string{"cap#0000"}, chunksForEdge...)
		} else {
			chunksForEdge = append([]string{"cap#0001"}, chunksForEdge...)
		}
		store.Edges[key] = &graph.Edge{Key: key, Source: e.source, Target: e.target, Type: e.rel, Weight: 1, Chunks: chunksForEdge}
	}
	store.ExternalGraph = true
	raw, err := index.BuildBytes(store)
	if err != nil {
		t.Fatal(err)
	}
	view, err := index.OpenBytesForTest(raw)
	if err != nil {
		t.Fatal(err)
	}
	defer view.Close()
	opts := DefaultOptions()
	opts.KChunks = 2
	opts.MaxChunks = 5
	result := Retrieve(view, "Orbit tenant jobs", opts)
	if len(result.LexicalHits) != 2 {
		t.Fatalf("lexical hits = %d, want 2", len(result.LexicalHits))
	}
	lexical := map[string]bool{}
	for i, hit := range result.LexicalHits {
		lexical[hit.ChunkID] = true
		if result.Evidence[i].ChunkID != hit.ChunkID || result.Evidence[i].Kind != "lexical" {
			t.Fatalf("evidence[%d] = %+v, want lexical %s", i, result.Evidence[i], hit.ChunkID)
		}
	}
	perHit := map[string]int{}
	pulled := 0
	seenPulled := false
	for _, item := range result.Evidence {
		if item.Kind == "lexical" {
			if seenPulled {
				t.Fatalf("lexical chunk %s ranked after a pulled chunk", item.ChunkID)
			}
			continue
		}
		seenPulled = true
		if lexical[item.ChunkID] {
			t.Fatalf("pulled chunk %s is already lexical", item.ChunkID)
		}
		pulled++
		source := item.PulledBy[0].SourceChunk
		perHit[source]++
	}
	if pulled != MaxPulledChunks {
		t.Fatalf("pulled = %d, want total cap %d: %+v", pulled, MaxPulledChunks, result.Evidence)
	}
	for source, count := range perHit {
		if count > MaxPulledPerHitException {
			t.Fatalf("hit %s pulled %d, want <= %d", source, count, MaxPulledPerHitException)
		}
	}
}

func gatedView(t *testing.T) *index.View {
	t.Helper()
	store := graph.NewStore(42)
	chunks := []graph.Chunk{
		{ID: "gate#0000", DocID: "gate", Index: 0, Heading: "Rule", Text: "Orbit tenant jobs alpha run every night."},
		{ID: "gate#0001", DocID: "gate", Index: 1, Heading: "Second rule", Text: "Orbit tenant jobs beta run every week."},
		{ID: "gate#0002", DocID: "gate", Index: 2, Heading: "Holiday", Text: "Work stops on public holidays."},
		{ID: "gate#0003", DocID: "gate", Index: 3, Heading: "Cap", Text: "The nightly total is ten."},
		{ID: "gate#0004", DocID: "gate", Index: 4, Heading: "Ticket", Text: "A signed ticket is needed first."},
	}
	store.AddDocument("gate", "sha", chunks, nil, nil, "rules", "gate.md")
	store.Nodes = map[string]*graph.Node{
		"rule":      {ID: "rule", Name: "Rule", Type: "rule", Chunks: []string{"gate#0000"}},
		"exception": {ID: "exception", Name: "Holiday", Type: "exception", Chunks: []string{"gate#0002"}},
		"limit":     {ID: "limit", Name: "Cap", Type: "limitation", Chunks: []string{"gate#0003"}},
		"condition": {ID: "condition", Name: "Ticket", Type: "condition", Chunks: []string{"gate#0004"}},
	}
	store.Edges = map[string]*graph.Edge{}
	for _, e := range []struct{ target, rel, chunk string }{
		{"exception", "EXCEPTION", "gate#0002"},
		{"limit", "LIMITATION", "gate#0003"},
		{"condition", "CONDITION", "gate#0004"},
	} {
		key := "rule|" + e.rel + "|" + e.target
		store.Edges[key] = &graph.Edge{Key: key, Source: "rule", Target: e.target, Type: e.rel, Weight: 1, Chunks: []string{"gate#0000", e.chunk}}
	}
	store.ExternalGraph = true
	raw, err := index.BuildBytes(store)
	if err != nil {
		t.Fatal(err)
	}
	view, err := index.OpenBytesForTest(raw)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { view.Close() })
	return view
}

func TestQualificationQuestionGatesPulledChunksIntoTopFive(t *testing.T) {
	view := gatedView(t)
	opts := DefaultOptions()
	opts.KChunks = 2
	opts.MaxChunks = 5
	normal := Retrieve(view, "Which team runs Orbit tenant jobs alpha?", opts)
	if normal.QualificationSeeking {
		t.Fatalf("normal question classified as qualification-seeking")
	}
	if len(normal.Evidence) < 2 || normal.Evidence[1].Kind != "lexical" {
		t.Fatalf("normal question must keep lexical hits first: %+v", normal.Evidence)
	}
	gated := Retrieve(view, "What exception applies to Orbit tenant jobs alpha?", opts)
	if !gated.QualificationSeeking {
		t.Fatalf("exception question not classified as qualification-seeking")
	}
	if len(gated.Evidence) < 5 {
		t.Fatalf("gated evidence too short: %+v", gated.Evidence)
	}
	if gated.Evidence[0].Kind != "lexical" || gated.Evidence[0].ChunkID != gated.LexicalHits[0].ChunkID {
		t.Fatalf("gated evidence[0] must be the first lexical hit: %+v", gated.Evidence)
	}
	wantPulled := []struct{ chunkID, rel string }{
		{"gate#0002", "EXCEPTION"},
		{"gate#0003", "LIMITATION"},
		{"gate#0004", "CONDITION"},
	}
	for i, want := range wantPulled {
		item := gated.Evidence[1+i]
		if item.ChunkID != want.chunkID || item.Kind != "pulled" {
			t.Fatalf("gated evidence[%d] = %+v, want pulled %s", 1+i, item, want.chunkID)
		}
		if len(item.PulledBy) == 0 || item.PulledBy[0].RelationType != want.rel {
			t.Fatalf("gated evidence[%d] relation = %+v, want %s", 1+i, item.PulledBy, want.rel)
		}
	}
	// Pulled chunks sit inside top five, before the second lexical hit.
	secondLexical := gated.LexicalHits[1].ChunkID
	secondPos := -1
	for i, item := range gated.Evidence {
		if item.ChunkID == secondLexical {
			secondPos = i
			break
		}
	}
	if secondPos <= len(wantPulled) {
		t.Fatalf("second lexical hit at %d, want after gated pulled chunks: %+v", secondPos, gated.Evidence)
	}
	if gated.Evidence[0].ChunkID == secondLexical {
		t.Fatalf("first lexical hit duplicated")
	}
}
