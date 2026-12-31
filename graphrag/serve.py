"""Tiny local web page for asking questions: GET / and POST /api/ask."""

import json
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

from graphrag.answer import answer_question
from graphrag.graph import GraphStore

PAGE = """<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>graphrag-from-scratch</title>
<style>
  body { font-family: system-ui, sans-serif; max-width: 820px; margin: 2rem auto; padding: 0 1rem; line-height: 1.5; color: #1c1c1c; }
  h1 { font-size: 1.35rem; }
  textarea { width: 100%; font: inherit; padding: 0.5rem; box-sizing: border-box; }
  button { font: inherit; padding: 0.45rem 1rem; margin-top: 0.5rem; cursor: pointer; }
  .card { border: 1px solid #d4d4d4; border-radius: 8px; padding: 0.9rem 1rem; margin-top: 1rem; }
  .muted { color: #666; font-size: 0.9rem; }
  code { background: #f2f2f2; padding: 0.1rem 0.3rem; border-radius: 4px; }
  ul { padding-left: 1.2rem; }
  .chunk { margin: 0.4rem 0; }
</style>
</head>
<body>
<h1>graphrag-from-scratch</h1>
<p class="muted">Ask a question. The answer cites document chunks and graph paths. No evidence, no answer.</p>
<textarea id="q" rows="2" placeholder="Who maintains Orbit?"></textarea><br>
<label><input type="checkbox" id="graph" checked> use graph</label>
<button id="ask">Ask</button>
<div id="out"></div>
<script>
function esc(s) { const d = document.createElement('div'); d.textContent = s; return d.innerHTML; }
document.getElementById('ask').onclick = async () => {
  const out = document.getElementById('out');
  const question = document.getElementById('q').value.trim();
  if (!question) return;
  out.innerHTML = 'Thinking...';
  try {
    const res = await fetch('/api/ask', {
      method: 'POST',
      headers: {'Content-Type': 'application/json'},
      body: JSON.stringify({question: question, use_graph: document.getElementById('graph').checked})
    });
    const data = await res.json();
    if (!res.ok) { out.innerHTML = '<div class="card">Error: ' + esc(data.error || res.status) + '</div>'; return; }
    let html = '<div class="card"><strong>' + esc(data.answer) + '</strong>';
    html += '<div class="muted">' + esc(data.mode) + ' | ' + data.latency_ms + ' ms</div>';
    html += '<p class="muted">Citations: ' + (data.citations.length ? data.citations.map(c => '<code>' + esc(c) + '</code>').join(' ') : 'none') + '</p>';
    if (data.paths && data.paths.length) {
      html += '<p class="muted">Graph paths:</p><ul>' + data.paths.map(p => '<li>' + esc(p) + '</li>').join('') + '</ul>';
    }
    if (data.evidence && data.evidence.length) {
      html += '<p class="muted">Evidence:</p>';
      for (const e of data.evidence) {
        html += '<div class="chunk"><code>' + esc(e.chunk_id) + '</code> <span class="muted">' + esc(e.sources.join(',')) + '</span><br>' + esc(e.text) + '</div>';
      }
    }
    html += '</div>';
    out.innerHTML = html;
  } catch (err) {
    out.innerHTML = '<div class="card">Error: ' + esc(String(err)) + '</div>';
  }
};
</script>
</body>
</html>
"""


def make_handler(store_path, mode, client, k_chunks, hops, max_chunks):
    class Handler(BaseHTTPRequestHandler):
        def _send(self, code, body, content_type):
            data = body.encode("utf-8")
            self.send_response(code)
            self.send_header("Content-Type", content_type)
            self.send_header("Content-Length", str(len(data)))
            self.end_headers()
            self.wfile.write(data)

        def do_GET(self):
            if self.path in ("/", "/index.html"):
                self._send(200, PAGE, "text/html; charset=utf-8")
            elif self.path == "/api/health":
                self._send(200, json.dumps({"ok": True, "mode": mode}), "application/json")
            else:
                self._send(404, "not found", "text/plain; charset=utf-8")

        def do_POST(self):
            if self.path != "/api/ask":
                self._send(404, "not found", "text/plain; charset=utf-8")
                return
            try:
                length = int(self.headers.get("Content-Length") or 0)
                if length > 10000:
                    self._send(413, json.dumps({"error": "request too large"}), "application/json")
                    return
                raw = self.rfile.read(length) if length else b"{}"
                payload = json.loads(raw.decode("utf-8") or "{}")
                question = (payload.get("question") or "").strip()
                if not question:
                    self._send(400, json.dumps({"error": "question is required"}), "application/json")
                    return
                if len(question) > 500:
                    self._send(400, json.dumps({"error": "question is too long (max 500 chars)"}), "application/json")
                    return
                use_graph = bool(payload.get("use_graph", True))
                store = GraphStore.load(store_path)
                result = answer_question(
                    store,
                    question,
                    mode=mode,
                    client=client,
                    k_chunks=k_chunks,
                    hops=hops,
                    max_chunks=max_chunks,
                    use_graph=use_graph,
                )
                out = {
                    "answer": result["answer"],
                    "abstained": result["abstained"],
                    "citations": result["citations"],
                    "paths": result["paths"],
                    "mode": result["mode"],
                    "latency_ms": result["latency_ms"],
                    "tokens": result["tokens"],
                    "seeds": result["retrieval"]["seeds"],
                    "evidence": [
                        {"chunk_id": item["chunk_id"], "text": item["text"], "sources": item["sources"]}
                        for item in result["evidence"]
                    ],
                }
                self._send(200, json.dumps(out, ensure_ascii=False), "application/json; charset=utf-8")
            except Exception as error:
                self._send(500, json.dumps({"error": str(error)}), "application/json")

        def log_message(self, format, *args):
            pass

    return Handler


def serve(store_path, host="127.0.0.1", port=8765, mode="offline", client=None, k_chunks=4, hops=2, max_chunks=4):
    handler = make_handler(store_path, mode, client, k_chunks, hops, max_chunks)
    server = ThreadingHTTPServer((host, port), handler)
    print("serving on http://%s:%d (mode=%s, store=%s)" % (host, port, mode, store_path))
    print("press Ctrl+C to stop")
    try:
        server.serve_forever()
    except KeyboardInterrupt:
        print("stopped")
    finally:
        server.server_close()
    return 0
