"""Command line interface: ingest, build, summarize, ask, eval, export, serve."""

import argparse
import json
import os
import sys

from graphrag import __version__
from graphrag.answer import answer_question
from graphrag.community import build_communities
from graphrag.eval import run_comparison
from graphrag.export import export_store
from graphrag.graph import GraphStore
from graphrag.llm import DEFAULT_BASE_URL, LLMClient, LLMError
from graphrag.pipeline import ingest_corpus
from graphrag.serve import serve
from graphrag.summarize import summarize_store

DEFAULT_STORE = os.path.join("data", "store.json")
DEFAULT_CORPUS = "corpus"
DEFAULT_GOLD = os.path.join("eval", "gold.jsonl")
DEFAULT_EXPORT_DIR = os.path.join("data", "exports")


def add_common(parser):
    parser.add_argument("--store", default=DEFAULT_STORE, help="store JSON path (default: data/store.json)")
    parser.add_argument(
        "--mode",
        default=None,
        choices=["offline", "llm", "auto"],
        help="offline = deterministic rules, no network (default). llm = local OpenAI-compatible endpoint, falls back to offline.",
    )
    parser.add_argument("--base-url", default=None, help="OpenAI-compatible base URL (default: GRAPHRAG_BASE_URL or http://127.0.0.1:18020/v1)")
    parser.add_argument("--model", default=None, help="model name (default: first id at /v1/models)")
    parser.add_argument("--json", action="store_true", help="print machine-readable JSON")


def prepare_mode(args):
    requested = (args.mode or os.environ.get("GRAPHRAG_MODE") or "offline").strip().lower()
    if requested in ("offline", "none", "fake"):
        return "offline", None, "offline mode (no model calls)"
    base_url = args.base_url or os.environ.get("GRAPHRAG_BASE_URL") or DEFAULT_BASE_URL
    client = LLMClient(base_url=base_url, model=args.model)
    if client.available():
        try:
            model_name = client.resolve_model()
        except LLMError as error:
            return "offline", None, "fallback to offline: %s" % error
        return "llm", client, "using model %s at %s" % (model_name, client.base_url)
    return "offline", None, "fallback to offline: no model answers at %s/models" % client.base_url


def _print_tokens(tokens):
    estimated = "yes" if tokens.get("estimated") else "no"
    print("tokens: prompt=%d completion=%d calls=%d estimated=%s" % (
        tokens.get("prompt", 0),
        tokens.get("completion", 0),
        tokens.get("calls", 0),
        estimated,
    ))


def cmd_ingest(args):
    mode, client, note = prepare_mode(args)
    print("mode: %s (%s)" % (mode, note))
    report = ingest_corpus(
        args.corpus,
        args.store,
        mode=mode,
        client=client,
        max_chars=args.max_chars,
        overlap_chars=args.overlap,
        seed=args.seed,
        max_extract_tokens=args.max_extract_tokens,
    )
    if args.json:
        print(json.dumps(report, indent=2, sort_keys=True))
        return 0
    print("extractor: %s" % report["extractor"])
    print("added: %s" % (", ".join(report["added"]) or "none"))
    print("updated: %s" % (", ".join(report["updated"]) or "none"))
    print("skipped (unchanged): %s" % (", ".join(report["skipped"]) or "none"))
    print("removed: %s" % (", ".join(report["removed"]) or "none"))
    if report["fallbacks"]:
        print("extraction fallbacks: %d (%s)" % (report["fallbacks"], "; ".join(report["fallback_reasons"][:3])))
    stats = report["stats"]
    print("store: %d documents, %d chunks, %d nodes, %d edges" % (stats["documents"], stats["chunks"], stats["nodes"], stats["edges"]))
    _print_tokens(report["tokens"])
    print("latency: %.1f ms" % report["latency_ms"])
    return 0


def _load_store_or_fail(path):
    if not os.path.exists(path):
        print("store not found: %s (run 'graphrag ingest' first)" % path, file=sys.stderr)
        return None
    store = GraphStore.load(path)
    if not store.data["documents"]:
        print("store is empty: %s (run 'graphrag ingest' first)" % path, file=sys.stderr)
        return None
    return store


def cmd_build(args):
    store = _load_store_or_fail(args.store)
    if store is None:
        return 1
    info = build_communities(store, seed=args.seed, resolution=args.resolution)
    store.save(args.store)
    export_report = None
    if args.export and args.export != "none":
        export_report = export_store(store, args.out_dir, args.export)
    if args.json:
        print(json.dumps({"build": info, "export": export_report}, indent=2, sort_keys=True))
        return 0
    print("communities: %d (louvain, seed=%d, resolution=%.2f, modularity=%.4f, levels=%d)" % (
        info["communities"], info["seed"], info["resolution"], info["modularity"], info["levels"]
    ))
    print("sizes: %s" % ", ".join("%s:%d" % (cid, size) for cid, size in sorted(info["sizes"].items(), key=lambda item: int(item[0]))))
    if export_report:
        print("exports written: %s" % (", ".join(export_report["written"]) or "none"))
        for name, reason in sorted(export_report["skipped"].items()):
            print("export skipped %s: %s" % (name, reason))
    return 0


def cmd_summarize(args):
    store = _load_store_or_fail(args.store)
    if store is None:
        return 1
    mode, client, note = prepare_mode(args)
    print("mode: %s (%s)" % (mode, note))
    try:
        report = summarize_store(store, mode=mode, client=client, max_tokens=args.max_tokens)
    except ValueError as error:
        print(str(error), file=sys.stderr)
        return 1
    store.save(args.store)
    if args.json:
        print(json.dumps({"report": report, "summaries": store.data["summaries"]}, indent=2, sort_keys=True))
        return 0
    for cid in sorted(store.data["summaries"], key=lambda value: int(value)):
        summary = store.data["summaries"][cid]
        print("community %s [%s]: %s" % (cid, summary["method"], summary["text"]))
    print("communities: %d, method: %s, llm_calls: %d, fallbacks: %d" % (
        report["communities"], report["method"], report["llm_calls"], report["fallbacks"]
    ))
    tokens = {
        "prompt": report["prompt_tokens"],
        "completion": report["completion_tokens"],
        "calls": report["llm_calls"],
        "estimated": report["estimated_tokens"],
    }
    _print_tokens(tokens)
    print("latency: %.1f ms" % report["latency_ms"])
    return 0


def cmd_ask(args):
    store = _load_store_or_fail(args.store)
    if store is None:
        return 1
    mode, client, note = prepare_mode(args)
    if not args.json:
        print("mode: %s (%s)" % (mode, note))
    result = answer_question(
        store,
        args.question,
        mode=mode,
        client=client,
        k_chunks=args.k_chunks,
        hops=args.hops,
        max_chunks=args.chunks,
        use_graph=not args.no_graph,
        max_tokens=args.max_tokens,
    )
    if args.json:
        out = dict(result)
        out.pop("evidence", None)
        print(json.dumps(out, indent=2, sort_keys=True))
        return 0
    print("Q: %s" % args.question)
    print("Answer: %s" % result["answer"])
    print("Citations: %s" % (", ".join(result["citations"]) or "none"))
    if result["paths"]:
        print("Graph paths:")
        for path in result["paths"]:
            print("  - %s" % path)
    if result["retrieval"]["seeds"]:
        print("Seed entities: %s" % ", ".join(result["retrieval"]["seeds"]))
    print("Evidence chunks:")
    for item in result["evidence"]:
        text = item["text"].replace("\n", " ")
        if len(text) > 140:
            text = text[:140].rstrip() + " ..."
        print("  [%s] %s (score %.3f) %s" % (item["chunk_id"], ",".join(item["sources"]), item["score"], text))
    if result.get("fallback"):
        print("fallback: %s" % result["fallback"])
    print("answer mode: %s | tokens: prompt=%d completion=%d | latency: %.1f ms" % (
        result["mode"], result["tokens"].get("prompt", 0), result["tokens"].get("completion", 0), result["latency_ms"]
    ))
    return 0


def _print_aggregate(label, aggregate):
    print("%-22s accuracy=%.2f  exact_evidence=%.2f  contains_answer=%.2f  recall=%.2f  abstain=%.2f" % (
        label,
        aggregate["accuracy"],
        aggregate["exact_evidence_rate"],
        aggregate["contains_answer_rate"],
        aggregate["mean_evidence_recall"],
        aggregate["abstain_rate"],
    ))


def cmd_eval(args):
    if not os.path.exists(args.gold):
        print("gold file not found: %s" % args.gold, file=sys.stderr)
        return 1
    if not os.path.exists(args.store):
        print("store not found: %s (run 'graphrag ingest' first)" % args.store, file=sys.stderr)
        return 1
    mode, client, note = prepare_mode(args)
    report = run_comparison(
        args.store,
        args.gold,
        mode=mode,
        client=client,
        k_chunks=args.k_chunks,
        hops=args.hops,
        max_chunks=args.chunks,
        max_tokens=args.max_tokens,
    )
    if args.out:
        folder = os.path.dirname(os.path.abspath(args.out))
        os.makedirs(folder, exist_ok=True)
        with open(args.out, "w", encoding="utf-8") as handle:
            json.dump(report, handle, indent=2, sort_keys=True, ensure_ascii=False)
            handle.write("\n")
    if args.json:
        print(json.dumps(report, indent=2, sort_keys=True))
        return 0
    print("mode: %s (%s)" % (mode, note))
    print("gold: %s (%d questions), k_chunks=%d, hops=%d, max_chunks=%d" % (
        args.gold, report["graph"]["aggregate"]["n"], args.k_chunks, args.hops, args.chunks
    ))
    _print_aggregate(report["graph"]["label"], report["graph"]["aggregate"])
    _print_aggregate(report["no_graph"]["label"], report["no_graph"]["aggregate"])
    for label, part in (("graph+vector", report["graph"]), ("no-graph", report["no_graph"])):
        for row in part["rows"]:
            mark = "ok  " if row["correct"] else "MISS"
            print("  %s %s [%s] %s" % (mark, label, row["id"], row["question"]))
    if args.verbose:
        for label, part in (("graph+vector", report["graph"]), ("no-graph", report["no_graph"])):
            for row in part["rows"]:
                print("--- %s %s" % (label, row["id"]))
                print("    answer: %s" % row["answer"])
                print("    cited: %s | gold: %s" % (", ".join(row["citations"]) or "none", ", ".join(row["gold_chunks"])))
    if mode == "llm" and client is not None:
        print("llm totals: calls=%d prompt_tokens=%d completion_tokens=%d" % (
            client.stats["calls"], client.stats["prompt_tokens"], client.stats["completion_tokens"]
        ))
    print("mean latency: graph=%.1f ms no-graph=%.1f ms" % (
        report["graph"]["aggregate"]["mean_latency_ms"], report["no_graph"]["aggregate"]["mean_latency_ms"]
    ))
    if args.out:
        print("report written: %s" % args.out)
    return 0


def cmd_export(args):
    store = _load_store_or_fail(args.store)
    if store is None:
        return 1
    report = export_store(store, args.out_dir, args.formats)
    if args.neo4j_uri:
        from graphrag.export import export_neo4j

        password = os.environ.get("NEO4J_PASSWORD") or ""
        result = export_neo4j(store, args.neo4j_uri, args.neo4j_user, password)
        report["neo4j"] = result
    if args.json:
        print(json.dumps(report, indent=2, sort_keys=True))
        return 0
    print("exports written: %s" % (", ".join(report["written"]) or "none"))
    for name, reason in sorted(report["skipped"].items()):
        print("export skipped %s: %s" % (name, reason))
    if "neo4j" in report:
        print("neo4j: %d statements sent to %s" % (report["neo4j"]["statements"], report["neo4j"]["uri"]))
    return 0


def cmd_serve(args):
    if not os.path.exists(args.store):
        print("store not found: %s (run 'graphrag ingest' first)" % args.store, file=sys.stderr)
        return 1
    mode, client, note = prepare_mode(args)
    print("mode: %s (%s)" % (mode, note))
    return serve(
        args.store,
        host=args.host,
        port=args.port,
        mode=mode,
        client=client,
        k_chunks=args.k_chunks,
        hops=args.hops,
        max_chunks=args.chunks,
    )


def build_parser():
    parser = argparse.ArgumentParser(
        prog="graphrag",
        description="Small, readable, local-first graph RAG. Offline by default; the local model is optional.",
    )
    parser.add_argument("--version", action="version", version="graphrag-from-scratch " + __version__)
    subparsers = parser.add_subparsers(dest="command")

    ingest = subparsers.add_parser("ingest", help="read documents, chunk, extract, update the graph incrementally")
    ingest.add_argument("corpus", nargs="?", default=DEFAULT_CORPUS, help="corpus folder (default: corpus)")
    ingest.add_argument("--max-chars", type=int, default=480, help="max characters per chunk (default: 480)")
    ingest.add_argument("--overlap", type=int, default=80, help="overlap characters between chunks (default: 80)")
    ingest.add_argument("--seed", type=int, default=42, help="store seed (default: 42)")
    ingest.add_argument("--max-extract-tokens", type=int, default=260, help="max tokens for an LLM extraction reply")
    add_common(ingest)
    ingest.set_defaults(func=cmd_ingest)

    build = subparsers.add_parser("build", help="detect communities on the graph and optionally export it")
    build.add_argument("--seed", type=int, default=None, help="Louvain seed (default: store seed)")
    build.add_argument("--resolution", type=float, default=1.0, help="Louvain resolution (default: 1.0)")
    build.add_argument("--export", default="none", help="comma list: networkx,neo4j,all (default: none)")
    build.add_argument("--out-dir", default=DEFAULT_EXPORT_DIR, help="export folder (default: data/exports)")
    add_common(build)
    build.set_defaults(func=cmd_build)

    summarize = subparsers.add_parser("summarize", help="write one summary per community")
    summarize.add_argument("--max-tokens", type=int, default=110, help="max tokens per LLM summary")
    add_common(summarize)
    summarize.set_defaults(func=cmd_summarize)

    ask = subparsers.add_parser("ask", help="answer a question with citations and graph paths")
    ask.add_argument("question", help="the question text")
    ask.add_argument("--no-graph", action="store_true", help="vector-only baseline (no graph traversal)")
    ask.add_argument("--k-chunks", type=int, default=4, help="vector search hits (default: 4)")
    ask.add_argument("--chunks", type=int, default=4, help="max evidence chunks (default: 4)")
    ask.add_argument("--hops", type=int, default=2, help="max graph traversal hops (default: 2)")
    ask.add_argument("--max-tokens", type=int, default=120, help="max tokens for an LLM answer")
    add_common(ask)
    ask.set_defaults(func=cmd_ask)

    evaluate = subparsers.add_parser("eval", help="score graph+vector against the no-graph baseline on the gold set")
    evaluate.add_argument("--gold", default=DEFAULT_GOLD, help="gold QA jsonl (default: eval/gold.jsonl)")
    evaluate.add_argument("--k-chunks", type=int, default=4, help="vector search hits (default: 4)")
    evaluate.add_argument("--chunks", type=int, default=4, help="max evidence chunks (default: 4)")
    evaluate.add_argument("--hops", type=int, default=2, help="max graph traversal hops (default: 2)")
    evaluate.add_argument("--max-tokens", type=int, default=120, help="max tokens for an LLM answer")
    evaluate.add_argument("--out", default=None, help="write the full JSON report to this path")
    evaluate.add_argument("--verbose", action="store_true", help="print every answer with citations")
    add_common(evaluate)
    evaluate.set_defaults(func=cmd_eval)

    export = subparsers.add_parser("export", help="export the graph as Cypher and/or NetworkX GEXF")
    export.add_argument("--formats", default="all", help="comma list: networkx,neo4j,all (default: all)")
    export.add_argument("--out-dir", default=DEFAULT_EXPORT_DIR, help="export folder (default: data/exports)")
    export.add_argument("--neo4j-uri", default=None, help="optional: push to a running Neo4j with the neo4j driver")
    export.add_argument("--neo4j-user", default="neo4j", help="Neo4j user (password from env NEO4J_PASSWORD)")
    add_common(export)
    export.set_defaults(func=cmd_export)

    serve_cmd = subparsers.add_parser("serve", help="serve a tiny local web page on 127.0.0.1")
    serve_cmd.add_argument("--host", default="127.0.0.1", help="bind host (default: 127.0.0.1)")
    serve_cmd.add_argument("--port", type=int, default=8765, help="bind port (default: 8765)")
    serve_cmd.add_argument("--k-chunks", type=int, default=4, help="vector search hits (default: 4)")
    serve_cmd.add_argument("--chunks", type=int, default=4, help="max evidence chunks (default: 4)")
    serve_cmd.add_argument("--hops", type=int, default=2, help="max graph traversal hops (default: 2)")
    add_common(serve_cmd)
    serve_cmd.set_defaults(func=cmd_serve)

    return parser


def main(argv=None):
    parser = build_parser()
    args = parser.parse_args(argv)
    if not getattr(args, "command", None):
        parser.print_help()
        return 2
    try:
        return args.func(args)
    except ValueError as error:
        print("error: %s" % error, file=sys.stderr)
        return 1
    except LLMError as error:
        print("llm error: %s" % error, file=sys.stderr)
        return 1
    except RuntimeError as error:
        print("error: %s" % error, file=sys.stderr)
        return 1
    except KeyboardInterrupt:
        return 130
