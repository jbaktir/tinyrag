"""Evaluation harness: gold QA set, exact-evidence scoring, graph vs no-graph."""

import json

from graphrag.answer import answer_question
from graphrag.graph import GraphStore


def load_gold(path):
    items = []
    with open(path, "r", encoding="utf-8") as handle:
        for line_no, line in enumerate(handle, 1):
            line = line.strip()
            if not line or line.startswith("#"):
                continue
            try:
                item = json.loads(line)
            except Exception as error:
                raise ValueError("gold line %d is not valid JSON: %s" % (line_no, error))
            for key in ("id", "question", "answer_contains", "gold_chunks"):
                if key not in item:
                    raise ValueError("gold line %d is missing '%s'" % (line_no, key))
            if not isinstance(item["answer_contains"], list) or not item["answer_contains"]:
                raise ValueError("gold line %d needs a non-empty answer_contains list" % line_no)
            if not isinstance(item["gold_chunks"], list) or not item["gold_chunks"]:
                raise ValueError("gold line %d needs a non-empty gold_chunks list" % line_no)
            items.append(item)
    if not items:
        raise ValueError("gold file has no questions: %s" % path)
    return items


def score_answer(item, result):
    """Exact-evidence scoring.

    correct = the system did not abstain, the answer text contains every
    string in answer_contains, and the citations cover every gold chunk.
    """
    citations = list(result.get("citations", []))
    answer = result.get("answer") or ""
    answered = not result.get("abstained", False)
    gold = list(item["gold_chunks"])
    cited_gold = [chunk_id for chunk_id in gold if chunk_id in citations]
    evidence_complete = len(cited_gold) == len(gold)
    evidence_recall = round(len(set(cited_gold)) / len(gold), 4) if gold else 0.0
    contains_all = all(str(text).lower() in answer.lower() for text in item["answer_contains"])
    correct = bool(answered and contains_all and evidence_complete)
    return {
        "id": item.get("id"),
        "type": item.get("type", "untyped"),
        "question": item["question"],
        "answer": answer,
        "gold_chunks": gold,
        "citations": citations,
        "gold_answer_contains": item["answer_contains"],
        "answered": answered,
        "contains_answer": contains_all,
        "evidence_complete": evidence_complete,
        "evidence_recall": evidence_recall,
        "correct": correct,
        "paths": result.get("paths", []),
        "mode": result.get("mode"),
        "tokens": result.get("tokens", {}),
        "latency_ms": result.get("latency_ms", 0.0),
    }


def summarize_scores(rows):
    n = len(rows)
    if n == 0:
        return {
            "n": 0,
            "accuracy": 0.0,
            "exact_evidence_rate": 0.0,
            "contains_answer_rate": 0.0,
            "abstain_rate": 0.0,
            "mean_evidence_recall": 0.0,
            "by_type": {},
            "mean_latency_ms": 0.0,
            "tokens": {"prompt": 0, "completion": 0},
        }
    by_type = {}
    for row in rows:
        bucket = by_type.setdefault(row["type"], {"n": 0, "correct": 0})
        bucket["n"] += 1
        if row["correct"]:
            bucket["correct"] += 1
    for bucket in by_type.values():
        bucket["accuracy"] = round(bucket["correct"] / bucket["n"], 4)
    return {
        "n": n,
        "accuracy": round(sum(1 for row in rows if row["correct"]) / n, 4),
        "exact_evidence_rate": round(sum(1 for row in rows if row["evidence_complete"]) / n, 4),
        "contains_answer_rate": round(sum(1 for row in rows if row["contains_answer"]) / n, 4),
        "abstain_rate": round(sum(1 for row in rows if not row["answered"]) / n, 4),
        "mean_evidence_recall": round(sum(row["evidence_recall"] for row in rows) / n, 4),
        "by_type": by_type,
        "mean_latency_ms": round(sum(row["latency_ms"] for row in rows) / n, 1),
        "tokens": {
            "prompt": sum(row["tokens"].get("prompt", 0) for row in rows),
            "completion": sum(row["tokens"].get("completion", 0) for row in rows),
        },
    }


def run_eval(store_path, gold_path, mode="offline", client=None, use_graph=True, k_chunks=4, hops=2, max_chunks=4, max_tokens=120):
    store = GraphStore.load(store_path)
    items = load_gold(gold_path)
    rows = []
    for item in items:
        result = answer_question(
            store,
            item["question"],
            mode=mode,
            client=client,
            k_chunks=k_chunks,
            hops=hops,
            max_chunks=max_chunks,
            use_graph=use_graph,
            max_tokens=max_tokens,
        )
        rows.append(score_answer(item, result))
    return {
        "label": "graph+vector" if use_graph else "no-graph (vector only)",
        "use_graph": bool(use_graph),
        "mode": mode,
        "config": {"k_chunks": k_chunks, "hops": hops, "max_chunks": max_chunks},
        "aggregate": summarize_scores(rows),
        "rows": rows,
    }


def run_comparison(store_path, gold_path, mode="offline", client=None, k_chunks=4, hops=2, max_chunks=4, max_tokens=120):
    graph = run_eval(
        store_path,
        gold_path,
        mode=mode,
        client=client,
        use_graph=True,
        k_chunks=k_chunks,
        hops=hops,
        max_chunks=max_chunks,
        max_tokens=max_tokens,
    )
    no_graph = run_eval(
        store_path,
        gold_path,
        mode=mode,
        client=client,
        use_graph=False,
        k_chunks=k_chunks,
        hops=hops,
        max_chunks=max_chunks,
        max_tokens=max_tokens,
    )
    return {
        "config": {"k_chunks": k_chunks, "hops": hops, "max_chunks": max_chunks},
        "mode": mode,
        "graph": graph,
        "no_graph": no_graph,
    }
