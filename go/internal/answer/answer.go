// Package answer generates cited answers from evidence. No answer without
// evidence: the offline path abstains when nothing matches.
package answer

import (
	"math"
	"regexp"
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

// AnswerSystem is the prompt for model answers.
const AnswerSystem = "You answer a question from evidence only. Reply in one short sentence. " +
	"Cite every source chunk you use by its id in square brackets, for example [doc#0000]. " +
	"If the evidence does not answer the question, reply exactly: INSUFFICIENT EVIDENCE."

var citationRe = regexp.MustCompile(`\[([A-Za-z0-9_.\-]+#\d+)\]`)
var spaceBeforePunctRe = regexp.MustCompile(`\s+([.,;:])`)

// Tokens counts answer tokens.
type Tokens struct {
	Prompt     int  `json:"prompt"`
	Completion int  `json:"completion"`
	Estimated  bool `json:"estimated"`
}

// RetrievalSummary is the compact retrieval view stored with each answer.
type RetrievalSummary struct {
	Seeds       []string `json:"seeds"`
	LexicalHits []string `json:"lexical_hits"`
	Paths       []string `json:"paths"`
	Evidence    []string `json:"evidence"`
}

// Result is one answer with citations and graph paths.
type Result struct {
	Answer    string              `json:"answer"`
	Abstained bool                `json:"abstained"`
	Citations []string            `json:"citations"`
	Paths     []string            `json:"paths"`
	Mode      string              `json:"mode"`
	Model     string              `json:"model,omitempty"`
	Evidence  []retrieve.Evidence `json:"evidence"`
	Retrieval RetrievalSummary    `json:"retrieval"`
	Tokens    Tokens              `json:"tokens"`
	LatencyMs float64             `json:"latency_ms"`
	Fallback  string              `json:"fallback,omitempty"`
}

func retrievalSummary(ret retrieve.Result) RetrievalSummary {
	summary := RetrievalSummary{
		Seeds: append([]string{}, ret.SeedNames...), LexicalHits: []string{},
		Paths: []string{}, Evidence: []string{},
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
		Answer: AbstainText, Abstained: true, Citations: []string{}, Paths: []string{},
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
				if !containsString(citations, chunkID) {
					if _, ok := view.ChunkIndexByID(chunkID); ok {
						citations = append(citations, chunkID)
					}
				}
			}
		}
	}
	return Result{
		Answer: sentence, Abstained: false, Citations: citations, Paths: pathsUsed,
		Mode: "offline-extractive", Evidence: ret.Evidence, Retrieval: retrievalSummary(ret),
		Tokens: Tokens{}, LatencyMs: elapsedMs(started),
	}
}

func buildLLMPrompt(query string, ret retrieve.Result) string {
	lines := []string{"Question: " + query, "Evidence chunks:"}
	for _, item := range ret.Evidence {
		text := strings.ReplaceAll(item.Text, "\n", " ")
		if textutil.RuneLen(text) > 360 {
			cut := string([]rune(text)[:360])
			if idx := strings.LastIndex(cut, " "); idx > 0 {
				cut = cut[:idx]
			}
			text = cut + " ..."
		}
		lines = append(lines, "["+item.ChunkID+"] "+text)
	}
	if len(ret.Paths) > 0 {
		lines = append(lines, "Graph paths:")
		paths := ret.Paths
		if len(paths) > 6 {
			paths = paths[:6]
		}
		for _, path := range paths {
			lines = append(lines, "- "+path.Text+" ("+strings.Join(path.Chunks, ", ")+")")
		}
	}
	lines = append(lines, "Answer:")
	return strings.Join(lines, "\n")
}

func llmAnswer(view *index.View, query string, ret retrieve.Result, client *llm.Client, started time.Time, maxTokens int) Result {
	evidenceIDs := []string{}
	for _, item := range ret.Evidence {
		evidenceIDs = append(evidenceIDs, item.ChunkID)
	}
	if len(evidenceIDs) == 0 {
		return abstain(ret, "llm", started, "")
	}
	user := buildLLMPrompt(query, ret)
	reply, err := client.Chat(AnswerSystem, user, maxTokens)
	if err != nil {
		return OfflineAnswer(view, query, ret, started)
	}
	content := strings.Join(strings.Fields(reply.Content), " ")
	tokens := Tokens{Prompt: reply.PromptTokens, Completion: reply.CompletionTokens, Estimated: reply.Estimated}
	if content == "" {
		result := OfflineAnswer(view, query, ret, started)
		result.Fallback = "empty model reply"
		return result
	}
	if strings.Contains(strings.ToUpper(content), "INSUFFICIENT EVIDENCE") {
		result := abstain(ret, "llm", started, "")
		result.Tokens = tokens
		result.LatencyMs = elapsedMs(started)
		return result
	}
	citations := []string{}
	for _, match := range citationRe.FindAllStringSubmatch(content, -1) {
		chunkID := match[1]
		if containsString(evidenceIDs, chunkID) && !containsString(citations, chunkID) {
			citations = append(citations, chunkID)
		}
	}
	if len(citations) == 0 {
		result := OfflineAnswer(view, query, ret, started)
		result.Fallback = "model reply had no valid chunk citation"
		result.Tokens = tokens
		return result
	}
	answerText := citationRe.ReplaceAllString(content, "")
	answerText = spaceBeforePunctRe.ReplaceAllString(answerText, "$1")
	answerText = strings.TrimSpace(strings.Join(strings.Fields(answerText), " "))
	pathsUsed := []string{}
	lowered := strings.ToLower(answerText)
	for _, path := range ret.Paths {
		shares := false
		for _, chunkID := range path.Chunks {
			if containsString(citations, chunkID) {
				shares = true
				break
			}
		}
		named := false
		for _, name := range path.NodeNames {
			if textutil.NamedIn(lowered, name) {
				named = true
				break
			}
		}
		if shares || named {
			pathsUsed = append(pathsUsed, path.Text)
		}
	}
	return Result{
		Answer: answerText, Abstained: false, Citations: citations, Paths: pathsUsed,
		Mode: "llm", Model: reply.Model, Evidence: ret.Evidence, Retrieval: retrievalSummary(ret),
		Tokens: tokens, LatencyMs: elapsedMs(started),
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
// network; in llm mode a failed or uncited reply falls back to offline.
func Question(view *index.View, query, mode string, client *llm.Client, opts Options) Result {
	started := time.Now()
	ret := retrieve.Retrieve(view, query, opts.Retrieve)
	if mode == "llm" && client != nil {
		maxTokens := opts.MaxTokens
		if maxTokens == 0 {
			maxTokens = 120
		}
		return llmAnswer(view, query, ret, client, started, maxTokens)
	}
	return OfflineAnswer(view, query, ret, started)
}

func containsString(items []string, target string) bool {
	for _, item := range items {
		if item == target {
			return true
		}
	}
	return false
}
