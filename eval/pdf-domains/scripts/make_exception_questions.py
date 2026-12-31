#!/usr/bin/env python3
"""Build the exception/limitation question split from full extracted PDF text.

The first-pass chunks cover only the first 10 pages / 5000 characters, and
qualifier spans exist in only 7 use cases there. This script mines the full
extracted text (offline, no LLM calls) for qualifier spans across all use cases.
Each entry has:
  - a rule chunk (the main rule sentence(s) before the qualifier),
  - an exception chunk (the sentence that carries the qualifier and the answer),
  - a question that quotes the rule sentence so the keyword top hit is the rule
    chunk and the answer sits only in the exception chunk.

Only candidates where BM25 top-1 is the rule chunk and the exception chunk is
not in the top 5 are kept. The selection uses keyword retrieval only; it does
not look at graph results, so no graph cherry-picking.
"""

import argparse
import json
import os
import re
import shutil
import subprocess
import sys
import tempfile

HERE = os.path.dirname(os.path.abspath(__file__))
sys.path.insert(0, HERE)

import pdfdomains_lib as lib
import build_store

QUALIFIERS = [
    ("except", "exception"),
    ("unless", "exception"),
    ("provided that", "exception"),
    ("notwithstanding", "exception"),
    ("does not apply", "exception"),
    ("does not include", "exception"),
    ("only if", "exception"),
    ("subject to", "limitation"),
    ("as amended", "limitation"),
    ("see section", "limitation"),
    ("is defined as", "limitation"),
]

QUALIFIER_RE = re.compile(
    r"(?P<except>\b(?:except|unless|notwithstanding)\b)"
    r"|(?P<provided>\bprovided\s+that\b)"
    r"|(?P<doesnot>\bdoes\s+not\s+(?:apply|include)\b)"
    r"|(?P<onlyif>\bonly\s+if\b)"
    r"|(?P<subject>\bsubject\s+to\b)"
    r"|(?P<amended>\bas\s+amended\b)"
    r"|(?P<seesection>\bsee\s+section\b)"
    r"|(?P<defined>\bis\s+defined\s+as\b)",
    re.I,
)
SENTENCE_BOUNDARY_RE = re.compile(r"[.!?](?:\s+|$)")


def normalize_with_map(raw):
    """Collapse whitespace and map each normalized char back to raw index."""
    out = []
    mapping = []
    in_ws = False
    for index, char in enumerate(raw):
        if char.isspace():
            if out and not in_ws:
                out.append(" ")
                mapping.append(index)
            in_ws = True
        else:
            out.append(char)
            mapping.append(index)
            in_ws = False
    if out and out[-1] == " ":
        out.pop()
        mapping.pop()
    return "".join(out), mapping


def raw_span(raw, mapping, norm_start, norm_end):
    start = mapping[norm_start]
    end = mapping[norm_end - 1] + 1
    while start < end and raw[start].isspace():
        start += 1
    while end > start and raw[end - 1].isspace():
        end -= 1
    return start, end


def page_markers(raw):
    return [(m.start(), int(m.group(1))) for m in re.finditer(r"\[\[PAGE (\d+)\]\]", raw)]


def page_at(markers, offset):
    page = 1
    for position, number in markers:
        if position <= offset:
            page = number
        else:
            break
    return page


def sentence_around(norm, start, end):
    """Return (sentence_start, sentence_end) around norm[start:end]."""
    left_limit = max(0, start - 700)
    left_matches = list(SENTENCE_BOUNDARY_RE.finditer(norm, left_limit, start))
    sentence_start = left_matches[-1].end() if left_matches else max(0, start - 180)
    right_match = SENTENCE_BOUNDARY_RE.search(norm, end, min(len(norm), end + 700))
    if right_match:
        sentence_end = right_match.end() - 1
    else:
        sentence_end = min(len(norm), end + 180)
    while sentence_start < sentence_end and norm[sentence_start].isspace():
        sentence_start += 1
    while sentence_end > sentence_start and norm[sentence_end - 1].isspace():
        sentence_end -= 1
    if sentence_end - sentence_start > 520:
        # Trim symmetrically around the qualifier, keeping the qualifier inside.
        centre = (start + end) // 2
        sentence_start = max(sentence_start, centre - 240)
        sentence_end = min(sentence_end, centre + 240)
        while sentence_start > 0 and not norm[sentence_start - 1].isspace() and sentence_start > centre - 300:
            sentence_start -= 1
        while sentence_end < len(norm) and not norm[sentence_end - 1].isspace() and sentence_end < centre + 300:
            sentence_end += 1
        sentence_start = 0 if sentence_start < 0 else sentence_start
        if not norm[sentence_start].isupper() and sentence_start > 0:
            sentence_start = norm.find(" ", sentence_start) + 1
    return sentence_start, sentence_end


def previous_rule_span(norm, sentence_start):
    """Return rule span before sentence_start, with no qualifier inside."""
    end = sentence_start
    left_limit = max(0, end - 900)
    matches = list(SENTENCE_BOUNDARY_RE.finditer(norm, left_limit, end))
    if not matches:
        start = max(0, end - 240)
    else:
        start = matches[-1].end()
        if end - start < 70 and len(matches) >= 2:
            start = matches[-2].end()
    while start < end and norm[start].isspace():
        start += 1
    while end > start and norm[end - 1].isspace():
        end -= 1
    return start, end


STOPWORDS = set("""
about above after again against all also although among and any are because been before being
between both but can could did does doing during each either for from further had has have having
here how into its itself just more most must not now only other our out over own same she should
some such than that the their them then there these they this those through too under until very
was were what when where which while who whom why will with would your
said says may might shall
section sections subsection paragraph article clause
means mean meaning specified specified herein hereunder thereof thereto hereby
provision provisions requirement requirements following person persons party parties
""".split())


def content_terms(text):
    return set(
        word.lower() for word in re.findall(r"[A-Za-z]{4,}", text)
        if word.lower() not in STOPWORDS
    )


def clean_sentence(text):
    words = re.findall(r"[A-Za-z]{2,}", text)
    if len(words) < 8:
        return False
    if len(text) < 55 or len(text) > 520:
        return False
    if len(text) > 0 and text.count(" ") + 1 < 8:
        return False
    if re.search(r"\.{4,}|\*{3,}|_{3,}|-{4,}", text):
        return False
    if re.search(r"https?://|www\.", text, re.I):
        return False
    if "[[PAGE" in text:
        return False
    if re.search(r"\bPage \d+ of \d+\b", text):
        return False
    if re.search(r"[A-Za-z]{3,}- ", text):
        return False
    if not re.match(r"[A-Z0-9(\"“]", text):
        return False
    letters = sum(1 for c in text if c.isalpha())
    if letters / float(len(text)) < 0.58:
        return False
    digits = sum(1 for c in text if c.isdigit())
    if digits / float(len(text)) > 0.22:
        return False
    return True


def match_type(term):
    term = re.sub(r"\s+", " ", term.lower())
    for name, qtype in QUALIFIERS:
        if name == term:
            return qtype
    return "limitation"


def overlaps_original(chunk_map, doc_id, char_start, char_end):
    for chunk in chunk_map.values():
        if chunk.get("doc_id") != doc_id:
            continue
        if lib.text_overlap(char_start, char_end, int(chunk.get("char_start", 0)), int(chunk.get("char_end", 0))) > 0:
            return True
    return False


def collect_candidates(chunk_map, per_use_case=60):
    manifest = lib.load_manifest()
    by_use_case = {}
    for doc in manifest["documents"]:
        path = os.path.join(lib.TEXT_DIR, doc["use_case"], doc["name"] + ".json")
        if not os.path.exists(path):
            raise RuntimeError("missing extracted text: %s" % path)
        with open(path, "r", encoding="utf-8") as handle:
            text_data = json.load(handle)
        raw = text_data.get("text", "")
        norm, mapping = normalize_with_map(raw)
        markers = page_markers(raw)
        for index, match in enumerate(QUALIFIER_RE.finditer(norm)):
            qualifier = re.sub(r"\s+", " ", match.group(0)).lower()
            sent_start, sent_end = sentence_around(norm, match.start(), match.end())
            sentence = norm[sent_start:sent_end].strip()
            if not clean_sentence(sentence):
                continue
            if sentence != norm[sent_start:sent_end]:
                continue
            rule_start, rule_end = previous_rule_span(norm, sent_start)
            rule_text = norm[rule_start:rule_end].strip()
            if len(rule_text) < 60 or len(rule_text) > 520:
                continue
            if QUALIFIER_RE.search(rule_text):
                continue
            if not clean_sentence(rule_text):
                continue
            shared = content_terms(rule_text) & content_terms(sentence)
            if len(shared) < 1:
                continue
            ex_char_start, ex_char_end = raw_span(raw, mapping, sent_start, sent_end)
            rule_char_start, rule_char_end = raw_span(raw, mapping, rule_start, rule_end)
            if rule_char_start >= ex_char_start or rule_char_end > ex_char_start:
                continue
            # Keep spans away from original first-pass chunks so there are no
            # duplicate or overlapping labels in the combined exception index.
            if overlaps_original(chunk_map, doc["id"], ex_char_start, ex_char_end):
                continue
            if overlaps_original(chunk_map, doc["id"], rule_char_start, rule_char_end):
                continue
            qtype = match_type(qualifier)
            if qtype == "exception":
                question = 'The rule says: "%s" What exception applies to this rule?' % rule_text
            else:
                question = 'The rule says: "%s" What limitation or condition applies to this rule?' % rule_text
            ex_text = raw[ex_char_start:ex_char_end]
            rule_raw = raw[rule_char_start:rule_char_end]
            if lib.normalize_ws(sentence) not in lib.normalize_ws(ex_text):
                continue
            quality = -abs(len(sentence) - 170) + 25 * min(len(shared), 4) - (20 if len(re.findall(r"[A-Za-z]{3,}- ", rule_text + " " + sentence)) else 0)
            candidate = {
                "use_case": doc["use_case"],
                "doc_id": doc["id"],
                "doc_name": doc["name"],
                "qualifier": qualifier,
                "type": qtype,
                "question": question,
                "ground_truth": sentence,
                "rule_text": rule_text,
                "rule_char_start": rule_char_start,
                "rule_char_end": rule_char_end,
                "exception_char_start": ex_char_start,
                "exception_char_end": ex_char_end,
                "rule_raw_text": rule_raw,
                "exception_raw_text": ex_text,
                "exception_page_start": page_at(markers, ex_char_start),
                "exception_page_end": page_at(markers, ex_char_end),
                "rule_page_start": page_at(markers, rule_char_start),
                "rule_page_end": page_at(markers, rule_char_end),
                "quality": quality,
                "order": (doc["id"], ex_char_start),
            }
            by_use_case.setdefault(doc["use_case"], []).append(candidate)
    selected = {}
    for use_case, items in by_use_case.items():
        items.sort(key=lambda item: (-item["quality"], item["order"]))
        # Spread across documents in the use case where possible.
        by_doc = {}
        for item in items:
            by_doc.setdefault(item["doc_id"], []).append(item)
        picked = []
        doc_ids = sorted(by_doc)
        while len(picked) < per_use_case and any(by_doc[doc_id] for doc_id in doc_ids):
            for doc_id in doc_ids:
                if by_doc[doc_id] and len(picked) < per_use_case:
                    picked.append(by_doc[doc_id].pop(0))
        selected[use_case] = picked
    return selected


def assign_ids(candidates):
    counts = {}
    for candidate in candidates:
        doc_id = candidate["doc_id"]
        counts[doc_id] = counts.get(doc_id, 0) + 1
        number = counts[doc_id]
        candidate["rule_chunk_id"] = lib.chunk_id(doc_id, 10000 + number)
        candidate["exception_chunk_id"] = lib.chunk_id(doc_id, 20000 + number)
        candidate["rule_index"] = 10000 + number
        candidate["exception_index"] = 20000 + number


def candidate_chunks(candidates):
    chunks = []
    for candidate in candidates:
        chunks.append({
            "id": candidate["rule_chunk_id"],
            "chunk_id": candidate["rule_chunk_id"],
            "doc_id": candidate["doc_id"],
            "use_case": candidate["use_case"],
            "index": candidate["rule_index"],
            "heading": "Rule span before qualifier",
            "text": candidate["rule_raw_text"],
            "char_start": candidate["rule_char_start"],
            "char_end": candidate["rule_char_end"],
            "page_start": candidate["rule_page_start"],
            "page_end": candidate["rule_page_end"],
            "chunker": "offline_qualifier_miner",
            "ground_truth": "",
        })
        chunks.append({
            "id": candidate["exception_chunk_id"],
            "chunk_id": candidate["exception_chunk_id"],
            "doc_id": candidate["doc_id"],
            "use_case": candidate["use_case"],
            "index": candidate["exception_index"],
            "heading": "Exception/limitation (%s)" % candidate["qualifier"],
            "text": candidate["exception_raw_text"],
            "char_start": candidate["exception_char_start"],
            "char_end": candidate["exception_char_end"],
            "page_start": candidate["exception_page_start"],
            "page_end": candidate["exception_page_end"],
            "chunker": "offline_qualifier_miner",
            "ground_truth": candidate["ground_truth"],
        })
    return chunks


def run_go_ask(question, index_path):
    if not os.path.exists(build_store.GO_BINARY):
        build_store.build_go_index()
    cmd = [
        build_store.GO_BINARY, "ask", question,
        "--index", index_path,
        "--k-chunks", "5", "--chunks", "5", "--no-graph", "--json",
    ]
    proc = subprocess.run(cmd, cwd=build_store.ROOT_REPO, capture_output=True, text=True, timeout=60)
    if proc.returncode != 0:
        raise RuntimeError("go ask failed: %s" % (proc.stderr or proc.stdout)[:300])
    data = json.loads(proc.stdout[proc.stdout.find("{"):])
    retrieval = data.get("retrieval") or {}
    ids = retrieval.get("evidence") or retrieval.get("lexical_hits") or retrieval.get("vector_hits") or []
    cleaned = []
    for item in ids:
        if isinstance(item, dict):
            cleaned.append(item.get("chunk_id"))
        elif isinstance(item, str):
            cleaned.append(item)
    return [value for value in cleaned if value]


def keyword_check(candidates, work_dir, base_chunk_map, original_ordered, label):
    extra_chunks = candidate_chunks(candidates)
    store_path = os.path.join(work_dir, "store.json")
    index_path = os.path.join(work_dir, "graph.idx")
    build_store.build_store(extra_chunks=extra_chunks, store_path=store_path, index_path=index_path)
    build_store.build_go_index(store_path=store_path, index_path=index_path)
    combined = dict(base_chunk_map)
    for chunk in extra_chunks:
        combined[chunk["chunk_id"]] = chunk
    accepted = []
    rejected = []
    for candidate in candidates:
        retrieved = run_go_ask(candidate["question"], index_path)
        rule_top1 = retrieved[0] == candidate["rule_chunk_id"] if retrieved else False
        exception_hit = False
        for chunk_id in retrieved[:5]:
            if chunk_id == candidate["exception_chunk_id"]:
                exception_hit = True
                break
            retrieved_chunk = combined.get(chunk_id)
            if retrieved_chunk is None:
                continue
            if retrieved_chunk.get("doc_id") == candidate["doc_id"]:
                if lib.text_overlap(
                    int(retrieved_chunk.get("char_start", 0)),
                    int(retrieved_chunk.get("char_end", 0)),
                    candidate["exception_char_start"],
                    candidate["exception_char_end"],
                ) > 0:
                    exception_hit = True
                    break
                if lib.normalize_ws(candidate["ground_truth"]) in lib.normalize_ws(retrieved_chunk.get("text", "")):
                    exception_hit = True
                    break
        if rule_top1 and not exception_hit:
            accepted.append(candidate)
        else:
            rejected.append(candidate)
    print("%s: tested=%d accepted=%d rejected=%d" % (label, len(candidates), len(accepted), len(rejected)))
    return accepted, rejected


def balanced_pick(accepted_by_use_case, target):
    picked = []
    use_cases = sorted(accepted_by_use_case)
    level = 0
    while len(picked) < target:
        added = False
        for use_case in use_cases:
            items = accepted_by_use_case.get(use_case, [])
            if level < len(items) and len(picked) < target:
                picked.append(items[level])
                added = True
        if not added:
            break
        level += 1
    return picked


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("--target", type=int, default=40)
    parser.add_argument("--per-use-case", type=int, default=60)
    args = parser.parse_args()
    chunk_map, original_ordered = lib.load_all_chunks()
    by_use_case = collect_candidates(chunk_map, per_use_case=args.per_use_case)
    print("candidate pool by use case:", {k: len(v) for k, v in sorted(by_use_case.items())})
    all_candidates = []
    for use_case in sorted(by_use_case):
        all_candidates.extend(by_use_case[use_case])
    if not all_candidates:
        print("no candidates found", file=sys.stderr)
        return 1
    assign_ids(all_candidates)
    work_dir = tempfile.mkdtemp(prefix="tinyrag-exc-")
    try:
        accepted, rejected = keyword_check(all_candidates, work_dir, chunk_map, original_ordered, "candidate pool")
    finally:
        shutil.rmtree(work_dir, ignore_errors=True)
    accepted_by_use_case = {}
    for candidate in accepted:
        accepted_by_use_case.setdefault(candidate["use_case"], []).append(candidate)
    print("accepted by use case:", {k: len(v) for k, v in sorted(accepted_by_use_case.items())})
    picked = balanced_pick(accepted_by_use_case, args.target)
    used = {c["doc_id"] + str(c["exception_char_start"]) for c in picked}
    remaining = [c for c in accepted if c["doc_id"] + str(c["exception_char_start"]) not in used]
    final_accepted = []
    final_rejected = []
    for attempt in range(12):
        if len(picked) < args.target:
            print("only %d candidates passed; target is %d" % (len(picked), args.target))
            return 1
        work_dir = tempfile.mkdtemp(prefix="tinyrag-exc-final-")
        try:
            final_accepted, final_rejected = keyword_check(
                picked, work_dir, chunk_map, original_ordered, "final set attempt %d" % (attempt + 1)
            )
        finally:
            shutil.rmtree(work_dir, ignore_errors=True)
        if len(final_accepted) == len(picked):
            break
        bad = {c["doc_id"] + str(c["exception_char_start"]) for c in final_rejected}
        picked = [c for c in picked if c["doc_id"] + str(c["exception_char_start"]) not in bad]
        # Refill from the remaining accepted pool, preferring use cases with fewer picks.
        while len(picked) < args.target and remaining:
            counts = {}
            for item in picked:
                counts[item["use_case"]] = counts.get(item["use_case"], 0) + 1
            remaining.sort(key=lambda item: (counts.get(item["use_case"], 0), -item["quality"], item["order"]))
            picked.append(remaining.pop(0))
        if len(picked) < args.target:
            print("no more accepted candidates to replace failures", file=sys.stderr)
            return 1
    else:
        print("final verification failed after retries", file=sys.stderr)
        return 1
    if len(final_accepted) != len(picked):
        print("final verification failed after retries", file=sys.stderr)
        return 1
    picked = sorted(picked, key=lambda item: (item["order"][0], item["order"][1]))
    for index, candidate in enumerate(picked, start=1):
        candidate["question_id"] = "e%04d" % index
    chunks = candidate_chunks(picked)
    questions = []
    for candidate in picked:
        questions.append({
            "question_id": candidate["question_id"],
            "question": candidate["question"],
            "type": candidate["type"],
            "use_case": candidate["use_case"],
            "split": "exception_limitation",
            "doc_id": candidate["doc_id"],
            "rule_chunk_id": candidate["rule_chunk_id"],
            "exception_chunk_id": candidate["exception_chunk_id"],
            "labels": [candidate["exception_chunk_id"]],
            "ground_truth": candidate["ground_truth"],
            "qualifier": candidate["qualifier"],
            "rule_text": candidate["rule_text"],
            "generator": "offline_qualifier_miner",
            "verified": True,
        })
    lib.write_jsonl(lib.EXCEPTION_CHUNKS_PATH, chunks)
    lib.write_jsonl(lib.EXCEPTION_QUESTIONS_PATH, questions)
    use_case_counts = {}
    type_counts = {}
    qualifier_counts = {}
    for question in questions:
        use_case_counts[question["use_case"]] = use_case_counts.get(question["use_case"], 0) + 1
        type_counts[question["type"]] = type_counts.get(question["type"], 0) + 1
        qualifier_counts[question["qualifier"]] = qualifier_counts.get(question["qualifier"], 0) + 1
    meta = {
        "questions": len(questions),
        "chunks": len(chunks),
        "use_cases": len(use_case_counts),
        "use_case_counts": use_case_counts,
        "type_counts": type_counts,
        "qualifier_counts": qualifier_counts,
        "selection": "BM25 top-1 is rule chunk and exception chunk is not in top-5; no graph results used for selection",
        "source": "full extracted text; qualifiers mined offline; rule and exception chunks are new spans outside the first-pass chunk spans",
        "target": args.target,
    }
    with open(lib.EXCEPTION_META_PATH, "w", encoding="utf-8") as handle:
        json.dump(meta, handle, indent=2, sort_keys=True, ensure_ascii=False)
        handle.write("\n")
    print("wrote %d exception questions across %d use cases" % (len(questions), len(use_case_counts)))
    print("use case counts:", use_case_counts)
    print("type counts:", type_counts)
    return 0


if __name__ == "__main__":
    sys.exit(main())
