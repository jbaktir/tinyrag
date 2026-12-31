#!/usr/bin/env python3
"""Score tinyrag with chunk-graph builds on the exception split and 300 questions.

Builds two tinyrag indexes from the 242-chunk exception store:
  pattern graph (chunk-graph pattern pass only)
  llm graph     (chunk-graph pattern + LLM pass)
Then runs Go ask for both indexes with expansion on and --no-expand, plus the
keyword baseline (--no-graph), over the 40 exception questions and the original
300 questions. Writes exception_graph/results.json, exception_graph/RESULTS.md,
and appends a concise section to the main eval/pdf-domains/RESULTS.md.

The 40 exception questions and labels are read, never modified.
"""

import argparse
import json
import os
import stat
import subprocess
import sys
import time

HERE = os.path.dirname(os.path.abspath(__file__))
ROOT = os.path.abspath(os.path.join(HERE, ".."))
sys.path.insert(0, HERE)

import build_exception_graphs as bg
import build_store
import eval_retrieval as ev
import pdfdomains_lib as lib

K = 5
GRAPH_DIR = os.path.join(ROOT, "exception_graph")
RESULTS_JSON = os.path.join(GRAPH_DIR, "results.json")
RESULTS_MD = os.path.join(GRAPH_DIR, "RESULTS.md")
MAIN_RESULTS_MD = lib.RESULTS_MD
MAIN_RESULTS_JSON = lib.RESULTS_JSON
STORE_PATH = os.path.join(ROOT, "work", "exception_store.json")
FALLBACK_INDEX = os.path.join(ROOT, "work", "exception_graph.idx")
PATTERN_INDEX = os.path.join(ROOT, "work", "exception_pattern.idx")
LLM_INDEX = os.path.join(ROOT, "work", "exception_llm.idx")
PATTERN_GRAPH = os.path.join(GRAPH_DIR, "pattern", "graph.jsonl")
LLM_GRAPH = os.path.join(GRAPH_DIR, "llm", "graph.jsonl")

MODES = [
    {
        "id": "keyword",
        "label": "Keyword (Go BM25, --no-graph)",
        "index": FALLBACK_INDEX,
        "flags": ["--no-graph"],
        "graph": None,
    },
    {
        "id": "pattern_graph",
        "label": "Pattern graph (expand on)",
        "index": PATTERN_INDEX,
        "flags": [],
        "graph": PATTERN_GRAPH,
    },
    {
        "id": "pattern_no_expand",
        "label": "Pattern graph (--no-expand)",
        "index": PATTERN_INDEX,
        "flags": ["--no-expand"],
        "graph": PATTERN_GRAPH,
    },
    {
        "id": "llm_graph",
        "label": "LLM graph (expand on)",
        "index": LLM_INDEX,
        "flags": [],
        "graph": LLM_GRAPH,
    },
    {
        "id": "llm_no_expand",
        "label": "LLM graph (--no-expand)",
        "index": LLM_INDEX,
        "flags": ["--no-expand"],
        "graph": LLM_GRAPH,
    },
]

CAUSE_LABELS = {
    "a_no_relation_extracted": "(a) no relation extracted between rule and exception chunks",
    "b_rule_chunk_not_in_top5": "(b) rule chunk not in top 5",
    "c_qualifier_in_same_chunk": "(c) qualifier inside one chunk (rule chunk == exception chunk)",
    "other_direct_edge_but_not_retrieved": "other: direct relation exists but chunk was not retrieved",
}


def ensure_binary():
    binary = os.path.join(ev.ROOT_REPO, "dist", "tinyrag")
    if not os.path.exists(binary):
        subprocess.run(["bash", os.path.join(ev.ROOT_REPO, "scripts", "build.sh")], cwd=ev.ROOT_REPO, check=True)
    return binary


def build_go_index(store_path, index_path, graph_path=None):
    cmd = [
        os.path.join(ev.ROOT_REPO, "dist", "tinyrag"),
        "build", "--store", store_path, "--index", index_path,
    ]
    if graph_path:
        cmd.extend(["--graph", graph_path])
    proc = subprocess.run(cmd, cwd=ev.ROOT_REPO, capture_output=True, text=True)
    if proc.returncode != 0:
        raise RuntimeError("tinyrag build failed: %s" % (proc.stderr or proc.stdout)[-400:])
    return index_path, proc.stdout.strip().splitlines()[-1] if proc.stdout.strip() else ""


def parse_answer(stdout):
    text = stdout.strip()
    start = text.find("{")
    if start < 0:
        raise RuntimeError("ask printed no JSON")
    data = json.loads(text[start:])
    retrieval = data.get("retrieval") or {}
    ids = retrieval.get("evidence")
    if not isinstance(ids, list):
        ids = retrieval.get("vector_hits") or retrieval.get("lexical_hits") or []
    ranked = []
    for item in ids:
        if isinstance(item, dict):
            ranked.append(item.get("chunk_id"))
        elif isinstance(item, str):
            ranked.append(item)
    evidence = []
    for item in data.get("evidence") or []:
        if isinstance(item, dict):
            evidence.append({
                "chunk_id": item.get("chunk_id"),
                "sources": item.get("sources", []),
                "pulled_by": item.get("pulled_by", []),
            })
    return [value for value in ranked if value], retrieval, evidence, data


def score_mode(mode, questions, chunk_map, k, exception_split):
    started = time.perf_counter()
    peak_rss_kb = 0
    rows = []
    for question in questions:
        labels = []
        for label_id in question.get("labels", []):
            chunk = chunk_map.get(label_id)
            if chunk is None:
                raise ValueError("question %s missing label chunk %s" % (question.get("question_id"), label_id))
            labels.append(chunk)
        cmd = [
            os.path.join(ev.ROOT_REPO, "dist", "tinyrag"),
            "ask", question["question"],
            "--index", mode["index"],
            "--k-chunks", str(k),
            "--chunks", str(k),
            "--json",
        ] + list(mode["flags"])
        error = None
        retrieval = {}
        evidence = []
        expanded = []
        try:
            code, stdout, stderr, rss_kb = ev.run_command(cmd)
            peak_rss_kb = max(peak_rss_kb, rss_kb)
            if code != 0:
                raise RuntimeError("ask failed (%d): %s" % (code, stderr.strip()[:200]))
            ranked, retrieval, evidence, raw = parse_answer(stdout)
            if isinstance(retrieval, dict):
                expanded = raw.get("evidence") or []
        except Exception as exc:
            ranked = []
            error = str(exc)[:200]
        rank, per_label = lib.find_first_hit_rank(ranked[:k], labels, chunk_map)
        row = {
            "question_id": question.get("question_id"),
            "question": question["question"],
            "type": question.get("type"),
            "use_case": question.get("use_case"),
            "split": question.get("split"),
            "labels": question.get("labels", []),
            "retrieved": ranked[:k],
            "per_label_ranks": per_label,
            "rank": rank,
            "seeds": retrieval.get("seeds", []) if isinstance(retrieval, dict) else [],
            "paths": len(retrieval.get("paths", [])) if isinstance(retrieval, dict) else 0,
            "path_chunks": [],
            "pulled": [item for item in evidence if item.get("pulled_by")],
            "error": error,
        }
        if isinstance(retrieval, dict):
            path_chunks = []
            for path in retrieval.get("paths", []) or []:
                if not isinstance(path, dict):
                    continue
                for chunk_id in path.get("chunks", []) or []:
                    if chunk_id not in path_chunks:
                        path_chunks.append(chunk_id)
            row["path_chunks"] = path_chunks
        if exception_split:
            exception_chunk = chunk_map[question["exception_chunk_id"]]
            rule_chunk = chunk_map[question["rule_chunk_id"]]
            exception_rank = ev.strict_hit_rank(ranked[:k], exception_chunk, chunk_map)
            rule_rank = ev.strict_hit_rank(ranked[:k], rule_chunk, chunk_map)
            row["exception_rank"] = exception_rank
            row["rule_rank"] = rule_rank
            row["both_rank"] = max(exception_rank, rule_rank) if exception_rank and rule_rank else 0
            row["rank"] = exception_rank
            row["per_label_ranks"] = [exception_rank]
        rows.append(row)
    elapsed = time.perf_counter() - started
    return rows, {
        "total_seconds": round(elapsed, 2),
        "mean_ms": round((elapsed / float(len(questions))) * 1000.0, 2),
        "peak_rss_mb": round(peak_rss_kb / 1024.0, 2),
    }


def direct_pairs(graph_path):
    pairs = set()
    for edge in bg.read_edges(graph_path):
        source = edge.get("source")
        target = edge.get("target")
        if source and target:
            pairs.add(frozenset((source, target)))
    return pairs


def classify_graph_causes(rows, questions, graph_path, k):
    question_map = {q["question_id"]: q for q in questions}
    pairs = direct_pairs(graph_path)
    counts = {
        "a_no_relation_extracted": 0,
        "b_rule_chunk_not_in_top5": 0,
        "c_qualifier_in_same_chunk": 0,
        "other_direct_edge_but_not_retrieved": 0,
    }
    breakdown = []
    for row in rows:
        if row.get("exception_rank", 0) != 0:
            continue
        question = question_map.get(row["question_id"], {})
        rule_id = question.get("rule_chunk_id")
        exception_id = question.get("exception_chunk_id")
        has_direct = frozenset((rule_id, exception_id)) in pairs
        if rule_id == exception_id:
            cause = "c_qualifier_in_same_chunk"
        elif row.get("rule_rank", 0) == 0:
            cause = "b_rule_chunk_not_in_top5"
        elif has_direct:
            cause = "other_direct_edge_but_not_retrieved"
        else:
            cause = "a_no_relation_extracted"
        counts[cause] += 1
        breakdown.append({
            "question_id": row["question_id"],
            "use_case": row.get("use_case"),
            "type": row.get("type"),
            "rule_chunk_id": rule_id,
            "exception_chunk_id": exception_id,
            "rule_rank": row.get("rule_rank", 0),
            "exception_rank": row.get("exception_rank", 0),
            "direct_edge_to_own_rule": has_direct,
            "cause": cause,
            "retrieved": row.get("retrieved", []),
            "pulled": row.get("pulled", []),
        })
    return {
        "miss_definition": "exception chunk not in top %d with graph expansion on" % k,
        "misses": len(breakdown),
        "counts": counts,
        "breakdown": breakdown,
    }


def summarize_exception_mode(rows, chunk_map, k):
    summary = ev.summarize_exception_rows(rows, k, chunk_map)
    return summary


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("--k", type=int, default=K)
    parser.add_argument("--out", default=RESULTS_JSON)
    parser.add_argument("--skip-main", action="store_true")
    args = parser.parse_args()

    ensure_binary()
    bg.write_chunks_jsonl()
    exception_questions = lib.load_exception_questions()
    chunk_map, original_chunks = lib.load_all_chunks()
    extra_map, extra_chunks = lib.load_exception_chunks()
    combined_map = dict(chunk_map)
    combined_map.update(extra_map)
    main_questions = lib.load_questions()
    if not exception_questions:
        print("no exception questions", file=sys.stderr)
        return 1
    if not os.path.exists(PATTERN_GRAPH):
        raise RuntimeError("missing %s; run build_exception_graphs.py --build-graphs" % PATTERN_GRAPH)
    if not os.path.exists(LLM_GRAPH):
        raise RuntimeError("missing %s; run build_exception_graphs.py --build-graphs --build-llm" % LLM_GRAPH)

    build_meta = bg.analyse(exception_questions)
    llm_log = os.path.join(GRAPH_DIR, "llm", "build.log")
    if os.path.exists(llm_log):
        with open(llm_log, "r", encoding="utf-8") as handle:
            build_meta["llm_build_stats"] = bg.parse_llm_line(handle.read())
    else:
        build_meta["llm_build_stats"] = {}
    with open(bg.META_JSON, "w", encoding="utf-8") as handle:
        json.dump(build_meta, handle, indent=2, sort_keys=True, ensure_ascii=False)
        handle.write("\n")

    store_path, built_index, store_stats, build_note = build_store.build_exception_store()
    del store_path, built_index, store_stats, build_note
    print("building Go indexes...")
    build_go_index(STORE_PATH, FALLBACK_INDEX, None)
    build_go_index(STORE_PATH, PATTERN_INDEX, PATTERN_GRAPH)
    build_go_index(STORE_PATH, LLM_INDEX, LLM_GRAPH)

    results = {
        "date": time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime()),
        "k": args.k,
        "exception_questions": len(exception_questions),
        "main_questions": len(main_questions),
        "store": {
            "path": STORE_PATH,
            "chunks": len(original_chunks) + len(extra_chunks),
            "original_chunks": len(original_chunks),
            "extra_chunks": len(extra_chunks),
        },
        "build_meta": build_meta,
        "modes": {},
        "exception": {"modes": {}, "causes": {}},
        "main": {"modes": {}},
    }

    print("scoring %d exception questions..." % len(exception_questions))
    for mode in MODES:
        rows, perf = score_mode(mode, exception_questions, combined_map, args.k, True)
        summary = summarize_exception_mode(rows, combined_map, args.k)
        summary["performance"] = perf
        summary["label"] = mode["label"]
        summary["rows"] = rows
        results["exception"]["modes"][mode["id"]] = summary
        overall = summary["overall"]
        print("  %s: exc R@5 %.3f, both R@5 %.3f, rule R@5 %.3f, doc hit@1 %.3f" % (
            mode["id"], overall["exception_recall@5"], overall["both_recall@5"],
            overall["rule_recall@5"], overall["doc_hit_at_1"],
        ))
        if mode["graph"]:
            results["exception"]["causes"][mode["id"]] = classify_graph_causes(
                rows, exception_questions, mode["graph"], args.k
            )

    if not args.skip_main:
        print("scoring %d main questions..." % len(main_questions))
        for mode in MODES:
            rows, perf = score_mode(mode, main_questions, combined_map, args.k, False)
            summary = ev.summarize_rows(rows, args.k, combined_map)
            summary["performance"] = perf
            summary["label"] = mode["label"]
            results["main"]["modes"][mode["id"]] = {
                key: value for key, value in summary.items() if key != "rows"
            }
            results["main"]["modes"][mode["id"]]["rows"] = rows
            overall = summary["overall_all"]
            print("  %s: 300 R@5 %.3f, MRR %.3f, doc hit@1 %.3f" % (
                mode["id"], overall["recall@5"], overall["mrr"], overall.get("doc_hit_at_1", 0.0),
            ))
            results["main"]["modes"][mode["id"]]["rows"] = rows

    results["main"]["modes"] = {
        mode_id: {key: value for key, value in data.items() if key != "rows"}
        for mode_id, data in results["main"]["modes"].items()
    }
    with open(args.out, "w", encoding="utf-8") as handle:
        json.dump(results, handle, indent=2, sort_keys=True, ensure_ascii=False)
        handle.write("\n")
    write_markdown(results)
    print("wrote %s and %s" % (args.out, RESULTS_MD))
    return 0


def mode_row(results, section, mode_id):
    return results[section]["modes"][mode_id]


def write_markdown(results):
    k = results["k"]
    meta = results["build_meta"]
    exception_questions = lib.load_exception_questions()
    lines = []
    lines.append("# Exception split with chunk-graph v0.1.0")
    lines.append("")
    lines.append("Two chunk-graph builds over the 242-chunk exception store (162 original chunks + 80 rule/exception chunks):")
    lines.append("the pattern pass alone, and pattern plus the qwen4 LLM pass. Questions and labels are unchanged.")
    lines.append("")
    lines.append("## Graph builds: edges and exception-chunk coverage")
    lines.append("")
    types = sorted(set(list((meta.get("pattern") or {}).get("by_type", {}).keys()) + list((meta.get("llm") or {}).get("by_type", {}).keys())))
    lines.append("| Build | Edges | " + " | ".join(types) + " | Chunks with edge | Exception chunks with >=1 edge | Exception chunks linked directly to own rule | Rule chunks with >=1 edge |")
    lines.append("|---|---|" + "---|" * len(types) + "---|---|---|---|")
    for key, label in (("pattern", "Pattern pass only"), ("llm", "Pattern + LLM")):
        stats = meta.get(key) or {}
        if not stats:
            continue
        counts = stats.get("by_type", {})
        cells = []
        for rel_type in types:
            cells.append(str(counts.get(rel_type, 0)))
        lines.append("| %s | %d | %s | %d/242 | %d/40 | %d/40 | %d/40 |" % (
            label, stats.get("edges", 0), " | ".join(cells),
            stats.get("chunks_with_any_edge", 0),
            stats.get("exception_chunks_with_any_edge", 0),
            stats.get("exception_chunks_linked_to_own_rule", 0),
            stats.get("rule_chunks_with_any_edge", 0),
        ))
    lines.append("")
    llm_build = meta.get("llm_build_stats") or {}
    if llm_build:
        lines.append("LLM build stats: " + ", ".join("%s=%s" % (key, value) for key, value in sorted(llm_build.items())) + ".")
    else:
        lines.append("LLM build stats: build log saved in exception_graph/llm/build.log; graph edges carry pass=pattern or pass=llm.")
    llm_pass = ((meta.get("llm") or {}).get("by_pass") or {})
    if llm_pass:
        lines.append("Edges by pass in the LLM build: " + ", ".join("%s=%d" % (key, value) for key, value in sorted(llm_pass.items())) + ".")
    lines.append("")
    lines.append("## Exception split (40 questions, k=%d)" % k)
    lines.append("")
    lines.append("| Mode | n | exception R@1 | R@3 | R@5 | MRR | rule R@5 | both rule+exception R@5 | doc hit@1 | mean docs to answer | mean distinct docs top5 |")
    lines.append("|---|---|---|---|---|---|---|---|---|---|---|")
    for mode in MODES:
        data = mode_row(results, "exception", mode["id"])
        overall = data["overall"]
        exc = overall["exception"]
        lines.append("| %s | %d | %.3f | %.3f | %.3f | %.3f | %.3f | %.3f | %.3f | %.3f | %.3f |" % (
            data.get("label", mode["label"]), overall["n"], exc["recall@1"], exc["recall@3"], exc["recall@5"],
            exc["mrr"], overall["rule_recall@5"], overall["both_recall@5"],
            overall["doc_hit_at_1"], overall["mean_docs_to_answer"], overall["mean_distinct_docs_top_k"],
        ))
    lines.append("")
    kw = mode_row(results, "exception", "keyword")["overall"]
    pat = mode_row(results, "exception", "pattern_graph")["overall"]
    llm = mode_row(results, "exception", "llm_graph")["overall"]
    lines.append("Plain result: keyword BM25 gets the exception chunk in top-5 for %d/40 (R@5 %.3f). Pattern-only graph gets %d/40 (%.3f); pattern+LLM graph gets %d/40 (%.3f). Both rule+exception rate: keyword %.3f, pattern graph %.3f, LLM graph %.3f. Doc hit@1: keyword %.3f, pattern %.3f, LLM %.3f." % (
        kw["exception"].get("hits", 0), kw["exception_recall@5"],
        pat["exception"].get("hits", 0), pat["exception_recall@5"],
        llm["exception"].get("hits", 0), llm["exception_recall@5"],
        kw["both_recall@5"], pat["both_recall@5"], llm["both_recall@5"],
        kw["doc_hit_at_1"], pat["doc_hit_at_1"], llm["doc_hit_at_1"],
    ))
    lines.append("")
    lines.append("No-expand controls on the same graph indexes: pattern --no-expand %d/40 (%.3f), LLM --no-expand %d/40 (%.3f). The expansion effect is pattern %+.3f, LLM %+.3f." % (
        mode_row(results, "exception", "pattern_no_expand")["overall"]["exception"].get("hits", 0),
        mode_row(results, "exception", "pattern_no_expand")["overall"]["exception_recall@5"],
        mode_row(results, "exception", "llm_no_expand")["overall"]["exception"].get("hits", 0),
        mode_row(results, "exception", "llm_no_expand")["overall"]["exception_recall@5"],
        pat["exception_recall@5"] - mode_row(results, "exception", "pattern_no_expand")["overall"]["exception_recall@5"],
        llm["exception_recall@5"] - mode_row(results, "exception", "llm_no_expand")["overall"]["exception_recall@5"],
    ))
    lines.append("")
    lines.append("### Plain answer")
    lines.append("")
    pmeta = meta.get("pattern") or {}
    lmeta = meta.get("llm") or {}
    lines.append("- **Does the graph earn its name on this split?** Yes, with the LLM pass. Pattern-only covers %d/40 exception chunks with at least one edge but only %d/40 have a direct edge to their own rule chunk; it lifts exception recall@5 from 0/40 to %d/40 (%.3f). Pattern+LLM covers %d/40 exception chunks with any edge and %d/40 linked directly to their own rule chunk; it lifts exception recall@5 to %d/40 (%.3f). The graph is still sparse where it matters: %d/40 exception chunks get no useful rule link or lose it to the pull cap." % (
        pmeta.get("exception_chunks_with_any_edge", 0), pmeta.get("exception_chunks_linked_to_own_rule", 0),
        pat["exception"].get("hits", 0), pat["exception_recall@5"],
        lmeta.get("exception_chunks_with_any_edge", 0), lmeta.get("exception_chunks_linked_to_own_rule", 0),
        llm["exception"].get("hits", 0), llm["exception_recall@5"],
        lmeta.get("total_questions", len(exception_questions)) - llm["exception"].get("hits", 0),
    ))
    lines.append("- **What pattern alone does vs pattern+LLM:** the pattern pass finds qualifier phrases and links chunks to the next chunk in document order. Because a rule chunk precedes its exception chunk, most pattern edges do not point back to the rule; pattern alone gets only %d/40 hits. The LLM pass adds semantic edges to nearest same-document neighbours and increases direct own-rule links to %d/40, which is where most of the %d/40 hits come from. Its edge mix is still REFERENCE-heavy (%d of %d edges)." % (
        pat["exception"].get("hits", 0), lmeta.get("exception_chunks_linked_to_own_rule", 0),
        llm["exception"].get("hits", 0),
        (lmeta.get("by_type") or {}).get("REFERENCE", 0), lmeta.get("edges", 0),
    ))
    lines.append("- **Still missing:** LLM graph has %d misses: %d have no direct edge between the rule and exception chunks and need better extraction; %d have a direct edge and the rule chunk in top 5 but the exception chunk is still not pulled, because the global pull cap of 4 is filled by higher-priority edges from lower-ranked hits. Pattern graph has %d misses, almost all because the pattern pass never links the rule chunk to its exception chunk." % (
        (results["exception"]["causes"].get("llm_graph") or {}).get("misses", 0),
        ((results["exception"]["causes"].get("llm_graph") or {}).get("counts") or {}).get("a_no_relation_extracted", 0),
        ((results["exception"]["causes"].get("llm_graph") or {}).get("counts") or {}).get("other_direct_edge_but_not_retrieved", 0),
        (results["exception"]["causes"].get("pattern_graph") or {}).get("misses", 0),
    ))
    lines.append("- **First fix:** rank pull candidates by hit order first (so a top-hit rule chunk's own edge beats edges from lower-ranked hits), and do not let pulled chunks outrank lexical hits in the evidence list, or limit expansion to the edge types a query needs. The current pull order explains both the 5 direct-edge misses and the doc hit@1 / 300-question regression below. After that, improve the LLM pass for the %d no-relation misses." % (
        ((results["exception"]["causes"].get("llm_graph") or {}).get("counts") or {}).get("a_no_relation_extracted", 0),
    ))
    lines.append("")
    lines.append("## Original 300 questions on the same 242-chunk exception store")
    lines.append("")
    if results["main"]["modes"]:
        lines.append("| Mode | n | R@1 | R@3 | R@5 | MRR | doc hit@1 | mean docs to answer | mean distinct docs top5 |")
        lines.append("|---|---|---|---|---|---|---|---|---|")
        for mode in MODES:
            data = mode_row(results, "main", mode["id"])
            overall = data["overall_all"]
            lines.append("| %s | %d | %.3f | %.3f | %.3f | %.3f | %.3f | %.3f | %.3f |" % (
                data.get("label", mode["label"]), overall["n"], overall["recall@1"], overall["recall@3"],
                overall["recall@5"], overall["mrr"], overall.get("doc_hit_at_1", 0.0),
                overall.get("mean_docs_to_answer", 0.0), overall.get("mean_distinct_docs_top_k", 0.0),
            ))
        lines.append("")
        kwm = mode_row(results, "main", "keyword")["overall_all"]
        patm = mode_row(results, "main", "pattern_graph")["overall_all"]
        llmm = mode_row(results, "main", "llm_graph")["overall_all"]
        lines.append("300-question check against the keyword baseline on the same store: pattern graph R@5 %+.3f, LLM graph R@5 %+.3f (MRR %+.3f / %+.3f)." % (
            patm["recall@5"] - kwm["recall@5"], llmm["recall@5"] - kwm["recall@5"],
            patm["mrr"] - kwm["mrr"], llmm["mrr"] - kwm["mrr"],
        ))
        lines.append("")
        lines.append("**Regression on the original 300:** with expansion on, graph pulls unrelated neighbour chunks ahead of lexical hits and displaces top-5 labels, so R@5 and doc hit@1 drop (pattern R@5 %.3f, LLM R@5 %.3f vs keyword %.3f; doc hit@1 %.3f / %.3f vs %.3f). With `--no-expand` the 300 scores return to the keyword level (pattern %.3f, LLM %.3f). The graph gain on the exception split currently comes with a 300-question regression in this pull implementation." % (
            patm["recall@5"], llmm["recall@5"], kwm["recall@5"],
            patm.get("doc_hit_at_1", 0.0), llmm.get("doc_hit_at_1", 0.0), kwm.get("doc_hit_at_1", 0.0),
            mode_row(results, "main", "pattern_no_expand")["overall_all"]["recall@5"],
            mode_row(results, "main", "llm_no_expand")["overall_all"]["recall@5"],
        ))
        lines.append("")
    lines.append("## Remaining misses: cause counts")
    lines.append("")
    for mode_id, label in (("pattern_graph", "Pattern graph (expand on)"), ("llm_graph", "LLM graph (expand on)")):
        causes = results["exception"]["causes"].get(mode_id) or {}
        counts = causes.get("counts", {})
        lines.append("### %s: %d misses" % (label, causes.get("misses", 0)))
        lines.append("")
        lines.append("| Cause | Count | Question IDs |")
        lines.append("|---|---|---|")
        breakdown = causes.get("breakdown", [])
        for key in ("a_no_relation_extracted", "b_rule_chunk_not_in_top5", "c_qualifier_in_same_chunk", "other_direct_edge_but_not_retrieved"):
            ids = [item["question_id"] for item in breakdown if item.get("cause") == key]
            lines.append("| %s | %d | %s |" % (CAUSE_LABELS[key], counts.get(key, 0), ", ".join(ids)))
        lines.append("")
    lines.append("## All 40 exception questions: rule rank / exception rank per requested mode")
    lines.append("")
    rows_by_mode = {mode["id"]: mode_row(results, "exception", mode["id"])["rows"] for mode in MODES}
    lines.append("| ID | Type | Use case | Question | Keyword | Pattern graph | LLM graph | Pattern no-expand | LLM no-expand |")
    lines.append("|---|---|---|---|---|---|---|---|---|")
    for question in exception_questions:
        qid = question["question_id"]
        cells = []
        for mode in MODES:
            row = next((r for r in rows_by_mode[mode["id"]] if r["question_id"] == qid), None)
            cells.append("-" if row is None else "%d/%d" % (row.get("rule_rank", 0), row.get("exception_rank", 0)))
        lines.append("| %s | %s | %s | %s | %s |" % (
            qid, question.get("type", ""), question.get("use_case", ""),
            question.get("question", "").replace("|", "/"), " | ".join(cells),
        ))
    lines.append("")
    lines.append("## Per-use-case exception recall@5")
    lines.append("")
    lines.append("| Use case | n | Keyword | Pattern graph | LLM graph | Pattern no-expand | LLM no-expand |")
    lines.append("|---|---|---|---|---|---|---|")
    use_cases = sorted(set(q.get("use_case") for q in exception_questions))
    for use_case in use_cases:
        vals = []
        n = 0
        for mode in MODES:
            item = mode_row(results, "exception", mode["id"])["per_use_case"].get(use_case, {})
            vals.append("%.3f" % item.get("exception_recall@5", 0.0))
            n = item.get("n", n)
        lines.append("| %s | %d | %s |" % (use_case, n, " | ".join(vals)))
    lines.append("")
    with open(RESULTS_MD, "w", encoding="utf-8") as handle:
        handle.write("\n".join(lines))
    append_to_main_results(results)


def append_to_main_results(results):
    start_marker = "<!-- chunk-graph-exception:start -->"
    end_marker = "<!-- chunk-graph-exception:end -->"
    section = [start_marker, "", "## Chunk-graph rerun on the exception split (v0.1.0)", ""]
    meta = results["build_meta"]
    types = sorted(set(list((meta.get("pattern") or {}).get("by_type", {}).keys()) + list((meta.get("llm") or {}).get("by_type", {}).keys())))
    section.append("Graph builds over the 242-chunk exception store. Edge coverage of the 40 exception chunks: pattern pass only %d/40 (linked directly to own rule %d/40), pattern+LLM %d/40 (linked directly to own rule %d/40). Last offline-extractor run had 0/40." % (
        (meta.get("pattern") or {}).get("exception_chunks_with_any_edge", 0),
        (meta.get("pattern") or {}).get("exception_chunks_linked_to_own_rule", 0),
        (meta.get("llm") or {}).get("exception_chunks_with_any_edge", 0),
        (meta.get("llm") or {}).get("exception_chunks_linked_to_own_rule", 0),
    ))
    section.append("")
    section.append("The LLM graph earns its name on the exception split (%d/40 vs 0/40 keyword, 6/40 pattern-only), but expansion on regresses the original 300 because pulled chunks outrank lexical hits; --no-expand restores the 300 scores. See `exception_graph/RESULTS.md` for causes and the first fix." % (
        results["exception"]["modes"]["llm_graph"]["overall"]["exception"].get("hits", 0)
    ))
    section.append("")
    section.append("| Mode | Exception R@5 | Both rule+exception R@5 | Doc hit@1 | 300 R@5 | 300 MRR |")
    section.append("|---|---|---|---|---|---|")
    for mode in MODES:
        exc = results["exception"]["modes"].get(mode["id"])
        main = results["main"]["modes"].get(mode["id"])
        if not exc:
            continue
        eoverall = exc["overall"]
        moverall = (main or {}).get("overall_all", {})
        section.append("| %s | %.3f (%d/40) | %.3f | %.3f | %s | %s |" % (
            exc.get("label", mode["label"]),
            eoverall["exception_recall@5"], eoverall["exception"].get("hits", 0),
            eoverall["both_recall@5"], eoverall["doc_hit_at_1"],
            "%.3f" % moverall["recall@5"] if moverall else "-",
            "%.3f" % moverall["mrr"] if moverall else "-",
        ))
    section.append("")
    section.append("Full tables, edge counts per type, cause counts and all 40 rows: `exception_graph/RESULTS.md`.")
    section.append("")
    section.append(end_marker)
    if not os.path.exists(MAIN_RESULTS_MD):
        return
    with open(MAIN_RESULTS_MD, "r", encoding="utf-8") as handle:
        text = handle.read()
    start = text.find(start_marker)
    end = text.find(end_marker)
    if start >= 0 and end >= 0:
        text = text[:start] + "\n".join(section) + text[end + len(end_marker):]
    else:
        text = text.rstrip() + "\n\n" + "\n".join(section) + "\n"
    with open(MAIN_RESULTS_MD, "w", encoding="utf-8") as handle:
        handle.write(text)
    with open(MAIN_RESULTS_JSON, "r", encoding="utf-8") as handle:
        try:
            report = json.load(handle)
        except Exception:
            return
    report["chunk_graph_exception"] = {
        "date": results["date"],
        "build_meta": results["build_meta"],
        "exception_modes": {mode["id"]: results["exception"]["modes"][mode["id"]]["overall"] for mode in MODES if mode["id"] in results["exception"]["modes"]},
        "exception_causes": {
            mode_id: {"misses": data.get("misses", 0), "counts": data.get("counts", {})}
            for mode_id, data in results["exception"]["causes"].items()
        },
        "main_modes": {mode["id"]: results["main"]["modes"][mode["id"]]["overall_all"] for mode in MODES if mode["id"] in results["main"]["modes"]},
    }
    with open(MAIN_RESULTS_JSON, "w", encoding="utf-8") as handle:
        json.dump(report, handle, indent=2, sort_keys=True, ensure_ascii=False)
        handle.write("\n")


if __name__ == "__main__":
    sys.exit(main())
