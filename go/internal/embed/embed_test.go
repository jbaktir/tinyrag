package embed

import (
	"encoding/binary"
	"math"
	"os"
	"path/filepath"
	"testing"
)

// writeTinyModel writes a valid 1-layer, dim-4 model file for tests.
func writeTinyModel(t *testing.T, path string) {
	t.Helper()
	const (
		dim          = 4
		layers       = 1
		heads        = 1
		intermediate = 4
		maxPos       = 8
	)
	tokens := []string{"[PAD]", "[UNK]", "[CLS]", "[SEP]", "hello", "world", "##s", "##ing", "what"}
	vocabSize := len(tokens)
	vocab := ""
	for i, token := range tokens {
		if i > 0 {
			vocab += "\n"
		}
		vocab += token
	}
	floatCount := 2*dim + vocabSize + maxPos + 2 + layers*(9*dim+intermediate+5*dim+intermediate)
	floats := make([]float32, floatCount)
	for i := range floats {
		if i < 2*dim {
			floats[i] = 1
		} else {
			floats[i] = 0.05
		}
	}
	weightCount := vocabSize*dim + maxPos*dim + 2*dim + layers*(4*dim*dim+intermediate*dim+dim*intermediate)
	weights := make([]int8, weightCount)
	for i := range weights {
		weights[i] = int8((i*7)%11 - 5)
	}
	floatBytes := make([]byte, len(floats)*4)
	for i, value := range floats {
		binary.LittleEndian.PutUint32(floatBytes[i*4:], math.Float32bits(value))
	}
	int8Bytes := make([]byte, len(weights))
	for i, value := range weights {
		int8Bytes[i] = byte(value)
	}
	header := make([]byte, HeaderSize)
	copy(header[0:8], Magic)
	put32 := func(off int, value uint32) { binary.LittleEndian.PutUint32(header[off:], value) }
	put64 := func(off int, value uint64) { binary.LittleEndian.PutUint64(header[off:], value) }
	put32(8, 1)
	put32(12, dim)
	put32(16, layers)
	put32(20, heads)
	put32(24, intermediate)
	put32(28, uint32(vocabSize))
	put32(32, maxPos)
	put32(36, 2)
	put32(40, 3)
	put32(44, 1)
	put32(48, 0)
	vocabOff := HeaderSize
	floatOff := vocabOff + len(vocab)
	int8Off := floatOff + len(floatBytes)
	put64(56, uint64(vocabOff))
	put64(64, uint64(len(vocab)))
	put64(72, uint64(floatOff))
	put64(80, uint64(len(floatBytes)))
	put64(88, uint64(int8Off))
	put64(96, uint64(len(int8Bytes)))
	data := append(append(append(header, []byte(vocab)...), floatBytes...), int8Bytes...)
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestTinyModelEmbedAndTokenize(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "tiny.tiny")
	writeTinyModel(t, path)
	m, err := Load(path)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	defer m.Close()
	if m.Dim() != 4 {
		t.Fatalf("dim = %d", m.Dim())
	}
	ids := m.tokenize("Hello worlds!", 8)
	if len(ids) < 4 || ids[0] != 2 || ids[len(ids)-1] != 3 {
		t.Fatalf("token ids = %v", ids)
	}
	vec := m.Embed("hello world")
	if len(vec) != 4 {
		t.Fatalf("embed len = %d", len(vec))
	}
	norm := 0.0
	for _, value := range vec {
		norm += float64(value * value)
	}
	if math.Abs(norm-1) > 1e-4 {
		t.Errorf("norm = %v, want 1", norm)
	}
	q := m.EmbedQuery("hello world")
	if len(q) != 4 || math.Abs(float64(q[0]-vec[0])) < 1e-6 {
		t.Errorf("query embedding did not use query prefix: %v vs %v", q, vec)
	}
}

func TestLoadModelRejectsBadMagic(t *testing.T) {
	path := filepath.Join(t.TempDir(), "bad.tiny")
	if err := os.WriteFile(path, make([]byte, HeaderSize), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(path); err == nil {
		t.Fatal("expected error for bad magic")
	}
}

func TestVectorsFileRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "vec.tiny")
	buf := make([]byte, 0, 64)
	header := make([]byte, 16)
	copy(header[0:8], VectorsMagic)
	binary.LittleEndian.PutUint32(header[8:], 1)
	binary.LittleEndian.PutUint32(header[12:], 2)
	buf = append(buf, header...)
	id := "doc#0000"
	var idLen [4]byte
	binary.LittleEndian.PutUint32(idLen[:], uint32(len(id)))
	buf = append(buf, idLen[:]...)
	buf = append(buf, []byte(id)...)
	for _, value := range []float32{0.5, -0.25} {
		var tmp [2]byte
		binary.LittleEndian.PutUint16(tmp[:], Float16Bits(value))
		buf = append(buf, tmp[:]...)
	}
	if err := os.WriteFile(path, buf, 0o644); err != nil {
		t.Fatal(err)
	}
	vectors, dim, err := LoadVectorsFile(path)
	if err != nil {
		t.Fatalf("load vectors: %v", err)
	}
	if dim != 2 || len(vectors[id]) != 2 || math.Abs(float64(vectors[id][0])-0.5) > 1e-3 || math.Abs(float64(vectors[id][1])+0.25) > 1e-3 {
		t.Fatalf("vectors = %v dim = %d", vectors, dim)
	}
}
