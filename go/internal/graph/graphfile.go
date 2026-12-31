package graph

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"strings"
)

// GraphFileLine is one line of the portable graph.jsonl format.
// A node line has kind=node, id, type, label and chunk_ids.
// An edge line has kind=edge, source, target, type and chunk_ids.
type GraphFileLine struct {
	Kind     string   `json:"kind"`
	ID       string   `json:"id"`
	Type     string   `json:"type"`
	Label    string   `json:"label"`
	ChunkIDs []string `json:"chunk_ids"`
	Source   string   `json:"source"`
	Target   string   `json:"target"`
}

// LoadGraphFile reads a portable line-per-line graph file and replaces the
// nodes and edges of store with the file's graph. Every line is validated and
// a bad line returns an error that names the file and line number.
func LoadGraphFile(path string, store *Store) error {
	if store == nil {
		return fmt.Errorf("graph file %s: nil store", path)
	}
	file, err := os.Open(path)
	if err != nil {
		return fmt.Errorf("graph file %s: %w", path, err)
	}
	defer file.Close()
	chunks := map[string]bool{}
	for _, chunk := range store.AllChunks() {
		chunks[chunk.ID] = true
	}
	nodes := map[string]*Node{}
	edges := map[string]*Edge{}
	nodeLines := map[string]int{}
	edgeLines := map[string]int{}
	scanner := bufio.NewScanner(file)
	scanner.Buffer(make([]byte, 0, 64*1024), 16*1024*1024)
	lineNo := 0
	for scanner.Scan() {
		lineNo++
		text := strings.TrimSpace(scanner.Text())
		if text == "" || strings.HasPrefix(text, "#") {
			continue
		}
		var line GraphFileLine
		if err := json.Unmarshal([]byte(text), &line); err != nil {
			return fmt.Errorf("graph file %s line %d: invalid JSON: %w", path, lineNo, err)
		}
		kind := strings.ToLower(strings.TrimSpace(line.Kind))
		if kind == "" {
			if strings.TrimSpace(line.Source) != "" || strings.TrimSpace(line.Target) != "" {
				kind = "edge"
			} else if strings.TrimSpace(line.ID) != "" {
				kind = "node"
			}
		}
		switch kind {
		case "node":
			id := strings.TrimSpace(line.ID)
			if id == "" {
				return fmt.Errorf("graph file %s line %d: node is missing id", path, lineNo)
			}
			if strings.TrimSpace(line.Type) == "" {
				return fmt.Errorf("graph file %s line %d: node %q is missing type", path, lineNo, id)
			}
			label := strings.TrimSpace(line.Label)
			if label == "" {
				return fmt.Errorf("graph file %s line %d: node %q is missing label", path, lineNo, id)
			}
			if len(line.ChunkIDs) == 0 {
				return fmt.Errorf("graph file %s line %d: node %q has no chunk_ids", path, lineNo, id)
			}
			if _, exists := nodes[id]; exists {
				return fmt.Errorf("graph file %s line %d: duplicate node id %q", path, lineNo, id)
			}
			seen := map[string]bool{}
			ids := []string{}
			for _, chunkID := range line.ChunkIDs {
				chunkID = strings.TrimSpace(chunkID)
				if chunkID == "" {
					return fmt.Errorf("graph file %s line %d: node %q has an empty chunk id", path, lineNo, id)
				}
				if !chunks[chunkID] {
					return fmt.Errorf("graph file %s line %d: node %q references unknown chunk %q", path, lineNo, id, chunkID)
				}
				if seen[chunkID] {
					continue
				}
				seen[chunkID] = true
				ids = append(ids, chunkID)
			}
			nodes[id] = &Node{
				ID: id, Name: label, Type: strings.TrimSpace(line.Type), Aliases: []string{},
				Chunks: ids, Mentions: len(ids),
			}
			nodeLines[id] = lineNo
		case "edge":
			source := strings.TrimSpace(line.Source)
			target := strings.TrimSpace(line.Target)
			relType := strings.ToUpper(strings.TrimSpace(line.Type))
			if source == "" || target == "" || relType == "" {
				return fmt.Errorf("graph file %s line %d: edge needs source, target and type", path, lineNo)
			}
			if source == target {
				return fmt.Errorf("graph file %s line %d: edge source and target are the same node %q", path, lineNo, source)
			}
			if len(line.ChunkIDs) == 0 {
				return fmt.Errorf("graph file %s line %d: edge %s->%s has no chunk_ids", path, lineNo, source, target)
			}
			seen := map[string]bool{}
			ids := []string{}
			for _, chunkID := range line.ChunkIDs {
				chunkID = strings.TrimSpace(chunkID)
				if chunkID == "" {
					return fmt.Errorf("graph file %s line %d: edge %s->%s has an empty chunk id", path, lineNo, source, target)
				}
				if !chunks[chunkID] {
					return fmt.Errorf("graph file %s line %d: edge %s->%s references unknown chunk %q", path, lineNo, source, target, chunkID)
				}
				if seen[chunkID] {
					continue
				}
				seen[chunkID] = true
				ids = append(ids, chunkID)
			}
			key := fmt.Sprintf("%s|%s|%s", source, relType, target)
			if _, exists := edges[key]; exists {
				return fmt.Errorf("graph file %s line %d: duplicate edge %s->%s (%s)", path, lineNo, source, target, relType)
			}
			edges[key] = &Edge{
				Key: key, Source: source, Target: target, Type: relType, Weight: 1,
				Chunks: ids, Evidence: []string{},
			}
			edgeLines[key] = lineNo
		default:
			return fmt.Errorf("graph file %s line %d: kind %q is not node or edge", path, lineNo, line.Kind)
		}
	}
	if err := scanner.Err(); err != nil {
		return fmt.Errorf("graph file %s: %w", path, err)
	}
	for _, edge := range edges {
		if _, ok := nodes[edge.Source]; !ok {
			return fmt.Errorf("graph file %s line %d: edge source node %q is not declared", path, edgeLines[edge.Key], edge.Source)
		}
		if _, ok := nodes[edge.Target]; !ok {
			return fmt.Errorf("graph file %s line %d: edge target node %q is not declared", path, edgeLines[edge.Key], edge.Target)
		}
	}
	store.Nodes = nodes
	store.Edges = edges
	store.ExternalGraph = true
	return nil
}
