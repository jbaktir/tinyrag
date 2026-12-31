package index

import (
	"bytes"
	"encoding/binary"
)

// ---- graph paths ----

// PathEdge is one edge on an index path.
type PathEdge struct {
	EdgeIdx uint32   `json:"-"`
	Key     string   `json:"key"`
	Source  string   `json:"source"`
	Target  string   `json:"target"`
	Type    string   `json:"type"`
	Forward bool     `json:"forward"`
	Weight  int      `json:"weight"`
	Chunks  []string `json:"chunks"`
}

// Path is one graph path starting from a seed.
type Path struct {
	Hops      int        `json:"hops"`
	NodeIdx   []uint32   `json:"-"`
	NodeIDs   []string   `json:"node_ids"`
	NodeNames []string   `json:"node_names"`
	Edges     []PathEdge `json:"edges"`
	Chunks    []string   `json:"chunks"`
	Text      string     `json:"text"`
}

func (v *View) other(ei, node uint32) uint32 {
	if v.EdgeSource(ei) == node {
		return v.EdgeTarget(ei)
	}
	return v.EdgeSource(ei)
}

// FindPaths returns breadth-first paths from seeds up to maxHops edges.
// Incident edge lists are pre-sorted at build time, so this is deterministic.
func (v *View) FindPaths(seedIdx []uint32, maxHops, maxPaths int) []Path {
	type item struct {
		current  uint32
		nodePath []uint32
		edgePath []uint32
	}
	type rawPath struct {
		nodeIdx []uint32
		edgeIdx []uint32
	}
	paths := []rawPath{}
	seen := map[string]bool{}
	queue := []item{}
	for _, seed := range seedIdx {
		queue = append(queue, item{seed, []uint32{seed}, []uint32{}})
	}
	for head := 0; head < len(queue) && len(paths) < maxPaths; head++ {
		current := queue[head]
		if len(current.edgePath) >= maxHops {
			continue
		}
		count := v.NodeEdgeCount(current.current)
		for j := uint32(0); j < count && len(paths) < maxPaths; j++ {
			ei := v.NodeEdge(current.current, j)
			other := v.other(ei, current.current)
			if containsU32(current.nodePath, other) {
				continue
			}
			newNodes := append(append([]uint32{}, current.nodePath...), other)
			newEdges := append(append([]uint32{}, current.edgePath...), ei)
			key := stateKey("e", newEdges)
			if seen[key] {
				continue
			}
			seen[key] = true
			queue = append(queue, item{other, newNodes, newEdges})
			paths = append(paths, rawPath{newNodes, newEdges})
		}
	}
	results := make([]Path, 0, len(paths))
	for _, raw := range paths {
		nodeNames := make([]string, len(raw.nodeIdx))
		nodeIDs := make([]string, len(raw.nodeIdx))
		for i, ni := range raw.nodeIdx {
			nodeNames[i] = v.NodeName(ni)
			nodeIDs[i] = v.NodeID(ni)
		}
		pathEdges := make([]PathEdge, 0, len(raw.edgeIdx))
		pathChunks := []string{}
		pieces := []string{}
		if len(nodeNames) > 0 {
			pieces = append(pieces, nodeNames[0])
		}
		for index, ei := range raw.edgeIdx {
			source := v.EdgeSource(ei)
			target := v.EdgeTarget(ei)
			previous := raw.nodeIdx[index]
			following := raw.nodeIdx[index+1]
			forward := source == previous && target == following
			chunkIdx := v.EdgeChunks(ei)
			chunkIDs := make([]string, len(chunkIdx))
			for k, ci := range chunkIdx {
				chunkIDs[k] = v.ChunkID(ci)
				if !containsString(pathChunks, chunkIDs[k]) {
					pathChunks = append(pathChunks, chunkIDs[k])
				}
			}
			pathEdges = append(pathEdges, PathEdge{
				EdgeIdx: ei, Key: v.EdgeKey(ei), Source: v.NodeID(source), Target: v.NodeID(target),
				Type: v.EdgeType(ei), Forward: forward, Weight: int(v.EdgeWeight(ei)), Chunks: chunkIDs,
			})
			if forward {
				pieces = append(pieces, "-["+v.EdgeType(ei)+"]->")
			} else {
				pieces = append(pieces, "<-["+v.EdgeType(ei)+"]-")
			}
			pieces = append(pieces, nodeNames[index+1])
		}
		results = append(results, Path{
			Hops: len(pathEdges), NodeIdx: raw.nodeIdx, NodeIDs: nodeIDs, NodeNames: nodeNames,
			Edges: pathEdges, Chunks: pathChunks, Text: joinSpace(pieces),
		})
	}
	return results
}

func stateKey(prefix string, values []uint32) string {
	var buf bytes.Buffer
	buf.WriteString(prefix)
	buf.WriteByte(':')
	var tmp [4]byte
	for _, value := range values {
		binary.LittleEndian.PutUint32(tmp[:], value)
		buf.Write(tmp[:])
	}
	return buf.String()
}

func containsU32(items []uint32, target uint32) bool {
	for _, item := range items {
		if item == target {
			return true
		}
	}
	return false
}

func containsString(items []string, target string) bool {
	for _, item := range items {
		if item == target {
			return true
		}
	}
	return false
}

func joinSpace(parts []string) string {
	out := ""
	for i, part := range parts {
		if i > 0 {
			out += " "
		}
		out += part
	}
	return out
}
