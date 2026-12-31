#!/usr/bin/env bash
# Runnable README example for the retrieval eval (tinyrag eval --docs / --store).
# Indexes examples/docs in a temp folder, scores examples/eval-retrieval.jsonl,
# checks the JSON on stdout, and shows the small table on stderr. Then runs the
# same eval against a JSON store instead of a docs folder.
set -euo pipefail
cd "$(dirname "$0")/.."
OUT="$(mktemp)"
STORE="$(mktemp)"
rm -f "$STORE"
trap 'rm -f "$OUT" "$STORE"' EXIT
./dist/tinyrag eval --docs examples/docs --gold examples/eval-retrieval.jsonl > "$OUT"
python3 - "$OUT" <<'PY'
import json
import sys

report = json.load(open(sys.argv[1]))
assert report["n"] == 3, report
for key in ("recall_at_1", "recall_at_3", "recall_at_5", "mrr"):
    assert key in report, key
assert report["recall_at_1"] == 1.0, report
assert report["mrr"] == 1.0, report
print("retrieval eval example ok: recall@1=%.2f recall@3=%.2f recall@5=%.2f mrr=%.2f" % (
    report["recall_at_1"], report["recall_at_3"], report["recall_at_5"], report["mrr"]))
PY
./dist/tinyrag ingest examples/docs --store "$STORE" > /dev/null
./dist/tinyrag eval --store "$STORE" --gold examples/eval-retrieval.jsonl --json > "$OUT"
python3 - "$OUT" <<'PY'
import json
import sys

report = json.load(open(sys.argv[1]))
assert report["source"].startswith("store:"), report["source"]
assert report["n"] == 3 and report["mrr"] == 1.0, report
print("store eval example ok: recall@5=%.2f mrr=%.2f" % (report["recall_at_5"], report["mrr"]))
PY
