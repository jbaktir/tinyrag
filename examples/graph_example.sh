#!/usr/bin/env bash
# Runnable example for the portable graph.jsonl input and related-chunk pull.
# Ingests examples/exception-corpus, builds an index from the hand-written
# graph file, and checks the exception gold set: expansion must answer all 10,
# while keyword-only and --no-expand must miss them.
set -euo pipefail
cd "$(dirname "$0")/.."
TMP="$(mktemp -d)"
trap 'rm -rf "$TMP"' EXIT
./dist/tinyrag ingest examples/exception-corpus --store "$TMP/store.json" >/dev/null
./dist/tinyrag build --store "$TMP/store.json" --graph examples/exception-graph.jsonl --index "$TMP/graph.idx" >/dev/null
./dist/tinyrag eval --index "$TMP/graph.idx" --gold examples/exception-gold.jsonl --json > "$TMP/expand.json"
./dist/tinyrag eval --index "$TMP/graph.idx" --gold examples/exception-gold.jsonl --no-expand --json > "$TMP/noexpand.json"
./dist/tinyrag ask "How many Orbit tenant jobs can run per night?" --index "$TMP/graph.idx" --json > "$TMP/ask.json"
python3 - "$TMP" <<'PY'
import json
import os
import sys

tmp = sys.argv[1]
expand = json.load(open(os.path.join(tmp, "expand.json")))
noexpand = json.load(open(os.path.join(tmp, "noexpand.json")))
ask = json.load(open(os.path.join(tmp, "ask.json")))
graph = expand["graph"]["aggregate"]
no_graph = expand["no_graph"]["aggregate"]
print("exception fixture: expand=%.2f keyword-only=%.2f no-expand=%.2f (n=%d)" % (
    graph["accuracy"], no_graph["accuracy"], noexpand["graph"]["aggregate"]["accuracy"], graph["n"]))
assert graph["n"] == 10
assert graph["accuracy"] == 1.0, graph
assert no_graph["accuracy"] == 0.0, no_graph
assert noexpand["graph"]["aggregate"]["accuracy"] == 0.0, noexpand
details = ask.get("citation_details", [])
assert any(d.get("relation_type") and d.get("source_chunk") for d in details), details
assert "orbit#0001" in ask["citations"], ask["citations"]
print("ask citation: %s" % ", ".join(
    "%s (%s from %s)" % (d["chunk_id"], d["relation_type"], d["source_chunk"]) if d.get("relation_type") else d["chunk_id"]
    for d in details))
PY
# A bad graph line must fail with a named line error.
printf '{"kind":"node","id":"bad","type":"rule","label":"Bad","chunk_ids":["nope#0000"]}\n' > "$TMP/bad.jsonl"
if ./dist/tinyrag build --store "$TMP/store.json" --graph "$TMP/bad.jsonl" --index "$TMP/bad.idx" > "$TMP/bad.out" 2>&1; then
  echo "bad graph line was accepted" >&2
  exit 1
fi
grep -q "line 1" "$TMP/bad.out"
echo "graph example ok"
