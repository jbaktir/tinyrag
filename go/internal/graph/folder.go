package graph

import (
	"fmt"
	"sort"
	"strings"

	"github.com/jbaktir/tinyrag/internal/textutil"
)

// Folder folds per-document entity and relation records into nodes and edges
// one document at a time. Documents must be added in sorted doc id order
// (entities before relations for each doc), which gives the same result as
// Store.Recompute.
type Folder struct {
	nodes      map[string]*Node
	nameCounts map[string]map[string]int
	edges      map[string]*Edge
}

// NewFolder returns an empty folder.
func NewFolder() *Folder {
	return &Folder{
		nodes:      map[string]*Node{},
		nameCounts: map[string]map[string]int{},
		edges:      map[string]*Edge{},
	}
}

func (f *Folder) ensureNode(name, entityType string) *Node {
	nodeID := textutil.Slugify(name)
	if name == "" || nodeID == "node" {
		return nil
	}
	node := f.nodes[nodeID]
	if node == nil {
		if entityType == "" {
			entityType = "entity"
		}
		node = &Node{ID: nodeID, Name: name, Type: entityType, Aliases: []string{}, Chunks: []string{}}
		f.nodes[nodeID] = node
	} else if entityType != "" && entityType != "entity" && node.Type == "entity" {
		node.Type = entityType
	}
	counts := f.nameCounts[nodeID]
	if counts == nil {
		counts = map[string]int{}
		f.nameCounts[nodeID] = counts
	}
	counts[name]++
	return node
}

// AddEntities folds one document's entity records.
func (f *Folder) AddEntities(records []DocEntity) {
	for _, record := range records {
		name := strings.TrimSpace(record.Name)
		if name == "" {
			continue
		}
		node := f.ensureNode(name, record.Type)
		if node == nil {
			continue
		}
		for _, chunkID := range record.ChunkIDs {
			if !containsString(node.Chunks, chunkID) {
				node.Chunks = append(node.Chunks, chunkID)
			}
		}
		mentions := len(record.ChunkIDs)
		if mentions < 1 {
			mentions = 1
		}
		node.Mentions += mentions
	}
}

// AddRelations folds one document's relation records.
func (f *Folder) AddRelations(records []DocRelation) {
	for _, record := range records {
		source := strings.TrimSpace(record.Source)
		target := strings.TrimSpace(record.Target)
		if source == "" || target == "" {
			continue
		}
		sourceNode := f.ensureNode(source, "")
		targetNode := f.ensureNode(target, "")
		if sourceNode == nil || targetNode == nil {
			continue
		}
		if sourceNode.ID == targetNode.ID {
			continue
		}
		relType := record.Type
		if relType == "" {
			relType = "RELATED_TO"
		}
		key := fmt.Sprintf("%s|%s|%s", sourceNode.ID, relType, targetNode.ID)
		edge := f.edges[key]
		if edge == nil {
			edge = &Edge{Key: key, Source: sourceNode.ID, Target: targetNode.ID, Type: relType, Chunks: []string{}, Evidence: []string{}}
			f.edges[key] = edge
		}
		edge.Weight++
		if record.ChunkID != "" && !containsString(edge.Chunks, record.ChunkID) {
			edge.Chunks = append(edge.Chunks, record.ChunkID)
		}
		evidence := strings.TrimSpace(record.Evidence)
		if evidence != "" && !containsString(edge.Evidence, evidence) && len(edge.Evidence) < 5 {
			edge.Evidence = append(edge.Evidence, evidence)
		}
	}
}

// Finish picks canonical names and aliases, sorts node chunks, and returns the
// nodes and edges maps.
func (f *Folder) Finish() (map[string]*Node, map[string]*Edge) {
	for nodeID, node := range f.nodes {
		counts := f.nameCounts[nodeID]
		if len(counts) > 0 {
			canonical := ""
			bestCount := -1
			for name, count := range counts {
				if count > bestCount || (count == bestCount && name < canonical) {
					canonical = name
					bestCount = count
				}
			}
			node.Name = canonical
			aliases := []string{}
			for name := range counts {
				if name != canonical {
					aliases = append(aliases, name)
				}
			}
			sort.Strings(aliases)
			node.Aliases = aliases
		}
		sort.Strings(node.Chunks)
	}
	return f.nodes, f.edges
}
