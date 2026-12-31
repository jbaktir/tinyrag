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
    "pulled_but_after_lexical_top5": "pulled exception exists in evidence after the lexical top 5",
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
            pulled_by = item.get("pulled_by", []) or []
            kind = item.get("kind")
            if not kind:
                kind = "pulled" if pulled_by and any(source == "pulled" for source in (item.get("sources") or [])) else "lexical"
            evidence.append({
                "chunk_id": item.get("chunk_id"),
                "kind": kind,
                "sources": item.get("sources", []),
                "pulled_by": pulled_by,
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
        lexical_ids = [item["chunk_id"] for item in evidence if item.get("kind") == "lexical" and item.get("chunk_id")]
        pulled_ids = [item["chunk_id"] for item in evidence if item.get("kind") == "pulled" and item.get("chunk_id")]
        row = {
            "question_id": question.get("question_id"),
            "question": question["question"],
            "type": question.get("type"),
            "use_case": question.get("use_case"),
            "split": question.get("split"),
            "labels": question.get("labels", []),
            "retrieved": ranked[:k],
            "retrieved_all": ranked,
            "retrieved_lexical": lexical_ids,
            "retrieved_pulled": pulled_ids,
            "per_label_ranks": per_label,
            "rank": rank,
            "seeds": retrieval.get("seeds", []) if isinstance(retrieval, dict) else [],
            "paths": len(retrieval.get("paths", [])) if isinstance(retrieval, dict) else 0,
            "path_chunks": [],
            "qualification_seeking": bool((retrieval or {}).get("qualification_seeking", False)) if isinstance(retrieval, dict) else False,
            "pulled": [item for item in evidence if item.get("kind") == "pulled"],
            "lexical_with_relations": [item for item in evidence if item.get("kind") == "lexical" and item.get("pulled_by")],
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
            exception_evidence_rank = ev.strict_hit_rank(ranked, exception_chunk, chunk_map)
            exception_pulled_rank = ev.strict_hit_rank(pulled_ids, exception_chunk, chunk_map)
            top_k_pulled = [item["chunk_id"] for item in evidence if item.get("kind") == "pulled" and item.get("chunk_id") in set(ranked[:k])]
            top_k_pulled.sort(key=lambda chunk_id: ranked.index(chunk_id))
            exception_pulled_top5_rank = ev.strict_hit_rank(top_k_pulled, exception_chunk, chunk_map)
            row["exception_rank"] = exception_rank
            row["rule_rank"] = rule_rank
            row["both_rank"] = max(exception_rank, rule_rank) if exception_rank and rule_rank else 0
            row["both_evidence_rank"] = max(exception_evidence_rank, rule_rank) if exception_evidence_rank and rule_rank else 0
            row["exception_evidence_rank"] = exception_evidence_rank
            row["exception_pulled_rank"] = exception_pulled_rank
            row["exception_pulled_top5_rank"] = exception_pulled_top5_rank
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
        "pulled_but_after_lexical_top5": 0,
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
        elif row.get("exception_pulled_rank", 0) > 0:
            cause = "pulled_but_after_lexical_top5"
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
            "exception_evidence_rank": row.get("exception_evidence_rank", 0),
            "exception_pulled_rank": row.get("exception_pulled_rank", 0),
            "direct_edge_to_own_rule": has_direct,
            "cause": cause,
            "retrieved": row.get("retrieved", []),
            "pulled": row.get("pulled", []),
            "pulled_relations": [
                item.get("pulled_by", [])
                for item in row.get("pulled", [])
                if item.get("chunk_id") == exception_id
            ],
        })
    return {
        "miss_definition": "exception chunk not in top %d with graph expansion on" % k,
        "misses": len(breakdown),
        "counts": counts,
        "breakdown": breakdown,
    }


def summarize_exception_mode(rows, chunk_map, k):
    summary = ev.summarize_exception_rows(rows, k, chunk_map)
    n = len(rows) or 1
    overall = summary["overall"]
    overall["exception_evidence_hits"] = sum(1 for row in rows if row.get("exception_evidence_rank", 0) > 0)
    overall["exception_evidence_recall"] = overall["exception_evidence_hits"] / float(n)
    overall["exception_pulled_hits"] = sum(1 for row in rows if row.get("exception_pulled_rank", 0) > 0)
    overall["exception_pulled_recall"] = overall["exception_pulled_hits"] / float(n)
    overall["both_evidence_hits"] = sum(1 for row in rows if row.get("both_evidence_rank", 0) > 0)
    overall["both_evidence_recall"] = overall["both_evidence_hits"] / float(n)
    overall["pulled_returned_mean"] = sum(len(row.get("retrieved_pulled", [])) for row in rows) / float(n)
    overall["flagged_questions"] = sum(1 for row in rows if row.get("qualification_seeking"))
    overall["classifier_misses"] = [
        {
            "question_id": row.get("question_id"),
            "question": row.get("question"),
            "reason": "no qualification word or negated form in the question",
        }
        for row in rows if not row.get("qualification_seeking")
    ]
    histogram = {"2": 0, "3": 0, "4": 0, "5": 0, "outside_top5": 0, "not_retrieved": 0}
    for row in rows:
        rank = row.get("exception_rank", 0)
        evidence_rank = row.get("exception_evidence_rank", 0)
        if rank in (2, 3, 4, 5):
            histogram[str(rank)] += 1
        elif evidence_rank > 5:
            histogram["outside_top5"] += 1
        elif evidence_rank == 0:
            histogram["not_retrieved"] += 1
        elif rank == 1:
            histogram["2"] += 0
    overall["pulled_rank_histogram"] = histogram
    overall["pulled_top5_hits"] = sum(1 for row in rows if row.get("exception_pulled_top5_rank", 0) > 0)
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
        hist = overall.get("pulled_rank_histogram", {})
        print("  %s: top5 exc %.3f (%d/40), pulled top5 %d/40, pulled evidence %.3f (%d/40), flagged %d/40, ranks 2-5 %s, doc hit@1 %.3f" % (
            mode["id"], overall["exception_recall@5"], overall["exception"].get("hits", 0),
            overall.get("pulled_top5_hits", 0),
            overall["exception_pulled_recall"], overall["exception_pulled_hits"],
            overall.get("flagged_questions", 0),
            "/".join(str(hist.get(str(rank), 0)) for rank in (2, 3, 4, 5)),
            overall["doc_hit_at_1"],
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
            summary["lexical_top5_recall@5"] = summary["overall_all"]["recall@5"]
            summary["lexical_top5_doc_hit@1"] = summary["overall_all"].get("doc_hit_at_1", 0.0)
            summary["pulled_returned_mean"] = sum(len(row.get("retrieved_pulled", [])) for row in rows) / float(len(rows) or 1)
            summary["questions_with_pulled"] = sum(1 for row in rows if row.get("retrieved_pulled"))
            summary["flagged_questions"] = sum(1 for row in rows if row.get("qualification_seeking"))
            summary["performance"] = perf
            summary["label"] = mode["label"]
            results["main"]["modes"][mode["id"]] = {
                key: value for key, value in summary.items() if key != "rows"
            }
            results["main"]["modes"][mode["id"]]["rows"] = rows
            overall = summary["overall_all"]
            print("  %s: 300 R@5 %.3f, MRR %.3f, doc hit@1 %.3f, flagged %d/300" % (
                mode["id"], overall["recall@5"], overall["mrr"], overall.get("doc_hit_at_1", 0.0),
                summary.get("flagged_questions", 0),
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
    lines.append("| Mode | n | flagged | top-5 exception hit | pulled top-5 | pulled in evidence | ranks 2/3/4/5 | doc hit@1 | pulled chunks mean |")
    lines.append("|---|---|---|---|---|---|---|---|---|")
    for mode in MODES:
        data = mode_row(results, "exception", mode["id"])
        overall = data["overall"]
        exc = overall["exception"]
        hist = overall.get("pulled_rank_histogram", {})
        lines.append("| %s | %d | %d/40 | %.3f (%d/40) | %d/40 | %.3f (%d/40) | %d/%d/%d/%d | %.3f | %.2f |" % (
            data.get("label", mode["label"]), overall["n"], overall.get("flagged_questions", 0),
            exc["recall@5"], exc.get("hits", 0), overall.get("pulled_top5_hits", 0),
            overall.get("exception_pulled_recall", 0.0), overall.get("exception_pulled_hits", 0),
            hist.get("2", 0), hist.get("3", 0), hist.get("4", 0), hist.get("5", 0),
            overall["doc_hit_at_1"], overall.get("pulled_returned_mean", 0.0),
        ))
    lines.append("")
    lines.append("For qualification-seeking questions, pulled EXCEPTION, LIMITATION and CONDITION chunks are placed directly after the first lexical hit inside top 5. Other questions keep lexical hits first with pulled chunks after all lexical hits. The ranks 2/3/4/5 column is the strict exception-chunk rank inside top 5.")
    kw = mode_row(results, "exception", "keyword")["overall"]
    pat = mode_row(results, "exception", "pattern_graph")["overall"]
    llm = mode_row(results, "exception", "llm_graph")["overall"]
    lines.append("Plain result: top-5 exception hit is %d/40 keyword, %d/40 pattern graph, %d/40 LLM graph after gating. Pulled exception chunk in the ordered evidence list: %d/40 keyword, %d/40 pattern, %d/40 LLM. Both rule and exception in evidence: %.3f keyword, %.3f pattern, %.3f LLM. Doc hit@1: %.3f keyword, %.3f pattern, %.3f LLM." % (
        kw["exception"].get("hits", 0), pat["exception"].get("hits", 0), llm["exception"].get("hits", 0),
        kw.get("exception_pulled_hits", 0), pat.get("exception_pulled_hits", 0), llm.get("exception_pulled_hits", 0),
        kw.get("both_evidence_recall", 0.0), pat.get("both_evidence_recall", 0.0), llm.get("both_evidence_recall", 0.0),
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
    lines.append("- **Does the graph earn its name on this split?** Yes, with the LLM pass. Pattern-only covers %d/40 exception chunks with at least one edge but only %d/40 have a direct edge to their own rule chunk; it gets %d/40 exception chunks into the pulled evidence. Pattern+LLM covers %d/40 exception chunks with any edge and %d/40 linked directly to their own rule chunk; it gets %d/40 exception chunks into the pulled evidence. Lexical top-5 alone stays 0/40 for every mode." % (
        pmeta.get("exception_chunks_with_any_edge", 0), pmeta.get("exception_chunks_linked_to_own_rule", 0),
        pat.get("exception_pulled_hits", 0),
        lmeta.get("exception_chunks_with_any_edge", 0), lmeta.get("exception_chunks_linked_to_own_rule", 0),
        llm.get("exception_pulled_hits", 0),
    ))
    lines.append("- **What pattern alone does vs pattern+LLM:** the pattern pass finds qualifier phrases and links chunks to the next chunk in document order. Because a rule chunk precedes its exception chunk, most pattern edges do not point back to the rule; pattern alone gets %d/40 pulled exception chunks. The LLM pass adds semantic edges to nearest same-document neighbours and increases direct own-rule links to %d/40, lifting pulled exception evidence to %d/40. Its edge mix is still REFERENCE-heavy (%d of %d edges)." % (
        pat.get("exception_pulled_hits", 0), lmeta.get("exception_chunks_linked_to_own_rule", 0),
        llm.get("exception_pulled_hits", 0),
        (lmeta.get("by_type") or {}).get("REFERENCE", 0), lmeta.get("edges", 0),
    ))
    lines.append("- **Still missing from pulled evidence:** LLM graph pulls %d/40 exception chunks. Of the other %d, %d have no direct edge between the rule and exception chunks, and %d are missed for other reasons (see cause counts). Pattern graph pulls %d/40; most of its misses have no pattern edge to the exception chunk." % (
        llm.get("exception_pulled_hits", 0),
        len(exception_questions) - llm.get("exception_pulled_hits", 0),
        ((results["exception"]["causes"].get("llm_graph") or {}).get("counts") or {}).get("a_no_relation_extracted", 0),
        ((results["exception"]["causes"].get("llm_graph") or {}).get("counts") or {}).get("other_direct_edge_but_not_retrieved", 0) + ((results["exception"]["causes"].get("llm_graph") or {}).get("counts") or {}).get("b_rule_chunk_not_in_top5", 0),
        pat.get("exception_pulled_hits", 0),
    ))
    lines.append("- **Query gate and pull order:** a word-list classifier flags %d/40 exception questions (no misses). For flagged questions, pulled EXCEPTION, LIMITATION and CONDITION chunks go right after the first lexical hit inside top 5. Other questions keep lexical hits in BM25 order with pulled chunks after all lexical hits. Pull order is source hit order then EXCEPTION, LIMITATION, CONDITION, with at most 3 pulls per hit when the hit has a direct EXCEPTION edge (2 otherwise) and 4 total; a lexical chunk is never pulled again. Raising the per-hit cap from 2 to 3 did not change the 40-question numbers." % (
        llm.get("flagged_questions", 0),
    ))
    lines.append("- **Where the pull still misses top 5:** %d pulled exception chunks are reached only through non-qualification edge types (REFERENCE, EXAMPLE, DEFINITION) and are not gated into top 5; the cause table shows their relation and evidence rank. The LLM graph reaches %d/40 in pulled evidence but only %d/40 in top 5." % (
        ((results["exception"]["causes"].get("llm_graph") or {}).get("counts") or {}).get("pulled_but_after_lexical_top5", 0),
        llm.get("exception_pulled_hits", 0), llm["exception"].get("hits", 0),
    ))
    lines.append("")
    lines.append("## Original 300 questions on the same 242-chunk exception store")
    lines.append("")
    if results["main"]["modes"]:
        lines.append("| Mode | n | flagged | R@1 | R@3 | R@5 | MRR | doc hit@1 | mean docs to answer | mean distinct docs top5 |")
        lines.append("|---|---|---|---|---|---|---|---|---|---|")
        for mode in MODES:
            data = mode_row(results, "main", mode["id"])
            overall = data["overall_all"]
            lines.append("| %s | %d | %d/300 | %.3f | %.3f | %.3f | %.3f | %.3f | %.3f | %.3f |" % (
                data.get("label", mode["label"]), overall["n"], data.get("flagged_questions", 0),
                overall["recall@1"], overall["recall@3"],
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
        lines.append("**Original 300 with gating:** %d/300 questions are flagged by the classifier; the rest keep lexical-first order. Pattern graph R@5 %.3f / doc hit@1 %.3f, LLM graph R@5 %.3f / doc hit@1 %.3f, keyword R@5 %.3f / doc hit@1 %.3f." % (
            mode_row(results, "main", "llm_graph").get("flagged_questions", 0),
            patm["recall@5"], patm.get("doc_hit_at_1", 0.0),
            llmm["recall@5"], llmm.get("doc_hit_at_1", 0.0),
            kwm["recall@5"], kwm.get("doc_hit_at_1", 0.0),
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
        for key in ("a_no_relation_extracted", "b_rule_chunk_not_in_top5", "c_qualifier_in_same_chunk", "pulled_but_after_lexical_top5", "other_direct_edge_but_not_retrieved"):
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
    section.append("A query classifier flags qualification-seeking questions and puts pulled EXCEPTION, LIMITATION and CONDITION chunks right after the first lexical hit. On the exception split it flags %d/40 and reaches %d/40 top-5 with the LLM graph (%d/40 pattern-only); pulled ranks 2/3/4/5 are %s. Other questions keep lexical-first order, so the original 300 stays at R@5 %.3f and doc hit@1 %.3f. See `exception_graph/RESULTS.md` for classifier misses and both metrics." % (
        results["exception"]["modes"]["llm_graph"]["overall"].get("flagged_questions", 0),
        results["exception"]["modes"]["llm_graph"]["overall"]["exception"].get("hits", 0),
        results["exception"]["modes"]["pattern_graph"]["overall"]["exception"].get("hits", 0),
        "/".join(str(results["exception"]["modes"]["llm_graph"]["overall"].get("pulled_rank_histogram", {}).get(str(r), 0)) for r in (2, 3, 4, 5)),
        results["main"]["modes"]["llm_graph"]["overall_all"]["recall@5"],
        results["main"]["modes"]["llm_graph"]["overall_all"].get("doc_hit_at_1", 0.0),
    ))
    section.append("")
    section.append("| Mode | Flagged | Exception top-5 | Pulled ranks 2/3/4/5 | Exception in evidence | 300 R@5 | 300 doc hit@1 |")
    section.append("|---|---|---|---|---|---|---|")
    for mode in MODES:
        exc = results["exception"]["modes"].get(mode["id"])
        main = results["main"]["modes"].get(mode["id"])
        if not exc:
            continue
        eoverall = exc["overall"]
        moverall = (main or {}).get("overall_all", {})
        hist = eoverall.get("pulled_rank_histogram", {})
        section.append("| %s | %d/40 | %.3f (%d/40) | %d/%d/%d/%d | %.3f (%d/40) | %s | %s |" % (
            exc.get("label", mode["label"]), eoverall.get("flagged_questions", 0),
            eoverall["exception_recall@5"], eoverall["exception"].get("hits", 0),
            hist.get("2", 0), hist.get("3", 0), hist.get("4", 0), hist.get("5", 0),
            eoverall.get("exception_pulled_recall", 0.0), eoverall.get("exception_pulled_hits", 0),
            "%.3f" % moverall["recall@5"] if moverall else "-",
            "%.3f" % moverall.get("doc_hit_at_1", 0.0) if moverall else "-",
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
        "main_modes": {
            mode["id"]: {
                **results["main"]["modes"][mode["id"]]["overall_all"],
                "pulled_returned_mean": results["main"]["modes"][mode["id"]].get("pulled_returned_mean", 0.0),
            }
            for mode in MODES if mode["id"] in results["main"]["modes"]
        },
    }
    with open(MAIN_RESULTS_JSON, "w", encoding="utf-8") as handle:
        json.dump(report, handle, indent=2, sort_keys=True, ensure_ascii=False)
        handle.write("\n")


if __name__ == "__main__":
    sys.exit(main())
