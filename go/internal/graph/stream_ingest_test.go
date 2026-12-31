package graph

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

type ingestFixture struct {
	docs      map[string]*Document
	entities  map[string][]DocEntity
	relations map[string][]DocRelation
}

func newIngestFixture() ingestFixture {
	docA := &Document{ID: "a", Path: "a.md", SHA256: "sha-a", Extractor: "offline-rules",
		Chunks: []Chunk{{ID: "a#0000", DocID: "a", Index: 0, Heading: "A", Text: "Alpha uses Beta."}}}
	docB := &Document{ID: "b", Path: "b.md", SHA256: "sha-b", Extractor: "offline-rules",
		Chunks: []Chunk{{ID: "b#0000", DocID: "b", Index: 0, Heading: "B", Text: "Beta runs in Harbor."}}}
	entities := map[string][]DocEntity{
		"a": {{Name: "Alpha", Type: "entity", ChunkIDs: []string{"a#0000"}}, {Name: "Beta", Type: "entity", ChunkIDs: []string{"a#0000"}}},
		"b": {{Name: "Beta", Type: "entity", ChunkIDs: []string{"b#0000"}}, {Name: "Harbor", Type: "entity", ChunkIDs: []string{"b#0000"}}},
	}
	relations := map[string][]DocRelation{
		"a": {{Source: "Alpha", Type: "USES", Target: "Beta", ChunkID: "a#0000", Evidence: "Alpha uses Beta."}},
		"b": {{Source: "Beta", Type: "RUNS_IN", Target: "Harbor", ChunkID: "b#0000", Evidence: "Beta runs in Harbor."}},
	}
	return ingestFixture{docs: map[string]*Document{"a": docA, "b": docB}, entities: entities, relations: relations}
}

func legacyStoreBytes(t *testing.T, fixture ingestFixture, withMeta bool) []byte {
	t.Helper()
	store := NewStore(42)
	for _, docID := range []string{"a", "b"} {
		document := fixture.docs[docID]
		store.PutDocument(docID, document.SHA256, document.Chunks, fixture.entities[docID], fixture.relations[docID], document.Extractor, document.Path)
	}
	store.Recompute()
	if withMeta {
		store.Communities = Communities{
			Algorithm: "louvain", Seed: 42, Resolution: 1, Modularity: 0.5, Levels: 1,
			Assignments: map[string]int{"alpha": 0, "beta": 1, "harbor": 1},
			Members:     map[string][]string{"0": {"alpha"}, "1": {"beta", "harbor"}},
		}
		store.Summaries = map[string]*Summary{"0": {Community: 0, Text: "Alpha uses Beta.", Method: "offline", Nodes: []string{"alpha"}, Chunks: []string{"a#0000"}}}
	}
	path := filepath.Join(t.TempDir(), "expected.json")
	if err := store.Save(path); err != nil {
		t.Fatalf("save legacy: %v", err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func TestScanStore(t *testing.T) {
	dir := t.TempDir()
	missing, err := ScanStore(filepath.Join(dir, "missing.json"))
	if err != nil {
		t.Fatalf("missing: %v", err)
	}
	if missing.Exists || missing.Version != StoreVersion || len(missing.DocSHAs) != 0 {
		t.Errorf("missing info = %+v", missing)
	}
	fixture := newIngestFixture()
	path := filepath.Join(dir, "store.json")
	if err := os.WriteFile(path, legacyStoreBytes(t, fixture, true), 0o644); err != nil {
		t.Fatal(err)
	}
	info, err := ScanStore(path)
	if err != nil {
		t.Fatalf("scan: %v", err)
	}
	if !info.Exists || info.Version != StoreVersion || info.Seed != 42 {
		t.Errorf("info = %+v", info)
	}
	if info.DocSHAs["a"] != "sha-a" || info.DocSHAs["b"] != "sha-b" || len(info.DocSHAs) != 2 {
		t.Errorf("doc shas = %v", info.DocSHAs)
	}
}

func TestStreamIngestFreshMatchesSave(t *testing.T) {
	fixture := newIngestFixture()
	dir := t.TempDir()
	storePath := filepath.Join(dir, "store.json")
	stats, err := StreamIngest(storePath, StoreVersion, 42, []string{"a", "b"}, false, func(docID string) (IngestDecision, error) {
		return IngestDecision{Mode: ReplaceDoc, Document: fixture.docs[docID], Entities: fixture.entities[docID], Relations: fixture.relations[docID]}, nil
	})
	if err != nil {
		t.Fatalf("stream: %v", err)
	}
	if stats.Documents != 2 || stats.Chunks != 2 || stats.Nodes != 3 || stats.Edges != 2 {
		t.Errorf("stats = %+v", stats)
	}
	got, err := os.ReadFile(storePath)
	if err != nil {
		t.Fatal(err)
	}
	want := legacyStoreBytes(t, fixture, false)
	if !bytes.Equal(got, want) {
		t.Fatalf("fresh store bytes differ from legacy Save\n got: %s\nwant: %s", got, want)
	}
}

func TestStreamIngestKeepPreservesMeta(t *testing.T) {
	fixture := newIngestFixture()
	dir := t.TempDir()
	storePath := filepath.Join(dir, "store.json")
	want := legacyStoreBytes(t, fixture, true)
	if err := os.WriteFile(storePath, want, 0o644); err != nil {
		t.Fatal(err)
	}
	stats, err := StreamIngest(storePath, StoreVersion, 42, []string{"a", "b"}, true, func(docID string) (IngestDecision, error) {
		return IngestDecision{Mode: KeepOld}, nil
	})
	if err != nil {
		t.Fatalf("stream keep: %v", err)
	}
	got, err := os.ReadFile(storePath)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("keep store bytes differ\n got: %s\nwant: %s", got, want)
	}
	if stats.Communities != 2 || stats.Summaries != 1 {
		t.Errorf("stats = %+v", stats)
	}
}

func TestStreamIngestReplaceAndRemoveMatchSave(t *testing.T) {
	fixture := newIngestFixture()
	dir := t.TempDir()
	storePath := filepath.Join(dir, "store.json")
	if err := os.WriteFile(storePath, legacyStoreBytes(t, fixture, true), 0o644); err != nil {
		t.Fatal(err)
	}
	// Replace doc a, keep b, clear meta as PutDocument does.
	updated := fixture.docs["a"]
	updated.SHA256 = "sha-a2"
	updated.Chunks = append([]Chunk{}, updated.Chunks...)
	updated.Chunks[0].Text = "Alpha uses Beta and Delta."
	entitiesA := append([]DocEntity{}, fixture.entities["a"]...)
	_, err := StreamIngest(storePath, StoreVersion, 42, []string{"a", "b"}, false, func(docID string) (IngestDecision, error) {
		if docID == "a" {
			return IngestDecision{Mode: ReplaceDoc, Document: updated, Entities: entitiesA, Relations: fixture.relations["a"]}, nil
		}
		return IngestDecision{Mode: KeepOld}, nil
	})
	if err != nil {
		t.Fatalf("stream replace: %v", err)
	}
	legacy := NewStore(42)
	for _, docID := range []string{"a", "b"} {
		document := fixture.docs[docID]
		entities := fixture.entities[docID]
		relations := fixture.relations[docID]
		sha := document.SHA256
		if docID == "a" {
			sha = "sha-a2"
			entities = entitiesA
		}
		legacy.PutDocument(docID, sha, fixture.docs[docID].Chunks, entities, relations, document.Extractor, document.Path)
	}
	legacy.Recompute()
	wantReplace := filepath.Join(dir, "expected-replace.json")
	if err := legacy.Save(wantReplace); err != nil {
		t.Fatal(err)
	}
	wantBytes, _ := os.ReadFile(wantReplace)
	got, _ := os.ReadFile(storePath)
	if !bytes.Equal(got, wantBytes) {
		t.Fatalf("replace store bytes differ\n got: %s\nwant: %s", got, wantBytes)
	}

	// Remove b: keep a, clear meta.
	_, err = StreamIngest(storePath, StoreVersion, 42, []string{"a"}, false, func(docID string) (IngestDecision, error) {
		return IngestDecision{Mode: KeepOld}, nil
	})
	if err != nil {
		t.Fatalf("stream remove: %v", err)
	}
	legacyLoaded, err := LoadStore(storePath)
	if err != nil {
		t.Fatal(err)
	}
	if legacyLoaded.Documents["a"] == nil || len(legacyLoaded.Documents) != 1 || len(legacyLoaded.Communities.Members) != 0 || len(legacyLoaded.Summaries) != 0 {
		t.Errorf("after remove: %+v", legacyLoaded.Stats())
	}
	if got := legacyLoaded.Documents["a"].Chunks[0].Text; got != "Alpha uses Beta and Delta." {
		t.Errorf("kept chunk text = %q", got)
	}
}
