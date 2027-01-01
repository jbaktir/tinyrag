package index

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"unsafe"

	"github.com/jbaktir/tinyrag/internal/textutil"
)

// View is a read-only mapped index. All string access points into the mapped
// bytes; nothing is parsed into Go maps at open time.
type View struct {
	data    []byte
	mapped  bool
	file    *os.File
	header  Header
	fileLen uint64
}

// Open maps the index file at path read-only.
func Open(path string) (*View, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	info, err := file.Stat()
	if err != nil {
		file.Close()
		return nil, err
	}
	data, err := mmapFile(file, info.Size())
	if err != nil {
		file.Close()
		return nil, fmt.Errorf("map index %s: %w", path, err)
	}
	view, err := newView(data, info.Size())
	if err != nil {
		file.Close()
		return nil, fmt.Errorf("index %s: %w", path, err)
	}
	view.file = file
	markMapped(view)
	return view, nil
}

// OpenBytesForTest validates and wraps an in-memory index.
func OpenBytesForTest(data []byte) (*View, error) {
	return newView(data, int64(len(data)))
}

func newView(data []byte, size int64) (*View, error) {
	if len(data) < Version2HeaderSize {
		return nil, errors.New("file shorter than header")
	}
	if string(data[0:8]) != Magic {
		return nil, errors.New("bad magic")
	}
	version := getU32(data, offVersion)
	if version != 2 && version != Version {
		return nil, fmt.Errorf("unsupported version %d", version)
	}
	if version == Version && len(data) < HeaderSize {
		return nil, errors.New("file shorter than header")
	}
	h := Header{
		Version:        version,
		Flags:          getU32(data, offFlags),
		NodeCount:      getU32(data, offNodeCount),
		EdgeCount:      getU32(data, offEdgeCount),
		ChunkCount:     getU32(data, offChunkCount),
		AliasCount:     getU32(data, offAliasCount),
		TermCount:      getU32(data, offTermCount),
		PostingCount:   getU32(data, offPostingCnt),
		BlobOff:        getU64(data, offBlobOff),
		BlobLen:        getU64(data, offBlobLen),
		NodesOff:       getU64(data, offNodesOff),
		NodeChunksOff:  getU64(data, offNodeChunkOf),
		AliasesOff:     getU64(data, offAliasesOff),
		EdgesOff:       getU64(data, offEdgesOff),
		EdgeChunksOff:  getU64(data, offEdgeChunkOf),
		ChunksOff:      getU64(data, offChunksOff),
		TermsOff:       getU64(data, offTermsOff),
		PostingsOff:    getU64(data, offPostingsOff),
		ChunkTokensOff: getU64(data, offChunkTokOff),
		NodeEdgesOff:   getU64(data, offNodeEdgeOf),
	}
	if version == Version {
		h.EmbOff = getU64(data, offEmbOff)
		h.EmbScaleOff = getU64(data, offEmbScaleOff)
		h.EmbDim = uint32(getU64(data, offEmbDim))
		if h.Flags&FlagDense == 0 && h.EmbDim != 0 {
			return nil, errors.New("dense section without dense flag")
		}
	}
	if err := validateLayout(&h, uint64(len(data))); err != nil {
		return nil, err
	}
	v := &View{data: data, header: h, fileLen: uint64(len(data))}
	return v, nil
}

func validateLayout(h *Header, size uint64) error {
	check := func(name string, off, length uint64) error {
		if off > size || length > size-off {
			return fmt.Errorf("section %s out of bounds", name)
		}
		return nil
	}
	if err := check("blob", h.BlobOff, h.BlobLen); err != nil {
		return err
	}
	if err := check("nodes", h.NodesOff, uint64(h.NodeCount)*nodeRecSize); err != nil {
		return err
	}
	if err := check("aliases", h.AliasesOff, uint64(h.AliasCount)*aliasRecSize); err != nil {
		return err
	}
	if err := check("edges", h.EdgesOff, uint64(h.EdgeCount)*edgeRecSize); err != nil {
		return err
	}
	if err := check("chunks", h.ChunksOff, uint64(h.ChunkCount)*chunkRecSize); err != nil {
		return err
	}
	if err := check("terms", h.TermsOff, uint64(h.TermCount)*termRecSize); err != nil {
		return err
	}
	if err := check("postings", h.PostingsOff, uint64(h.PostingCount)*postingSize); err != nil {
		return err
	}
	if err := check("chunkTokens", h.ChunkTokensOff, uint64(h.ChunkCount)*4); err != nil {
		return err
	}
	if err := check("nodeEdges", h.NodeEdgesOff, uint64(h.EdgeCount)*2*4); err != nil {
		return err
	}
	if h.EmbDim > 0 {
		vecLen := uint64(h.ChunkCount) * uint64(h.EmbDim)
		if err := check("embeddings", h.EmbOff, vecLen); err != nil {
			return err
		}
		if err := check("embeddingScales", h.EmbScaleOff, uint64(h.ChunkCount)*4); err != nil {
			return err
		}
	}
	// Remaining flat sections are bounded by the next known offset or the
	// file size, so check that they do not point past the file.
	for name, off := range map[string]uint64{
		"nodeChunks": h.NodeChunksOff, "edgeChunks": h.EdgeChunksOff,
	} {
		if off > size {
			return fmt.Errorf("section %s out of bounds", name)
		}
	}
	return nil
}

// Close releases the mapping and file handle.
func (v *View) Close() error {
	if v == nil || v.data == nil {
		return nil
	}
	var err error
	if v.mapped {
		err = munmapFile(v.data)
	}
	if v.file != nil {
		fileErr := v.file.Close()
		if err == nil {
			err = fileErr
		}
	}
	v.data = nil
	return err
}

// Header returns a copy of the file header.
func (v *View) Header() Header {
	return v.header
}

// ExternalGraph reports whether the index graph came from a graph file.
func (v *View) ExternalGraph() bool { return v.header.Flags&FlagExternalGraph != 0 }

// HasEmbeddings reports whether the index holds dense chunk vectors.
func (v *View) HasEmbeddings() bool {
	return v.header.Flags&FlagDense != 0 && v.header.EmbDim > 0
}

// EmbedDim returns the dense vector dimension, or 0 when absent.
func (v *View) EmbedDim() int { return int(v.header.EmbDim) }

// Size returns the mapped file size in bytes.
func (v *View) Size() int {
	return len(v.data)
}

// Mapped reports whether the data is an OS mapping (false only on platforms
// without mmap, where the file is read into memory).
func (v *View) Mapped() bool {
	return v.mapped
}

func (v *View) str(ref stringRef) string {
	if ref.length == 0 {
		return ""
	}
	start := v.header.BlobOff + uint64(ref.off)
	return unsafe.String(&v.data[start], int(ref.length))
}

func (v *View) refAt(offset int) stringRef {
	return getRef(v.data, offset)
}

// Counts.
func (v *View) NodeCount() int  { return int(v.header.NodeCount) }
func (v *View) EdgeCount() int  { return int(v.header.EdgeCount) }
func (v *View) ChunkCount() int { return int(v.header.ChunkCount) }
func (v *View) TermCount() int  { return int(v.header.TermCount) }

// FileHeaderInfo describes the index in one struct for inspection and tests.
type FileHeaderInfo struct {
	Magic        string
	Version      uint32
	Flags        uint32
	NodeCount    uint32
	EdgeCount    uint32
	ChunkCount   uint32
	AliasCount   uint32
	TermCount    uint32
	PostingCount uint32
	BlobOff      uint64
	BlobLen      uint64
	TotalBytes   uint64
	EmbDim       uint32
}

// Info returns parsed header information.
func (v *View) Info() FileHeaderInfo {
	return FileHeaderInfo{
		Magic: Magic, Version: v.header.Version, Flags: v.header.Flags,
		NodeCount: v.header.NodeCount, EdgeCount: v.header.EdgeCount, ChunkCount: v.header.ChunkCount,
		AliasCount: v.header.AliasCount, TermCount: v.header.TermCount, PostingCount: v.header.PostingCount,
		BlobOff: v.header.BlobOff, BlobLen: v.header.BlobLen, TotalBytes: v.fileLen,
		EmbDim: v.header.EmbDim,
	}
}

// ---- nodes ----

func (v *View) nodeBase(i uint32) int {
	return int(v.header.NodesOff) + int(i)*nodeRecSize
}

// NodeName returns the canonical name of node i (zero copy).
func (v *View) NodeName(i uint32) string {
	base := v.nodeBase(i)
	return v.str(v.refAt(base + 0))
}

// NodeID returns the id of node i (zero copy).
func (v *View) NodeID(i uint32) string {
	base := v.nodeBase(i)
	return v.str(v.refAt(base + 8))
}

// NodeType returns the type of node i.
func (v *View) NodeType(i uint32) string {
	base := v.nodeBase(i)
	return v.str(v.refAt(base + 16))
}

// NodeAliases returns alias names of node i.
func (v *View) NodeAliases(i uint32) []string {
	base := v.nodeBase(i)
	first := getU32(v.data, base+24)
	count := getU32(v.data, base+28)
	out := make([]string, 0, count)
	aliasBase := int(v.header.AliasesOff)
	for j := uint32(0); j < count; j++ {
		out = append(out, v.str(v.refAt(aliasBase+int(first+j)*aliasRecSize)))
	}
	return out
}

// NodeMentions returns the mention count of node i.
func (v *View) NodeMentions(i uint32) uint32 {
	return getU32(v.data, v.nodeBase(i)+40)
}

// NodeChunks returns chunk indexes for node i.
func (v *View) NodeChunks(i uint32) []uint32 {
	base := v.nodeBase(i)
	first := getU32(v.data, base+32)
	count := getU32(v.data, base+36)
	return v.u32Range(v.header.NodeChunksOff, first, count)
}

// NodeDegree returns the weighted degree of node i.
func (v *View) NodeDegree(i uint32) float64 {
	base := v.nodeBase(i)
	return math.Float64frombits(binary.LittleEndian.Uint64(v.data[base+56 : base+64]))
}

// NodeEdgeCount returns the number of incident edges of node i.
func (v *View) NodeEdgeCount(i uint32) uint32 {
	return getU32(v.data, v.nodeBase(i)+48)
}

// NodeEdge returns incident edge index j of node i.
func (v *View) NodeEdge(i uint32, j uint32) uint32 {
	base := v.nodeBase(i)
	first := getU32(v.data, base+44)
	count := getU32(v.data, base+48)
	if j >= count {
		return 0
	}
	return getU32(v.data, int(v.header.NodeEdgesOff)+int(first+j)*4)
}

func (v *View) u32Range(sectionOff uint64, first, count uint32) []uint32 {
	out := make([]uint32, count)
	off := int(sectionOff) + int(first)*4
	for j := uint32(0); j < count; j++ {
		out[j] = getU32(v.data, off+int(j)*4)
	}
	return out
}

// NodeIndexOfID finds a node by id with binary search (nodes are sorted by id).
func (v *View) NodeIndexOfID(id string) (uint32, bool) {
	low, high := 0, v.NodeCount()
	for low < high {
		mid := (low + high) / 2
		current := v.NodeID(uint32(mid))
		if current == id {
			return uint32(mid), true
		}
		if current < id {
			low = mid + 1
		} else {
			high = mid
		}
	}
	return 0, false
}

// ---- edges ----

func (v *View) edgeBase(i uint32) int {
	return int(v.header.EdgesOff) + int(i)*edgeRecSize
}

// EdgeKey returns the key of edge i.
func (v *View) EdgeKey(i uint32) string {
	return v.str(v.refAt(v.edgeBase(i) + 0))
}

// EdgeType returns the relation type of edge i.
func (v *View) EdgeType(i uint32) string {
	return v.str(v.refAt(v.edgeBase(i) + 8))
}

// EdgeSource returns the source node index of edge i.
func (v *View) EdgeSource(i uint32) uint32 {
	return getU32(v.data, v.edgeBase(i)+16)
}

// EdgeTarget returns the target node index of edge i.
func (v *View) EdgeTarget(i uint32) uint32 {
	return getU32(v.data, v.edgeBase(i)+20)
}

// EdgeWeight returns the weight of edge i.
func (v *View) EdgeWeight(i uint32) uint32 {
	return getU32(v.data, v.edgeBase(i)+24)
}

// EdgeChunks returns chunk indexes of edge i.
func (v *View) EdgeChunks(i uint32) []uint32 {
	base := v.edgeBase(i)
	first := getU32(v.data, base+28)
	count := getU32(v.data, base+32)
	return v.u32Range(v.header.EdgeChunksOff, first, count)
}

// ---- chunks ----

func (v *View) chunkBase(i uint32) int {
	return int(v.header.ChunksOff) + int(i)*chunkRecSize
}

// ChunkID returns the chunk id of chunk i.
func (v *View) ChunkID(i uint32) string {
	return v.str(v.refAt(v.chunkBase(i) + 0))
}

// ChunkDocID returns the document id of chunk i.
func (v *View) ChunkDocID(i uint32) string {
	return v.str(v.refAt(v.chunkBase(i) + 8))
}

// ChunkHeading returns the heading of chunk i.
func (v *View) ChunkHeading(i uint32) string {
	return v.str(v.refAt(v.chunkBase(i) + 16))
}

// ChunkText returns the text of chunk i (zero copy).
func (v *View) ChunkText(i uint32) string {
	return v.str(v.refAt(v.chunkBase(i) + 24))
}

// ChunkIndex returns the per-document chunk index.
func (v *View) ChunkIndex(i uint32) uint32 {
	return getU32(v.data, v.chunkBase(i)+32)
}

// ChunkTokens returns the BM25 token count of chunk i.
func (v *View) ChunkTokens(i uint32) uint32 {
	return getU32(v.data, int(v.header.ChunkTokensOff)+int(i)*4)
}

// chunkEmbeddingScale returns the scale of chunk i's quantized vector.
func (v *View) chunkEmbeddingScale(i uint32) float32 {
	off := int(v.header.EmbScaleOff) + int(i)*4
	return math.Float32frombits(getU32(v.data, off))
}

// ChunkDot returns the dot product of query with chunk i's dense vector.
func (v *View) ChunkDot(query []float32, i uint32) float32 {
	dim := int(v.header.EmbDim)
	if dim == 0 || len(query) != dim {
		return 0
	}
	base := int(v.header.EmbOff) + int(i)*dim
	scale := v.chunkEmbeddingScale(i)
	var s0, s1, s2, s3 float32
	d := 0
	for ; d+4 <= dim; d += 4 {
		s0 += query[d] * float32(int8(v.data[base+d]))
		s1 += query[d+1] * float32(int8(v.data[base+d+1]))
		s2 += query[d+2] * float32(int8(v.data[base+d+2]))
		s3 += query[d+3] * float32(int8(v.data[base+d+3]))
	}
	acc := s0 + s1 + s2 + s3
	for ; d < dim; d++ {
		acc += query[d] * float32(int8(v.data[base+d]))
	}
	return acc * scale
}

// ChunkVector returns a copy of chunk i's reconstructed dense vector.
func (v *View) ChunkVector(i uint32) []float32 {
	dim := int(v.header.EmbDim)
	if dim == 0 {
		return nil
	}
	base := int(v.header.EmbOff) + int(i)*dim
	scale := v.chunkEmbeddingScale(i)
	out := make([]float32, dim)
	for d := 0; d < dim; d++ {
		out[d] = float32(int8(v.data[base+d])) * scale
	}
	return out
}

// ChunkIndexByID finds a chunk by id with binary search (chunks sorted by id).
func (v *View) ChunkIndexByID(id string) (uint32, bool) {
	low, high := 0, v.ChunkCount()
	for low < high {
		mid := (low + high) / 2
		current := v.ChunkID(uint32(mid))
		if current == id {
			return uint32(mid), true
		}
		if current < id {
			low = mid + 1
		} else {
			high = mid
		}
	}
	return 0, false
}

// ---- BM25 ----

func (v *View) termBase(i uint32) int {
	return int(v.header.TermsOff) + int(i)*termRecSize
}

// Term returns the term string at dictionary index i.
func (v *View) Term(i uint32) string {
	return v.str(v.refAt(v.termBase(i) + 0))
}

// LookupTerm binary searches the term dictionary.
func (v *View) LookupTerm(term string) (uint32, bool) {
	low, high := 0, v.TermCount()
	for low < high {
		mid := (low + high) / 2
		current := v.Term(uint32(mid))
		if current == term {
			return uint32(mid), true
		}
		if current < term {
			low = mid + 1
		} else {
			high = mid
		}
	}
	return 0, false
}

// termPostingInfo returns first posting index, count and document frequency.
func (v *View) termPostingInfo(i uint32) (uint32, uint32) {
	base := v.termBase(i)
	first := getU32(v.data, base+8)
	count := getU32(v.data, base+12)
	return first, count
}

// Stats returns index counts for reporting.
type Stats struct {
	Nodes  int `json:"nodes"`
	Edges  int `json:"edges"`
	Chunks int `json:"chunks"`
	Terms  int `json:"terms"`
	Bytes  int `json:"bytes"`
}

// Stats returns index counts.
func (v *View) Stats() Stats {
	return Stats{Nodes: v.NodeCount(), Edges: v.EdgeCount(), Chunks: v.ChunkCount(), Terms: v.TermCount(), Bytes: v.Size()}
}

// QueryTerms returns the unique content words of a query in order.
func QueryTerms(query string) []string {
	seen := map[string]bool{}
	out := []string{}
	for _, word := range textutil.ContentWords(query) {
		if seen[word] {
			continue
		}
		seen[word] = true
		out = append(out, word)
	}
	return out
}

func writeFileAtomic(path string, raw []byte, mode os.FileMode) error {
	if dir := filepath.Dir(path); dir != "" {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, raw, mode); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}
