// Package index stores the graph in a compact binary file that is mapped
// read-only at startup. No graph text is parsed at query time.
//
// File layout (little endian):
//
//	header (136 bytes)
//	blob        all strings, referenced as (offset, length) into the blob
//	nodes       fixed 64-byte records, sorted by node id
//	nodeChunks  u32 chunk indexes per node (flat)
//	aliases     (offset, length) string refs per node (flat)
//	edges       fixed 40-byte records, sorted by edge key
//	edgeChunks  u32 chunk indexes per edge (flat)
//	chunks      fixed 40-byte records, sorted by chunk id
//	terms       fixed 16-byte records, sorted by term string (BM25 dictionary)
//	postings    (chunk index, term frequency) pairs, 8 bytes each
//	chunkTokens u32 token count per chunk (BM25 document length)
//	nodeEdges   u32 edge indexes per node, sorted by (-weight, other name, key)
package index

import (
	"encoding/binary"
	"fmt"
	"math"
	"sort"

	"github.com/jbaktir/tinyrag/internal/extract"
	"github.com/jbaktir/tinyrag/internal/graph"
	"github.com/jbaktir/tinyrag/internal/textutil"
)

// Magic identifies the index file format.
const Magic = "TINYRAG2"

// Version is the binary format version.
const Version = 3

// HeaderSize is the fixed header size in bytes.
const HeaderSize = 176

// Version2HeaderSize is the old v2 header size, still accepted on read.
const Version2HeaderSize = 136

// Header flag bits. FlagExternalGraph marks an index whose nodes and edges
// came from a portable graph file instead of the fallback text extractor.
// FlagDense marks an index with chunk embeddings in the dense section.
const (
	FlagExternalGraph uint32 = 1 << 0
	FlagDense         uint32 = 1 << 1
)

const (
	nodeRecSize  = 64
	aliasRecSize = 8
	edgeRecSize  = 40
	chunkRecSize = 40
	termRecSize  = 16
	postingSize  = 8
)

// Section offsets inside the header.
const (
	offMagic       = 0
	offVersion     = 8
	offFlags       = 12
	offNodeCount   = 16
	offEdgeCount   = 20
	offChunkCount  = 24
	offAliasCount  = 28
	offTermCount   = 32
	offPostingCnt  = 36
	offBlobOff     = 40
	offBlobLen     = 48
	offNodesOff    = 56
	offNodeChunkOf = 64
	offAliasesOff  = 72
	offEdgesOff    = 80
	offEdgeChunkOf = 88
	offChunksOff   = 96
	offTermsOff    = 104
	offPostingsOff = 112
	offChunkTokOff = 120
	offNodeEdgeOf  = 128
	offEmbOff      = 136
	offEmbScaleOff = 144
	offEmbDim      = 152
)

// Header is the fixed header of an index file.
type Header struct {
	Version        uint32
	Flags          uint32
	NodeCount      uint32
	EdgeCount      uint32
	ChunkCount     uint32
	AliasCount     uint32
	TermCount      uint32
	PostingCount   uint32
	BlobOff        uint64
	BlobLen        uint64
	NodesOff       uint64
	NodeChunksOff  uint64
	AliasesOff     uint64
	EdgesOff       uint64
	EdgeChunksOff  uint64
	ChunksOff      uint64
	TermsOff       uint64
	PostingsOff    uint64
	ChunkTokensOff uint64
	NodeEdgesOff   uint64
	EmbOff         uint64
	EmbScaleOff    uint64
	EmbDim         uint32
}

type stringRef struct {
	off    uint32
	length uint32
}

type blobBuilder struct {
	data []byte
	pool map[string]stringRef
}

func newBlobBuilder() *blobBuilder {
	return &blobBuilder{pool: map[string]stringRef{}}
}

func (b *blobBuilder) add(s string) stringRef {
	if s == "" {
		return stringRef{}
	}
	if ref, ok := b.pool[s]; ok {
		return ref
	}
	ref := stringRef{off: uint32(len(b.data)), length: uint32(len(s))}
	b.data = append(b.data, s...)
	b.pool[s] = ref
	return ref
}

type nodeBuild struct {
	name, id, kind string
	aliases        []string
	chunkIdx       []uint32
	incident       []int
	mentions       uint32
	degree         float64
	firstEdge      uint32
	edgeCount      uint32
	firstChunk     uint32
	chunkCount     uint32
	firstAlias     uint32
	aliasCount     uint32
}

type edgeBuild struct {
	key, kind  string
	source     uint32
	target     uint32
	weight     uint32
	chunkIdx   []uint32
	firstChunk uint32
	chunkCount uint32
}

// BuildBytes turns a graph store into the binary index without embeddings.
func BuildBytes(store *graph.Store) ([]byte, error) {
	return BuildBytesWithVectors(store, nil)
}

// BuildBytesWithVectors turns a graph store into the binary index. When vectors
// is non-nil, every chunk must have an L2-normalized vector of the same length;
// the index stores per-chunk int8 vectors with one float32 scale per chunk.
func BuildBytesWithVectors(store *graph.Store, vectors map[string][]float32) ([]byte, error) {
	if store == nil {
		return nil, fmt.Errorf("nil store")
	}
	var embDim int
	if len(vectors) > 0 {
		for _, v := range vectors {
			embDim = len(v)
			break
		}
		if embDim <= 0 || embDim > 65535 {
			return nil, fmt.Errorf("bad embedding dimension %d", embDim)
		}
	}

	chunks := store.AllChunks()
	sort.SliceStable(chunks, func(i, j int) bool { return chunks[i].ID < chunks[j].ID })
	if len(chunks) > math.MaxUint32 || len(store.Nodes) > math.MaxUint32 || len(store.Edges) > math.MaxUint32 {
		return nil, fmt.Errorf("graph too large for index")
	}
	chunkIndex := make(map[string]uint32, len(chunks))
	for i, chunk := range chunks {
		chunkIndex[chunk.ID] = uint32(i)
	}

	nodeIDs := make([]string, 0, len(store.Nodes))
	for id := range store.Nodes {
		nodeIDs = append(nodeIDs, id)
	}
	sort.Strings(nodeIDs)
	nodeIndex := make(map[string]uint32, len(nodeIDs))
	nodes := make([]nodeBuild, len(nodeIDs))
	for i, id := range nodeIDs {
		nodeIndex[id] = uint32(i)
		node := store.Nodes[id]
		nb := nodeBuild{name: node.Name, id: node.ID, kind: node.Type, aliases: append([]string{}, node.Aliases...), mentions: uint32(node.Mentions)}
		for _, chunkID := range node.Chunks {
			if ci, ok := chunkIndex[chunkID]; ok {
				nb.chunkIdx = append(nb.chunkIdx, ci)
			}
		}
		nodes[i] = nb
	}

	edgeKeys := make([]string, 0, len(store.Edges))
	for key := range store.Edges {
		edgeKeys = append(edgeKeys, key)
	}
	sort.Strings(edgeKeys)
	edges := make([]edgeBuild, len(edgeKeys))
	for i, key := range edgeKeys {
		edge := store.Edges[key]
		src, okSrc := nodeIndex[edge.Source]
		dst, okDst := nodeIndex[edge.Target]
		if !okSrc || !okDst {
			continue
		}
		eb := edgeBuild{key: edge.Key, kind: edge.Type, source: src, target: dst, weight: uint32(edge.Weight)}
		for _, chunkID := range edge.Chunks {
			if ci, ok := chunkIndex[chunkID]; ok {
				eb.chunkIdx = append(eb.chunkIdx, ci)
			}
		}
		edges[i] = eb
		nodes[src].incident = append(nodes[src].incident, i)
		nodes[dst].incident = append(nodes[dst].incident, i)
	}

	for i := range nodes {
		nb := &nodes[i]
		sort.SliceStable(nb.incident, func(a, b int) bool {
			ea, eb := edges[nb.incident[a]], edges[nb.incident[b]]
			if ea.weight != eb.weight {
				return ea.weight > eb.weight
			}
			otherA, otherB := ea.target, ea.source
			if ea.source == uint32(i) {
				otherA = ea.target
			}
			if ea.target == uint32(i) {
				otherA = ea.source
			}
			if eb.source == uint32(i) {
				otherB = eb.target
			}
			if eb.target == uint32(i) {
				otherB = eb.source
			}
			nameA := ""
			if int(otherA) < len(nodes) {
				nameA = lower(nodes[otherA].name)
			}
			nameB := ""
			if int(otherB) < len(nodes) {
				nameB = lower(nodes[otherB].name)
			}
			if nameA != nameB {
				return nameA < nameB
			}
			return ea.key < eb.key
		})
		for _, ei := range nb.incident {
			nb.degree += float64(edges[ei].weight)
		}
	}

	// BM25 dictionary and postings.
	termPostings := map[string][]uint32{}
	chunkTokens := make([]uint32, len(chunks))
	for i, chunk := range chunks {
		words := textutil.ContentWords(chunk.Text)
		chunkTokens[i] = uint32(len(words))
		tf := map[string]uint32{}
		for _, word := range words {
			tf[word]++
		}
		for term, count := range tf {
			termPostings[term] = append(termPostings[term], uint32(i), count)
		}
	}
	terms := make([]string, 0, len(termPostings))
	for term := range termPostings {
		terms = append(terms, term)
	}
	sort.Strings(terms)
	if len(terms) > math.MaxUint32 {
		return nil, fmt.Errorf("too many terms for index")
	}

	// Serialize.
	blob := newBlobBuilder()
	aliasRefs := []stringRef{}
	chunkRecs := make([]byte, len(chunks)*chunkRecSize)
	for i, chunk := range chunks {
		base := i * chunkRecSize
		putRef(chunkRecs, base+0, blob.add(chunk.ID))
		putRef(chunkRecs, base+8, blob.add(chunk.DocID))
		putRef(chunkRecs, base+16, blob.add(chunk.Heading))
		putRef(chunkRecs, base+24, blob.add(chunk.Text))
		putU32(chunkRecs, base+32, uint32(chunk.Index))
		putU32(chunkRecs, base+36, 0)
	}
	chunkTokenBytes := make([]byte, len(chunkTokens)*4)
	for i, count := range chunkTokens {
		putU32(chunkTokenBytes, i*4, count)
	}
	nodeRecs := make([]byte, len(nodes)*nodeRecSize)
	nodeChunkBytes := []byte{}
	nodeEdgeBytes := []byte{}
	for i := range nodes {
		nb := &nodes[i]
		nb.firstAlias = uint32(len(aliasRefs))
		for _, alias := range nb.aliases {
			aliasRefs = append(aliasRefs, blob.add(alias))
		}
		nb.aliasCount = uint32(len(nb.aliases))
		nb.firstChunk = uint32(len(nodeChunkBytes) / 4)
		for _, ci := range nb.chunkIdx {
			nodeChunkBytes = appendU32(nodeChunkBytes, ci)
		}
		nb.chunkCount = uint32(len(nb.chunkIdx))
		nb.firstEdge = uint32(len(nodeEdgeBytes) / 4)
		for _, ei := range nb.incident {
			nodeEdgeBytes = appendU32(nodeEdgeBytes, uint32(ei))
		}
		nb.edgeCount = uint32(len(nb.incident))
	}
	// Alias refs are written after the refs are final; the loop above only
	// collects refs, so encode them now.
	aliasBytes := make([]byte, len(aliasRefs)*aliasRecSize)
	for i, ref := range aliasRefs {
		putRef(aliasBytes, i*aliasRecSize, ref)
	}
	for i := range nodes {
		nb := &nodes[i]
		base := i * nodeRecSize
		putRef(nodeRecs, base+0, blob.add(nb.name))
		putRef(nodeRecs, base+8, blob.add(nb.id))
		putRef(nodeRecs, base+16, blob.add(nb.kind))
		putU32(nodeRecs, base+24, nb.firstAlias)
		putU32(nodeRecs, base+28, nb.aliasCount)
		putU32(nodeRecs, base+32, nb.firstChunk)
		putU32(nodeRecs, base+36, nb.chunkCount)
		putU32(nodeRecs, base+40, nb.mentions)
		putU32(nodeRecs, base+44, nb.firstEdge)
		putU32(nodeRecs, base+48, nb.edgeCount)
		putU32(nodeRecs, base+52, 0)
		binary.LittleEndian.PutUint64(nodeRecs[base+56:], math.Float64bits(nb.degree))
	}
	edgeRecs := make([]byte, len(edges)*edgeRecSize)
	edgeChunkBytes := []byte{}
	for i := range edges {
		eb := &edges[i]
		base := i * edgeRecSize
		putRef(edgeRecs, base+0, blob.add(eb.key))
		putRef(edgeRecs, base+8, blob.add(eb.kind))
		putU32(edgeRecs, base+16, eb.source)
		putU32(edgeRecs, base+20, eb.target)
		putU32(edgeRecs, base+24, eb.weight)
		eb.firstChunk = uint32(len(edgeChunkBytes) / 4)
		for _, ci := range eb.chunkIdx {
			edgeChunkBytes = appendU32(edgeChunkBytes, ci)
		}
		eb.chunkCount = uint32(len(eb.chunkIdx))
		putU32(edgeRecs, base+28, eb.firstChunk)
		putU32(edgeRecs, base+32, eb.chunkCount)
		putU32(edgeRecs, base+36, 0)
	}
	termRecs := make([]byte, len(terms)*termRecSize)
	postingBytes := []byte{}
	postingCount := uint32(0)
	for i, term := range terms {
		base := i * termRecSize
		putRef(termRecs, base+0, blob.add(term))
		list := termPostings[term]
		putU32(termRecs, base+8, postingCount)
		count := uint32(len(list) / 2)
		putU32(termRecs, base+12, count)
		for j := 0; j < len(list); j += 2 {
			postingBytes = appendU32(postingBytes, list[j])
			postingBytes = appendU32(postingBytes, list[j+1])
		}
		postingCount += count
	}

	// Dense chunk vectors: normalized int8 rows plus one float32 scale each.
	embBytes := []byte{}
	scaleBytes := []byte{}
	if embDim > 0 {
		for _, chunk := range chunks {
			vec, ok := vectors[chunk.ID]
			if !ok || len(vec) != embDim {
				return nil, fmt.Errorf("chunk %s has no %d-dimensional embedding", chunk.ID, embDim)
			}
			maxAbs := float32(0)
			for _, value := range vec {
				if value < 0 {
					value = -value
				}
				if value > maxAbs {
					maxAbs = value
				}
			}
			scale := maxAbs / 127.0
			if scale == 0 {
				scale = 1.0
			}
			for _, value := range vec {
				q := int(math.Round(float64(value / scale)))
				if q > 127 {
					q = 127
				}
				if q < -127 {
					q = -127
				}
				embBytes = append(embBytes, byte(int8(q)))
			}
			var scaleBuf [4]byte
			binary.LittleEndian.PutUint32(scaleBuf[:], math.Float32bits(scale))
			scaleBytes = append(scaleBytes, scaleBuf[:]...)
		}
	}

	flags := uint32(0)
	if store.ExternalGraph {
		flags = FlagExternalGraph
	}
	if embDim > 0 {
		flags |= FlagDense
	}
	header := Header{
		Version: Version, Flags: flags,
		NodeCount: uint32(len(nodes)), EdgeCount: uint32(len(edges)), ChunkCount: uint32(len(chunks)),
		AliasCount: uint32(len(aliasRefs)), TermCount: uint32(len(terms)), PostingCount: postingCount,
		EmbDim: uint32(embDim),
	}
	offset := uint64(HeaderSize)
	header.BlobOff, header.BlobLen = offset, uint64(len(blob.data))
	offset += header.BlobLen
	header.NodesOff = offset
	offset += uint64(len(nodeRecs))
	header.NodeChunksOff = offset
	offset += uint64(len(nodeChunkBytes))
	header.AliasesOff = offset
	offset += uint64(len(aliasBytes))
	header.EdgesOff = offset
	offset += uint64(len(edgeRecs))
	header.EdgeChunksOff = offset
	offset += uint64(len(edgeChunkBytes))
	header.ChunksOff = offset
	offset += uint64(len(chunkRecs))
	header.TermsOff = offset
	offset += uint64(len(termRecs))
	header.PostingsOff = offset
	offset += uint64(len(postingBytes))
	header.ChunkTokensOff = offset
	offset += uint64(len(chunkTokenBytes))
	header.NodeEdgesOff = offset
	offset += uint64(len(nodeEdgeBytes))
	header.EmbOff = offset
	offset += uint64(len(embBytes))
	header.EmbScaleOff = offset
	offset += uint64(len(scaleBytes))

	out := make([]byte, offset)
	copy(out[offMagic:offMagic+8], Magic)
	putU32(out, offVersion, header.Version)
	putU32(out, offFlags, header.Flags)
	putU32(out, offNodeCount, header.NodeCount)
	putU32(out, offEdgeCount, header.EdgeCount)
	putU32(out, offChunkCount, header.ChunkCount)
	putU32(out, offAliasCount, header.AliasCount)
	putU32(out, offTermCount, header.TermCount)
	putU32(out, offPostingCnt, header.PostingCount)
	putU64(out, offBlobOff, header.BlobOff)
	putU64(out, offBlobLen, header.BlobLen)
	putU64(out, offNodesOff, header.NodesOff)
	putU64(out, offNodeChunkOf, header.NodeChunksOff)
	putU64(out, offAliasesOff, header.AliasesOff)
	putU64(out, offEdgesOff, header.EdgesOff)
	putU64(out, offEdgeChunkOf, header.EdgeChunksOff)
	putU64(out, offChunksOff, header.ChunksOff)
	putU64(out, offTermsOff, header.TermsOff)
	putU64(out, offPostingsOff, header.PostingsOff)
	putU64(out, offChunkTokOff, header.ChunkTokensOff)
	putU64(out, offNodeEdgeOf, header.NodeEdgesOff)
	putU64(out, offEmbOff, header.EmbOff)
	putU64(out, offEmbScaleOff, header.EmbScaleOff)
	putU64(out, offEmbDim, uint64(header.EmbDim))

	copy(out[header.BlobOff:], blob.data)
	copy(out[header.NodesOff:], nodeRecs)
	copy(out[header.NodeChunksOff:], nodeChunkBytes)
	copy(out[header.AliasesOff:], aliasBytes)
	copy(out[header.EdgesOff:], edgeRecs)
	copy(out[header.EdgeChunksOff:], edgeChunkBytes)
	copy(out[header.ChunksOff:], chunkRecs)
	copy(out[header.TermsOff:], termRecs)
	copy(out[header.PostingsOff:], postingBytes)
	copy(out[header.ChunkTokensOff:], chunkTokenBytes)
	copy(out[header.NodeEdgesOff:], nodeEdgeBytes)
	copy(out[header.EmbOff:], embBytes)
	copy(out[header.EmbScaleOff:], scaleBytes)
	return out, nil
}

func putU32(buf []byte, offset int, value uint32) {
	binary.LittleEndian.PutUint32(buf[offset:offset+4], value)
}

func putU64(buf []byte, offset int, value uint64) {
	binary.LittleEndian.PutUint64(buf[offset:offset+8], value)
}

func appendU32(buf []byte, value uint32) []byte {
	var tmp [4]byte
	binary.LittleEndian.PutUint32(tmp[:], value)
	return append(buf, tmp[:]...)
}

func getU32(buf []byte, offset int) uint32 {
	return binary.LittleEndian.Uint32(buf[offset : offset+4])
}

func getU64(buf []byte, offset int) uint64 {
	return binary.LittleEndian.Uint64(buf[offset : offset+8])
}

func putRef(buf []byte, offset int, ref stringRef) {
	putU32(buf, offset, ref.off)
	putU32(buf, offset+4, ref.length)
}

func getRef(buf []byte, offset int) stringRef {
	return stringRef{off: getU32(buf, offset), length: getU32(buf, offset+4)}
}

func lower(s string) string {
	out := []byte(s)
	for i := range out {
		if out[i] >= 'A' && out[i] <= 'Z' {
			out[i] += 'a' - 'A'
		}
	}
	return string(out)
}

// BuildIndex builds and writes the binary index for store at path.
func BuildIndex(store *graph.Store, path string) (Header, int, error) {
	return BuildIndexWithVectors(store, path, nil)
}

// BuildIndexWithVectors builds and writes the binary index with chunk vectors.
func BuildIndexWithVectors(store *graph.Store, path string, vectors map[string][]float32) (Header, int, error) {
	raw, err := BuildBytesWithVectors(store, vectors)
	if err != nil {
		return Header{}, 0, err
	}
	if err := writeFileAtomic(path, raw, 0o644); err != nil {
		return Header{}, 0, err
	}
	view, err := OpenBytesForTest(raw)
	if err != nil {
		return Header{}, 0, err
	}
	header := view.Header()
	view.Close()
	return header, len(raw), nil
}

var _ = extract.ExtractOffline
