package lambda_test

import (
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/jbaktir/tinyrag/internal/graph"
	"github.com/jbaktir/tinyrag/internal/httpapi"
	"github.com/jbaktir/tinyrag/internal/index"
	"github.com/jbaktir/tinyrag/internal/lambda"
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

type gatewayEnvelope struct {
	StatusCode int               `json:"statusCode"`
	Headers    map[string]string `json:"headers"`
	Body       string            `json:"body"`
}

func TestHandleInvokeDirect(t *testing.T) {
	view := fixtureView(t)
	cfg := httpapi.DefaultConfig()
	out := lambda.HandleInvoke(view, cfg, []byte(`{"question":"Who maintains Orbit?"}`))
	var parsed map[string]any
	if err := json.Unmarshal(out, &parsed); err != nil {
		t.Fatalf("response is not JSON: %v (%s)", err, out)
	}
	answer, _ := parsed["answer"].(string)
	if !strings.Contains(answer, "Tessa Ward") {
		t.Errorf("answer = %q", answer)
	}
	citations, _ := parsed["citations"].([]any)
	if len(citations) == 0 {
		t.Errorf("expected citations: %s", out)
	}

	abstain := lambda.HandleInvoke(view, cfg, []byte(`{"question":"What is the capital of France?"}`))
	var abstainParsed map[string]any
	if err := json.Unmarshal(abstain, &abstainParsed); err != nil {
		t.Fatal(err)
	}
	if abstainParsed["abstained"] != true {
		t.Errorf("expected abstain: %s", abstain)
	}
}

func makeGatewayEvent(method, path, body string, base64Body bool) []byte {
	encoded := body
	if base64Body {
		encoded = base64.StdEncoding.EncodeToString([]byte(body))
	}
	raw, _ := json.Marshal(map[string]any{
		"version": "2.0", "routeKey": method + " " + path, "rawPath": path,
		"requestContext": map[string]any{"http": map[string]any{"method": method, "path": path}},
		"body":           encoded, "isBase64Encoded": base64Body,
	})
	return raw
}

func TestHandleInvokeGatewayTable(t *testing.T) {
	view := fixtureView(t)
	cfg := httpapi.DefaultConfig()
	cases := []struct {
		name       string
		event      []byte
		wantStatus int
		wantBody   string
	}{
		{"v2 ask", makeGatewayEvent("POST", "/api/ask", `{"question":"Who wrote the Orbit retry design?"}`, false), 200, "Tessa Ward"},
		{"v2 ask base64", makeGatewayEvent("POST", "/api/ask", `{"question":"Which region does Mira run in?"}`, true), 200, "Harbor"},
		{"v2 ask no graph", makeGatewayEvent("POST", "/api/ask", `{"question":"Who maintains Orbit?","use_graph":false}`, false), 200, "Tessa Ward"},
		{"v2 health", makeGatewayEvent("GET", "/api/health", "", false), 200, `"ok":true`},
		{"v2 page", makeGatewayEvent("GET", "/", "", false), 200, "tinyrag"},
		{"v2 bad body", makeGatewayEvent("POST", "/api/ask", `{`, false), 400, "not valid JSON"},
		{"v2 empty question", makeGatewayEvent("POST", "/api/ask", `{"question":""}`, false), 400, "question is required"},
		{"v2 not found", makeGatewayEvent("GET", "/nope", "", false), 404, "not found"},
		{"v2 wrong method", makeGatewayEvent("GET", "/api/ask", "", false), 405, "method not allowed"},
		{"invalid event", []byte(`{`), 0, "not valid JSON"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			out := lambda.HandleInvoke(view, cfg, tc.event)
			if tc.wantStatus == 0 {
				if !strings.Contains(string(out), tc.wantBody) {
					t.Errorf("response = %s", out)
				}
				return
			}
			var envelope gatewayEnvelope
			if err := json.Unmarshal(out, &envelope); err != nil {
				t.Fatalf("envelope is not JSON: %v (%s)", err, out)
			}
			if envelope.StatusCode != tc.wantStatus {
				t.Errorf("status = %d, want %d (body %s)", envelope.StatusCode, tc.wantStatus, envelope.Body)
			}
			if !strings.Contains(envelope.Body, tc.wantBody) {
				t.Errorf("body = %s, want substring %q", envelope.Body, tc.wantBody)
			}
		})
	}
}

func TestRuntimeLoopOnce(t *testing.T) {
	view := fixtureView(t)
	cfg := httpapi.DefaultConfig()
	var mu sync.Mutex
	posted := ""
	steps := 0
	stub := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		switch {
		case request.Method == http.MethodGet && strings.HasSuffix(request.URL.Path, "/invocation/next"):
			steps++
			if steps > 1 {
				http.Error(writer, "done", http.StatusInternalServerError)
				return
			}
			writer.Header().Set("Lambda-Runtime-Aws-Request-Id", "req-1")
			writer.Write([]byte(`{"question":"Which company built Helios?"}`))
		case request.Method == http.MethodPost && strings.HasSuffix(request.URL.Path, "/invocation/req-1/response"):
			raw, _ := io.ReadAll(request.Body)
			posted = string(raw)
			writer.WriteHeader(http.StatusAccepted)
		default:
			http.NotFound(writer, request)
		}
	}))
	defer stub.Close()
	t.Setenv("AWS_LAMBDA_RUNTIME_API", strings.TrimPrefix(stub.URL, "http://"))
	if err := lambda.Serve(view, cfg); err == nil {
		t.Errorf("expected loop to stop when the stub ends")
	}
	if !strings.Contains(posted, "Kestrel Labs") || !strings.Contains(posted, "helios_overview#0000") {
		t.Errorf("runtime response = %q", posted)
	}
}
