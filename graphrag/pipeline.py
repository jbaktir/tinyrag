"""Ingest: read a corpus folder, chunk, extract, update the graph incrementally."""

import os
import time

from graphrag.chunking import chunk_document
from graphrag.extract import extract_offline, extract_with_llm
from graphrag.graph import GraphStore
from graphrag.textutil import sha256_text, slugify


def list_corpus_files(corpus_dir):
    if not os.path.isdir(corpus_dir):
        raise ValueError("corpus folder not found: %s" % corpus_dir)
    files = []
    for name in sorted(os.listdir(corpus_dir)):
        path = os.path.join(corpus_dir, name)
        if not os.path.isfile(path):
            continue
        lower = name.lower()
        if lower.endswith(".md") or lower.endswith(".markdown") or lower.endswith(".txt"):
            files.append(path)
    return files


def doc_id_for(path):
    stem = os.path.splitext(os.path.basename(path))[0]
    return slugify(stem)


def _extract_records(doc_id, chunks, mode, client, max_tokens):
    entity_map = {}
    relations = []
    seen_relations = set()
    fallbacks = []
    tokens = {"prompt": 0, "completion": 0, "calls": 0, "estimated": False}

    def add_entity(name, entity_type, chunk_id):
        key = name.lower()
        record = entity_map.get(key)
        if record is None:
            record = {"name": name, "type": entity_type or "entity", "chunk_ids": []}
            entity_map[key] = record
        elif (entity_type or "entity") != "entity" and record["type"] == "entity":
            record["type"] = entity_type
        if chunk_id not in record["chunk_ids"]:
            record["chunk_ids"].append(chunk_id)

    for chunk in chunks:
        result = None
        if mode == "llm" and client is not None:
            result, error, reply = extract_with_llm(chunk["text"], client, max_tokens=max_tokens)
            if reply is not None:
                tokens["prompt"] += reply["prompt_tokens"]
                tokens["completion"] += reply["completion_tokens"]
                tokens["calls"] += 1
                if reply["estimated_tokens"]:
                    tokens["estimated"] = True
            if result is None or error is not None:
                fallbacks.append("%s: %s" % (chunk["id"], error or "llm call failed"))
                result = None
            elif not result["entities"] and not result["relations"]:
                fallbacks.append("%s: empty extraction from model" % chunk["id"])
                result = None
        if result is None:
            result = extract_offline(chunk["text"])
        for item in result["entities"]:
            add_entity(item["name"], item.get("type"), chunk["id"])
        for item in result["relations"]:
            source = item["source"]
            target = item["target"]
            rel_type = item["type"]
            add_entity(source, "entity", chunk["id"])
            add_entity(target, "entity", chunk["id"])
            key = (source.lower(), rel_type, target.lower())
            if key in seen_relations:
                continue
            seen_relations.add(key)
            relations.append(
                {
                    "source": source,
                    "type": rel_type,
                    "target": target,
                    "chunk_id": chunk["id"],
                    "evidence": item.get("evidence") or chunk["text"][:160],
                }
            )
    return list(entity_map.values()), relations, fallbacks, tokens


def ingest_corpus(corpus_dir, store_path, mode="offline", client=None, max_chars=480, overlap_chars=80, seed=42, extractor="offline-rules", max_extract_tokens=260):
    started = time.perf_counter()
    store = GraphStore.load(store_path)
    if not store.data["documents"]:
        store.data["seed"] = seed
    files = list_corpus_files(corpus_dir)
    report = {
        "corpus": corpus_dir,
        "store": store_path,
        "extractor": mode if mode == "llm" else "offline-rules",
        "added": [],
        "updated": [],
        "skipped": [],
        "removed": [],
        "chunks_added": 0,
        "fallbacks": 0,
        "fallback_reasons": [],
        "tokens": {"prompt": 0, "completion": 0, "calls": 0, "estimated": False},
        "latency_ms": 0.0,
        "stats": {},
    }
    seen_doc_ids = set()
    for path in files:
        doc_id = doc_id_for(path)
        if doc_id in seen_doc_ids:
            raise ValueError("two corpus files map to the same doc id: %s" % doc_id)
        seen_doc_ids.add(doc_id)
        with open(path, "r", encoding="utf-8") as handle:
            text = handle.read()
        digest = sha256_text(text)
        existing = store.document_sha(doc_id)
        if existing == digest:
            report["skipped"].append(doc_id)
            continue
        chunks = chunk_document(doc_id, text, max_chars=max_chars, overlap_chars=overlap_chars)
        entities, relations, fallbacks, tokens = _extract_records(doc_id, chunks, mode, client, max_extract_tokens)
        was_present = existing is not None or doc_id in store.data["documents"]
        store.add_document(
            doc_id,
            digest,
            chunks,
            entities,
            relations,
            extractor="llm" if mode == "llm" else "offline-rules",
            source_path=os.path.relpath(path, corpus_dir),
        )
        if was_present:
            report["updated"].append(doc_id)
        else:
            report["added"].append(doc_id)
        report["chunks_added"] += len(chunks)
        report["fallbacks"] += len(fallbacks)
        report["fallback_reasons"].extend(fallbacks)
        report["tokens"]["prompt"] += tokens["prompt"]
        report["tokens"]["completion"] += tokens["completion"]
        report["tokens"]["calls"] += tokens["calls"]
        if tokens["estimated"]:
            report["tokens"]["estimated"] = True

    for doc_id in sorted(list(store.data["documents"].keys())):
        if doc_id not in seen_doc_ids:
            store.remove_document(doc_id)
            report["removed"].append(doc_id)

    store.save(store_path)
    report["latency_ms"] = round((time.perf_counter() - started) * 1000.0, 1)
    report["stats"] = store.stats()
    return report
