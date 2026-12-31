// Package retrieve combines BM25 lexical search with graph traversal from
// seed entities. The lexical scorer is the seam where another scorer (for
// example embeddings) can replace BM25 later.
package retrieve

import (
	"math"
	"sort"
	"strings"

	"github.com/jbaktir/tinyrag/internal/index"
	"github.com/jbaktir/tinyrag/internal/textutil"
)

// MaxFocusPaths is the maximum number of focus paths kept.
const MaxFocusPaths = 3

// Options controls retrieval.
type Options struct {
	KChunks   int
	Hops      int
	MaxChunks int
	MaxPaths  int
	UseGraph  bool
}

// DefaultOptions matches the v0.1 budget for both graph and no-graph modes.
func DefaultOptions() Options {
	return Options{KChunks: 4, Hops: 2, MaxChunks: 4, MaxPaths: 8, UseGraph: true}
}

// Evidence is one evidence chunk with its score and sources.
type Evidence struct {
	ChunkID string   `json:"chunk_id"`
	DocID   string   `json:"doc_id"`
	Heading string   `json:"heading"`
	Text    string   `json:"text"`
	Score   float64  `json:"score"`
	Sources []string `json:"sources"`
}

// LexicalHit is one BM25 hit summary.
type LexicalHit struct {
	ChunkID string  `json:"chunk_id"`
	Score   float64 `json:"score"`
}

// PathInfo is the compact path shape in retrieval results.
type PathInfo struct {
	Hops      int      `json:"hops"`
	Relevance int      `json:"relevance"`
	NodeNames []string `json:"node_names"`
	Chunks    []string `json:"chunks"`
	Text      string   `json:"text"`
}

// Result is the full retrieval result.
type Result struct {
	Query            string       `json:"query"`
	UseGraph         bool         `json:"use_graph"`
	ChunksConsidered int          `json:"chunks_considered"`
	LexicalHits      []LexicalHit `json:"lexical_hits"`
	Seeds            []string     `json:"seeds"`
	SeedNames        []string     `json:"seed_names"`
	Paths            []PathInfo   `json:"paths"`
	FocusPaths       []index.Path `json:"-"`
	Evidence         []Evidence   `json:"evidence"`
}

func round4(value float64) float64 {
	return math.Round(value*10000) / 10000
}

// FindSeedNodes links query text to nodes by exact name/alias match, then by
// name tokens. Returns node indexes and ids.
func FindSeedNodes(view *index.View, query string, maxSeeds int) []uint32 {
	queryLower := strings.ToLower(query)
	queryTerms := textutil.ContentWords(query)
	type scored struct {
		score float64
		node  uint32
		id    string
	}
	items := []scored{}
	for i := 0; i < view.NodeCount(); i++ {
		node := uint32(i)
		names := append([]string{view.NodeName(node)}, view.NodeAliases(node)...)
		best := 0.0
		for _, name := range names {
			lowerName := strings.ToLower(name)
			if textutil.HasPhrase(queryLower, lowerName) {
				value := 1.0 + float64(textutil.RuneLen(name))/100.0
				if value > best {
					best = value
				}
			}
		}
		if best <= 0.0 {
			nameTerms := textutil.ContentWords(view.NodeName(node))
			if len(nameTerms) > 0 {
				allMatch := true
				for _, term := range nameTerms {
					found := false
					for _, qterm := range queryTerms {
						if textutil.TermMatches(term, qterm) {
							found = true
							break
						}
					}
					if !found {
						allMatch = false
						break
					}
				}
				if allMatch {
					best = 0.6
				}
			}
		}
		if best > 0.0 {
			items = append(items, scored{best, node, view.NodeID(node)})
		}
	}
	sort.SliceStable(items, func(i, j int) bool {
		if items[i].score != items[j].score {
			return items[i].score > items[j].score
		}
		return items[i].id < items[j].id
	})
	if len(items) > maxSeeds {
		items = items[:maxSeeds]
	}
	out := make([]uint32, len(items))
	for i, item := range items {
		out[i] = item.node
	}
	return out
}

// PathRelevance counts distinct query terms found in non-seed node names and
// relation types.
func PathRelevance(path index.Path, queryTerms []string) int {
	tokens := []string{}
	for _, name := range path.NodeNames {
		if len(path.NodeNames) > 0 && name == path.NodeNames[0] {
			continue
		}
		tokens = append(tokens, textutil.ContentWords(name)...)
	}
	for _, edge := range path.Edges {
		for _, token := range strings.Split(strings.ToLower(edge.Type), "_") {
			if token != "" {
				tokens = append(tokens, token)
			}
		}
	}
	seen := map[string]bool{}
	hits := 0
	for _, term := range queryTerms {
		if seen[term] {
			continue
		}
		seen[term] = true
		for _, token := range tokens {
			if textutil.TermMatches(term, token) {
				hits++
				break
			}
		}
	}
	return hits
}

// Retrieve runs lexical search plus optional graph traversal.
func Retrieve(view *index.View, query string, opts Options) Result {
	result := Result{
		Query: query, UseGraph: opts.UseGraph, ChunksConsidered: view.ChunkCount(),
		LexicalHits: []LexicalHit{}, Seeds: []string{}, SeedNames: []string{},
		Paths: []PathInfo{}, FocusPaths: []index.Path{}, Evidence: []Evidence{},
	}
	queryTerms := index.QueryTerms(query)
	hits := view.BM25(queryTerms, opts.KChunks)
	rawScores := map[string]float64{}
	maxRaw := 0.0
	if len(hits) > 0 {
		maxRaw = hits[0].Score
	}
	for _, hit := range hits {
		norm := 0.0
		if maxRaw > 0 {
			norm = hit.Score / maxRaw
		}
		rawScores[hit.ChunkID] = norm
		result.LexicalHits = append(result.LexicalHits, LexicalHit{ChunkID: hit.ChunkID, Score: round4(norm)})
	}
	evidence := map[string]*Evidence{}
	evidenceOrder := []string{}
	for _, hit := range hits {
		chunkIdx := hit.ChunkIdx
		evidence[hit.ChunkID] = &Evidence{
			ChunkID: hit.ChunkID, DocID: view.ChunkDocID(chunkIdx), Heading: view.ChunkHeading(chunkIdx),
			Text: view.ChunkText(chunkIdx), Score: rawScores[hit.ChunkID], Sources: []string{"lexical"},
		}
		evidenceOrder = append(evidenceOrder, hit.ChunkID)
	}
	if !opts.UseGraph {
		result.Evidence = rankEvidence(evidence, opts.MaxChunks)
		return result
	}

	seeds := FindSeedNodes(view, query, 2)
	seedIDs := make([]string, len(seeds))
	seedNames := make([]string, len(seeds))
	for i, seed := range seeds {
		seedIDs[i] = view.NodeID(seed)
		seedNames[i] = view.NodeName(seed)
	}
	result.Seeds = seedIDs
	result.SeedNames = seedNames

	pathPool := opts.MaxPaths * 32
	if pathPool < 64 {
		pathPool = 64
	}
	paths := view.FindPaths(seeds, opts.Hops, pathPool)
	type scoredPath struct {
		relevance int
		path      index.Path
	}
	scoredPaths := make([]scoredPath, 0, len(paths))
	for _, path := range paths {
		scoredPaths = append(scoredPaths, scoredPath{PathRelevance(path, queryTerms), path})
	}
	sort.SliceStable(scoredPaths, func(i, j int) bool {
		a, b := scoredPaths[i], scoredPaths[j]
		if a.relevance != b.relevance {
			return a.relevance > b.relevance
		}
		if a.path.Hops != b.path.Hops {
			return a.path.Hops < b.path.Hops
		}
		return a.path.Text < b.path.Text
	})
	focus := []scoredPath{}
	if len(scoredPaths) > 0 && scoredPaths[0].relevance >= 1 {
		topRelevance := scoredPaths[0].relevance
		best := []scoredPath{}
		for _, item := range scoredPaths {
			if item.relevance == topRelevance {
				best = append(best, item)
			}
		}
		fewestHops := best[0].path.Hops
		for _, item := range best {
			if item.path.Hops < fewestHops {
				fewestHops = item.path.Hops
			}
		}
		for _, item := range best {
			if item.path.Hops == fewestHops && len(focus) < MaxFocusPaths {
				focus = append(focus, item)
			}
		}
	}
	for _, item := range focus {
		result.FocusPaths = append(result.FocusPaths, item.path)
		if result.Paths == nil {
			result.Paths = []PathInfo{}
		}
		result.Paths = append(result.Paths, PathInfo{
			Hops: item.path.Hops, Relevance: item.relevance, NodeNames: item.path.NodeNames,
			Chunks: item.path.Chunks, Text: item.path.Text,
		})
	}

	for rank, item := range focus {
		bonus := 0.45 - 0.05*float64(rank)
		for _, chunkID := range item.path.Chunks {
			chunkIdx, ok := view.ChunkIndexByID(chunkID)
			if !ok {
				continue
			}
			base := rawScores[chunkID]
			existing := evidence[chunkID]
			if existing == nil {
				score := math.Max(base, 0.05) + bonus
				evidence[chunkID] = &Evidence{
					ChunkID: chunkID, DocID: view.ChunkDocID(chunkIdx), Heading: view.ChunkHeading(chunkIdx),
					Text: view.ChunkText(chunkIdx), Score: score, Sources: []string{"graph"},
				}
				evidenceOrder = append(evidenceOrder, chunkID)
			} else {
				existing.Score = base + bonus + 0.15
				if !containsString(existing.Sources, "graph") {
					existing.Sources = append(existing.Sources, "graph")
				}
			}
		}
	}
	result.Evidence = rankEvidence(evidence, opts.MaxChunks)
	return result
}

func rankEvidence(evidence map[string]*Evidence, maxChunks int) []Evidence {
	items := make([]Evidence, 0, len(evidence))
	for _, item := range evidence {
		copied := *item
		copied.Score = round4(copied.Score)
		copied.Sources = append([]string{}, item.Sources...)
		items = append(items, copied)
	}
	sort.SliceStable(items, func(i, j int) bool {
		if items[i].Score != items[j].Score {
			return items[i].Score > items[j].Score
		}
		return items[i].ChunkID < items[j].ChunkID
	})
	if len(items) > maxChunks {
		items = items[:maxChunks]
	}
	return items
}

func containsString(items []string, target string) bool {
	for _, item := range items {
		if item == target {
			return true
		}
	}
	return false
}
