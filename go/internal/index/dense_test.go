package index

import (
	"math"
	"testing"
)

func TestDenseVectorsRoundTrip(t *testing.T) {
	store := sampleStore()
	vectors := map[string][]float32{
		"doc#0000": {1, 0, 0, 0},
		"doc#0001": {0, 1, 0, 0},
	}
	raw, err := BuildBytesWithVectors(store, vectors)
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	view, err := OpenBytesForTest(raw)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if !view.HasEmbeddings() || view.EmbedDim() != 4 {
		t.Fatalf("dense metadata: has=%t dim=%d", view.HasEmbeddings(), view.EmbedDim())
	}
	if info := view.Info(); info.EmbDim != 4 {
		t.Errorf("info EmbDim = %d, want 4", info.EmbDim)
	}
	idx0, _ := view.ChunkIndexByID("doc#0000")
	idx1, _ := view.ChunkIndexByID("doc#0001")
	query := []float32{0.8, 0.6, 0, 0}
	if dot0 := view.ChunkDot(query, idx0); math.Abs(float64(dot0)-0.8) > 0.02 {
		t.Errorf("dot chunk0 = %v, want ~0.8", dot0)
	}
	if dot1 := view.ChunkDot(query, idx1); math.Abs(float64(dot1)-0.6) > 0.02 {
		t.Errorf("dot chunk1 = %v, want ~0.6", dot1)
	}
	vec := view.ChunkVector(idx1)
	if len(vec) != 4 || math.Abs(float64(vec[1])-1) > 0.02 {
		t.Errorf("vector = %v", vec)
	}
}

func TestBuildWithVectorsRejectsMissingChunk(t *testing.T) {
	store := sampleStore()
	_, err := BuildBytesWithVectors(store, map[string][]float32{"doc#0000": {1, 0}})
	if err == nil {
		t.Fatal("expected error for missing chunk vector")
	}
}
