// Package retrieve combines BM25 lexical search with graph traversal from
// seed entities. The lexical scorer is the seam where another scorer (for
// example embeddings) can replace BM25 later.
package retrieve

import (
	"math"
	"sort"
	"strings"

	"github.com/jbaktir/tinyrag/internal/index"
	"github.com/jbaktir/tinyrag/internal/qualify"
)

// MaxFocusPaths is the maximum number of focus paths kept.
const MaxFocusPaths = 3

// MaxPulledChunks is the cap on 1-hop related chunks pulled from top hits.
// MaxPulledPerHit is the cap on pulled chunks from one top lexical hit.
// MaxPulledPerHitException raises that cap when the hit has a direct
// EXCEPTION edge.
const (
	MaxPulledChunks          = 4
	MaxPulledPerHit          = 2
	MaxPulledPerHitException = 3
)

// Options controls retrieval.
type Options struct {
	KChunks   int
	Hops      int
	MaxChunks int
	MaxPaths  int
	UseGraph  bool
	// NoExpand turns off the 1-hop related chunk pull for comparison.
	NoExpand bool
	// Scorer replaces the default BM25 scorer when set.
	Scorer Scorer
	// QueryEmbedder enables dense or hybrid retrieval when the index has
	// chunk embeddings. Scorer, when set, wins over this seam.
	QueryEmbedder QueryEmbedder
	// RetrievalMode is bm25 (default), dense or hybrid.
	RetrievalMode string
	// HybridWeight is the BM25 weight in fused scoring (default 0.5).
	HybridWeight float64
}

// DefaultOptions matches the v0.1 budget for both graph and no-graph modes.
func DefaultOptions() Options {
	return Options{KChunks: 4, Hops: 2, MaxChunks: 4, MaxPaths: 8, UseGraph: true}
}

// PullInfo says why a related chunk was pulled: its relation type and the
// top-hit source chunk that linked to it.
type PullInfo struct {
	RelationType string `json:"relation_type"`
	SourceChunk  string `json:"source_chunk"`
}

// Evidence is one evidence chunk with its score and sources.
type Evidence struct {
	ChunkID string  `json:"chunk_id"`
	DocID   string  `json:"doc_id"`
	Heading string  `json:"heading"`
	Text    string  `json:"text"`
	Score   float64 `json:"score"`
	// Kind is "lexical" for BM25 or graph-path evidence and "pulled" for a
	// related chunk added by the 1-hop pull.
	Kind     string     `json:"kind"`
	Sources  []string   `json:"sources"`
	PulledBy []PullInfo `json:"pulled_by,omitempty"`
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
	Query                string       `json:"query"`
	UseGraph             bool         `json:"use_graph"`
	ChunksConsidered     int          `json:"chunks_considered"`
	LexicalHits          []LexicalHit `json:"lexical_hits"`
	Seeds                []string     `json:"seeds"`
	SeedNames            []string     `json:"seed_names"`
	Paths                []PathInfo   `json:"paths"`
	FocusPaths           []index.Path `json:"-"`
	QualificationSeeking bool         `json:"qualification_seeking"`
	Evidence             []Evidence   `json:"evidence"`
}

func round4(value float64) float64 {
	return math.Round(value*10000) / 10000
}

// Retrieve runs lexical search plus optional graph traversal.
func Retrieve(view *index.View, query string, opts Options) Result {
	result := Result{
		Query: query, UseGraph: opts.UseGraph, ChunksConsidered: view.ChunkCount(),
		LexicalHits: []LexicalHit{}, Seeds: []string{}, SeedNames: []string{},
		Paths: []PathInfo{}, FocusPaths: []index.Path{}, Evidence: []Evidence{},
		QualificationSeeking: qualify.IsQualificationSeeking(query),
	}
	queryTerms := index.QueryTerms(query)
	scorer := scorerForQuery(view, query, queryTerms, opts)
	hits := scorer.Score(view, queryTerms, opts.KChunks)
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
	lexicalSet := map[string]bool{}
	lexicalOrder := make([]string, 0, len(hits))
	for _, hit := range hits {
		chunkIdx := hit.ChunkIdx
		evidence[hit.ChunkID] = &Evidence{
			ChunkID: hit.ChunkID, DocID: view.ChunkDocID(chunkIdx), Heading: view.ChunkHeading(chunkIdx),
			Text: view.ChunkText(chunkIdx), Score: rawScores[hit.ChunkID], Kind: "lexical", Sources: []string{"lexical"},
		}
		lexicalSet[hit.ChunkID] = true
		lexicalOrder = append(lexicalOrder, hit.ChunkID)
	}
	if !opts.UseGraph {
		result.Evidence = rankEvidence(evidence, opts.MaxChunks)
		return result
	}
	pulledOrder := []string{}
	graphOrder := []string{}

	if view.ExternalGraph() && !opts.NoExpand {
		type pullCandidate struct {
			priority        int
			relType         string
			hitOrder        int
			edgeIdx         uint32
			source          string
			target          uint32
			directed        bool
			directException bool
		}
		containsChunk := func(list []uint32, target uint32) bool {
			for _, ci := range list {
				if ci == target {
					return true
				}
			}
			return false
		}
		candidates := []pullCandidate{}
		hitDirectException := map[int]bool{}
		for hitOrder, hit := range hits {
			for ei := uint32(0); ei < uint32(view.EdgeCount()); ei++ {
				edgeChunks := view.EdgeChunks(ei)
				touches := false
				for _, ci := range edgeChunks {
					if ci == hit.ChunkIdx {
						touches = true
						break
					}
				}
				if !touches {
					continue
				}
				relType := strings.ToUpper(view.EdgeType(ei))
				priority := 3
				switch relType {
				case "EXCEPTION":
					priority = 0
				case "LIMITATION":
					priority = 1
				case "CONDITION":
					priority = 2
				}
				sourceNode := view.EdgeSource(ei)
				targetNode := view.EdgeTarget(ei)
				hitIsSource := containsChunk(view.NodeChunks(sourceNode), hit.ChunkIdx)
				for _, ci := range edgeChunks {
					if ci == hit.ChunkIdx {
						continue
					}
					directed := hitIsSource && containsChunk(view.NodeChunks(targetNode), ci)
					if directed && relType == "EXCEPTION" {
						hitDirectException[hitOrder] = true
					}
					candidates = append(candidates, pullCandidate{
						priority: priority, relType: relType, hitOrder: hitOrder,
						edgeIdx: ei, source: hit.ChunkID, target: ci,
						directed: directed,
					})
				}
			}
		}
		// Source hit order comes first. Within one hit, closest relation types
		// come first. Ties keep edge index order; there is no relType
		// alphabetical tie-break.
		sort.SliceStable(candidates, func(i, j int) bool {
			a, b := candidates[i], candidates[j]
			if a.hitOrder != b.hitOrder {
				return a.hitOrder < b.hitOrder
			}
			if a.priority != b.priority {
				return a.priority < b.priority
			}
			return a.edgeIdx < b.edgeIdx
		})
		pulled := 0
		perHit := map[int]int{}
		seenPulled := map[string]bool{}
		for _, candidate := range candidates {
			targetID := view.ChunkID(candidate.target)
			if targetID == candidate.source {
				continue
			}
			// A chunk already in the lexical list is never pulled. If a
			// directed edge from a top hit points to it, keep the relation as
			// citation metadata without changing its lexical kind or rank.
			if lexicalSet[targetID] {
				if !candidate.directed {
					continue
				}
				existing := evidence[targetID]
				pull := PullInfo{RelationType: candidate.relType, SourceChunk: candidate.source}
				hasPull := false
				for _, item := range existing.PulledBy {
					if item == pull {
						hasPull = true
						break
					}
				}
				if !hasPull {
					existing.PulledBy = append(existing.PulledBy, pull)
				}
				continue
			}
			if pulled >= MaxPulledChunks {
				break
			}
			perHitCap := MaxPulledPerHit
			if hitDirectException[candidate.hitOrder] {
				perHitCap = MaxPulledPerHitException
			}
			if perHit[candidate.hitOrder] >= perHitCap {
				continue
			}
			if seenPulled[targetID] {
				continue
			}
			seenPulled[targetID] = true
			pull := PullInfo{RelationType: candidate.relType, SourceChunk: candidate.source}
			evidence[targetID] = &Evidence{
				ChunkID: targetID, DocID: view.ChunkDocID(candidate.target), Heading: view.ChunkHeading(candidate.target),
				Text: view.ChunkText(candidate.target), Score: round4(1.8 - 0.02*float64(pulled)),
				Kind: "pulled", Sources: []string{"pulled"}, PulledBy: []PullInfo{pull},
			}
			pulledOrder = append(pulledOrder, targetID)
			pulled++
			perHit[candidate.hitOrder]++
		}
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
					Text: view.ChunkText(chunkIdx), Score: score, Kind: "lexical", Sources: []string{"graph"},
				}
				graphOrder = append(graphOrder, chunkID)
			} else {
				existing.Score = base + bonus + 0.15
				if !containsString(existing.Sources, "graph") {
					existing.Sources = append(existing.Sources, "graph")
				}
			}
		}
	}
	mode := normalizeRetrievalMode(opts.RetrievalMode)
	if opts.QueryEmbedder == nil || !view.HasEmbeddings() {
		mode = "bm25"
	}
	if view.ExternalGraph() || mode != "bm25" {
		// Lexical/fused hits keep their order; pulled and graph-path chunks
		// never outrank them.
		result.Evidence = orderedEvidence(evidence, lexicalOrder, pulledOrder, graphOrder, opts.MaxChunks, result.QualificationSeeking)
	} else {
		result.Evidence = rankEvidence(evidence, opts.MaxChunks)
	}
	return result
}

// orderedEvidence keeps lexical hits in BM25 order, then appends pulled chunks
// in pull order, then extra graph-path chunks up to the non-pulled budget.
// Pulled chunks never displace lexical hits.
func orderedEvidence(evidence map[string]*Evidence, lexicalOrder, pulledOrder, graphOrder []string, maxChunks int, gated bool) []Evidence {
	items := make([]Evidence, 0, len(lexicalOrder)+len(pulledOrder)+len(graphOrder))
	copyItem := func(chunkID string) {
		item, ok := evidence[chunkID]
		if !ok {
			return
		}
		copied := *item
		copied.Score = round4(copied.Score)
		copied.Sources = append([]string{}, item.Sources...)
		if len(item.PulledBy) > 0 {
			copied.PulledBy = append([]PullInfo{}, item.PulledBy...)
		}
		items = append(items, copied)
	}
	lexical := make([]string, 0, len(lexicalOrder))
	for _, chunkID := range lexicalOrder {
		if maxChunks > 0 && len(lexical) >= maxChunks {
			break
		}
		lexical = append(lexical, chunkID)
	}
	isGatedPull := func(chunkID string) bool {
		item := evidence[chunkID]
		if item == nil || len(item.PulledBy) == 0 {
			return false
		}
		switch strings.ToUpper(item.PulledBy[0].RelationType) {
		case "EXCEPTION", "LIMITATION", "CONDITION":
			return true
		}
		return false
	}
	if gated && len(lexical) > 0 {
		// Qualification-seeking questions put pulled exception, limitation and
		// condition chunks right after the first lexical hit, inside top 5.
		copyItem(lexical[0])
		for _, chunkID := range pulledOrder {
			if isGatedPull(chunkID) {
				copyItem(chunkID)
			}
		}
		for _, chunkID := range lexical[1:] {
			copyItem(chunkID)
		}
		for _, chunkID := range pulledOrder {
			if !isGatedPull(chunkID) {
				copyItem(chunkID)
			}
		}
	} else {
		for _, chunkID := range lexical {
			copyItem(chunkID)
		}
		for _, chunkID := range pulledOrder {
			copyItem(chunkID)
		}
	}
	nonPulled := len(lexical)
	for _, chunkID := range graphOrder {
		if maxChunks > 0 && nonPulled >= maxChunks {
			break
		}
		copyItem(chunkID)
		nonPulled++
	}
	return items
}

func rankEvidence(evidence map[string]*Evidence, maxChunks int) []Evidence {
	items := make([]Evidence, 0, len(evidence))
	for _, item := range evidence {
		copied := *item
		copied.Score = round4(copied.Score)
		copied.Sources = append([]string{}, item.Sources...)
		if len(item.PulledBy) > 0 {
			copied.PulledBy = append([]PullInfo{}, item.PulledBy...)
		}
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
