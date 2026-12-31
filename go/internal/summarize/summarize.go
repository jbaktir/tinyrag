// Package summarize writes one summary per community: an offline template or
// a small local model prompt.
package summarize

import (
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/jbaktir/tinyrag/internal/graph"
	"github.com/jbaktir/tinyrag/internal/llm"
	"github.com/jbaktir/tinyrag/internal/textutil"
)

// SummarySystem is the prompt for model summaries.
const SummarySystem = "You summarize one community of a knowledge graph in two short sentences. " +
	"Use only the given entities, relations and source ids. Do not add facts that are not listed. " +
	"Mention the most connected entity first."

type material struct {
	names  []string
	edges  []string
	chunks []string
}

func communityMaterial(store *graph.Store, memberIDs []string) material {
	memberSet := map[string]bool{}
	for _, id := range memberIDs {
		memberSet[id] = true
	}
	ordered := append([]string{}, memberIDs...)
	sort.SliceStable(ordered, func(i, j int) bool {
		a := store.Nodes[ordered[i]]
		b := store.Nodes[ordered[j]]
		degreeA, degreeB := store.Degree(ordered[i]), store.Degree(ordered[j])
		if degreeA != degreeB {
			return degreeA > degreeB
		}
		nameA, nameB := "", ""
		if a != nil {
			nameA = strings.ToLower(a.Name)
		}
		if b != nil {
			nameB = strings.ToLower(b.Name)
		}
		return nameA < nameB
	})
	names := []string{}
	for _, id := range ordered {
		if node := store.Nodes[id]; node != nil {
			names = append(names, node.Name)
		}
	}
	edgeKeys := make([]string, 0, len(store.Edges))
	for key := range store.Edges {
		edgeKeys = append(edgeKeys, key)
	}
	sort.Strings(edgeKeys)
	edgeLines := []string{}
	chunks := []string{}
	for _, key := range edgeKeys {
		edge := store.Edges[key]
		if !memberSet[edge.Source] || !memberSet[edge.Target] {
			continue
		}
		sourceName, targetName := edge.Source, edge.Target
		if node := store.Nodes[edge.Source]; node != nil {
			sourceName = node.Name
		}
		if node := store.Nodes[edge.Target]; node != nil {
			targetName = node.Name
		}
		edgeLines = append(edgeLines, fmt.Sprintf("%s -[%s]-> %s", sourceName, edge.Type, targetName))
		for _, chunkID := range edge.Chunks {
			if !containsString(chunks, chunkID) {
				chunks = append(chunks, chunkID)
			}
		}
	}
	if len(chunks) == 0 {
		for _, nodeID := range ordered {
			if node := store.Nodes[nodeID]; node != nil {
				for _, chunkID := range node.Chunks {
					if !containsString(chunks, chunkID) {
						chunks = append(chunks, chunkID)
					}
				}
			}
		}
	}
	sort.Strings(chunks)
	if len(chunks) > 6 {
		chunks = chunks[:6]
	}
	return material{names: names, edges: edgeLines, chunks: chunks}
}

func containsString(items []string, target string) bool {
	for _, item := range items {
		if item == target {
			return true
		}
	}
	return false
}

// OfflineSummary builds the template summary for one community.
func OfflineSummary(store *graph.Store, cid string, memberIDs []string) string {
	mat := communityMaterial(store, memberIDs)
	lines := []string{fmt.Sprintf("Community %s has %d entities: %s.", cid, len(mat.names), strings.Join(mat.names, ", "))}
	if len(mat.edges) > 0 {
		shown := mat.edges
		if len(shown) > 8 {
			shown = shown[:8]
		}
		lines = append(lines, fmt.Sprintf("Relations: %s.", strings.Join(shown, "; ")))
	}
	if len(mat.chunks) > 0 {
		lines = append(lines, fmt.Sprintf("Sources: %s.", strings.Join(mat.chunks, ", ")))
	}
	return strings.Join(lines, " ")
}

func llmSummary(store *graph.Store, cid string, memberIDs []string, client *llm.Client, maxTokens int) (string, llm.Reply, error) {
	mat := communityMaterial(store, memberIDs)
	names := mat.names
	if len(names) > 10 {
		names = names[:10]
	}
	edges := mat.edges
	if len(edges) > 8 {
		edges = edges[:8]
	}
	relations := strings.Join(edges, "; ")
	if relations == "" {
		relations = "none"
	}
	sources := strings.Join(mat.chunks, ", ")
	if sources == "" {
		sources = "none"
	}
	user := fmt.Sprintf("Community %s\nEntities: %s\nRelations: %s\nSources: %s", cid, strings.Join(names, ", "), relations, sources)
	reply, err := client.Chat(SummarySystem, user, maxTokens)
	if err != nil {
		return "", llm.Reply{}, err
	}
	text := strings.Join(strings.Fields(reply.Content), " ")
	if text == "" {
		return "", reply, fmt.Errorf("empty summary from model")
	}
	return text, reply, nil
}

// Report is the summarize result summary.
type Report struct {
	Communities      int      `json:"communities"`
	Method           string   `json:"method"`
	LLMCalls         int      `json:"llm_calls"`
	Fallbacks        int      `json:"fallbacks"`
	PromptTokens     int      `json:"prompt_tokens"`
	CompletionTokens int      `json:"completion_tokens"`
	EstimatedTokens  bool     `json:"estimated_tokens"`
	LatencyMs        float64  `json:"latency_ms"`
	FallbackReasons  []string `json:"fallback_reasons"`
}

// SummarizeStore writes summaries for all communities in the store.
func SummarizeStore(store *graph.Store, mode string, client *llm.Client, maxTokens int) (Report, error) {
	members := store.Communities.Members
	if len(members) == 0 {
		return Report{}, fmt.Errorf("no communities in the store; run 'tinyrag build' first")
	}
	summaries := map[string]*graph.Summary{}
	report := Report{Communities: len(members), Method: "offline-template", FallbackReasons: []string{}}
	cids := make([]string, 0, len(members))
	for cid := range members {
		cids = append(cids, cid)
	}
	sort.SliceStable(cids, func(i, j int) bool {
		a, errA := strconv.Atoi(cids[i])
		b, errB := strconv.Atoi(cids[j])
		if errA == nil && errB == nil {
			return a < b
		}
		return cids[i] < cids[j]
	})
	for _, cid := range cids {
		memberIDs := members[cid]
		offlineText := OfflineSummary(store, cid, memberIDs)
		text := offlineText
		method := "offline-template"
		promptTokens := textutil.EstimateTokens(SummarySystem)
		completionTokens := textutil.EstimateTokens(offlineText)
		if mode == "llm" && client != nil {
			llmText, reply, err := llmSummary(store, cid, memberIDs, client, maxTokens)
			if err != nil {
				if errors.Is(err, llm.ErrUnauthorized) {
					return Report{}, err
				}
				report.Fallbacks++
				report.FallbackReasons = append(report.FallbackReasons, fmt.Sprintf("community %s: %s", cid, err))
			} else {
				text = llmText
				method = "llm"
				report.LLMCalls++
				report.PromptTokens += reply.PromptTokens
				report.CompletionTokens += reply.CompletionTokens
				report.LatencyMs += reply.LatencyMs
				if reply.Estimated {
					report.EstimatedTokens = true
				}
				promptTokens = reply.PromptTokens
				completionTokens = reply.CompletionTokens
			}
		}
		memberSet := map[string]bool{}
		for _, id := range memberIDs {
			memberSet[id] = true
		}
		internalChunks := []string{}
		edgeKeys := make([]string, 0, len(store.Edges))
		for key := range store.Edges {
			edgeKeys = append(edgeKeys, key)
		}
		sort.Strings(edgeKeys)
		for _, key := range edgeKeys {
			edge := store.Edges[key]
			if memberSet[edge.Source] && memberSet[edge.Target] {
				for _, chunkID := range edge.Chunks {
					if !containsString(internalChunks, chunkID) {
						internalChunks = append(internalChunks, chunkID)
					}
				}
			}
		}
		sort.Strings(internalChunks)
		communityNumber, _ := strconv.Atoi(cid)
		summaries[cid] = &graph.Summary{
			Community: communityNumber, Text: text, Method: method,
			Nodes: append([]string{}, memberIDs...), Chunks: internalChunks,
			PromptTokens: promptTokens, CompletionTokens: completionTokens,
		}
	}
	store.Summaries = summaries
	report.LatencyMs = float64(int(report.LatencyMs*10+0.5)) / 10.0
	return report, nil
}

var _ = time.Now
