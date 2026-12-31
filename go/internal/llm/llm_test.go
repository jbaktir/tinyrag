package llm

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestClientSendsBearerKeyFromEnv(t *testing.T) {
	authHeaders := []string{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		authHeaders = append(authHeaders, r.Header.Get("Authorization"))
		if r.Header.Get("Authorization") != "Bearer test-key" {
			http.Error(w, `{"error":"Unauthorized"}`, http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/models":
			_ = json.NewEncoder(w).Encode(map[string]any{"data": []map[string]string{{"id": "stub-model"}}})
		case "/chat/completions":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"model": "stub-model",
				"choices": []map[string]any{{
					"message": map[string]string{"role": "assistant", "content": "answer [doc#0000]"},
				}},
				"usage": map[string]int{"prompt_tokens": 3, "completion_tokens": 2},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	t.Setenv("VLLM_API_KEY", "test-key")
	client := New(server.URL, "")
	if err := client.Check(); err != nil {
		t.Fatalf("check: %v", err)
	}
	model, err := client.ResolveModel()
	if err != nil || model != "stub-model" {
		t.Fatalf("model = %q, err = %v", model, err)
	}
	reply, err := client.Chat("system", "user", 32)
	if err != nil {
		t.Fatalf("chat: %v", err)
	}
	if reply.Content != "answer [doc#0000]" {
		t.Fatalf("reply = %+v", reply)
	}
	if len(authHeaders) != 3 {
		t.Fatalf("requests = %d, want 3", len(authHeaders))
	}
	for i, header := range authHeaders {
		if header != "Bearer test-key" {
			t.Errorf("request %d Authorization = %q", i, header)
		}
	}
}

func TestClientReportsUnauthorized(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, `{"error":"Unauthorized"}`, http.StatusUnauthorized)
	}))
	defer server.Close()
	t.Setenv("VLLM_API_KEY", "wrong-key")
	client := New(server.URL, "")
	if err := client.Check(); !errors.Is(err, ErrUnauthorized) {
		t.Errorf("check err = %v, want ErrUnauthorized", err)
	}
	if _, err := client.ResolveModel(); !errors.Is(err, ErrUnauthorized) {
		t.Errorf("resolve err = %v, want ErrUnauthorized", err)
	}
	if _, err := client.Chat("system", "user", 32); !errors.Is(err, ErrUnauthorized) {
		t.Errorf("chat err = %v, want ErrUnauthorized", err)
	}
}
