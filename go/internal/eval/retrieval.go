package eval

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"strings"

	"github.com/jbaktir/tinyrag/internal/index"
	"github.com/jbaktir/tinyrag/internal/retrieve"
)

// RetrievalItem is one gold-set line for chunk retrieval metrics. Give either
// gold_chunks (labelled chunk ids) or answer_span (text found in the chunks).
type RetrievalItem struct {
	ID         string   `json:"id"`
	Question   string   `json:"question"`
	GoldChunks []string `json:"gold_chunks"`
	AnswerSpan string   `json:"answer_span"`
}

// RetrievalRow is the scored result of one retrieval question.
type RetrievalRow struct {
	ID             string   `json:"id"`
	Question       string   `json:"question"`
	GoldChunks     []string `json:"gold_chunks"`
	AnswerSpan     string   `json:"answer_span,omitempty"`
	Resolved       bool     `json:"resolved"`
	Rank           int      `json:"rank"`
	ReciprocalRank float64  `json:"reciprocal_rank"`
	HitAt1         bool     `json:"hit_at_1"`
	HitAt3         bool     `json:"hit_at_3"`
	HitAt5         bool     `json:"hit_at_5"`
	Retrieved      []string `json:"retrieved"`
}

// RetrievalReport holds recall@1, recall@3, recall@5 and MRR for a gold set.
// Recall@k is the share of questions where at least one gold chunk is in the
// top k retrieved chunks. MRR is the mean reciprocal rank of the first gold
// chunk.
type RetrievalReport struct {
	Gold       string         `json:"gold,omitempty"`
	Source     string         `json:"source,omitempty"`
	Questions  int            `json:"n"`
	Graph      bool           `json:"graph"`
	Unresolved int            `json:"unresolved"`
	RecallAt1  float64        `json:"recall_at_1"`
	RecallAt3  float64        `json:"recall_at_3"`
	RecallAt5  float64        `json:"recall_at_5"`
	MRR        float64        `json:"mrr"`
	Rows       []RetrievalRow `json:"rows"`
}

// LoadRetrievalGold reads a JSONL gold set: one object per line with question
// and either gold_chunks or answer_span. Blank lines and # comments are skipped.
func LoadRetrievalGold(path string) ([]RetrievalItem, error) {
	handle, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer handle.Close()
	items := []RetrievalItem{}
	scanner := bufio.NewScanner(handle)
	scanner.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	lineNo := 0
	for scanner.Scan() {
		lineNo++
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		var item RetrievalItem
		if err := json.Unmarshal([]byte(line), &item); err != nil {
			return nil, fmt.Errorf("gold line %d is not valid JSON: %w", lineNo, err)
		}
		if strings.TrimSpace(item.Question) == "" {
			return nil, fmt.Errorf("gold line %d is missing question", lineNo)
		}
		if len(item.GoldChunks) == 0 && strings.TrimSpace(item.AnswerSpan) == "" {
			return nil, fmt.Errorf("gold line %d needs gold_chunks or answer_span", lineNo)
		}
		if item.ID == "" {
			item.ID = fmt.Sprintf("q%02d", len(items)+1)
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

func normalizeText(text string) string {
	return strings.Join(strings.Fields(strings.ToLower(text)), " ")
}

func resolveGoldChunks(view *index.View, item RetrievalItem) []string {
	if len(item.GoldChunks) > 0 {
		return item.GoldChunks
	}
	span := normalizeText(item.AnswerSpan)
	if span == "" {
		return []string{}
	}
	matches := []string{}
	for i := 0; i < view.ChunkCount(); i++ {
		chunk := uint32(i)
		if strings.Contains(normalizeText(view.ChunkText(chunk)), span) {
			matches = append(matches, view.ChunkID(chunk))
		}
	}
	return matches
}

// RunRetrieval scores the evidence chunk ranking against a gold set. The
// evidence budget is raised to at least 5 chunks so recall@5 is measured.
func RunRetrieval(view *index.View, items []RetrievalItem, opts retrieve.Options) RetrievalReport {
	if opts.KChunks < 5 {
		opts.KChunks = 5
	}
	if opts.MaxChunks < 5 {
		opts.MaxChunks = 5
	}
	report := RetrievalReport{Questions: len(items), Graph: opts.UseGraph, Rows: []RetrievalRow{}}
	sumRR := 0.0
	hits1 := 0
	hits3 := 0
	hits5 := 0
	for _, item := range items {
		gold := resolveGoldChunks(view, item)
		if gold == nil {
			gold = []string{}
		}
		result := retrieve.Retrieve(view, item.Question, opts)
		retrieved := []string{}
		for _, evidence := range result.Evidence {
			retrieved = append(retrieved, evidence.ChunkID)
		}
		rank := 0
		for i, chunkID := range retrieved {
			if containsString(gold, chunkID) {
				rank = i + 1
				break
			}
		}
		row := RetrievalRow{
			ID: item.ID, Question: item.Question, GoldChunks: gold, AnswerSpan: item.AnswerSpan,
			Resolved: len(gold) > 0, Rank: rank, Retrieved: retrieved,
		}
		if rank > 0 {
			row.ReciprocalRank = round4(1.0 / float64(rank))
			sumRR += 1.0 / float64(rank)
			row.HitAt1 = rank <= 1
			row.HitAt3 = rank <= 3
			row.HitAt5 = rank <= 5
		}
		if !row.Resolved {
			report.Unresolved++
		}
		if row.HitAt1 {
			hits1++
		}
		if row.HitAt3 {
			hits3++
		}
		if row.HitAt5 {
			hits5++
		}
		report.Rows = append(report.Rows, row)
	}
	n := float64(len(items))
	if n > 0 {
		report.RecallAt1 = round4(float64(hits1) / n)
		report.RecallAt3 = round4(float64(hits3) / n)
		report.RecallAt5 = round4(float64(hits5) / n)
		report.MRR = round4(sumRR / n)
	}
	return report
}
