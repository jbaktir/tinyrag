#!/usr/bin/env bash
# Run the Lambda handler under the standalone AWS Lambda RIE on port 9000 with
# the Runtime API on 9001, ask the 18 gold questions, and print latency and
# peak RSS from /proc. No Docker needed.
set -euo pipefail
cd "$(dirname "$0")/.."
ROOT="$(pwd)"
if [ -d "$HOME/.local/go/bin" ]; then
  export PATH="$HOME/.local/go/bin:$PATH"
fi

RIE="${RIE:-}"
if [ -z "$RIE" ]; then
  for candidate in "$HOME/.local/bin/aws-lambda-rie" "$HOME/.local/bin/aws-lambda-rie-v1.20"; do
    if [ -x "$candidate" ]; then
      RIE="$candidate"
      break
    fi
  done
fi
if [ -z "$RIE" ]; then
  echo "aws-lambda-rie not found. Install it with:" >&2
  echo "  curl -sSL -o ~/.local/bin/aws-lambda-rie https://github.com/aws/aws-lambda-runtime-interface-emulator/releases/latest/download/aws-lambda-rie" >&2
  echo "  chmod +x ~/.local/bin/aws-lambda-rie" >&2
  exit 1
fi

MEMORY_MB="${MEMORY_MB:-256}"
RIE_LOG="${RIE_LOG:-/tmp/tinyrag-rie.log}"

echo "== build local binaries =="
mkdir -p dist
CGO_ENABLED=0 go build -C go -trimpath -ldflags "-s -w" -o "$ROOT/dist/tinyrag" ./cmd/tinyrag
CGO_ENABLED=0 go build -C go -trimpath -ldflags "-s -w" -o "$ROOT/dist/bootstrap-local" ./cmd/bootstrap

echo "== build fixture index =="
STORE="${TINYRAG_BENCH_STORE:-/tmp/tinyrag-rie-store.json}"
INDEX="${TINYRAG_BENCH_INDEX:-/tmp/tinyrag-rie-graph.idx}"
"$ROOT/dist/tinyrag" ingest corpus --store "$STORE" >/dev/null
"$ROOT/dist/tinyrag" build --store "$STORE" --index "$INDEX" >/dev/null

echo "== start RIE (invocations 9000, runtime API 9001) =="
TINYRAG_INDEX="$INDEX" AWS_LAMBDA_FUNCTION_NAME=tinyrag AWS_LAMBDA_FUNCTION_MEMORY_SIZE="$MEMORY_MB" \
  "$RIE" "$ROOT/dist/bootstrap-local" > "$RIE_LOG" 2>&1 &
RIE_PID=$!
cleanup() {
  kill "$RIE_PID" 2>/dev/null || true
  wait "$RIE_PID" 2>/dev/null || true
  pkill -x bootstrap-local 2>/dev/null || true
}
trap cleanup EXIT

READY=0
for _ in $(seq 1 60); do
  if python3 - "$RIE_PID" <<'PY'
import socket
import sys

port = 8080
probe = socket.socket(socket.AF_INET, socket.SOCK_STREAM)
probe.settimeout(0.2)
try:
    probe.connect(("127.0.0.1", port))
except OSError:
    sys.exit(1)
finally:
    probe.close()
runtime = socket.socket(socket.AF_INET, socket.SOCK_STREAM)
runtime.settimeout(0.2)
try:
    runtime.connect(("127.0.0.1", 9001))
except OSError:
    sys.exit(1)
finally:
    runtime.close()
sys.exit(0)
PY
  then
    READY=1
    break
  fi
  sleep 0.1
done
if [ "$READY" -ne 1 ]; then
  echo "RIE did not start; log follows:" >&2
  cat "$RIE_LOG" >&2 || true
  exit 1
fi

EXTRA="${RIE_BENCH_ARGS:-}"
python3 scripts/rie_bench.py --gold eval/gold.jsonl --port 9000 --rie-port 8080 \
  --memory-mb "$MEMORY_MB" --out "${RIE_OUT:-}" $EXTRA
