#!/usr/bin/env python3
"""Write the exception-store chunks.jsonl and build chunk-graph graphs.

Input: original 162 chunks plus the 80 rule/exception chunks (242 chunks).
Chunks are written in natural document order (char_start, then chunk id) so
chunk-graph's neighbour candidates pair a rule chunk with its exception chunk.

Builds:
  pattern pass only -> exception_graph/pattern/graph.jsonl
  pattern + LLM pass -> exception_graph/llm/graph.jsonl

Use --build-graphs to call chunk-graph. Without it, this only writes chunks.jsonl
and analyses existing graph files into build_meta.json (used by the eval).
"""

import argparse
import collections
import json
import os
import stat
import subprocess
import sys

HERE = os.path.dirname(os.path.abspath(__file__))
ROOT = os.path.abspath(os.path.join(HERE, ".."))
sys.path.insert(0, HERE)

import pdfdomains_lib as lib

GRAPH_DIR = os.path.join(ROOT, "exception_graph")
CHUNKS_JSONL = os.path.join(GRAPH_DIR, "chunks.jsonl")
PATTERN_GRAPH = os.path.join(GRAPH_DIR, "pattern", "graph.jsonl")
LLM_GRAPH = os.path.join(GRAPH_DIR, "llm", "graph.jsonl")
META_JSON = os.path.join(GRAPH_DIR, "build_meta.json")
DEFAULT_CHUNK_GRAPH_REPO = "/home/joe/PROJECTS/chunk-graph"


def write_chunks_jsonl(path=CHUNKS_JSONL):
    chunk_map, original = lib.load_all_chunks()
    del chunk_map
    extra_map, extra = lib.load_exception_chunks()
    del extra_map
    by_doc = collections.defaultdict(list)
    for chunk in original + extra:
        by_doc[chunk["doc_id"]].append(chunk)
    count = 0
    os.makedirs(os.path.dirname(path), exist_ok=True)
    tmp = path + ".tmp"
    with open(tmp, "w", encoding="utf-8") as handle:
        for doc_id in sorted(by_doc):
            chunks = sorted(
                by_doc[doc_id],
                key=lambda item: (int(item.get("char_start", 0)), item.get("chunk_id") or item.get("id")),
            )
            for index, chunk in enumerate(chunks):
                cid = chunk.get("chunk_id") or chunk.get("id")
                row = {
                    "id": cid,
                    "chunk_id": cid,
                    "doc_id": chunk.get("doc_id"),
                    "use_case": chunk.get("use_case"),
                    "index": index,
                    "heading": chunk.get("heading", ""),
                    "text": chunk.get("text", ""),
                    "page_start": chunk.get("page_start"),
                    "page_end": chunk.get("page_end"),
                    "chunker": chunk.get("chunker", "unknown"),
                }
                handle.write(json.dumps(row, ensure_ascii=False, sort_keys=True) + "\n")
                count += 1
    os.replace(tmp, path)
    return count


def read_edges(path):
    edges = []
    with open(path, "r", encoding="utf-8") as handle:
        for line in handle:
            line = line.strip()
            if not line or line.startswith("#"):
                continue
            obj = json.loads(line)
            if obj.get("kind") == "edge":
                edges.append(obj)
    return edges


def graph_stats(path, exception_questions):
    edges = read_edges(path)
    by_type = collections.Counter(edge.get("type") for edge in edges)
    by_pass = collections.Counter(edge.get("pass") for edge in edges)
    touched = set()
    rule_to_exc = {}
    exc_to_rule = {}
    for question in exception_questions:
        rule_to_exc[question["rule_chunk_id"]] = question["exception_chunk_id"]
        exc_to_rule[question["exception_chunk_id"]] = question["rule_chunk_id"]
    direct = set()
    for edge in edges:
        ids = set(edge.get("chunk_ids") or [edge.get("source"), edge.get("target")])
        touched.update(ids)
        pair = {edge.get("source"), edge.get("target")}
        for exc_id, rule_id in exc_to_rule.items():
            if pair == {exc_id, rule_id}:
                direct.add(exc_id)
    exc_any = sum(1 for question in exception_questions if question["exception_chunk_id"] in touched)
    rule_any = sum(1 for question in exception_questions if question["rule_chunk_id"] in touched)
    direct_count = sum(1 for question in exception_questions if question["exception_chunk_id"] in direct)
    return {
        "edges": len(edges),
        "by_type": dict(sorted(by_type.items())),
        "by_pass": dict(sorted(by_pass.items())),
        "chunks_with_any_edge": len(touched),
        "exception_chunks_with_any_edge": exc_any,
        "exception_chunks_linked_to_own_rule": direct_count,
        "rule_chunks_with_any_edge": rule_any,
        "total_questions": len(exception_questions),
    }


def chunk_graph_command(repo, chunks_path, out_path, report_path, llm=False, cache_dir=None, endpoint=None, model=None):
    script = os.path.join(repo, "bin", "chunk-graph")
    if not os.path.exists(script):
        script = os.path.join(repo, "chunk_graph", "cli.py")
    cmd = [sys.executable, script, "build", "--chunks", chunks_path, "--out", out_path, "--report", report_path]
    if llm:
        cmd.append("--llm")
    if endpoint:
        cmd.extend(["--endpoint", endpoint])
    if model:
        cmd.extend(["--model", model])
    if cache_dir:
        cmd.extend(["--cache-dir", cache_dir])
    return cmd


def parse_llm_line(output):
    stats = {}
    for line in output.splitlines():
        if line.startswith("llm calls="):
            for part in line.split():
                if "=" in part:
                    key, value = part.split("=", 1)
                    try:
                        stats[key] = int(value)
                    except ValueError:
                        stats[key] = value
    return stats


def run_build(chunks_path, graph_dir, repo, llm=False, cache_dir=None, endpoint=None, model=None):
    out_path = os.path.join(graph_dir, "llm" if llm else "pattern", "graph.jsonl")
    report_path = os.path.join(graph_dir, "llm" if llm else "pattern", "GRAPH.md")
    os.makedirs(os.path.dirname(out_path), exist_ok=True)
    cmd = chunk_graph_command(repo, chunks_path, out_path, report_path, llm=llm, cache_dir=cache_dir, endpoint=endpoint, model=model)
    env = dict(os.environ)
    if llm and not (env.get("LLM_API_KEY") or env.get("VLLM_API_KEY") or env.get("OPENAI_API_KEY")):
        raise RuntimeError("LLM_API_KEY is not set; run via bws-box-env or export LLM_API_KEY")
    proc = subprocess.run(cmd, capture_output=True, text=True, env=env)
    if proc.returncode != 0:
        raise RuntimeError("chunk-graph failed: %s" % (proc.stderr or proc.stdout)[:400])
    return out_path, proc.stdout.strip()


def analyse(questions):
    stats = {
        "chunks": sum(1 for _ in open(CHUNKS_JSONL, "r", encoding="utf-8")),
        "pattern": graph_stats(PATTERN_GRAPH, questions),
        "llm": graph_stats(LLM_GRAPH, questions) if os.path.exists(LLM_GRAPH) else None,
    }
    return stats


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("--build-graphs", action="store_true")
    parser.add_argument("--build-llm", action="store_true")
    parser.add_argument("--repo", default=DEFAULT_CHUNK_GRAPH_REPO)
    parser.add_argument("--endpoint", default="http://127.0.0.1:18020/v1")
    parser.add_argument("--model", default="qwen4")
    parser.add_argument("--cache-dir", default=os.path.join(ROOT, "work", "chunk_graph_cache"))
    args = parser.parse_args()
    questions = lib.load_exception_questions()
    count = write_chunks_jsonl()
    print("chunks.jsonl: %d chunks" % count)
    stats = {"chunks": count, "pattern": None, "llm": None, "llm_build_stats": {}}
    if args.build_graphs:
        _, out = run_build(CHUNKS_JSONL, GRAPH_DIR, args.repo, llm=False)
        print("pattern build:", out.replace("\n", " | "))
        stats["pattern"] = graph_stats(PATTERN_GRAPH, questions)
    elif os.path.exists(PATTERN_GRAPH):
        stats["pattern"] = graph_stats(PATTERN_GRAPH, questions)
    if args.build_graphs and args.build_llm:
        _, out = run_build(
            CHUNKS_JSONL, GRAPH_DIR, args.repo, llm=True,
            cache_dir=args.cache_dir, endpoint=args.endpoint, model=args.model,
        )
        print("llm build:", out.replace("\n", " | "))
        stats["llm_build_stats"] = parse_llm_line(out)
    if os.path.exists(LLM_GRAPH):
        stats["llm"] = graph_stats(LLM_GRAPH, questions)
    with open(META_JSON, "w", encoding="utf-8") as handle:
        json.dump(stats, handle, indent=2, sort_keys=True, ensure_ascii=False)
        handle.write("\n")
    print(json.dumps(stats, indent=2, sort_keys=True))
    return 0


if __name__ == "__main__":
    sys.exit(main())
