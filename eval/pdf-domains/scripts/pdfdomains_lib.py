"""Shared helpers for the cross-domain PDF benchmark.

Pure functions, standard library only, absolute imports, no type hints.
"""

import hashlib
import json
import os
import re

HERE = os.path.dirname(os.path.abspath(__file__))
ROOT = os.path.abspath(os.path.join(HERE, ".."))
MANIFEST_PATH = os.path.join(ROOT, "manifest.json")
TEXT_DIR = os.path.join(ROOT, "text")
CHUNKS_DIR = os.path.join(ROOT, "chunks")
QUESTIONS_PATH = os.path.join(ROOT, "questions.jsonl")
EXCEPTION_CHUNKS_PATH = os.path.join(ROOT, "exception_chunks.jsonl")
EXCEPTION_QUESTIONS_PATH = os.path.join(ROOT, "exception_questions.jsonl")
EXCEPTION_META_PATH = os.path.join(ROOT, "exception_meta.json")
RESULTS_JSON = os.path.join(ROOT, "results.json")
RESULTS_MD = os.path.join(ROOT, "RESULTS.md")


def sha256_bytes(data):
    return hashlib.sha256(data).hexdigest()


def sha256_file(path):
    digest = hashlib.sha256()
    with open(path, "rb") as handle:
        while True:
            block = handle.read(1024 * 1024)
            if not block:
                break
            digest.update(block)
    return digest.hexdigest()


def manifest_hash(path=None):
    target = path or MANIFEST_PATH
    if not os.path.exists(target):
        return ""
    return sha256_file(target)


def load_manifest(path=None):
    target = path or MANIFEST_PATH
    with open(target, "r", encoding="utf-8") as handle:
        return json.load(handle)


def save_manifest(manifest, path=None):
    target = path or MANIFEST_PATH
    tmp = target + ".tmp"
    with open(tmp, "w", encoding="utf-8") as handle:
        json.dump(manifest, handle, indent=2, sort_keys=True, ensure_ascii=False)
        handle.write("\n")
    os.replace(tmp, target)


def manifest_round_trip(manifest, path):
    """Write a manifest to path and read it back. Used by tests and scripts."""
    with open(path, "w", encoding="utf-8") as handle:
        json.dump(manifest, handle, indent=2, sort_keys=True, ensure_ascii=False)
        handle.write("\n")
    with open(path, "r", encoding="utf-8") as handle:
        return json.load(handle)


def normalize_ws(text):
    return re.sub(r"\s+", " ", text or "").strip().lower()


def chunk_id(doc_id, index):
    return "%s#%04d" % (doc_id, index)


def split_chunk_id(value):
    doc_id, index = value.rsplit("#", 1)
    return doc_id, int(index)


def load_documents():
    with open(MANIFEST_PATH, "r", encoding="utf-8") as handle:
        manifest = json.load(handle)
    return manifest["documents"]


def load_text(doc):
    path = os.path.join(TEXT_DIR, doc["use_case"], doc["name"] + ".json")
    with open(path, "r", encoding="utf-8") as handle:
        return json.load(handle)


def chunks_path(doc):
    return os.path.join(CHUNKS_DIR, doc["use_case"], doc["name"] + ".jsonl")


def write_jsonl(path, rows):
    os.makedirs(os.path.dirname(path), exist_ok=True)
    tmp = path + ".tmp"
    with open(tmp, "w", encoding="utf-8") as handle:
        for row in rows:
            handle.write(json.dumps(row, sort_keys=True, ensure_ascii=False) + "\n")
    os.replace(tmp, path)


def read_jsonl(path):
    rows = []
    if not os.path.exists(path):
        return rows
    with open(path, "r", encoding="utf-8") as handle:
        for line in handle:
            line = line.strip()
            if line:
                rows.append(json.loads(line))
    return rows


def load_all_chunks():
    """Return {chunk_id: chunk} for all chunk files, plus list in stable order."""
    mapping = {}
    ordered = []
    for doc in load_documents():
        path = chunks_path(doc)
        for row in read_jsonl(path):
            row.setdefault("doc_id", doc["id"])
            row.setdefault("use_case", doc["use_case"])
            row["chunk_id"] = row.get("chunk_id") or row.get("id")
            if row["chunk_id"] in mapping:
                raise ValueError("duplicate chunk id: %s" % row["chunk_id"])
            mapping[row["chunk_id"]] = row
            ordered.append(row)
    return mapping, ordered


def load_exception_chunks():
    """Return {chunk_id: chunk} for extra exception/rule chunks, in file order."""
    mapping = {}
    ordered = []
    for row in read_jsonl(EXCEPTION_CHUNKS_PATH):
        row["chunk_id"] = row.get("chunk_id") or row.get("id")
        if row["chunk_id"] in mapping:
            raise ValueError("duplicate exception chunk id: %s" % row["chunk_id"])
        mapping[row["chunk_id"]] = row
        ordered.append(row)
    return mapping, ordered


def load_exception_questions():
    return read_jsonl(EXCEPTION_QUESTIONS_PATH)


def text_overlap(a_start, a_end, b_start, b_end):
    return max(0, min(a_end, b_end) - max(a_start, b_start))


def retrieved_hits_label(retrieved, label):
    """Hit rule for one labelled chunk.

    A retrieved chunk hits when:
      - it has the same chunk id as the label, OR
      - it is from the same document and char spans overlap, OR
      - its text contains the labelled chunk's ground_truth span (normalised).
    """
    label_id = label.get("chunk_id") or label.get("id")
    if retrieved.get("chunk_id") == label_id:
        return True
    if retrieved.get("doc_id") and label.get("doc_id") and retrieved.get("doc_id") != label.get("doc_id"):
        return False
    label_text_norm = normalize_ws(label.get("text", ""))
    retrieved_text_norm = normalize_ws(retrieved.get("text", ""))
    ground_truth = normalize_ws(label.get("ground_truth", ""))
    if ground_truth and len(ground_truth) >= 20:
        if ground_truth in retrieved_text_norm or ground_truth in label_text_norm:
            return True
    if retrieved.get("doc_id") == label.get("doc_id"):
        overlap = text_overlap(
            int(retrieved.get("char_start", 0)),
            int(retrieved.get("char_end", 0)),
            int(label.get("char_start", 0)),
            int(label.get("char_end", 0)),
        )
        if overlap > 0:
            return True
    return False


def find_first_hit_rank(ranked_ids, labels, chunk_map):
    """Return (first_hit_rank_for_all_labels, per_label_ranks).

    For each label, find the 1-based rank of the first retrieved chunk that hits it.
    The question's rank is the maximum of the per-label ranks for single labels,
    and for multi-label questions (cross-domain) the first rank where every label
    has been hit (0 if missing from ranking).
    """
    per_label = []
    for label in labels:
        rank = 0
        for position, chunk_id in enumerate(ranked_ids, start=1):
            retrieved = chunk_map.get(chunk_id)
            if retrieved is None:
                continue
            if retrieved_hits_label(retrieved, label):
                rank = position
                break
        per_label.append(rank)
    if not per_label:
        return 0, []
    if any(rank == 0 for rank in per_label):
        return 0, per_label
    return max(per_label), per_label


def recall_at(ranks, k):
    if not ranks:
        return 0.0
    hits = 0
    for rank in ranks:
        if rank and rank <= k:
            hits += 1
    return hits / float(len(ranks))


def mrr(ranks):
    if not ranks:
        return 0.0
    total = 0.0
    for rank in ranks:
        if rank and rank > 0:
            total += 1.0 / float(rank)
    return total / float(len(ranks))


def mean_first_rank(ranks):
    """Mean rank of the first correct chunk; misses count as k_max + 1 (passed by caller)."""
    if not ranks:
        return 0.0
    return sum(ranks) / float(len(ranks))


def summarize_ranks(ranks, miss_rank):
    """Metrics for a list of question ranks (0 means not retrieved in top k)."""
    adjusted = [rank if rank > 0 else miss_rank for rank in ranks]
    hits = sum(1 for rank in ranks if rank > 0)
    return {
        "n": len(ranks),
        "hits": hits,
        "recall@1": round(recall_at(ranks, 1), 4),
        "recall@3": round(recall_at(ranks, 3), 4),
        "recall@5": round(recall_at(ranks, 5), 4),
        "mrr": round(mrr(ranks), 4),
        "mean_first_rank": round(mean_first_rank(adjusted), 4),
        "mean_first_rank_hits_only": round(
            (sum(rank for rank in ranks if rank > 0) / float(hits)) if hits else 0.0, 4
        ),
    }


def load_questions(path=None):
    return read_jsonl(path or QUESTIONS_PATH)
