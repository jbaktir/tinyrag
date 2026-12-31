// Package httpapi is the stdlib HTTP surface shared by the Cloud Run server
// and the Lambda handler. It serves the same query code.
package httpapi

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/jbaktir/tinyrag/internal/answer"
	"github.com/jbaktir/tinyrag/internal/index"
	"github.com/jbaktir/tinyrag/internal/llm"
	"github.com/jbaktir/tinyrag/internal/retrieve"
)

// Config controls the query behaviour.
type Config struct {
	Mode      string
	Client    *llm.Client
	Retrieve  retrieve.Options
	MaxTokens int
}

// DefaultConfig returns the offline default query config.
func DefaultConfig() Config {
	return Config{Mode: "offline", Retrieve: retrieve.DefaultOptions(), MaxTokens: 120}
}

type askRequest struct {
	Question string `json:"question"`
	UseGraph *bool  `json:"use_graph"`
}

type errorBody struct {
	Error string `json:"error"`
}

func jsonBytes(value any) []byte {
	raw, err := json.Marshal(value)
	if err != nil {
		return []byte(`{"error":"encoding failed"}`)
	}
	return raw
}

// HealthPayload returns the /api/health JSON body.
func HealthPayload(view *index.View, cfg Config) []byte {
	mode := cfg.Mode
	if mode == "" {
		mode = "offline"
	}
	return jsonBytes(map[string]any{
		"ok": true, "mode": mode, "nodes": view.NodeCount(), "edges": view.EdgeCount(),
		"chunks": view.ChunkCount(), "index_bytes": view.Size(),
	})
}

// AskPayload answers one JSON ask request. It returns the HTTP status and
// the JSON response body.
func AskPayload(view *index.View, cfg Config, body []byte, useGraphDefault bool) (int, []byte) {
	var request askRequest
	if err := json.Unmarshal(body, &request); err != nil {
		return http.StatusBadRequest, jsonBytes(errorBody{Error: "request body is not valid JSON"})
	}
	question := strings.TrimSpace(request.Question)
	if question == "" {
		return http.StatusBadRequest, jsonBytes(errorBody{Error: "question is required"})
	}
	opts := answer.Options{Retrieve: cfg.Retrieve, MaxTokens: cfg.MaxTokens}
	if opts.MaxTokens == 0 {
		opts.MaxTokens = 120
	}
	opts.Retrieve.UseGraph = useGraphDefault
	if request.UseGraph != nil {
		opts.Retrieve.UseGraph = *request.UseGraph
	}
	mode := cfg.Mode
	if mode == "" {
		mode = "offline"
	}
	result, err := answer.Question(view, question, mode, cfg.Client, opts)
	if err != nil {
		return http.StatusBadGateway, jsonBytes(errorBody{Error: err.Error()})
	}
	return http.StatusOK, jsonBytes(result)
}

// IndexHTML is the tiny local web page.
const IndexHTML = `<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>tinyrag</title>
<style>
body{font-family:system-ui,sans-serif;max-width:760px;margin:2rem auto;padding:0 1rem;color:#1b1f23}
textarea{width:100%;font:inherit;padding:.5rem}
button{font:inherit;padding:.4rem .9rem;cursor:pointer}
pre{background:#f4f5f7;padding:1rem;white-space:pre-wrap;word-break:break-word}
label{margin-left:1rem}
small{color:#555}
</style>
</head>
<body>
<h1>tinyrag</h1>
<p><small>Offline graph RAG: evidence or an honest abstain. No model calls.</small></p>
<form id="form">
<textarea id="q" rows="2" placeholder="Which company employs the engineer who maintains Orbit?"></textarea>
<p><button type="submit">Ask</button><label><input type="checkbox" id="g" checked> use graph</label></p>
</form>
<pre id="out">Ask a question.</pre>
<script>
document.getElementById('form').addEventListener('submit', async (event) => {
  event.preventDefault();
  const out = document.getElementById('out');
  out.textContent = 'Thinking...';
  try {
    const response = await fetch('/api/ask', {
      method: 'POST',
      headers: {'Content-Type': 'application/json'},
      body: JSON.stringify({question: document.getElementById('q').value, use_graph: document.getElementById('g').checked})
    });
    const data = await response.json();
    if (!response.ok) { out.textContent = data.error || 'request failed'; return; }
    const lines = ['Answer: ' + data.answer, 'Citations: ' + (data.citations.join(', ') || 'none')];
    if (data.paths && data.paths.length) { lines.push('Graph paths:'); data.paths.forEach(p => lines.push('  - ' + p)); }
    lines.push('Mode: ' + data.mode + ' | latency: ' + data.latency_ms + ' ms');
    out.textContent = lines.join('\n');
  } catch (error) {
    out.textContent = 'Request failed: ' + error;
  }
});
</script>
</body>
</html>
`

// Handler returns the HTTP handler for the server mode.
func Handler(view *index.View, cfg Config) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(writer http.ResponseWriter, request *http.Request) {
		if request.URL.Path != "/" {
			http.NotFound(writer, request)
			return
		}
		if request.Method != http.MethodGet && request.Method != http.MethodHead {
			writer.Header().Set("Content-Type", "application/json")
			writer.WriteHeader(http.StatusMethodNotAllowed)
			writer.Write(jsonBytes(errorBody{Error: "method not allowed"}))
			return
		}
		writer.Header().Set("Content-Type", "text/html; charset=utf-8")
		writer.Write([]byte(IndexHTML))
	})
	mux.HandleFunc("/api/health", func(writer http.ResponseWriter, request *http.Request) {
		if request.Method != http.MethodGet {
			writer.Header().Set("Content-Type", "application/json")
			writer.WriteHeader(http.StatusMethodNotAllowed)
			writer.Write(jsonBytes(errorBody{Error: "method not allowed"}))
			return
		}
		writer.Header().Set("Content-Type", "application/json")
		writer.Write(HealthPayload(view, cfg))
	})
	mux.HandleFunc("/api/ask", func(writer http.ResponseWriter, request *http.Request) {
		if request.Method != http.MethodPost {
			writer.Header().Set("Content-Type", "application/json")
			writer.WriteHeader(http.StatusMethodNotAllowed)
			writer.Write(jsonBytes(errorBody{Error: "method not allowed"}))
			return
		}
		body, err := io.ReadAll(io.LimitReader(request.Body, 1<<20))
		if err != nil {
			writer.Header().Set("Content-Type", "application/json")
			writer.WriteHeader(http.StatusBadRequest)
			writer.Write(jsonBytes(errorBody{Error: "could not read body"}))
			return
		}
		status, payload := AskPayload(view, cfg, body, true)
		writer.Header().Set("Content-Type", "application/json")
		writer.WriteHeader(status)
		writer.Write(payload)
	})
	return mux
}

var _ = fmt.Sprintf
