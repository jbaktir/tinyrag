package main

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/jbaktir/tinyrag/internal/llm"
)

func TestPrepareModeFailsLoudOnUnauthorized(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, `{"error":"Unauthorized"}`, http.StatusUnauthorized)
	}))
	defer server.Close()
	t.Setenv("VLLM_API_KEY", "")
	mode, client, note, err := prepareMode("llm", server.URL, "stub-model")
	if err == nil {
		t.Fatalf("expected error on 401, got mode=%q client=%v note=%q", mode, client, note)
	}
	if !errors.Is(err, llm.ErrUnauthorized) {
		t.Fatalf("error = %v, want ErrUnauthorized", err)
	}
	if !strings.Contains(err.Error(), "VLLM_API_KEY") {
		t.Errorf("error should name VLLM_API_KEY: %v", err)
	}
	if mode != "" || client != nil {
		t.Errorf("must not fall back to offline: mode=%q client=%v", mode, client)
	}
}

func TestPrepareModeSendsKeyAndStaysOfflineWhenEndpointMissing(t *testing.T) {
	var gotAuth string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		if gotAuth != "Bearer secret" {
			http.Error(w, `{"error":"Unauthorized"}`, http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":[{"id":"stub-model"}]}`))
	}))
	defer server.Close()
	t.Setenv("VLLM_API_KEY", "secret")
	mode, client, _, err := prepareMode("llm", server.URL, "")
	if err != nil {
		t.Fatalf("prepareMode: %v", err)
	}
	if mode != "llm" || client == nil || gotAuth != "Bearer secret" {
		t.Fatalf("mode=%q client=%v auth=%q", mode, client, gotAuth)
	}
	mode, client, note, err := prepareMode("llm", "http://127.0.0.1:1", "stub-model")
	if err != nil {
		t.Fatalf("unreachable endpoint should fall back offline: %v", err)
	}
	if mode != "offline" || client != nil || !strings.Contains(note, "fallback to offline") {
		t.Fatalf("mode=%q client=%v note=%q", mode, client, note)
	}
}
