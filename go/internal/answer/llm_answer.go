package answer

import (
	"errors"
	"regexp"
	"strings"
	"time"

	"github.com/jbaktir/tinyrag/internal/index"
	"github.com/jbaktir/tinyrag/internal/llm"
	"github.com/jbaktir/tinyrag/internal/retrieve"
	"github.com/jbaktir/tinyrag/internal/textutil"
)

// AnswerSystem is the prompt for model answers.
const AnswerSystem = "You answer a question from evidence only. Reply in one short sentence. " +
	"Cite every source chunk you use by its id in square brackets, for example [doc#0000]. " +
	"If the evidence does not answer the question, reply exactly: INSUFFICIENT EVIDENCE."

var citationRe = regexp.MustCompile(`\[([A-Za-z0-9_.\-]+#\d+)\]`)
var spaceBeforePunctRe = regexp.MustCompile(`\s+([.,;:])`)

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

func llmAnswer(view *index.View, query string, ret retrieve.Result, client *llm.Client, started time.Time, maxTokens int) (Result, error) {
	evidenceIDs := []string{}
	for _, item := range ret.Evidence {
		evidenceIDs = append(evidenceIDs, item.ChunkID)
	}
	if len(evidenceIDs) == 0 {
		return abstain(ret, "llm", started, ""), nil
	}
	user := buildLLMPrompt(query, ret)
	reply, err := client.Chat(AnswerSystem, user, maxTokens)
	if err != nil {
		if errors.Is(err, llm.ErrUnauthorized) {
			return Result{}, err
		}
		result := OfflineAnswer(view, query, ret, started)
		result.Fallback = "llm error: " + err.Error()
		return result, nil
	}
	content := strings.Join(strings.Fields(reply.Content), " ")
	tokens := Tokens{Prompt: reply.PromptTokens, Completion: reply.CompletionTokens, Estimated: reply.Estimated}
	if content == "" {
		result := OfflineAnswer(view, query, ret, started)
		result.Fallback = "empty model reply"
		return result, nil
	}
	if strings.Contains(strings.ToUpper(content), "INSUFFICIENT EVIDENCE") {
		result := abstain(ret, "llm", started, "")
		result.Tokens = tokens
		result.LatencyMs = elapsedMs(started)
		return result, nil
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
		return result, nil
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
	}, nil
}
