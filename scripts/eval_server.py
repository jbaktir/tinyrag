#!/usr/bin/env python3
"""Score retrieval over the tinyrag HTTP server on the external PDF benchmarks.

Usage: python3 scripts/eval_server.py --bench open_ragbench|financebench|pdfqa \
  --index INDEX --questions QUESTIONS.jsonl --mode plain|today|dense|hybrid \
  --embed-model MODEL.tiny [--out report.json]

The question file needs `id`, `question`, `doc_slug` and, for financebench,
`evidence_pages`. Modes: plain = BM25 without graph, today = BM25 with graph,
dense = dense without graph, hybrid = BM25+dense with graph. A hit follows the
external eval rules: open_ragbench and pdfqa match any chunk of the gold
document; financebench matches the gold page markers or the gold document.
"""
import argparse
import json
import re
import socket
import subprocess
import sys
import time
import urllib.request

PAGE_MARKER_RE = re.compile(r"\[\[PAGE (\d+)\]\]")


def parse_chunk_id(chunk_id):
    if "#" in chunk_id:
        doc_id, index = chunk_id.rsplit("#", 1)
        try:
            return doc_id, int(index)
        except ValueError:
            return doc_id, -1
    return chunk_id, -1


def chunk_matches_oracle(chunk_id, chunk_pages, gold_doc, gold_pages, allow_doc):
    doc_id, _ = parse_chunk_id(chunk_id)
    if allow_doc and gold_doc and doc_id == gold_doc:
        return True
    if gold_pages and any(page in gold_pages for page in chunk_pages):
        return True
    return False


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("--bench", required=True, choices=["open_ragbench", "financebench", "pdfqa"])
    parser.add_argument("--index", required=True)
    parser.add_argument("--questions", required=True)
    parser.add_argument("--mode", required=True, choices=["plain", "today", "dense", "hybrid"])
    parser.add_argument("--embed-model", default="")
    parser.add_argument("--hybrid-weight", type=float, default=0.5)
    parser.add_argument("--server", default="dist/bootstrap-linux-amd64")
    parser.add_argument("--out", default="")
    parser.add_argument("--port", type=int, default=0)
    args = parser.parse_args()

    use_graph = args.mode in ("today", "hybrid")
    retrieval = {"plain": "bm25", "today": "bm25", "dense": "dense", "hybrid": "hybrid"}[args.mode]
    questions = [json.loads(line) for line in open(args.questions) if line.strip()]
    meta = {q["id"]: q for q in questions}
    cfg = {"index": args.index, "mode": "offline", "k_chunks": 5, "hops": 2,
           "max_chunks": 5, "max_paths": 8, "max_tokens": 120}
    if retrieval != "bm25":
        if not args.embed_model:
            parser.error("--embed-model is required for dense and hybrid")
        cfg.update({"embed_model": args.embed_model, "retrieval": retrieval,
                    "hybrid_weight": args.hybrid_weight})
    cfg_path = (args.out + ".cfg.json") if args.out else "/tmp/tinyrag-eval-server.cfg.json"
    with open(cfg_path, "w", encoding="utf-8") as handle:
        json.dump(cfg, handle)
    sock = socket.socket()
    sock.bind(("127.0.0.1", args.port))
    port = sock.getsockname()[1]
    sock.close()
    log = open("/tmp/tinyrag-eval-server.log", "w")
    server = subprocess.Popen([args.server, "-serve", "127.0.0.1:%d" % port,
                               "-index", args.index, "-config", cfg_path],
                              stdout=log, stderr=subprocess.STDOUT)
    base = "http://127.0.0.1:%d" % port

    def post(payload):
        data = json.dumps(payload).encode()
        req = urllib.request.Request(base + "/api/ask", data=data,
                                     headers={"Content-Type": "application/json"})
        with urllib.request.urlopen(req, timeout=120) as response:
            return json.loads(response.read().decode())

    try:
        for _ in range(100):
            try:
                urllib.request.urlopen(base + "/api/health", timeout=2).read()
                break
            except Exception:
                time.sleep(0.1)
        else:
            raise RuntimeError("server did not start")
        post({"question": "warm up", "use_graph": use_graph})
        rows = []
        latencies = []
        for q in questions:
            start = time.monotonic()
            result = post({"question": q["question"], "use_graph": use_graph})
            latencies.append((time.monotonic() - start) * 1000)
            chunk_pages = {}
            retrieved = []
            for ev in result.get("evidence") or []:
                cid = ev["chunk_id"]
                retrieved.append(cid)
                chunk_pages[cid] = sorted({int(v) for v in PAGE_MARKER_RE.findall(ev.get("text", ""))})
            rows.append({"id": q["id"], "retrieved": retrieved, "chunk_pages": chunk_pages})
    finally:
        server.terminate()
        try:
            server.wait(timeout=5)
        except subprocess.TimeoutExpired:
            server.kill()
        log.close()

    h1 = h3 = h5 = 0
    rr = 0.0
    doc1 = 0
    n = len(rows)
    for row in rows:
        item = meta[row["id"]]
        gold_doc = item.get("doc_slug")
        gold_pages = set(item.get("evidence_pages") or []) if args.bench == "financebench" else set()
        allow_doc = True
        first = 0
        for rank, cid in enumerate(row["retrieved"][:5], 1):
            pages = set(row["chunk_pages"].get(cid) or [])
            if chunk_matches_oracle(cid, pages, gold_doc, gold_pages, allow_doc):
                first = rank
                break
        if first:
            rr += 1.0 / first
            if first <= 1:
                h1 += 1
            if first <= 3:
                h3 += 1
            h5 += 1
        if row["retrieved"]:
            top_doc, _ = parse_chunk_id(row["retrieved"][0])
            if gold_doc and top_doc == gold_doc:
                doc1 += 1
    summary = {"bench": args.bench, "mode": args.mode, "n": n,
               "recall@1": round(h1 / n, 4), "recall@3": round(h3 / n, 4),
               "recall@5": round(h5 / n, 4), "mrr": round(rr / n, 4),
               "doc_hit@1": round(doc1 / n, 4),
               "p50_ms": round(sorted(latencies)[n // 2], 1)}
    if args.out:
        with open(args.out, "w", encoding="utf-8") as handle:
            json.dump({"summary": summary, "rows": rows}, handle)
    print(json.dumps(summary))
    return 0


if __name__ == "__main__":
    sys.exit(main())
