#!/usr/bin/env python3
"""Score retrieval from `tinyrag ask --json` evidence on a gold JSONL file.

Usage: python3 scripts/eval_ask.py BINARY INDEX GOLD.jsonl [ask flags]
Example: python3 scripts/eval_ask.py ./dist/tinyrag /tmp/exc.idx examples/exception-gold.jsonl --retrieval hybrid --embed-model data/embed.tiny

GOLD lines need `question` and `gold_chunks`. Prints recall@1, recall@3,
recall@5 and MRR for exact gold chunk ids in the top retrieved evidence.
"""
import argparse
import json
import subprocess
import sys


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("binary")
    parser.add_argument("index")
    parser.add_argument("gold")
    parser.add_argument("--k-chunks", type=int, default=5)
    parser.add_argument("--chunks", type=int, default=5)
    parser.add_argument("--no-graph", action="store_true")
    parser.add_argument("--no-expand", action="store_true")
    parser.add_argument("--embed-model", default="")
    parser.add_argument("--retrieval", default="")
    parser.add_argument("--hybrid-weight", type=float, default=0)
    args = parser.parse_args()

    items = [json.loads(line) for line in open(args.gold) if line.strip() and not line.startswith("#")]
    extra = []
    if args.no_graph:
        extra.append("--no-graph")
    if args.no_expand:
        extra.append("--no-expand")
    if args.embed_model:
        extra += ["--embed-model", args.embed_model]
    if args.retrieval:
        extra += ["--retrieval", args.retrieval]
    if args.hybrid_weight:
        extra += ["--hybrid-weight", str(args.hybrid_weight)]

    hits1 = hits3 = hits5 = 0
    rr = 0.0
    for item in items:
        cmd = [args.binary, "ask", item["question"], "--index", args.index,
               "--k-chunks", str(args.k_chunks), "--chunks", str(args.chunks), "--json"] + extra
        proc = subprocess.run(cmd, capture_output=True, text=True)
        if proc.returncode != 0:
            print("ERR", proc.stderr, file=sys.stderr)
            return 1
        txt = proc.stdout
        data = json.loads(txt[txt.find("{"):])
        got = data.get("retrieval", {}).get("evidence", [])
        gold = set(item["gold_chunks"])
        rank = 0
        for i, cid in enumerate(got, 1):
            if cid in gold:
                rank = i
                break
        if rank == 1:
            hits1 += 1
        if rank and rank <= 3:
            hits3 += 1
        if rank and rank <= 5:
            hits5 += 1
        if rank:
            rr += 1.0 / rank
    n = len(items)
    print(json.dumps({"n": n, "recall@1": round(hits1 / n, 4),
                      "recall@3": round(hits3 / n, 4),
                      "recall@5": round(hits5 / n, 4),
                      "mrr": round(rr / n, 4)}))
    return 0


if __name__ == "__main__":
    sys.exit(main())
