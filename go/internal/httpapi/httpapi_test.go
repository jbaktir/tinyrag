package httpapi_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jbaktir/tinyrag/internal/graph"
	"github.com/jbaktir/tinyrag/internal/httpapi"
	"github.com/jbaktir/tinyrag/internal/index"
	"github.com/jbaktir/tinyrag/internal/pipeline"
)

func fixtureView(t *testing.T) *index.View {
	t.Helper()
	dir := t.TempDir()
	storePath := filepath.Join(dir, "store.json")
	corpus := filepath.Join("..", "..", "..", "corpus")
	if _, err := pipeline.IngestCorpus(corpus, storePath, pipeline.Options{}); err != nil {
		t.Fatalf("ingest: %v", err)
	}
	store, err := graph.LoadStore(storePath)
	if err != nil {
		t.Fatalf("load store: %v", err)
	}
	indexPath := filepath.Join(dir, "graph.idx")
	if _, _, err := index.BuildIndex(store, indexPath); err != nil {
		t.Fatalf("build index: %v", err)
	}
	view, err := index.Open(indexPath)
	if err != nil {
		t.Fatalf("open index: %v", err)
	}
	t.Cleanup(func() { view.Close() })
	return view
}

type askResponse struct {
	Answer    string   `json:"answer"`
	Abstained bool     `json:"abstained"`
	Citations []string `json:"citations"`
	Paths     []string `json:"paths"`
	Error     string   `json:"error"`
}

func TestHTTPHandler(t *testing.T) {
	view := fixtureView(t)
	handler := httpapi.Handler(view, httpapi.DefaultConfig())
	server := httptest.NewServer(handler)
	defer server.Close()

	response, err := http.Get(server.URL + "/api/health")
	if err != nil {
		t.Fatal(err)
	}
	if response.StatusCode != http.StatusOK {
		t.Fatalf("health status = %d", response.StatusCode)
	}
	var health map[string]any
	if err := json.NewDecoder(response.Body).Decode(&health); err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	if health["ok"] != true || health["chunks"] != float64(10) {
		t.Errorf("health = %v", health)
	}

	cases := []struct {
		name     string
		method   string
		path     string
		body     string
		wantCode int
	}{
		{"ask graph", "POST", "/api/ask", `{"question":"Who maintains Orbit?"}`, 200},
		{"ask no graph", "POST", "/api/ask", `{"question":"Who maintains Orbit?","use_graph":false}`, 200},
		{"ask abstain", "POST", "/api/ask", `{"question":"What is the capital of France?"}`, 200},
		{"bad json", "POST", "/api/ask", `{`, 400},
		{"empty question", "POST", "/api/ask", `{"question":"  "}`, 400},
		{"wrong method ask", "GET", "/api/ask", "", 405},
		{"wrong method health", "POST", "/api/health", "", 405},
		{"not found", "GET", "/nope", "", 404},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			request, err := http.NewRequest(tc.method, server.URL+tc.path, strings.NewReader(tc.body))
			if err != nil {
				t.Fatal(err)
			}
			request.Header.Set("Content-Type", "application/json")
			resp, err := http.DefaultClient.Do(request)
			if err != nil {
				t.Fatal(err)
			}
			defer resp.Body.Close()
			if resp.StatusCode != tc.wantCode {
				t.Fatalf("status = %d, want %d", resp.StatusCode, tc.wantCode)
			}
			if tc.path == "/api/ask" && tc.wantCode == 200 {
				var parsed askResponse
				if err := json.NewDecoder(resp.Body).Decode(&parsed); err != nil {
					t.Fatal(err)
				}
				if strings.Contains(tc.body, "France") {
					if !parsed.Abstained || len(parsed.Citations) != 0 {
						t.Errorf("expected abstain: %+v", parsed)
					}
					return
				}
				if parsed.Abstained || !strings.Contains(parsed.Answer, "Tessa Ward") || len(parsed.Citations) == 0 {
					t.Errorf("answer = %+v", parsed)
				}
				if strings.Contains(tc.body, `"use_graph":false`) && len(parsed.Paths) != 0 {
					t.Errorf("no-graph response has paths: %v", parsed.Paths)
				}
			}
		})
	}

	page, err := http.Get(server.URL + "/")
	if err != nil {
		t.Fatal(err)
	}
	page.Body.Close()
	if page.StatusCode != http.StatusOK || !strings.Contains(page.Header.Get("Content-Type"), "text/html") {
		t.Errorf("page status/content-type = %d %q", page.StatusCode, page.Header.Get("Content-Type"))
	}
}
