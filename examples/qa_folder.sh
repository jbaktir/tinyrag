#!/usr/bin/env bash
# Runnable README example for the cross-domain folder command (tinyrag qa).
# Indexes examples/docs in a temp folder, answers one question, and checks the
# JSON answer. Run after scripts/build.sh or scripts/gate.sh builds dist/tinyrag.
set -euo pipefail
cd "$(dirname "$0")/.."
OUT="$(mktemp)"
trap 'rm -f "$OUT"' EXIT
./dist/tinyrag qa --docs examples/docs --question "Which system stores Cedar audit logs?" > "$OUT"
python3 - "$OUT" <<'PY'
import json
import sys

result = json.load(open(sys.argv[1]))
assert not result["abstained"], result
assert "Ledger" in result["answer"], result["answer"]
assert "ledger#0000" in result["citations"], result["citations"]
print("qa folder example ok:", result["answer"], result["citations"])
PY
