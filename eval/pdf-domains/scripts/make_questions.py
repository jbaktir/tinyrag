#!/usr/bin/env python3
"""Turn ground-truth chunks into real user questions with chunk-id labels.

1 to 3 questions per chunk (budget capped near 300 total), including hard types:
lookup, table/number extraction, rule/definition, comparing sections, plus a
separate small cross-domain split (two documents from different use cases).
"""

import argparse
import json
import os
import re
import sys
import time

HERE = os.path.dirname(os.path.abspath(__file__))
sys.path.insert(0, HERE)

import pdfdomains_lib as lib
from chunk_llm import LLMRouter, extract_json_array

MAX_TOTAL_QUESTIONS = 300
CROSS_DOMAIN_COUNT = 12
BATCH_SIZE = 6
MAX_LLM_CALLS = 90

QUESTION_SYSTEM = (
    "You write realistic user questions that the given chunk answers. "
    "Reply with strict JSON only, no markdown, no explanation."
)

CROSS_SYSTEM = (
    "You write one realistic question that needs facts from BOTH provided passages. "
    "Reply with strict JSON only, no markdown, no explanation."
)

TYPE_POOL = [
    "lookup",
    "rule_or_definition",
    "table_or_number",
    "comparing_sections",
]


def fallback_question(chunk, question_type):
    gt = " ".join(chunk["ground_truth"].split()).rstrip(".")
    words = [w for w in re.findall(r"[A-Za-z0-9'-]+", gt) if len(w) > 3][:8]
    topic = " ".join(words) if words else chunk.get("heading") or "this section"
    heading = chunk.get("heading") or chunk.get("title") or "this section"
    if question_type == "table_or_number":
        return "What number or amount does the section on %s give about %s?" % (heading[:70], topic)
    if question_type == "rule_or_definition":
        return "What rule or definition does the section on %s state about %s?" % (heading[:70], topic)
    if question_type == "comparing_sections":
        return "How does the section on %s describe or compare %s?" % (heading[:70], topic[:80])
    return "What does the document say about %s in the section on %s?" % (topic[:120], heading[:70])


def choose_counts(chunks, budget):
    base = {row["id"]: 1 for row in chunks}
    remaining = budget - len(chunks)
    if remaining <= 0:
        return base
    # Prefer a second question on chunks with numbers/dates/definitions.
    priority = []
    for row in chunks:
        text = row["text"]
        score = len(re.findall(r"\d", text)) + (2 if row["ground_truth"].startswith(("The ", "A ", "An ")) else 0)
        priority.append((score, row["id"]))
    priority.sort(key=lambda item: (-item[0], item[1]))
    for _, chunk_id in priority:
        if remaining <= 0:
            break
        base[chunk_id] = 2
        remaining -= 1
    return base


def llm_questions_for_batch(router, batch, counts):
    lines = [
        "For each chunk below, write the requested number of realistic user questions.",
        "Rules:",
        "- Each question must be answerable by that chunk (or its ground_truth) alone.",
        "- Do not mention 'the chunk' or block ids. Write like a real user.",
        "- Use varied hard types: lookup, table_or_number, rule_or_definition, comparing_sections.",
        "- Assign each question a type from that list.",
        "- Return JSON array: [{\"chunk_id\": \"...\", \"questions\": [{\"question\": \"...\", \"type\": \"...\"}]}]",
        "",
    ]
    for chunk in batch:
        count = counts.get(chunk["id"], 1)
        text = " ".join(chunk["text"].split())
        if len(text) > 1100:
            text = text[:1100] + " ..."
        lines.append("chunk_id: %s" % chunk["id"])
        lines.append("document: %s" % chunk.get("title", ""))
        lines.append("heading: %s" % chunk.get("heading", ""))
        lines.append("ground_truth: %s" % chunk.get("ground_truth", ""))
        lines.append("text: %s" % text)
        lines.append("questions_needed: %d" % count)
        lines.append("")
    content, error = router.chat(QUESTION_SYSTEM, "\n".join(lines), max_tokens=1800)
    if error:
        return {}, error
    parsed = extract_json_array(content)
    if not isinstance(parsed, list):
        return {}, "unparsable question JSON"
    by_chunk = {}
    for item in parsed:
        if not isinstance(item, dict):
            continue
        chunk_id = item.get("chunk_id")
        questions = item.get("questions")
        if not isinstance(chunk_id, str) or not isinstance(questions, list):
            continue
        cleaned = []
        for q in questions:
            if isinstance(q, dict):
                question_text = " ".join(str(q.get("question", "")).split())
                qtype = str(q.get("type", "lookup")).strip().lower()
            else:
                question_text = " ".join(str(q).split())
                qtype = "lookup"
            if len(question_text) < 12:
                continue
            if qtype not in TYPE_POOL:
                qtype = "lookup"
            cleaned.append({"question": question_text, "type": qtype})
        if cleaned:
            by_chunk[chunk_id] = cleaned
    return by_chunk, None


def make_cross_pairs(chunks, count):
    by_domain = {}
    for chunk in chunks:
        if len(chunk["ground_truth"]) < 60:
            continue
        by_domain.setdefault(chunk["use_case"], []).append(chunk)
    domains = sorted(by_domain)
    pairs = []
    cursor = {domain: 0 for domain in domains}
    if len(domains) < 2:
        return pairs
    attempt = 0
    while len(pairs) < count and attempt < count * 4:
        d1 = domains[attempt % len(domains)]
        d2 = domains[(attempt + 3) % len(domains)]
        attempt += 1
        if d1 == d2:
            continue
        i1 = cursor[d1] % len(by_domain[d1])
        i2 = cursor[d2] % len(by_domain[d2])
        cursor[d1] += 1
        cursor[d2] += 1
        c1 = by_domain[d1][i1]
        c2 = by_domain[d2][i2]
        pairs.append((c1, c2))
    return pairs


def llm_cross_question(router, c1, c2):
    user = "\n".join([
        "Write one question that a user would really ask and that needs facts from BOTH passages.",
        "Do not ask two unrelated questions; connect them (compare, apply one rule to the other, or combine facts).",
        "Return JSON array with one object: [{\"question\": \"...\"}]",
        "",
        "Passage A (%s - %s): %s" % (c1["use_case"], c1["title"], c1["ground_truth"]),
        "Passage B (%s - %s): %s" % (c2["use_case"], c2["title"], c2["ground_truth"]),
    ])
    content, error = router.chat(CROSS_SYSTEM, user, max_tokens=320)
    if error:
        return None
    parsed = extract_json_array(content)
    if isinstance(parsed, list) and parsed and isinstance(parsed[0], dict):
        question = " ".join(str(parsed[0].get("question", "")).split())
        if len(question) >= 20:
            return question
    return None


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("--force", action="store_true")
    args = parser.parse_args()

    chunk_map, chunks = lib.load_all_chunks()
    if not chunks:
        print("no chunks found; run chunk_llm.py first", file=sys.stderr)
        return 1
    if os.path.exists(lib.QUESTIONS_PATH) and not args.force:
        existing = lib.load_questions()
        if existing:
            print("questions exist (%d); use --force to regenerate" % len(existing))
            return 0

    router = LLMRouter(max_calls=MAX_LLM_CALLS)
    print("question route: %s model: %s (max calls %d)" % (router.route, router.model, router.max_calls))
    single_cap = MAX_TOTAL_QUESTIONS - CROSS_DOMAIN_COUNT
    if len(chunks) > single_cap:
        single_cap = len(chunks)
    counts = choose_counts(chunks, min(single_cap, MAX_TOTAL_QUESTIONS - CROSS_DOMAIN_COUNT))
    print("chunks: %d, planned single-domain questions: %d" % (len(chunks), sum(counts.values())))

    questions = []
    fallback_count = 0
    llm_ok = 0
    for start in range(0, len(chunks), BATCH_SIZE):
        batch = chunks[start:start + BATCH_SIZE]
        by_chunk = {}
        error = None
        if router.available():
            by_chunk, error = llm_questions_for_batch(router, batch, counts)
        else:
            error = "LLM route unavailable"
        for chunk in batch:
            needed = counts.get(chunk["id"], 1)
            generated = by_chunk.get(chunk["id"], [])
            generated = generated[:needed]
            while len(generated) < needed:
                qtype = TYPE_POOL[(len(questions) + len(generated)) % len(TYPE_POOL)]
                generated.append({
                    "question": fallback_question(chunk, qtype),
                    "type": qtype,
                    "generator": "fallback_template",
                })
            for item in generated:
                generator = item.get("generator") or "llm:%s" % router.route
                if generator.startswith("llm:"):
                    llm_ok += 1
                else:
                    fallback_count += 1
                question_id = "q%04d" % (len(questions) + 1)
                questions.append({
                    "question_id": question_id,
                    "question": item["question"],
                    "type": item["type"],
                    "use_case": chunk["use_case"],
                    "split": "single_domain",
                    "labels": [chunk["id"]],
                    "answer_chunk_id": chunk["id"],
                    "generator": generator,
                    "generator_model": router.model if generator.startswith("llm:") else "",
                })
        print("single-domain batch %d-%d: total questions %d" % (start + 1, start + len(batch), len(questions)))

    # Cross-domain split.
    cross_questions = []
    pairs = make_cross_pairs(chunks, CROSS_DOMAIN_COUNT)
    for index, (c1, c2) in enumerate(pairs):
        question = None
        generator = "llm:%s" % router.route
        if router.available():
            question = llm_cross_question(router, c1, c2)
        if not question:
            generator = "fallback_template"
            question = "How does the rule in %s about %s relate to %s in %s?" % (
                c1["use_case"], (c1["heading"] or c1["title"])[:60],
                (c2["heading"] or c2["title"])[:60], c2["use_case"],
            )
        cross_questions.append({
            "question_id": "x%04d" % (index + 1),
            "question": question,
            "type": "two_document_multi_hop",
            "use_case": "cross_domain",
            "split": "cross_domain",
            "labels": [c1["id"], c2["id"]],
            "answer_chunk_ids": [c1["id"], c2["id"]],
            "generator": generator,
            "generator_model": router.model if generator.startswith("llm:") else "",
            "label_use_cases": [c1["use_case"], c2["use_case"]],
        })
    questions.extend(cross_questions)
    if len(questions) > MAX_TOTAL_QUESTIONS:
        print("note: %d questions (cap ~%d)" % (len(questions), MAX_TOTAL_QUESTIONS))

    lib.write_jsonl(lib.QUESTIONS_PATH, questions)
    meta = {
        "date": time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime()),
        "route": router.route,
        "model": router.model,
        "llm_calls": router.calls,
        "prompt_tokens": router.prompt_tokens,
        "completion_tokens": router.completion_tokens,
        "total_questions": len(questions),
        "single_domain": len(questions) - len(cross_questions),
        "cross_domain": len(cross_questions),
        "llm_questions": llm_ok,
        "fallback_questions": fallback_count + sum(1 for q in cross_questions if q["generator"] == "fallback_template"),
        "type_counts": {},
        "split_counts": {},
    }
    for q in questions:
        meta["type_counts"][q["type"]] = meta["type_counts"].get(q["type"], 0) + 1
        meta["split_counts"][q["split"]] = meta["split_counts"].get(q["split"], 0) + 1
    with open(os.path.join(lib.ROOT, "question_meta.json"), "w", encoding="utf-8") as handle:
        json.dump(meta, handle, indent=2, sort_keys=True)
        handle.write("\n")
    print("questions: %d (single %d, cross %d, llm %d, fallback %d), calls %d" % (
        len(questions), meta["single_domain"], meta["cross_domain"],
        meta["llm_questions"], meta["fallback_questions"], router.calls
    ))
    return 0


if __name__ == "__main__":
    sys.exit(main())
