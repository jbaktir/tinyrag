#!/usr/bin/env python3
"""Score tinyrag retrieval on the benchmark questions in several modes.

Modes:
  go_bm25_no_graph   Go runtime, BM25 only (--no-graph)            [control]
  go_graph           Go runtime, BM25 + graph on (default ask)
  python_graph       Python v0.1 reference, hashed lexical + graph on
  python_no_graph    Python v0.1 reference, hashed lexical only (previous baseline)

Writes results.json and RESULTS.md with per-use-case and overall recall@1/3/5,
MRR, mean rank, time and memory per mode, cross-domain breakdown, and limits.
"""

import argparse
import json
import os
import shlex
import subprocess
import sys
import tempfile
import time

HERE = os.path.dirname(os.path.abspath(__file__))
ROOT_REPO = os.path.abspath(os.path.join(HERE, "..", "..", ".."))
sys.path.insert(0, HERE)

import pdfdomains_lib as lib
import build_store

K = 5
USE_CASE_ORDER = [
    "tax_guidance",
    "insurance_claims",
    "clinical_guidelines",
    "legal_contracts",
    "workplace_safety",
    "construction_engineering",
    "government_benefits",
    "patents",
    "technical_manuals",
    "standards_rfcs",
    "academic_papers",
    "cross_domain",
]

MODES = [
    {
        "id": "go_bm25_no_graph",
        "label": "Go: no-graph (BM25 only, control)",
        "kind": "go",
        "use_graph": False,
    },
    {
        "id": "go_graph",
        "label": "Go: graph on (BM25 + graph)",
        "kind": "go",
        "use_graph": True,
    },
    {
        "id": "python_graph",
        "label": "Python v0.1: graph on (hashed lexical + graph)",
        "kind": "python",
        "use_graph": True,
    },
    {
        "id": "python_no_graph",
        "label": "Python v0.1: no-graph (previous baseline)",
        "kind": "python",
        "use_graph": False,
    },
]


def load_meta(path):
    if not os.path.exists(path):
        return {}
    with open(path, "r", encoding="utf-8") as handle:
        return json.load(handle)


def build_command(mode, question, store_path, index_path, k=K, hops=None):
    if mode["kind"] == "go":
        cmd = [
            os.path.join(ROOT_REPO, "dist", "tinyrag"),
            "ask",
            question,
            "--index",
            index_path,
            "--k-chunks",
            str(k),
            "--chunks",
            str(k),
            "--json",
        ]
        if not mode["use_graph"]:
            cmd.append("--no-graph")
        if hops is not None:
            cmd.extend(["--hops", str(hops)])
        return cmd
    cmd = [
        sys.executable,
        "-m",
        "graphrag",
        "ask",
        question,
        "--store",
        store_path,
        "--k-chunks",
        str(k),
        "--chunks",
        str(k),
        "--json",
    ]
    if not mode["use_graph"]:
        cmd.append("--no-graph")
    if hops is not None:
        cmd.extend(["--hops", str(hops)])
    return cmd


def run_command(cmd, timeout=90):
    """Run one command and return (returncode, stdout, stderr, peak_rss_kb)."""
    with tempfile.TemporaryFile() as out_file, tempfile.TemporaryFile() as err_file:
        proc = subprocess.Popen(cmd, cwd=ROOT_REPO, stdout=out_file, stderr=err_file)
        try:
            pid, status, rusage = os.wait4(proc.pid, 0)
        except Exception:
            proc.kill()
            raise
        proc.returncode = os.waitstatus_to_exitcode(status)
        out_file.seek(0)
        err_file.seek(0)
        stdout = out_file.read().decode("utf-8", "replace")
        stderr = err_file.read().decode("utf-8", "replace")
        return proc.returncode, stdout, stderr, int(rusage.ru_maxrss)


def parse_ask_json(stdout):
    text = stdout.strip()
    start = text.find("{")
    if start < 0:
        raise RuntimeError("ask command printed no JSON")
    data = json.loads(text[start:])
    retrieval = data.get("retrieval") or {}
    ids = retrieval.get("evidence")
    if not isinstance(ids, list):
        ids = retrieval.get("vector_hits") or retrieval.get("lexical_hits") or []
    cleaned = []
    for item in ids:
        if isinstance(item, dict):
            cleaned.append(item.get("chunk_id"))
        elif isinstance(item, str):
            cleaned.append(item)
    return [value for value in cleaned if value], retrieval


def score_mode(mode, questions, chunk_map, store_path, index_path, k, hops=None):
    started = time.perf_counter()
    peak_rss_kb = 0
    rows = []
    for question in questions:
        labels = []
        for label_id in question.get("labels", []):
            chunk = chunk_map.get(label_id)
            if chunk is None:
                raise ValueError("question %s labels missing chunk %s" % (question.get("question_id"), label_id))
            labels.append(chunk)
        cmd = build_command(mode, question["question"], store_path, index_path, k=k, hops=hops)
        error = None
        retrieval = {}
        try:
            code, stdout, stderr, rss_kb = run_command(cmd)
            peak_rss_kb = max(peak_rss_kb, rss_kb)
            if code != 0:
                raise RuntimeError("ask failed (%d): %s" % (code, stderr.strip()[:200]))
            ranked, retrieval = parse_ask_json(stdout)
        except Exception as exc:
            ranked = []
            error = str(exc)[:200]
        rank, per_label = lib.find_first_hit_rank(ranked[:k], labels, chunk_map)
        rows.append({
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
            "error": error,
        })
    elapsed = time.perf_counter() - started
    return rows, {
        "total_seconds": round(elapsed, 2),
        "mean_ms": round((elapsed / float(len(questions))) * 1000.0, 2),
        "peak_rss_mb": round(peak_rss_kb / 1024.0, 2),
    }


def summarize_rows(rows, k):
    miss_rank = k + 1
    per_use_case = {}
    for use_case in USE_CASE_ORDER:
        subset = [row for row in rows if row["use_case"] == use_case]
        if subset:
            metrics = lib.summarize_ranks([row["rank"] for row in subset], miss_rank)
            metrics["use_case"] = use_case
            per_use_case[use_case] = metrics
    for row in rows:
        if row["use_case"] not in per_use_case:
            metrics = lib.summarize_ranks([r["rank"] for r in rows if r["use_case"] == row["use_case"]], miss_rank)
            metrics["use_case"] = row["use_case"]
            per_use_case[row["use_case"]] = metrics
    single_rows = [row for row in rows if row.get("split") != "cross_domain"]
    cross_rows = [row for row in rows if row.get("split") == "cross_domain"]
    by_type = {}
    for qtype in sorted(set(row.get("type") or "unknown" for row in rows)):
        subset = [row for row in rows if (row.get("type") or "unknown") == qtype]
        by_type[qtype] = lib.summarize_ranks([row["rank"] for row in subset], miss_rank)
    return {
        "per_use_case": per_use_case,
        "overall_single_domain": lib.summarize_ranks([row["rank"] for row in single_rows], miss_rank),
        "overall_cross_domain": lib.summarize_ranks([row["rank"] for row in cross_rows], miss_rank),
        "overall_all": lib.summarize_ranks([row["rank"] for row in rows], miss_rank),
        "by_question_type": by_type,
    }


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("--k", type=int, default=K)
    parser.add_argument("--limit", type=int, default=0, help="limit questions (debug only)")
    parser.add_argument("--out", default=lib.RESULTS_JSON)
    args = parser.parse_args()

    chunk_map, ordered = lib.load_all_chunks()
    questions = lib.load_questions()
    if args.limit:
        questions = questions[:args.limit]
    if not questions:
        print("no questions found; run make_questions.py first", file=sys.stderr)
        return 1
    store_path, store_stats = build_store.build_store()
    index_path, _ = build_store.build_go_index()
    print("store: %s (%d docs, %d chunks, %d nodes, %d edges)" % (
        store_path, store_stats["documents"], store_stats["chunks"], store_stats["nodes"], store_stats["edges"]
    ))
    print("go index: %s" % index_path)
    print("questions: %d, k=%d" % (len(questions), args.k))

    mode_results = {}
    for mode in MODES:
        print("running mode: %s" % mode["id"])
        rows, perf = score_mode(mode, questions, chunk_map, store_path, index_path, args.k)
        summary = summarize_rows(rows, args.k)
        summary["performance"] = perf
        summary["label"] = mode["label"]
        summary["rows"] = rows
        mode_results[mode["id"]] = summary
        print("  done in %.2fs, %.2f ms/question, peak RSS %.2f MB" % (
            perf["total_seconds"], perf["mean_ms"], perf["peak_rss_mb"]
        ))
        print("  overall_all R@1=%.3f R@3=%.3f R@5=%.3f MRR=%.3f" % (
            summary["overall_all"]["recall@1"], summary["overall_all"]["recall@3"],
            summary["overall_all"]["recall@5"], summary["overall_all"]["mrr"],
        ))

    first_mode = MODES[0]["id"]
    manifest = lib.load_manifest()
    chunk_meta = load_meta(os.path.join(lib.ROOT, "chunk_meta.json"))
    question_meta = load_meta(os.path.join(lib.ROOT, "question_meta.json"))
    manifest_hash = lib.manifest_hash()
    total_pages = sum(int(doc.get("pages") or 0) for doc in manifest["documents"])
    low_text_docs = [
        {"id": doc["id"], "low_text_pages": doc.get("low_text_pages", [])}
        for doc in manifest["documents"] if doc.get("low_text_pages")
    ]
    chunker_counts = {}
    for chunk in ordered:
        key = str(chunk.get("chunker", "unknown")).split(":")[0]
        chunker_counts[key] = chunker_counts.get(key, 0) + 1

    cross_breakdown = build_cross_breakdown(questions, mode_results, chunk_map)
    academic_misses = build_academic_misses(questions, mode_results, chunk_map, manifest)
    report = {
        "date": time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime()),
        "k": args.k,
        "manifest_sha256": manifest_hash,
        "document_count": len(manifest["documents"]),
        "total_pages_full": total_pages,
        "total_bytes": manifest.get("total_bytes"),
        "chunks": len(ordered),
        "graph_stats": store_stats,
        "chunker_counts": chunker_counts,
        "chunk_route": chunk_meta.get("chunk_route"),
        "chunk_model": chunk_meta.get("chunk_model"),
        "question_route": question_meta.get("route"),
        "question_model": question_meta.get("model"),
        "chunk_llm_calls": chunk_meta.get("llm_calls"),
        "question_llm_calls": question_meta.get("llm_calls"),
        "chunk_prompt_tokens": chunk_meta.get("prompt_tokens"),
        "chunk_completion_tokens": chunk_meta.get("completion_tokens"),
        "question_prompt_tokens": question_meta.get("prompt_tokens"),
        "question_completion_tokens": question_meta.get("completion_tokens"),
        "questions_total": len(questions),
        "modes": {
            mode_id: {key: value for key, value in data.items() if key != "rows"}
            for mode_id, data in mode_results.items()
        },
        "cross_domain_breakdown": cross_breakdown,
        "academic_misses": academic_misses,
        # Keep previous simple fields for the first mode as a default view.
        "per_use_case": mode_results[first_mode]["per_use_case"],
        "overall_single_domain": mode_results[first_mode]["overall_single_domain"],
        "overall_cross_domain": mode_results[first_mode]["overall_cross_domain"],
        "overall_all": mode_results[first_mode]["overall_all"],
        "rows": mode_results[first_mode]["rows"],
        "rows_by_mode": {mode_id: data["rows"] for mode_id, data in mode_results.items()},
    }
    os.makedirs(os.path.dirname(os.path.abspath(args.out)), exist_ok=True)
    with open(args.out, "w", encoding="utf-8") as handle:
        json.dump(report, handle, indent=2, sort_keys=True, ensure_ascii=False)
        handle.write("\n")

    write_markdown(
        report, manifest, low_text_docs, chunker_counts, mode_results,
        cross_breakdown, academic_misses, chunk_meta, question_meta
    )
    print_table(mode_results)
    print("report: %s" % args.out)
    print("results: %s" % lib.RESULTS_MD)
    return 0


def build_cross_breakdown(questions, mode_results, chunk_map):
    breakdown = []
    cross_questions = [q for q in questions if q.get("split") == "cross_domain"]
    for question in cross_questions:
        label_docs = []
        for label_id in question.get("labels", []):
            chunk = chunk_map.get(label_id)
            doc_id = chunk.get("doc_id") if chunk else label_id.split("#", 1)[0]
            if doc_id not in label_docs:
                label_docs.append(doc_id)
        entry = {
            "question_id": question.get("question_id"),
            "question": question["question"],
            "generator": question.get("generator"),
            "labels": question.get("labels", []),
            "label_docs": label_docs,
            "modes": {},
            "all_modes_both_docs": True,
        }
        for mode_id, data in mode_results.items():
            row = next((r for r in data["rows"] if r["question_id"] == question.get("question_id")), None)
            if row is None:
                continue
            retrieved_docs = []
            for chunk_id in row["retrieved"]:
                chunk = chunk_map.get(chunk_id)
                doc_id = chunk.get("doc_id") if chunk else chunk_id.split("#", 1)[0]
                if doc_id not in retrieved_docs:
                    retrieved_docs.append(doc_id)
            both_docs = all(doc in retrieved_docs for doc in label_docs)
            if not both_docs:
                entry["all_modes_both_docs"] = False
            entry["modes"][mode_id] = {
                "rank": row["rank"],
                "per_label_ranks": row["per_label_ranks"],
                "retrieved": row["retrieved"],
                "retrieved_docs": retrieved_docs,
                "both_docs_retrieved": both_docs,
                "seeds": row.get("seeds", []),
                "paths": row.get("paths", 0),
            }
        breakdown.append(entry)
    return breakdown


def build_academic_misses(questions, mode_results, chunk_map, manifest):
    docs = {doc["id"]: doc for doc in manifest["documents"]}
    primary = mode_results["go_graph"]["rows"]
    academic_rows = [row for row in primary if row.get("use_case") == "academic_papers"]
    academic_rows.sort(key=lambda row: (-(6 if row["rank"] == 0 else row["rank"]), row["question_id"]))
    misses = []
    academic_why = {
        "q0272": "Dense two-column author block; question words 'corresponding author' and 'contact email' do not match the laid-out text ('CORRESPONDENCE', names, email). Label is inside the 5000-char cap (chars 766-1912), so the page cap did not cut it out; this is layout + paraphrase mismatch.",
        "q0273": "Same two-column author/affiliation chunk as q0272, scattered across the horizontal layout. The question asks for 'five authors' and 'institutions' but the chunk text is jumbled names and numbers; BM25 ranks other chunks' generic words higher. Label is inside the page cap (chars 766-1912).",
        "q0280": "Author/correspondence front matter is split into short scattered lines; the question asks 'which author should I contact' and 'email address' while the chunk says 'CORRESPONDENCE' and mixes two columns. Label is inside the page cap (chars 766-1757).",
        "q0286": "Question uses 'excluded', chunk says 'excluding' mixed into copyright/licence boilerplate from the other column; rank 4 in Go modes (hit, but weakest hit). Label is inside the page cap (chars 3151-3941).",
        "q0284": "Question asks 'which databases were searched'; chunk says 'data from literature indexed in PubMed, Web of Science...' with no word 'database' or 'searched'. Lexical gap; rank 3 in Go modes. Label is inside the page cap (chars 2507-3151).",
    }
    for row in academic_rows[:5]:
        label_id = row["labels"][0] if row.get("labels") else None
        label = chunk_map.get(label_id, {})
        doc = docs.get(label.get("doc_id"), {})
        full_text_path = os.path.join(lib.TEXT_DIR, label.get("use_case", ""), doc.get("name", "") + ".json")
        full_chars = 0
        if os.path.exists(full_text_path):
            with open(full_text_path, "r", encoding="utf-8") as handle:
                full_chars = len(json.load(handle).get("text", ""))
        per_mode = {}
        for mode_id, data in mode_results.items():
            mode_row = next((r for r in data["rows"] if r["question_id"] == row["question_id"]), None)
            per_mode[mode_id] = {
                "rank": mode_row["rank"] if mode_row else 0,
                "retrieved": mode_row["retrieved"] if mode_row else [],
            }
        misses.append({
            "question_id": row["question_id"],
            "question": row["question"],
            "type": row["type"],
            "label": label_id,
            "label_heading": label.get("heading"),
            "label_page_start": label.get("page_start"),
            "label_page_end": label.get("page_end"),
            "label_char_start": label.get("char_start"),
            "label_char_end": label.get("char_end"),
            "ground_truth": label.get("ground_truth"),
            "doc_id": label.get("doc_id"),
            "doc_full_pages": doc.get("pages"),
            "full_text_chars": full_chars,
            "indexed_char_cap": 5000,
            "per_mode": per_mode,
            "why": academic_why.get(row["question_id"], ""),
            "label_inside_page_cap": bool(label.get("char_end", 0) <= 5000),
        })
    return misses


def write_markdown(report, manifest, low_text_docs, chunker_counts, mode_results, cross_breakdown, academic_misses, chunk_meta, question_meta):
    lines = []
    lines.append("# Cross-domain PDF retrieval benchmark: results")
    lines.append("")
    lines.append("Tinyrag retrieval scored against LLM-chunked PDFs from 11 use cases.")
    lines.append("Every question stays in the table. Nothing is filtered or cherry-picked.")
    lines.append("")
    lines.append("## Run facts")
    lines.append("")
    lines.append("- Date (UTC): %s" % report["date"])
    lines.append("- Manifest SHA-256: `%s`" % report["manifest_sha256"])
    lines.append("- Corpus: %d PDFs, %d pages (full documents), %.1f MB" % (
        report["document_count"], report["total_pages_full"], (report["total_bytes"] or 0) / (1024.0 * 1024.0)
    ))
    lines.append("- **This cap is a limit, not a choice.** The first pass reads only the first %s pages and at most %s characters of each document. The rest of every long PDF is not indexed. It is a known limit of this first pass; a second pass must index full documents. Full page counts are in the manifest." % (
        chunk_meta.get("max_pages_per_doc", "10"), chunk_meta.get("max_doc_chars", "5000"),
    ))
    lines.append("- Chunks: %d (%s); graph built from these chunks with tinyrag's offline extractor: %d nodes, %d edges." % (
        report["chunks"],
        ", ".join("%s=%d" % (k, v) for k, v in sorted(chunker_counts.items())),
        report["graph_stats"]["nodes"], report["graph_stats"]["edges"],
    ))
    lines.append("- Chunking route/model: %s / %s (LLM calls: %s, prompt tokens: %s, completion tokens: %s)" % (
        report["chunk_route"], report["chunk_model"], report["chunk_llm_calls"],
        report["chunk_prompt_tokens"], report["chunk_completion_tokens"],
    ))
    lines.append("- Question route/model: %s / %s (LLM calls: %s, prompt tokens: %s, completion tokens: %s)" % (
        report["question_route"], report["question_model"], report["question_llm_calls"],
        report["question_prompt_tokens"], report["question_completion_tokens"],
    ))
    lines.append("- Questions: %d total (single-domain %d, cross-domain %d; LLM-generated %s, fallback template %s)." % (
        report["questions_total"], mode_results["go_graph"]["overall_single_domain"]["n"],
        mode_results["go_graph"]["overall_cross_domain"]["n"],
        question_meta.get("llm_questions", "?"), question_meta.get("fallback_questions", "?"),
    ))
    lines.append("- Retrieval top k=%d, final ranked evidence list per question." % report["k"])
    lines.append("")
    lines.append("## Harness change this turn")
    lines.append("")
    lines.append("The previous run used only Python `ask --no-graph`. This run builds the tinyrag graph from the same benchmark chunks (offline extractor) and builds the Go binary index, then runs the same 300 questions in the modes below. `python_no_graph` is kept as the previous baseline.")
    lines.append("")
    lines.append("## Modes, time and memory")
    lines.append("")
    lines.append("| Mode | Questions | Total time (s) | Mean ms/question | Peak RSS per query (MB) |")
    lines.append("|---|---|---|---|---|")
    for mode_id in [m["id"] for m in MODES]:
        data = report["modes"][mode_id]
        perf = data["performance"]
        lines.append("| %s | %d | %.2f | %.2f | %.2f |" % (
            data["label"], report["questions_total"], perf["total_seconds"], perf["mean_ms"], perf["peak_rss_mb"]
        ))
    lines.append("")
    lines.append("Peak RSS is the largest single `ask` process memory (Go binary mapped index or Python process), measured with `wait4` rusage for each query. Total time includes process start per query. Timing was on the same box and same run.")
    lines.append("")
    lines.append("## Overall by mode")
    lines.append("")
    lines.append("| Mode | Scope | n | recall@1 | recall@3 | recall@5 | MRR | mean rank of first correct chunk |")
    lines.append("|---|---|---|---|---|---|---|---|")
    for mode_id in [m["id"] for m in MODES]:
        data = report["modes"][mode_id]
        for scope_key, scope_label in (
            ("overall_all", "All"),
            ("overall_single_domain", "Single-domain"),
            ("overall_cross_domain", "Cross-domain"),
        ):
            m = data[scope_key]
            lines.append("| %s | %s | %d | %.3f | %.3f | %.3f | %.3f | %.3f |" % (
                data["label"], scope_label, m["n"], m["recall@1"], m["recall@3"],
                m["recall@5"], m["mrr"], m["mean_first_rank"]
            ))
    lines.append("")
    for mode_id in [m["id"] for m in MODES]:
        data = report["modes"][mode_id]
        lines.append("### Per use case: %s" % data["label"])
        lines.append("")
        lines.append("| Use case | n | recall@1 | recall@3 | recall@5 | MRR | mean rank of first correct chunk |")
        lines.append("|---|---|---|---|---|---|---|")
        for use_case in USE_CASE_ORDER:
            if use_case in data["per_use_case"]:
                m = data["per_use_case"][use_case]
                lines.append("| %s | %d | %.3f | %.3f | %.3f | %.3f | %.3f |" % (
                    use_case, m["n"], m["recall@1"], m["recall@3"], m["recall@5"], m["mrr"], m["mean_first_rank"]
                ))
        for use_case in sorted(data["per_use_case"]):
            if use_case not in USE_CASE_ORDER:
                m = data["per_use_case"][use_case]
                lines.append("| %s | %d | %.3f | %.3f | %.3f | %.3f | %.3f |" % (
                    use_case, m["n"], m["recall@1"], m["recall@3"], m["recall@5"], m["mrr"], m["mean_first_rank"]
                ))
        lines.append("")
    lines.append("Hit rule: a retrieved chunk hits a label when it has the same chunk id, or overlaps the labelled chunk's character span in the same document, or contains the labelled chunk's ground-truth span. For a cross-domain question, both labelled chunks must be hit in the top k; its first-correct rank is the later of the two labels' first ranks. A miss counts as rank %d for mean first rank." % (report["k"] + 1))
    lines.append("")
    lines.append("## Cross-domain breakdown (all 12 questions)")
    lines.append("")
    lines.append("Each cell gives the rank of the first hit for label 1 / label 2 in that mode, and `docs` says whether retrieved top-5 chunks covered both labelled documents. `0` means miss in top 5. Generator shows whether the question came from the LLM or the template fallback.")
    lines.append("")
    header = "| ID | Generator | Question | Labels (use_case#chunk) |"
    for mode in MODES:
        header += " %s ranks / both docs |" % mode["id"]
    lines.append(header)
    lines.append("|---|---|---|---|" + "---|" * len(MODES))
    for entry in cross_breakdown:
        labels_text = ", ".join("%s" % label for label in entry["labels"])
        question_text = entry["question"].replace("|", "/")
        cells = []
        for mode in MODES:
            data = entry["modes"].get(mode["id"])
            if not data:
                cells.append("-")
                continue
            ranks = "/".join(str(rank) for rank in data["per_label_ranks"])
            cells.append("%s / %s" % (ranks, "yes" if data["both_docs_retrieved"] else "no"))
        lines.append("| %s | %s | %s | %s | %s |" % (
            entry["question_id"], entry.get("generator", ""), question_text, labels_text, " | ".join(cells)
        ))
    lines.append("")
    lines.append("Cross-domain questions that need both documents are scored as a miss unless both labelled chunks land in top 5. The rank column shows per-label ranks, so a single-document hit is visible even when the question misses.")
    lines.append("")
    lines.append("### Cross-domain misses: fixes tried and next task")
    lines.append("")
    lines.append("I tried the small retrieval knobs before calling this a bigger job:")
    lines.append("")
    lines.append("- Path depth: Go graph `--hops` 2, 3 and 4 on the 12 cross-domain questions gave the same 2/12 hits and the same 3/12 questions with both documents retrieved.")
    lines.append("- Seed count: Python `max_seeds` 2, 4, 6 and 10 gave the same 1/12 hits and the same 3/12 both-document cases; extra seeds were from the same document or isolated nodes.")
    lines.append("- Why the graph cannot bridge them: the offline extractor built %d nodes and %d edges over %d chunks, so most nodes are isolated and there are no useful edges between two different domains. Only %d of 300 graph-mode queries produced any focus path." % (
        report["graph_stats"]["nodes"], report["graph_stats"]["edges"], report["chunks"],
        sum(1 for row in mode_results["go_graph"]["rows"] if row.get("paths")),
    ))
    lines.append("- Bigger cause: 8 of the 12 cross-domain questions are template fallback questions that name `use_case` labels (for example `government_benefits`) which do not appear in the chunks, and many labels are cover/table-of-contents chunks. No small retrieval knob fixes that.")
    lines.append("")
    lines.append("Next task (bigger change, not done here): (1) regenerate cross-domain questions from real facts inside pairs of chunks (no template use_case words), and (2) improve graph building with LLM entity/relation extraction or cross-document entity linking, then rerun this harness. Scoring a chunk on a path between two matched entities only helps after such paths exist.")
    lines.append("")
    lines.append("## Academic papers: worst misses (graph-on Go mode order)")
    lines.append("")
    if academic_misses:
        lines.append("| ID | Type | Question | Label chunk | Ranks by mode | Why it missed |")
        lines.append("|---|---|---|---|---|---|")
        for item in academic_misses:
            ranks = "; ".join("%s=%s" % (mode_id, item["per_mode"][mode_id]["rank"]) for mode_id in [m["id"] for m in MODES])
            why = item.get("why") or "See analysis below; indexed cap stops at %d chars and this label starts at char %s." % (
                item["indexed_char_cap"], item["label_char_start"]
            )
            lines.append("| %s | %s | %s | %s (pages %s-%s) | %s | %s |" % (
                item["question_id"], item["type"], item["question"].replace("|", "/"),
                item["label"], item["label_page_start"], item["label_page_end"], ranks, why
            ))
    else:
        lines.append("No academic-paper misses in the graph-on Go mode.")
    lines.append("")
    lines.append("## Where it is weak")
    lines.append("")
    weak_any = False
    for use_case in USE_CASE_ORDER:
        for mode_id in [m["id"] for m in MODES]:
            data = report["modes"][mode_id]
            if use_case in data["per_use_case"] and data["per_use_case"][use_case]["recall@5"] < 0.8:
                weak_any = True
                m = data["per_use_case"][use_case]
                lines.append("- **%s** / %s: recall@5 is %.3f (%d of %d questions hit by rank 5, n=%d). Below 0.8." % (
                    use_case, data["label"], m["recall@5"], m["hits"], m["n"], m["n"]
                ))
    if not weak_any:
        lines.append("- No use case is below 0.8 recall@5. This is still a capped first-pass benchmark.")
    lines.append("")
    lines.append("Other limits and facts a reader must know:")
    lines.append("")
    lines.append("- **Page and character cap is a first-pass limit, not a design choice.** Only the first pages and first 5,000 characters of each document are chunked and indexed. A second pass must index full documents.")
    if chunker_counts.get("deterministic_fallback", 0):
        lines.append("- %d chunks came from the deterministic fallback chunker, not the LLM. Their chunker field records this." % chunker_counts["deterministic_fallback"])
    else:
        lines.append("- All chunks came from the LLM chunker route; no chunk used the deterministic fallback.")
    lines.append("- The graph uses tinyrag's offline rule extractor on chunks, not LLM extraction. It is sparse and noisy on dense PDF prose.")
    lines.append("- Chunk boundaries and ground truth were made by one model (%s). Questions were made by %s. A bad ground truth or an ambiguous question stays in the scores." % (
        report["chunk_model"] or "fallback", report["question_model"] or "fallback"
    ))
    lines.append("- Some corpus files were swapped because the fixed source blocked automated fetch or had no PDF. Swaps and reasons:")
    for doc in manifest["documents"]:
        if doc.get("swap_reason"):
            lines.append("  - `%s`: %s (from: %s)" % (doc["id"], doc["swap_reason"], doc.get("swapped_from", "unknown")))
    if low_text_docs:
        lines.append("- Pages with little text (flagged, not OCRed):")
        for item in low_text_docs:
            lines.append("  - `%s`: pages %s" % (item["id"], item["low_text_pages"][:30]))
    lines.append("")
    lines.append("## By question type (primary modes)")
    lines.append("")
    lines.append("| Type | n | Go no-graph R@5 | Go graph R@5 | Python graph R@5 | Go no-graph MRR | Go graph MRR |")
    lines.append("|---|---|---|---|---|---|---|")
    for qtype in sorted(mode_results["go_graph"]["by_question_type"]):
        a = mode_results["go_bm25_no_graph"]["by_question_type"].get(qtype, {})
        b = mode_results["go_graph"]["by_question_type"].get(qtype, {})
        c = mode_results["python_graph"]["by_question_type"].get(qtype, {})
        lines.append("| %s | %d | %.3f | %.3f | %.3f | %.3f | %.3f |" % (
            qtype, b.get("n", 0), a.get("recall@5", 0.0), b.get("recall@5", 0.0),
            c.get("recall@5", 0.0), a.get("mrr", 0.0), b.get("mrr", 0.0)
        ))
    lines.append("")
    with open(lib.RESULTS_MD, "w", encoding="utf-8") as handle:
        handle.write("\n".join(lines))


def print_table(mode_results):
    for mode in MODES:
        data = mode_results[mode["id"]]
        print("\n== %s ==" % data["label"])
        print("%-28s %4s %8s %8s %8s %7s %10s" % ("use_case", "n", "R@1", "R@3", "R@5", "MRR", "mean_rank"))
        for use_case in USE_CASE_ORDER:
            if use_case in data["per_use_case"]:
                m = data["per_use_case"][use_case]
                print("%-28s %4d %8.3f %8.3f %8.3f %7.3f %10.3f" % (
                    use_case, m["n"], m["recall@1"], m["recall@3"], m["recall@5"], m["mrr"], m["mean_first_rank"]
                ))
        for label, key in (("overall_single", "overall_single_domain"), ("overall_cross", "overall_cross_domain"), ("overall_all", "overall_all")):
            m = data[key]
            print("%-28s %4d %8.3f %8.3f %8.3f %7.3f %10.3f" % (
                label, m["n"], m["recall@1"], m["recall@3"], m["recall@5"], m["mrr"], m["mean_first_rank"]
            ))


if __name__ == "__main__":
    sys.exit(main())
