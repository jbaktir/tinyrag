#!/usr/bin/env bash
# One gate command: build the Go binaries, run the unit tests, run the README
# examples on checked-in fixtures (fixture corpus, examples/docs folder and eval), and
# run the standalone RIE memory gate when aws-lambda-rie is installed.
# Usage: gate.sh [all|python-only|go-only]
# CI calls: gate.sh (full gate) and gate.sh python-only (Python matrix).
set -euo pipefail
cd "$(dirname "$0")/.."
MODE="${1:-all}"
if [ -d "$HOME/.local/go/bin" ]; then
  export PATH="$HOME/.local/go/bin:$PATH"
fi

if [ "$MODE" = "all" ] || [ "$MODE" = "python-only" ]; then
  echo "== Python unit tests =="
  python3 -m unittest discover -s tests -v

  echo
  echo "== Python offline dry run on the fixture corpus =="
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
print("python dry run summary: graph+vector=%.2f no-graph=%.2f (n=%d)" % (graph["accuracy"], baseline["accuracy"], graph["n"]))
if graph["accuracy"] < baseline["accuracy"]:
    print("graph accuracy is below the no-graph baseline", file=sys.stderr)
    sys.exit(1)
PY
fi

if [ "$MODE" = "all" ] || [ "$MODE" = "go-only" ]; then
  echo
  echo "== Build (scripts/build.sh) =="
  if ! command -v go >/dev/null 2>&1; then
    echo "go not found in PATH" >&2
    exit 1
  fi
  bash scripts/build.sh

  echo
  echo "== Go vet and unit tests (includes examples/ tests) =="
  (cd go && go vet ./... && go test ./...)

  echo
  echo "== README example: fixture corpus ingest, build, ask, eval =="
  TMPG="$(mktemp -d)"
  trap 'rm -rf "$TMPG"' EXIT
  ./dist/tinyrag version
  ./dist/tinyrag ingest corpus --store "$TMPG/store.json"
  ./dist/tinyrag build --store "$TMPG/store.json" --index "$TMPG/graph.idx"
  ./dist/tinyrag summarize --store "$TMPG/store.json" >/dev/null
  ./dist/tinyrag ask "Which company employs the engineer who maintains Orbit?" --index "$TMPG/graph.idx"
  ./dist/tinyrag eval --index "$TMPG/graph.idx" --gold eval/gold.jsonl --out "$TMPG/eval.json"

  python3 - "$TMPG/eval.json" <<'PY'
import json
import sys

with open(sys.argv[1], "r", encoding="utf-8") as handle:
    report = json.load(handle)
graph = report["graph"]["aggregate"]
baseline = report["no_graph"]["aggregate"]
print("go dry run summary: graph+lexical=%.2f no-graph=%.2f (n=%d)" % (graph["accuracy"], baseline["accuracy"], graph["n"]))
if graph["accuracy"] < 0.95:
    print("go graph accuracy below 0.95", file=sys.stderr)
    sys.exit(1)
if graph["accuracy"] < baseline["accuracy"]:
    print("graph accuracy is below the no-graph baseline", file=sys.stderr)
    sys.exit(1)
if report["graph"]["config"] != report["no_graph"]["config"]:
    print("graph and no-graph must share the same evidence budget", file=sys.stderr)
    sys.exit(1)
PY

  echo
  echo "== README example: tinyrag qa on examples/docs =="
  bash examples/qa_folder.sh

  echo
  echo "== README example: tinyrag eval (retrieval) on examples/docs =="
  bash examples/eval_retrieval.sh

  echo
  echo "== README example: portable graph.jsonl and related-chunk pull =="
  bash examples/graph_example.sh

  RIE_BIN=""
  for candidate in "$HOME/.local/bin/aws-lambda-rie" "$HOME/.local/bin/aws-lambda-rie-v1.20"; do
    if [ -x "$candidate" ]; then
      RIE_BIN="$candidate"
      break
    fi
  done
  if [ -n "$RIE_BIN" ] || command -v aws-lambda-rie >/dev/null 2>&1; then
    echo
    echo "== Standalone RIE run at 256 MB =="
    bash scripts/local_rie.sh | tail -7
  else
    echo
    echo "== Standalone RIE run skipped (aws-lambda-rie not installed) =="
  fi
fi

echo
echo "GATE PASSED"
