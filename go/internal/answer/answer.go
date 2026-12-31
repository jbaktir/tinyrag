// Package answer generates cited answers from evidence. No answer without
// evidence: the offline path abstains when nothing matches.
package answer

import (
	"math"
	"sort"
	"strings"
	"time"

	"github.com/jbaktir/tinyrag/internal/index"
	"github.com/jbaktir/tinyrag/internal/llm"
	"github.com/jbaktir/tinyrag/internal/retrieve"
	"github.com/jbaktir/tinyrag/internal/textutil"
)

// AbstainText is the answer when evidence is missing or does not match.
const AbstainText = "I cannot answer from the corpus evidence."

// Tokens counts answer tokens.
type Tokens struct {
	Prompt     int  `json:"prompt"`
	Completion int  `json:"completion"`
	Estimated  bool `json:"estimated"`
}

// RetrievalSummary is the compact retrieval view stored with each answer.
type RetrievalSummary struct {
	Seeds                []string `json:"seeds"`
	LexicalHits          []string `json:"lexical_hits"`
	Paths                []string `json:"paths"`
	Evidence             []string `json:"evidence"`
	QualificationSeeking bool     `json:"qualification_seeking"`
}

// CitationDetail shows why a citation is present. RelationType and
// SourceChunk are set when the cited chunk was pulled from a related edge.
type CitationDetail struct {
	ChunkID string `json:"chunk_id"`
	// Kind is "lexical" or "pulled", matching the evidence chunk kind.
	Kind         string `json:"kind"`
	RelationType string `json:"relation_type,omitempty"`
	SourceChunk  string `json:"source_chunk,omitempty"`
}

// Result is one answer with citations and graph paths.
type Result struct {
	Answer          string              `json:"answer"`
	Abstained       bool                `json:"abstained"`
	Citations       []string            `json:"citations"`
	CitationDetails []CitationDetail    `json:"citation_details,omitempty"`
	Paths           []string            `json:"paths"`
	Mode            string              `json:"mode"`
	Model           string              `json:"model,omitempty"`
	Evidence        []retrieve.Evidence `json:"evidence"`
	Retrieval       RetrievalSummary    `json:"retrieval"`
	Tokens          Tokens              `json:"tokens"`
	LatencyMs       float64             `json:"latency_ms"`
	Fallback        string              `json:"fallback,omitempty"`
}

func retrievalSummary(ret retrieve.Result) RetrievalSummary {
	summary := RetrievalSummary{
		Seeds: append([]string{}, ret.SeedNames...), LexicalHits: []string{},
		Paths: []string{}, Evidence: []string{},
		QualificationSeeking: ret.QualificationSeeking,
	}
	for _, hit := range ret.LexicalHits {
		summary.LexicalHits = append(summary.LexicalHits, hit.ChunkID)
	}
	for _, path := range ret.Paths {
		summary.Paths = append(summary.Paths, path.Text)
	}
	for _, item := range ret.Evidence {
		summary.Evidence = append(summary.Evidence, item.ChunkID)
	}
	return summary
}

func round1(value float64) float64 {
	return math.Round(value*10) / 10
}

func elapsedMs(started time.Time) float64 {
	return round1(float64(time.Since(started).Microseconds()) / 1000.0)
}

func abstain(ret retrieve.Result, mode string, started time.Time, fallback string) Result {
	return Result{
		Answer: AbstainText, Abstained: true, Citations: []string{}, CitationDetails: []CitationDetail{}, Paths: []string{},
		Mode: mode, Evidence: ret.Evidence, Retrieval: retrievalSummary(ret),
		Tokens: Tokens{}, LatencyMs: elapsedMs(started), Fallback: fallback,
	}
}

// OfflineAnswer is the deterministic extractive answerer.
func OfflineAnswer(view *index.View, query string, ret retrieve.Result, started time.Time) Result {
	queryTerms := textutil.ContentWords(query)
	if len(ret.Evidence) == 0 || len(queryTerms) == 0 {
		return abstain(ret, "offline-extractive", started, "")
	}

	endpointNames := []string{}
	intermediateNames := []string{}
	lastHopChunks := map[string]bool{}
	lastEdgeTerms := []string{}
	if ret.UseGraph {
		for _, path := range ret.Paths {
			names := path.NodeNames
			if len(names) >= 2 && !containsString(endpointNames, names[len(names)-1]) {
				endpointNames = append(endpointNames, names[len(names)-1])
			}
			for _, name := range names[1 : len(names)-1] {
				if !containsString(endpointNames, name) && !containsString(intermediateNames, name) {
					intermediateNames = append(intermediateNames, name)
				}
			}
		}
		for _, path := range ret.FocusPaths {
			if len(path.Edges) == 0 {
				continue
			}
			last := path.Edges[len(path.Edges)-1]
			for _, chunkID := range last.Chunks {
				lastHopChunks[chunkID] = true
			}
			for _, token := range strings.Split(strings.ToLower(last.Type), "_") {
				if token != "" && !containsString(lastEdgeTerms, token) {
					lastEdgeTerms = append(lastEdgeTerms, token)
				}
			}
		}
	}

	type candidate struct {
		total    float64
		rank     int
		sIndex   int
		sentence string
		item     retrieve.Evidence
	}
	candidates := []candidate{}
	for rank, item := range ret.Evidence {
		for sIndex, sentence := range textutil.SplitSentences(item.Text) {
			words := textutil.Tokenize(sentence)
			matched := map[string]bool{}
			for _, term := range queryTerms {
				for _, word := range words {
					if textutil.TermMatches(term, word) {
						matched[term] = true
						break
					}
				}
			}
			if len(matched) == 0 {
				continue
			}
			sentenceLower := strings.ToLower(sentence)
			graphBonus := 0.0
			if ret.UseGraph {
				if len(item.PulledBy) > 0 {
					graphBonus += 2.5
				}
				for _, name := range endpointNames {
					if textutil.NamedIn(sentenceLower, name) {
						graphBonus = 2.5
						break
					}
				}
				if graphBonus == 0.0 {
					for _, name := range intermediateNames {
						if textutil.NamedIn(sentenceLower, name) {
							graphBonus = 0.5
							break
						}
					}
				}
				if lastHopChunks[item.ChunkID] {
					graphBonus += 0.75
				}
				for _, term := range lastEdgeTerms {
					matchedEdge := false
					for _, word := range words {
						if textutil.TermMatches(term, word) {
							matchedEdge = true
							break
						}
					}
					if matchedEdge {
						graphBonus += 1.0
						break
					}
				}
			}
			total := float64(len(matched)) + graphBonus
			candidates = append(candidates, candidate{total, rank, sIndex, sentence, item})
		}
	}
	if len(candidates) == 0 {
		return abstain(ret, "offline-extractive", started, "")
	}
	sort.SliceStable(candidates, func(i, j int) bool {
		if candidates[i].total != candidates[j].total {
			return candidates[i].total > candidates[j].total
		}
		if candidates[i].rank != candidates[j].rank {
			return candidates[i].rank < candidates[j].rank
		}
		return candidates[i].sIndex < candidates[j].sIndex
	})
	best := candidates[0]
	sentence := best.sentence
	chunkItem := best.item
	sentenceLower := strings.ToLower(sentence)

	citations := []string{chunkItem.ChunkID}
	chunkKind := chunkItem.Kind
	if chunkKind == "" {
		chunkKind = "lexical"
	}
	evidenceKinds := map[string]string{}
	for _, item := range ret.Evidence {
		kind := item.Kind
		if kind == "" {
			kind = "lexical"
		}
		evidenceKinds[item.ChunkID] = kind
	}
	citationDetails := []CitationDetail{{ChunkID: chunkItem.ChunkID, Kind: chunkKind}}
	appendCitation := func(chunkID, relType, sourceChunk string) {
		kind := evidenceKinds[chunkID]
		if kind == "" {
			kind = "lexical"
		}
		if !containsString(citations, chunkID) {
			citations = append(citations, chunkID)
			citationDetails = append(citationDetails, CitationDetail{ChunkID: chunkID, Kind: kind, RelationType: relType, SourceChunk: sourceChunk})
			return
		}
		if relType == "" {
			return
		}
		for i := range citationDetails {
			if citationDetails[i].ChunkID == chunkID && citationDetails[i].RelationType == "" {
				citationDetails[i].Kind = kind
				citationDetails[i].RelationType = relType
				citationDetails[i].SourceChunk = sourceChunk
				return
			}
		}
	}
	if ret.UseGraph {
		for _, item := range ret.Evidence {
			for _, pull := range item.PulledBy {
				appendCitation(item.ChunkID, pull.RelationType, pull.SourceChunk)
			}
		}
	}
	pathsUsed := []string{}
	if ret.UseGraph {
		for _, path := range ret.Paths {
			sharesChunk := false
			for _, chunkID := range path.Chunks {
				if containsString(citations, chunkID) {
					sharesChunk = true
					break
				}
			}
			namesSentence := false
			for _, name := range path.NodeNames {
				if textutil.NamedIn(sentenceLower, name) {
					namesSentence = true
					break
				}
			}
			if !sharesChunk && !namesSentence {
				continue
			}
			pathsUsed = append(pathsUsed, path.Text)
			for _, chunkID := range path.Chunks {
				if _, ok := view.ChunkIndexByID(chunkID); ok {
					appendCitation(chunkID, "", "")
				}
			}
		}
	}
	return Result{
		Answer: sentence, Abstained: false, Citations: citations, CitationDetails: citationDetails, Paths: pathsUsed,
		Mode: "offline-extractive", Evidence: ret.Evidence, Retrieval: retrievalSummary(ret),
		Tokens: Tokens{}, LatencyMs: elapsedMs(started),
	}
}

// Options controls answer generation.
type Options struct {
	Retrieve  retrieve.Options
	MaxTokens int
}

// DefaultOptions matches the v0.1 defaults.
func DefaultOptions() Options {
	return Options{Retrieve: retrieve.DefaultOptions(), MaxTokens: 120}
}

// Question runs retrieval and answering. In offline mode it never uses the
// network; in llm mode a failed or uncited reply falls back to offline, except
// an HTTP 401 from the endpoint, which is returned as an error.
func Question(view *index.View, query, mode string, client *llm.Client, opts Options) (Result, error) {
	started := time.Now()
	ret := retrieve.Retrieve(view, query, opts.Retrieve)
	if mode == "llm" && client != nil {
		maxTokens := opts.MaxTokens
		if maxTokens == 0 {
			maxTokens = 120
		}
		return llmAnswer(view, query, ret, client, started, maxTokens)
	}
	return OfflineAnswer(view, query, ret, started), nil
}

func containsString(items []string, target string) bool {
	for _, item := range items {
		if item == target {
			return true
		}
	}
	return false
}
