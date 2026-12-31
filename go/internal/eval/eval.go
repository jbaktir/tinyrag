// Package eval scores the graph pipeline against the no-graph baseline on a
// gold QA set with exact-evidence scoring.
package eval

import (
	"bufio"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"strings"

	"github.com/jbaktir/tinyrag/internal/answer"
	"github.com/jbaktir/tinyrag/internal/index"
	"github.com/jbaktir/tinyrag/internal/llm"
	"github.com/jbaktir/tinyrag/internal/retrieve"
)

// GoldItem is one question with gold answer strings and gold chunk ids.
type GoldItem struct {
	ID             string   `json:"id"`
	Type           string   `json:"type"`
	Question       string   `json:"question"`
	AnswerContains []string `json:"answer_contains"`
	GoldChunks     []string `json:"gold_chunks"`
}

// LoadGold reads a gold jsonl file.
func LoadGold(path string) ([]GoldItem, error) {
	handle, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer handle.Close()
	items := []GoldItem{}
	scanner := bufio.NewScanner(handle)
	scanner.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	lineNo := 0
	for scanner.Scan() {
		lineNo++
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		var item GoldItem
		if err := json.Unmarshal([]byte(line), &item); err != nil {
			return nil, fmt.Errorf("gold line %d is not valid JSON: %w", lineNo, err)
		}
		if item.ID == "" || item.Question == "" {
			return nil, fmt.Errorf("gold line %d is missing id or question", lineNo)
		}
		if len(item.AnswerContains) == 0 {
			return nil, fmt.Errorf("gold line %d needs a non-empty answer_contains list", lineNo)
		}
		if len(item.GoldChunks) == 0 {
			return nil, fmt.Errorf("gold line %d needs a non-empty gold_chunks list", lineNo)
		}
		if item.Type == "" {
			item.Type = "untyped"
		}
		items = append(items, item)
	}
	if err := scanner.Err(); err != nil {
		return nil, err
	}
	if len(items) == 0 {
		return nil, fmt.Errorf("gold file has no questions: %s", path)
	}
	return items, nil
}

// Row is the scored result of one question.
type Row struct {
	ID                 string        `json:"id"`
	Type               string        `json:"type"`
	Question           string        `json:"question"`
	Answer             string        `json:"answer"`
	GoldChunks         []string      `json:"gold_chunks"`
	Citations          []string      `json:"citations"`
	GoldAnswerContains []string      `json:"gold_answer_contains"`
	Answered           bool          `json:"answered"`
	ContainsAnswer     bool          `json:"contains_answer"`
	EvidenceComplete   bool          `json:"evidence_complete"`
	EvidenceRecall     float64       `json:"evidence_recall"`
	Correct            bool          `json:"correct"`
	Paths              []string      `json:"paths"`
	Mode               string        `json:"mode"`
	Tokens             answer.Tokens `json:"tokens"`
	LatencyMs          float64       `json:"latency_ms"`
}

func round4(value float64) float64 {
	return math.Round(value*10000) / 10000
}

func round1(value float64) float64 {
	return math.Round(value*10) / 10
}

// ScoreAnswer applies exact-evidence scoring: answered, answer contains every
// gold string, and citations cover every gold chunk.
func ScoreAnswer(item GoldItem, result answer.Result) Row {
	citedGold := []string{}
	for _, chunkID := range item.GoldChunks {
		if containsString(result.Citations, chunkID) {
			citedGold = append(citedGold, chunkID)
		}
	}
	unique := map[string]bool{}
	for _, chunkID := range citedGold {
		unique[chunkID] = true
	}
	recall := 0.0
	if len(item.GoldChunks) > 0 {
		recall = round4(float64(len(unique)) / float64(len(item.GoldChunks)))
	}
	answered := !result.Abstained
	evidenceComplete := len(citedGold) == len(item.GoldChunks)
	containsAll := true
	answerLower := strings.ToLower(result.Answer)
	for _, text := range item.AnswerContains {
		if !strings.Contains(answerLower, strings.ToLower(text)) {
			containsAll = false
			break
		}
	}
	itemType := item.Type
	if itemType == "" {
		itemType = "untyped"
	}
	return Row{
		ID: item.ID, Type: itemType, Question: item.Question, Answer: result.Answer,
		GoldChunks: item.GoldChunks, Citations: result.Citations, GoldAnswerContains: item.AnswerContains,
		Answered: answered, ContainsAnswer: containsAll, EvidenceComplete: evidenceComplete,
		EvidenceRecall: recall, Correct: answered && containsAll && evidenceComplete,
		Paths: result.Paths, Mode: result.Mode, Tokens: result.Tokens, LatencyMs: result.LatencyMs,
	}
}

// TypeStats is the per-type accuracy bucket.
type TypeStats struct {
	N        int     `json:"n"`
	Correct  int     `json:"correct"`
	Accuracy float64 `json:"accuracy"`
}

// TokenTotals counts evaluation tokens.
type TokenTotals struct {
	Prompt     int `json:"prompt"`
	Completion int `json:"completion"`
}

// Aggregate is the summarized metrics for one mode.
type Aggregate struct {
	N                  int                  `json:"n"`
	Accuracy           float64              `json:"accuracy"`
	ExactEvidenceRate  float64              `json:"exact_evidence_rate"`
	ContainsAnswerRate float64              `json:"contains_answer_rate"`
	AbstainRate        float64              `json:"abstain_rate"`
	MeanEvidenceRecall float64              `json:"mean_evidence_recall"`
	ByType             map[string]TypeStats `json:"by_type"`
	MeanLatencyMs      float64              `json:"mean_latency_ms"`
	Tokens             TokenTotals          `json:"tokens"`
}

// SummarizeScores aggregates scored rows.
func SummarizeScores(rows []Row) Aggregate {
	n := len(rows)
	if n == 0 {
		return Aggregate{ByType: map[string]TypeStats{}}
	}
	byType := map[string]TypeStats{}
	correct, exact, contains, abstain := 0, 0, 0, 0
	recallSum := 0.0
	latencySum := 0.0
	prompt, completion := 0, 0
	for _, row := range rows {
		bucket := byType[row.Type]
		bucket.N++
		if row.Correct {
			bucket.Correct++
			correct++
		}
		byType[row.Type] = bucket
		if row.EvidenceComplete {
			exact++
		}
		if row.ContainsAnswer {
			contains++
		}
		if !row.Answered {
			abstain++
		}
		recallSum += row.EvidenceRecall
		latencySum += row.LatencyMs
		prompt += row.Tokens.Prompt
		completion += row.Tokens.Completion
	}
	for key, bucket := range byType {
		bucket.Accuracy = round4(float64(bucket.Correct) / float64(bucket.N))
		byType[key] = bucket
	}
	return Aggregate{
		N: n, Accuracy: round4(float64(correct) / float64(n)),
		ExactEvidenceRate:  round4(float64(exact) / float64(n)),
		ContainsAnswerRate: round4(float64(contains) / float64(n)),
		AbstainRate:        round4(float64(abstain) / float64(n)),
		MeanEvidenceRecall: round4(recallSum / float64(n)),
		ByType:             byType, MeanLatencyMs: round1(latencySum / float64(n)),
		Tokens: TokenTotals{Prompt: prompt, Completion: completion},
	}
}

// Config records the retrieval budget.
type Config struct {
	KChunks   int `json:"k_chunks"`
	Hops      int `json:"hops"`
	MaxChunks int `json:"max_chunks"`
}

// EvalReport is one mode's eval report.
type EvalReport struct {
	Label     string    `json:"label"`
	UseGraph  bool      `json:"use_graph"`
	Mode      string    `json:"mode"`
	Config    Config    `json:"config"`
	Aggregate Aggregate `json:"aggregate"`
	Rows      []Row     `json:"rows"`
}

// ComparisonReport compares graph and no-graph modes.
type ComparisonReport struct {
	Config  Config     `json:"config"`
	Mode    string     `json:"mode"`
	Graph   EvalReport `json:"graph"`
	NoGraph EvalReport `json:"no_graph"`
}

// RunEval scores the gold set in one mode. Both modes use the same answerer
// and the same evidence budget.
func RunEval(view *index.View, goldPath, mode string, client *llm.Client, opts retrieve.Options, maxTokens int) (EvalReport, error) {
	items, err := LoadGold(goldPath)
	if err != nil {
		return EvalReport{}, err
	}
	rows := []Row{}
	for _, item := range items {
		result, err := answer.Question(view, item.Question, mode, client, answer.Options{Retrieve: opts, MaxTokens: maxTokens})
		if err != nil {
			return EvalReport{}, err
		}
		rows = append(rows, ScoreAnswer(item, result))
	}
	label := "graph+lexical"
	if !opts.UseGraph {
		label = "no-graph (lexical only)"
	}
	return EvalReport{
		Label: label, UseGraph: opts.UseGraph, Mode: mode,
		Config:    Config{KChunks: opts.KChunks, Hops: opts.Hops, MaxChunks: opts.MaxChunks},
		Aggregate: SummarizeScores(rows), Rows: rows,
	}, nil
}

// RunComparison scores graph and no-graph modes on the same gold set.
func RunComparison(view *index.View, goldPath, mode string, client *llm.Client, opts retrieve.Options, maxTokens int) (ComparisonReport, error) {
	graphOpts := opts
	graphOpts.UseGraph = true
	graphReport, err := RunEval(view, goldPath, mode, client, graphOpts, maxTokens)
	if err != nil {
		return ComparisonReport{}, err
	}
	noGraphOpts := opts
	noGraphOpts.UseGraph = false
	noGraphReport, err := RunEval(view, goldPath, mode, client, noGraphOpts, maxTokens)
	if err != nil {
		return ComparisonReport{}, err
	}
	return ComparisonReport{
		Config: Config{KChunks: opts.KChunks, Hops: opts.Hops, MaxChunks: opts.MaxChunks},
		Mode:   mode, Graph: graphReport, NoGraph: noGraphReport,
	}, nil
}

func containsString(items []string, target string) bool {
	for _, item := range items {
		if item == target {
			return true
		}
	}
	return false
}
