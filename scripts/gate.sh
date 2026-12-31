#!/usr/bin/env bash
# Local gate: unit tests plus an offline dry run on the fixture corpus.
set -euo pipefail
cd "$(dirname "$0")/.."

echo "== unit tests =="
python3 -m unittest discover -s tests -v

echo
echo "== offline dry run on the fixture corpus =="
TMP="$(mktemp -d)"
trap 'rm -rf "$TMP"' EXIT
STORE="$TMP/store.json"

python3 -m graphrag ingest corpus --store "$STORE"
python3 -m graphrag build --store "$STORE" --export all --out-dir "$TMP/exports"
python3 -m graphrag summarize --store "$STORE"
python3 -m graphrag ask "Which company employs the engineer who maintains Orbit?" --store "$STORE"
python3 -m graphrag eval --store "$STORE" --gold eval/gold.jsonl --out "$TMP/eval.json"

python3 - "$TMP/eval.json" <<'PY'
import json
import sys

with open(sys.argv[1], "r", encoding="utf-8") as handle:
    report = json.load(handle)
graph = report["graph"]["aggregate"]
baseline = report["no_graph"]["aggregate"]
print("dry run summary: graph+vector=%.2f no-graph=%.2f (n=%d)" % (graph["accuracy"], baseline["accuracy"], graph["n"]))
if graph["accuracy"] < baseline["accuracy"]:
    print("graph accuracy is below the no-graph baseline", file=sys.stderr)
    sys.exit(1)
PY

echo "GATE PASSED"
