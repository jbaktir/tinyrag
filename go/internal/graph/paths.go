package graph

import (
	"sort"
	"strings"
)

// PathEdge is one edge on a graph path.
type PathEdge struct {
	Key     string   `json:"key"`
	Source  string   `json:"source"`
	Target  string   `json:"target"`
	Type    string   `json:"type"`
	Forward bool     `json:"forward"`
	Weight  int      `json:"weight"`
	Chunks  []string `json:"chunks"`
}

// Path is a graph path from a seed node.
type Path struct {
	Hops      int        `json:"hops"`
	NodeIDs   []string   `json:"node_ids"`
	NodeNames []string   `json:"node_names"`
	Edges     []PathEdge `json:"edges"`
	Chunks    []string   `json:"chunks"`
	Text      string     `json:"text"`
}

// FindPaths returns breadth-first paths from seeds, deterministic, up to
// maxHops edges and maxPaths results.
func (s *Store) FindPaths(seedIDs []string, maxHops, maxPaths int) []Path {
	outEdges := s.OutEdges()
	paths := []struct {
		nodeIDs  []string
		edgeKeys []string
	}{}
	seenStates := map[string]bool{}
	queue := []struct {
		current  string
		nodePath []string
		edgePath []string
	}{}
	for _, seed := range seedIDs {
		if s.Nodes[seed] == nil {
			continue
		}
		queue = append(queue, struct {
			current  string
			nodePath []string
			edgePath []string
		}{seed, []string{seed}, []string{}})
		seenStates["seed:"+seed] = true
	}
	for head := 0; head < len(queue); head++ {
		item := queue[head]
		edgePath := item.edgePath
		if len(edgePath) >= maxHops {
			continue
		}
		type candidate struct {
			weight    int
			otherName string
			key       string
			other     string
		}
		candidates := []candidate{}
		for _, key := range outEdges[item.current] {
			edge := s.Edges[key]
			other := edge.Source
			if edge.Source == item.current {
				other = edge.Target
			}
			if containsString(item.nodePath, other) {
				continue
			}
			name := ""
			if node := s.Nodes[other]; node != nil {
				name = strings.ToLower(node.Name)
			}
			candidates = append(candidates, candidate{edge.Weight, name, key, other})
		}
		sort.SliceStable(candidates, func(i, j int) bool {
			a, b := candidates[i], candidates[j]
			if a.weight != b.weight {
				return a.weight > b.weight
			}
			if a.otherName != b.otherName {
				return a.otherName < b.otherName
			}
			return a.key < b.key
		})
		for _, cand := range candidates {
			newNodes := append(append([]string{}, item.nodePath...), cand.other)
			newEdges := append(append([]string{}, edgePath...), cand.key)
			state := "edges:" + strings.Join(newEdges, "\x00")
			if seenStates[state] {
				continue
			}
			seenStates[state] = true
			queue = append(queue, struct {
				current  string
				nodePath []string
				edgePath []string
			}{cand.other, newNodes, newEdges})
			if len(paths) < maxPaths*4 {
				paths = append(paths, struct {
					nodeIDs  []string
					edgeKeys []string
				}{newNodes, newEdges})
			}
		}
	}
	results := []Path{}
	limit := len(paths)
	if limit > maxPaths {
		limit = maxPaths
	}
	for _, item := range paths[:limit] {
		pathEdges := []PathEdge{}
		pathChunks := []string{}
		nodeNames := []string{}
		for _, nodeID := range item.nodeIDs {
			if node := s.Nodes[nodeID]; node != nil {
				nodeNames = append(nodeNames, node.Name)
			} else {
				nodeNames = append(nodeNames, nodeID)
			}
		}
		pieces := []string{}
		if len(nodeNames) > 0 {
			pieces = append(pieces, nodeNames[0])
		}
		for index, key := range item.edgeKeys {
			edge := s.Edges[key]
			previous := item.nodeIDs[index]
			following := item.nodeIDs[index+1]
			forward := edge.Source == previous && edge.Target == following
			chunks := append([]string{}, edge.Chunks...)
			pathEdges = append(pathEdges, PathEdge{
				Key: edge.Key, Source: edge.Source, Target: edge.Target, Type: edge.Type,
				Forward: forward, Weight: edge.Weight, Chunks: chunks,
			})
			for _, chunkID := range edge.Chunks {
				if !containsString(pathChunks, chunkID) {
					pathChunks = append(pathChunks, chunkID)
				}
			}
			if forward {
				pieces = append(pieces, "-["+edge.Type+"]->")
			} else {
				pieces = append(pieces, "<-["+edge.Type+"]-")
			}
			pieces = append(pieces, nodeNames[index+1])
		}
		results = append(results, Path{
			Hops: len(pathEdges), NodeIDs: item.nodeIDs, NodeNames: nodeNames,
			Edges: pathEdges, Chunks: pathChunks, Text: strings.Join(pieces, " "),
		})
	}
	return results
}
