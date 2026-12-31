#!/usr/bin/env bash
# Build everything and publish real numbers from this box:
# binary and zip size, peak RSS for a 1,000-doc corpus and a 10k-chunk corpus
# (measured with /usr/bin/time -v), ask latency, eval latency, HTTP cold start
# and warm p50/p95. Results go to stdout and to $WORK/summary.json.
set -euo pipefail
cd "$(dirname "$0")/.."
ROOT="$(pwd)"
if [ -d "$HOME/.local/go/bin" ]; then
  export PATH="$HOME/.local/go/bin:$PATH"
fi

WORK="${TINYRAG_BENCH_DIR:-/tmp/tinyrag-bench}"
rm -rf "$WORK"
mkdir -p "$WORK"

echo "== build =="
bash scripts/build.sh > "$WORK/build.log"
tail -5 "$WORK/build.log"

echo "== synthetic corpora =="
python3 scripts/gen_bench_corpus.py "$WORK/corpus-1k" 1000 2 > "$WORK/gen1k.log"
python3 scripts/gen_bench_corpus.py "$WORK/corpus-10k" 5000 2 > "$WORK/gen10k.log"
cat "$WORK/gen1k.log" "$WORK/gen10k.log"

run_timed() {
  # run_timed LABEL OUTFILE COMMAND...
  local label="$1"; shift
  local outfile="$1"; shift
  /usr/bin/time -v "$@" > "$outfile" 2> "$outfile.time"
  grep -E "Maximum resident set size" "$outfile.time" | awk -v label="$label" '{printf "%s_peak_rss_kb=%s\n", label, $NF}' >> "$WORK/measurements.env"
  grep -E "Elapsed \(wall clock\)" "$outfile.time" | awk -v label="$label" '{printf "%s_wall=%s\n", label, $NF}' >> "$WORK/measurements.env"
}

: > "$WORK/measurements.env"

echo "== fixture index and eval =="
FIXTURE_STORE="$WORK/fixture-store.json"
FIXTURE_INDEX="$WORK/fixture-graph.idx"
dist/tinyrag ingest corpus --store "$FIXTURE_STORE" > "$WORK/fixture-ingest.txt"
dist/tinyrag build --store "$FIXTURE_STORE" --index "$FIXTURE_INDEX" > "$WORK/fixture-build.txt"
dist/tinyrag eval --index "$FIXTURE_INDEX" --gold eval/gold.jsonl --out "$WORK/eval-report.json" > "$WORK/fixture-eval.txt"
grep -E "accuracy=|mean latency" "$WORK/fixture-eval.txt"

run_timed eval dist/eval-bench.txt dist/tinyrag eval --index "$FIXTURE_INDEX" --gold eval/gold.jsonl
dist/tinyrag bench --index "$FIXTURE_INDEX" --gold eval/gold.jsonl --iterations 1000 --out "$WORK/inproc-bench.json" > "$WORK/inproc-bench.txt"

echo "== 1,000-doc corpus =="
run_timed ingest1k "$WORK/ingest-1k.txt" dist/tinyrag ingest "$WORK/corpus-1k" --store "$WORK/store-1k.json"
dist/tinyrag build --store "$WORK/store-1k.json" --index "$WORK/graph-1k.idx" > "$WORK/build-1k.txt"
Q1="$(python3 - "$WORK/corpus-1k/doc_00000.md" <<'PY'
import re
import sys

text = open(sys.argv[1], encoding="utf-8").read()
match = re.search(r"# ([A-Za-z0-9]+)", text)
print("What does %s use for the nightly workload?" % (match.group(1) if match else "Helios"))
PY
)"
run_timed ask1k "$WORK/ask-1k.txt" dist/tinyrag ask "$Q1" --index "$WORK/graph-1k.idx" --json

echo "== 10,000-chunk corpus =="
run_timed ingest10k "$WORK/ingest-10k.txt" dist/tinyrag ingest "$WORK/corpus-10k" --store "$WORK/store-10k.json"
run_timed build10k "$WORK/build-10k.txt" dist/tinyrag build --store "$WORK/store-10k.json" --index "$WORK/graph-10k.idx"
Q10="$(python3 - "$WORK/corpus-10k/doc_00000.md" <<'PY'
import re
import sys

text = open(sys.argv[1], encoding="utf-8").read()
match = re.search(r"# ([A-Za-z0-9]+)", text)
print("What does %s use for the nightly workload?" % (match.group(1) if match else "Helios"))
PY
)"
run_timed ask10k "$WORK/ask-10k.txt" dist/tinyrag ask "$Q10" --index "$WORK/graph-10k.idx" --json

echo "== HTTP cold start and warm requests =="
python3 scripts/bench_http.py --binary "$ROOT/dist/bootstrap-linux-amd64" --index "$FIXTURE_INDEX" --gold eval/gold.jsonl --cold-runs 20 --warm-requests 360 --out "$WORK/http-bench.json" > "$WORK/http-bench.txt"

echo "== summary =="
python3 - "$WORK" <<'PY'
import json
import os
import sys

work = sys.argv[1]

def read_env(path):
    values = {}
    for line in open(path, encoding="utf-8"):
        line = line.strip()
        if "=" in line:
            key, value = line.split("=", 1)
            values[key] = value
    return values

env = read_env(os.path.join(work, "measurements.env"))
http = json.load(open(os.path.join(work, "http-bench.json"), encoding="utf-8"))
inproc = json.load(open(os.path.join(work, "inproc-bench.json"), encoding="utf-8"))
eval_report = json.load(open(os.path.join(work, "eval-report.json"), encoding="utf-8"))
sizes = {}
for name in ("tinyrag", "bootstrap-local", "bootstrap-linux-amd64", "bootstrap", "function.zip"):
    path = os.path.join("dist", name)
    sizes[name] = os.path.getsize(path)
summary = {
    "sizes_bytes": sizes,
    "peak_rss_kb": {key: int(value) for key, value in env.items() if key.endswith("_peak_rss_kb")},
    "wall": {key: value for key, value in env.items() if key.endswith("_wall")},
    "inproc": inproc,
    "http": http,
    "eval": {
        "graph_accuracy": eval_report["graph"]["aggregate"]["accuracy"],
        "no_graph_accuracy": eval_report["no_graph"]["aggregate"]["accuracy"],
        "graph_mean_latency_ms": eval_report["graph"]["aggregate"]["mean_latency_ms"],
        "no_graph_mean_latency_ms": eval_report["no_graph"]["aggregate"]["mean_latency_ms"],
    },
    "index_bytes": {
        "fixture": os.path.getsize(os.path.join(work, "fixture-graph.idx")),
        "1k_docs": os.path.getsize(os.path.join(work, "graph-1k.idx")),
        "10k_chunks": os.path.getsize(os.path.join(work, "graph-10k.idx")),
    },
    "store_bytes": {
        "1k_docs": os.path.getsize(os.path.join(work, "store-1k.json")),
        "10k_chunks": os.path.getsize(os.path.join(work, "store-10k.json")),
    },
}
with open(os.path.join(work, "summary.json"), "w", encoding="utf-8") as handle:
    json.dump(summary, handle, indent=2, sort_keys=True)
    handle.write("\n")
print(json.dumps(summary, indent=2, sort_keys=True))
PY
