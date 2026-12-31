// Package graph holds the JSON graph store: plain structs folded from
// per-document extraction records. Adding or removing one document only
// re-folds the aggregates; unchanged documents are never re-extracted.
package graph

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/jbaktir/tinyrag/internal/textutil"
)

// StoreVersion is the JSON store format version.
const StoreVersion = 1

// Chunk is one indexed text chunk with a stable id.
type Chunk struct {
	ID      string `json:"id"`
	DocID   string `json:"doc_id"`
	Index   int    `json:"index"`
	Heading string `json:"heading"`
	Text    string `json:"text"`
}

// Document is one ingested corpus file.
type Document struct {
	ID        string  `json:"id"`
	Path      string  `json:"path"`
	SHA256    string  `json:"sha256"`
	Extractor string  `json:"extractor"`
	Chunks    []Chunk `json:"chunks"`
}

// DocEntity is one entity mention record for a document.
type DocEntity struct {
	Name     string   `json:"name"`
	Type     string   `json:"type"`
	ChunkIDs []string `json:"chunk_ids"`
}

// DocRelation is one relation record for a document.
type DocRelation struct {
	Source   string `json:"source"`
	Type     string `json:"type"`
	Target   string `json:"target"`
	ChunkID  string `json:"chunk_id"`
	Evidence string `json:"evidence"`
}

// Node is one folded graph entity.
type Node struct {
	ID       string   `json:"id"`
	Name     string   `json:"name"`
	Type     string   `json:"type"`
	Aliases  []string `json:"aliases"`
	Chunks   []string `json:"chunks"`
	Mentions int      `json:"mentions"`
}

// Edge is one folded directed, typed relation.
type Edge struct {
	Key      string   `json:"key"`
	Source   string   `json:"source"`
	Target   string   `json:"target"`
	Type     string   `json:"type"`
	Weight   int      `json:"weight"`
	Chunks   []string `json:"chunks"`
	Evidence []string `json:"evidence"`
}

// Communities is the seeded Louvain result.
type Communities struct {
	Algorithm   string              `json:"algorithm"`
	Seed        int64               `json:"seed"`
	Resolution  float64             `json:"resolution"`
	Modularity  float64             `json:"modularity"`
	Levels      int                 `json:"levels"`
	Assignments map[string]int      `json:"assignments"`
	Members     map[string][]string `json:"members"`
}

// Summary is one community summary.
type Summary struct {
	Community        int      `json:"community"`
	Text             string   `json:"text"`
	Method           string   `json:"method"`
	Nodes            []string `json:"nodes"`
	Chunks           []string `json:"chunks"`
	PromptTokens     int      `json:"prompt_tokens"`
	CompletionTokens int      `json:"completion_tokens"`
}

// Store is the whole JSON graph store.
type Store struct {
	Version      int                      `json:"version"`
	Seed         int64                    `json:"seed"`
	Documents    map[string]*Document     `json:"documents"`
	DocEntities  map[string][]DocEntity   `json:"doc_entities"`
	DocRelations map[string][]DocRelation `json:"doc_relations"`
	Nodes        map[string]*Node         `json:"nodes"`
	Edges        map[string]*Edge         `json:"edges"`
	Communities  Communities              `json:"communities"`
	Summaries    map[string]*Summary      `json:"summaries"`

	Path string `json:"-"`
	adj  map[string]map[string]float64
	out  map[string][]string
}

// NewStore returns an empty store.
func NewStore(seed int64) *Store {
	store := &Store{Version: StoreVersion, Seed: seed}
	store.initMaps()
	return store
}

func (s *Store) initMaps() {
	if s.Documents == nil {
		s.Documents = map[string]*Document{}
	}
	if s.DocEntities == nil {
		s.DocEntities = map[string][]DocEntity{}
	}
	if s.DocRelations == nil {
		s.DocRelations = map[string][]DocRelation{}
	}
	if s.Nodes == nil {
		s.Nodes = map[string]*Node{}
	}
	if s.Edges == nil {
		s.Edges = map[string]*Edge{}
	}
	if s.Summaries == nil {
		s.Summaries = map[string]*Summary{}
	}
	if s.Communities.Assignments == nil {
		s.Communities.Assignments = map[string]int{}
	}
	if s.Communities.Members == nil {
		s.Communities.Members = map[string][]string{}
	}
}

// LoadStore reads a store JSON file. A missing file gives an empty store.
func LoadStore(path string) (*Store, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			store := NewStore(42)
			store.Path = path
			return store, nil
		}
		return nil, err
	}
	store := &Store{}
	if err := json.Unmarshal(raw, store); err != nil {
		return nil, fmt.Errorf("store %s is not valid JSON: %w", path, err)
	}
	store.Path = path
	store.initMaps()
	store.Recompute()
	return store, nil
}

// Save writes the store as pretty JSON with a trailing newline.
func (s *Store) Save(path string) error {
	target := path
	if target == "" {
		target = s.Path
	}
	if target == "" {
		return fmt.Errorf("no store path given")
	}
	if dir := filepath.Dir(target); dir != "" {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
	}
	raw, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	raw = append(raw, '\n')
	tmp := target + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, target)
}

func (s *Store) invalidate() {
	s.adj = nil
	s.out = nil
}

// DocumentSHA returns the stored sha256 for a doc id, or "".
func (s *Store) DocumentSHA(docID string) string {
	doc := s.Documents[docID]
	if doc == nil {
		return ""
	}
	return doc.SHA256
}

// PutDocument stores one document's records and clears communities and
// summaries. It does not re-fold the graph; call Recompute after a batch.
func (s *Store) PutDocument(docID, sha256 string, chunks []Chunk, entityRecords []DocEntity, relationRecords []DocRelation, extractor, sourcePath string) {
	if chunks == nil {
		chunks = []Chunk{}
	}
	if entityRecords == nil {
		entityRecords = []DocEntity{}
	}
	if relationRecords == nil {
		relationRecords = []DocRelation{}
	}
	s.Documents[docID] = &Document{ID: docID, Path: sourcePath, SHA256: sha256, Extractor: extractor, Chunks: chunks}
	s.DocEntities[docID] = entityRecords
	s.DocRelations[docID] = relationRecords
	s.Communities = Communities{Assignments: map[string]int{}, Members: map[string][]string{}}
	s.Summaries = map[string]*Summary{}
}

// AddDocument stores one document's records, clears communities and summaries,
// and re-folds the graph.
func (s *Store) AddDocument(docID, sha256 string, chunks []Chunk, entityRecords []DocEntity, relationRecords []DocRelation, extractor, sourcePath string) {
	s.PutDocument(docID, sha256, chunks, entityRecords, relationRecords, extractor, sourcePath)
	s.Recompute()
}

// DropDocument deletes a document's records without re-folding the graph.
func (s *Store) DropDocument(docID string) bool {
	_, existed := s.Documents[docID]
	delete(s.Documents, docID)
	delete(s.DocEntities, docID)
	delete(s.DocRelations, docID)
	if existed {
		s.Communities = Communities{Assignments: map[string]int{}, Members: map[string][]string{}}
		s.Summaries = map[string]*Summary{}
	}
	return existed
}

// RemoveDocument deletes a document and re-folds the graph when it existed.
func (s *Store) RemoveDocument(docID string) bool {
	existed := s.DropDocument(docID)
	if existed {
		s.Recompute()
	}
	return existed
}

// Recompute folds doc_entities and doc_relations into nodes and edges.
func (s *Store) Recompute() {
	s.initMaps()
	nodes := map[string]*Node{}
	nameCounts := map[string]map[string]int{}
	edges := map[string]*Edge{}

	ensureNode := func(name, entityType string) *Node {
		nodeID := textutil.Slugify(name)
		if name == "" || nodeID == "node" {
			return nil
		}
		node := nodes[nodeID]
		if node == nil {
			if entityType == "" {
				entityType = "entity"
			}
			node = &Node{ID: nodeID, Name: name, Type: entityType, Aliases: []string{}, Chunks: []string{}}
			nodes[nodeID] = node
		} else if entityType != "" && entityType != "entity" && node.Type == "entity" {
			node.Type = entityType
		}
		counts := nameCounts[nodeID]
		if counts == nil {
			counts = map[string]int{}
			nameCounts[nodeID] = counts
		}
		counts[name]++
		return node
	}

	docIDs := sortedKeysEntities(s.DocEntities)
	for _, docID := range docIDs {
		for _, record := range s.DocEntities[docID] {
			name := strings.TrimSpace(record.Name)
			if name == "" {
				continue
			}
			node := ensureNode(name, record.Type)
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

	relDocIDs := sortedKeysRelations(s.DocRelations)
	for _, docID := range relDocIDs {
		for _, record := range s.DocRelations[docID] {
			source := strings.TrimSpace(record.Source)
			target := strings.TrimSpace(record.Target)
			if source == "" || target == "" {
				continue
			}
			sourceNode := ensureNode(source, "")
			targetNode := ensureNode(target, "")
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
			edge := edges[key]
			if edge == nil {
				edge = &Edge{Key: key, Source: sourceNode.ID, Target: targetNode.ID, Type: relType, Chunks: []string{}, Evidence: []string{}}
				edges[key] = edge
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

	for nodeID, node := range nodes {
		counts := nameCounts[nodeID]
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

	s.Nodes = nodes
	s.Edges = edges
	s.invalidate()
}

func sortedKeysEntities(m map[string][]DocEntity) []string {
	keys := make([]string, 0, len(m))
	for key := range m {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

func sortedKeysRelations(m map[string][]DocRelation) []string {
	keys := make([]string, 0, len(m))
	for key := range m {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

func containsString(items []string, target string) bool {
	for _, item := range items {
		if item == target {
			return true
		}
	}
	return false
}

// AllChunks returns every chunk ordered by doc id.
func (s *Store) AllChunks() []Chunk {
	docIDs := make([]string, 0, len(s.Documents))
	for docID := range s.Documents {
		docIDs = append(docIDs, docID)
	}
	sort.Strings(docIDs)
	out := []Chunk{}
	for _, docID := range docIDs {
		out = append(out, s.Documents[docID].Chunks...)
	}
	return out
}

// ChunkByID returns a chunk by its id.
func (s *Store) ChunkByID(chunkID string) (Chunk, bool) {
	docID := chunkID
	if idx := strings.Index(chunkID, "#"); idx >= 0 {
		docID = chunkID[:idx]
	}
	doc := s.Documents[docID]
	if doc == nil {
		return Chunk{}, false
	}
	for _, chunk := range doc.Chunks {
		if chunk.ID == chunkID {
			return chunk, true
		}
	}
	return Chunk{}, false
}

// Adjacency returns the symmetric weighted adjacency map.
func (s *Store) Adjacency() map[string]map[string]float64 {
	if s.adj != nil {
		return s.adj
	}
	adj := map[string]map[string]float64{}
	for nodeID := range s.Nodes {
		adj[nodeID] = map[string]float64{}
	}
	for _, edge := range s.Edges {
		weight := float64(edge.Weight)
		if adj[edge.Source] == nil {
			adj[edge.Source] = map[string]float64{}
		}
		if adj[edge.Target] == nil {
			adj[edge.Target] = map[string]float64{}
		}
		adj[edge.Source][edge.Target] += weight
		adj[edge.Target][edge.Source] += weight
	}
	s.adj = adj
	return adj
}

// OutEdges maps each node id to incident edge keys sorted by key.
func (s *Store) OutEdges() map[string][]string {
	if s.out != nil {
		return s.out
	}
	mapping := map[string][]string{}
	for nodeID := range s.Nodes {
		mapping[nodeID] = []string{}
	}
	keys := make([]string, 0, len(s.Edges))
	for key := range s.Edges {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		edge := s.Edges[key]
		mapping[edge.Source] = append(mapping[edge.Source], key)
		mapping[edge.Target] = append(mapping[edge.Target], key)
	}
	s.out = mapping
	return mapping
}

// Degree is the weighted degree of a node.
func (s *Store) Degree(nodeID string) float64 {
	total := 0.0
	for _, weight := range s.Adjacency()[nodeID] {
		total += weight
	}
	return total
}

// Neighbors returns sorted neighbor ids.
func (s *Store) Neighbors(nodeID string) []string {
	out := []string{}
	for other := range s.Adjacency()[nodeID] {
		out = append(out, other)
	}
	sort.Strings(out)
	return out
}

// Stats returns simple counts.
type Stats struct {
	Documents   int `json:"documents"`
	Chunks      int `json:"chunks"`
	Nodes       int `json:"nodes"`
	Edges       int `json:"edges"`
	Communities int `json:"communities"`
	Summaries   int `json:"summaries"`
}

// Stats computes store counts.
func (s *Store) Stats() Stats {
	total := 0
	for _, doc := range s.Documents {
		total += len(doc.Chunks)
	}
	return Stats{
		Documents:   len(s.Documents),
		Chunks:      total,
		Nodes:       len(s.Nodes),
		Edges:       len(s.Edges),
		Communities: len(s.Communities.Members),
		Summaries:   len(s.Summaries),
	}
}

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
