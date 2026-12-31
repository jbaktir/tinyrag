package answer

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/jbaktir/tinyrag/internal/llm"
)

func stubLLM(t *testing.T, content string) *llm.Client {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/chat/completions" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"model": "stub-model",
			"choices": []map[string]any{{
				"message": map[string]string{"role": "assistant", "content": content},
			}},
			"usage": map[string]int{"prompt_tokens": 11, "completion_tokens": 7},
		})
	}))
	t.Cleanup(server.Close)
	return llm.New(server.URL, "stub-model")
}

func TestLLMAnswerValidatesCitations(t *testing.T) {
	view := fixtureView(t)
	query := "Which company employs the engineer who maintains Orbit?"
	client := stubLLM(t, "Kestrel Labs employs the engineer who maintains Orbit [orbit#0000].")
	result, err := Question(view, query, "llm", client, DefaultOptions())
	if err != nil {
		t.Fatalf("answer: %v", err)
	}
	if result.Mode != "llm" || result.Abstained {
		t.Fatalf("result = mode %q abstained %v", result.Mode, result.Abstained)
	}
	if result.Answer != "Kestrel Labs employs the engineer who maintains Orbit." {
		t.Errorf("answer = %q", result.Answer)
	}
	if len(result.Citations) != 1 || result.Citations[0] != "orbit#0000" {
		t.Errorf("citations = %v", result.Citations)
	}
	if result.Tokens.Prompt != 11 || result.Tokens.Completion != 7 {
		t.Errorf("tokens = %+v", result.Tokens)
	}
}

func TestLLMAnswerFallsBackWithoutCitation(t *testing.T) {
	view := fixtureView(t)
	query := "Which company employs the engineer who maintains Orbit?"
	client := stubLLM(t, "Kestrel Labs employs the engineer who maintains Orbit.")
	result, err := Question(view, query, "llm", client, DefaultOptions())
	if err != nil {
		t.Fatalf("answer: %v", err)
	}
	if result.Mode == "llm" {
		t.Errorf("uncited reply must not be a model answer: %+v", result)
	}
	if !strings.Contains(result.Fallback, "no valid chunk citation") {
		t.Errorf("fallback = %q", result.Fallback)
	}
	if len(result.Citations) == 0 {
		t.Errorf("offline fallback should still cite evidence")
	}
}

func TestLLMAnswerAbstainsOnInsufficientEvidence(t *testing.T) {
	view := fixtureView(t)
	query := "What is the capital of France?"
	result, err := Question(view, query, "llm", stubLLM(t, "anything"), DefaultOptions())
	if err != nil {
		t.Fatalf("answer: %v", err)
	}
	if !result.Abstained || result.Answer != AbstainText {
		t.Errorf("result = %+v", result)
	}
}

func TestLLMAnswerFailsLoudOnUnauthorized(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, `{"error":"Unauthorized"}`, http.StatusUnauthorized)
	}))
	defer server.Close()
	client := llm.New(server.URL, "stub-model")
	view := fixtureView(t)
	result, err := Question(view, "Which company employs the engineer who maintains Orbit?", "llm", client, DefaultOptions())
	if err == nil {
		t.Fatalf("expected unauthorized error, got result %+v", result)
	}
	if !errors.Is(err, llm.ErrUnauthorized) {
		t.Fatalf("error = %v, want ErrUnauthorized", err)
	}
	if result.Answer != "" || result.Fallback != "" {
		t.Fatalf("must not silently fall back to offline: %+v", result)
	}
}
