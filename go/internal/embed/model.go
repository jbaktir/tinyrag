// Package embed runs the small BGE sentence embedder (bge-small-en-v1.5,
// int8 weights, 384 dimensions) in pure Go with no third-party modules.
//
// The model file is built offline by scripts/build_embed_model.py from a
// Hugging Face BAAI/bge-small-en-v1.5 folder. It holds the WordPiece
// vocabulary, fp32 biases and layer norms, and per-row int8 weight matrices
// with fp32 scales. The file is mapped read-only, like the graph index.
package embed

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"os"
	"syscall"
)

const (
	// Magic identifies the model file format.
	Magic = "TINYEMB1"
	// HeaderSize is the fixed model header size in bytes.
	HeaderSize = 128
	// QueryPrefix is the BGE v1.5 instruction prepended to questions.
	QueryPrefix  = "Represent this sentence for searching relevant passages: "
	layerNormEps = 1e-12
)

type modelHeader struct {
	dim          int
	layers       int
	heads        int
	intermediate int
	vocabSize    int
	maxPos       int
	clsID        int
	sepID        int
	unkID        int
	padID        int
	vocabOff     int
	vocabLen     int
	floatOff     int
	floatLen     int
	int8Off      int
	int8Len      int
}

// Model is a read-only loaded embedder.
type Model struct {
	data    []byte
	mapped  bool
	file    *os.File
	h       modelHeader
	vocab   map[string]int32
	floats  []float32
	weights []int8
	// Offsets into floats (float32 indexes) and weights (byte indexes).
	embLNWeight, embLNBias         int
	scalesBase                     int
	layerFloatBase                 int
	layerScaleBase                 int
	layerWeightBase                int
	wordScale, posScale, typeScale int
	wordOff, posOff, typeOff       int
	layerFloatStride               int
	layerScaleStride               int
	layerWeightStride              int
}

func getU32(buf []byte, off int) uint32 {
	return binary.LittleEndian.Uint32(buf[off : off+4])
}

func getU64(buf []byte, off int) uint64 {
	return binary.LittleEndian.Uint64(buf[off : off+8])
}

// Load maps and validates a model file.
func Load(path string) (*Model, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	info, err := file.Stat()
	if err != nil {
		file.Close()
		return nil, err
	}
	if info.Size() < HeaderSize {
		file.Close()
		return nil, errors.New("model shorter than header")
	}
	var data []byte
	mapped := false
	if info.Size() > 0 {
		mm, err := syscall.Mmap(int(file.Fd()), 0, int(info.Size()), syscall.PROT_READ, syscall.MAP_PRIVATE)
		if err != nil {
			file.Close()
			return nil, fmt.Errorf("map model %s: %w", path, err)
		}
		data = mm
		mapped = true
	}
	m := &Model{data: data, mapped: mapped, file: file}
	if string(data[0:8]) != Magic {
		m.Close()
		return nil, errors.New("bad model magic")
	}
	if getU32(data, 8) != 1 {
		m.Close()
		return nil, fmt.Errorf("unsupported model version %d", getU32(data, 8))
	}
	m.h = modelHeader{
		dim: int(getU32(data, 12)), layers: int(getU32(data, 16)),
		heads: int(getU32(data, 20)), intermediate: int(getU32(data, 24)),
		vocabSize: int(getU32(data, 28)), maxPos: int(getU32(data, 32)),
		clsID: int(getU32(data, 36)), sepID: int(getU32(data, 40)),
		unkID: int(getU32(data, 44)), padID: int(getU32(data, 48)),
		vocabOff: int(getU64(data, 56)), vocabLen: int(getU64(data, 64)),
		floatOff: int(getU64(data, 72)), floatLen: int(getU64(data, 80)),
		int8Off: int(getU64(data, 88)), int8Len: int(getU64(data, 96)),
	}
	h := m.h
	if h.dim <= 0 || h.layers <= 0 || h.heads <= 0 || h.dim%h.heads != 0 || h.dim > 4096 || h.layers > 64 {
		m.Close()
		return nil, errors.New("bad model dimensions")
	}
	total := int64(len(data))
	if int64(h.vocabOff)+int64(h.vocabLen) > total || int64(h.floatOff)+int64(h.floatLen) > total || int64(h.int8Off)+int64(h.int8Len) > total {
		m.Close()
		return nil, errors.New("model section out of bounds")
	}
	if h.vocabOff < HeaderSize || h.floatOff < h.vocabOff+h.vocabLen || h.int8Off < h.floatOff+h.floatLen {
		m.Close()
		return nil, errors.New("model sections overlap")
	}
	// Layout sizes.
	floatCount := h.floatLen / 4
	if h.floatLen%4 != 0 {
		m.Close()
		return nil, errors.New("float section not 4-byte aligned")
	}
	m.floats = make([]float32, floatCount)
	raw := data[h.floatOff : h.floatOff+h.floatLen]
	for i := range m.floats {
		m.floats[i] = math.Float32frombits(binary.LittleEndian.Uint32(raw[i*4 : i*4+4]))
	}
	// Weight counts.
	word := h.vocabSize * h.dim
	pos := h.maxPos * h.dim
	tokType := 2 * h.dim
	layerW := 4*h.dim*h.dim + h.intermediate*h.dim + h.dim*h.intermediate
	layerS := 4*h.dim + h.intermediate + h.dim
	if h.int8Len != word+pos+tokType+h.layers*layerW {
		m.Close()
		return nil, fmt.Errorf("int8 section size %d, want %d", h.int8Len, word+pos+tokType+h.layers*layerW)
	}
	m.embLNWeight = 0
	m.embLNBias = h.dim
	m.layerFloatBase = 2 * h.dim
	m.layerFloatStride = 9*h.dim + h.intermediate
	m.scalesBase = m.layerFloatBase + h.layers*m.layerFloatStride
	m.wordScale = m.scalesBase
	m.posScale = m.wordScale + h.vocabSize
	m.typeScale = m.posScale + h.maxPos
	m.layerScaleBase = m.typeScale + 2
	m.layerScaleStride = layerS
	m.wordOff = 0
	m.posOff = m.wordOff + word
	m.typeOff = m.posOff + pos
	m.layerWeightBase = m.typeOff + tokType
	m.layerWeightStride = layerW
	if m.layerFloatBase+h.layers*m.layerFloatStride+h.vocabSize+h.maxPos+2+h.layers*m.layerScaleStride != floatCount {
		m.Close()
		return nil, fmt.Errorf("float section size %d does not match dimensions", floatCount)
	}
	m.weights = make([]int8, h.int8Len)
	raw8 := data[h.int8Off : h.int8Off+h.int8Len]
	for i, b := range raw8 {
		m.weights[i] = int8(b)
	}
	// Parse vocabulary, one token per line.
	m.vocab = make(map[string]int32, h.vocabSize)
	start := h.vocabOff
	lineStart := start
	end := start + h.vocabLen
	id := int32(0)
	for i := start; i <= end; i++ {
		if i == end || data[i] == '\n' {
			if id >= int32(h.vocabSize) {
				break
			}
			m.vocab[string(data[lineStart:i])] = id
			id++
			lineStart = i + 1
		}
	}
	if int(id) != h.vocabSize {
		m.Close()
		return nil, fmt.Errorf("vocab has %d tokens, want %d", id, h.vocabSize)
	}
	return m, nil
}

// Close releases the mapping and file handle.
func (m *Model) Close() error {
	if m == nil {
		return nil
	}
	if m.mapped && m.data != nil {
		_ = syscall.Munmap(m.data)
	}
	if m.file != nil {
		return m.file.Close()
	}
	return nil
}

// Dim returns the embedding dimension.
func (m *Model) Dim() int { return m.h.dim }
