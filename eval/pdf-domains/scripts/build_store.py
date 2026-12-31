#!/usr/bin/env python3
"""Build a tinyrag store (Python store.json shape) and a Go binary index from
the benchmark chunks.

Each benchmark chunk is placed verbatim into the tinyrag store with its own
chunk id, so tinyrag's retriever ranks the benchmark chunks directly. The graph
is built with tinyrag's offline entity/relation extractor (same rules as
`ingest` offline mode), so the graph modes test the real tinyrag graph path.
"""

import json
import os
import subprocess
import sys

HERE = os.path.dirname(os.path.abspath(__file__))
ROOT_REPO = os.path.abspath(os.path.join(HERE, "..", "..", ".."))
if ROOT_REPO not in sys.path:
    sys.path.insert(0, ROOT_REPO)
sys.path.insert(0, HERE)

import pdfdomains_lib as lib
from graphrag.extract import extract_offline
from graphrag.graph import GraphStore

STORE_PATH = os.path.join(lib.ROOT, "work", "tinyrag_store.json")
GO_INDEX_PATH = os.path.join(lib.ROOT, "work", "graph.idx")
EXCEPTION_STORE_PATH = os.path.join(lib.ROOT, "work", "exception_store.json")
EXCEPTION_INDEX_PATH = os.path.join(lib.ROOT, "work", "exception_graph.idx")
GO_BINARY = os.path.join(ROOT_REPO, "dist", "tinyrag")


def build_entities_for_chunk(chunk):
    result = extract_offline(chunk["text"])
    entity_map = {}
    relations = []

    def add_entity(name, entity_type):
        key = name.lower()
        record = entity_map.get(key)
        if record is None:
            record = {"name": name, "type": entity_type or "entity", "chunk_ids": []}
            entity_map[key] = record
        elif (entity_type or "entity") != "entity" and record["type"] == "entity":
            record["type"] = entity_type
        if chunk["id"] not in record["chunk_ids"]:
            record["chunk_ids"].append(chunk["id"])

    for item in result["entities"]:
        add_entity(item["name"], item.get("type"))
    seen = set()
    for item in result["relations"]:
        add_entity(item["source"], "entity")
        add_entity(item["target"], "entity")
        key = (item["source"].lower(), item["type"], item["target"].lower())
        if key in seen:
            continue
        seen.add(key)
        relations.append({
            "source": item["source"],
            "type": item["type"],
            "target": item["target"],
            "chunk_id": chunk["id"],
            "evidence": item.get("evidence") or chunk["text"][:160],
        })
    return list(entity_map.values()), relations


def build_store(extra_chunks=None, store_path=None, index_path=None):
    extra_chunks = extra_chunks or []
    chunk_map, ordered = lib.load_all_chunks()
    for chunk in extra_chunks:
        if chunk["chunk_id"] in chunk_map:
            raise ValueError("extra chunk id collides with base chunk: %s" % chunk["chunk_id"])
        chunk_map[chunk["chunk_id"]] = chunk
        ordered.append(chunk)
    store_path = store_path or STORE_PATH
    documents = {}
    doc_entities = {}
    doc_relations = {}
    for chunk in ordered:
        doc_id = chunk["doc_id"]
        doc = documents.get(doc_id)
        if doc is None:
            doc = {
                "id": doc_id,
                "path": "eval/pdf-domains/chunks/%s/%s.jsonl" % (chunk["use_case"], doc_id.split("__", 1)[1]),
                "sha256": "",
                "extractor": chunk.get("chunker", "unknown"),
                "chunks": [],
            }
            documents[doc_id] = doc
            doc_entities[doc_id] = []
            doc_relations[doc_id] = []
        doc["chunks"].append({
            "id": chunk["id"],
            "doc_id": doc_id,
            "index": chunk["index"],
            "heading": chunk.get("heading", ""),
            "text": chunk["text"],
        })
        entities, relations = build_entities_for_chunk(chunk)
        existing = {item["name"].lower(): item for item in doc_entities[doc_id]}
        for item in entities:
            key = item["name"].lower()
            record = existing.get(key)
            if record is None:
                record = {"name": item["name"], "type": item["type"], "chunk_ids": []}
                doc_entities[doc_id].append(record)
                existing[key] = record
            for chunk_id in item["chunk_ids"]:
                if chunk_id not in record["chunk_ids"]:
                    record["chunk_ids"].append(chunk_id)
        doc_relations[doc_id].extend(relations)
    store = {
        "version": 1,
        "seed": 42,
        "documents": documents,
        "doc_entities": doc_entities,
        "doc_relations": doc_relations,
        "nodes": {},
        "edges": {},
        "communities": {},
        "summaries": {},
    }
    graph = GraphStore(data=store)
    graph.recompute()
    os.makedirs(os.path.dirname(store_path), exist_ok=True)
    tmp = store_path + ".tmp"
    with open(tmp, "w", encoding="utf-8") as handle:
        json.dump(store, handle, indent=2, sort_keys=True, ensure_ascii=False)
        handle.write("\n")
    os.replace(tmp, store_path)
    stats = {
        "documents": len(documents),
        "chunks": len(ordered),
        "nodes": len(store["nodes"]),
        "edges": len(store["edges"]),
    }
    return store_path, stats


def build_go_index(store_path=None, index_path=None):
    store_path = store_path or STORE_PATH
    index_path = index_path or GO_INDEX_PATH
    if not os.path.exists(GO_BINARY):
        subprocess.run(["bash", os.path.join(ROOT_REPO, "scripts", "build.sh")], cwd=ROOT_REPO, check=True)
    os.makedirs(os.path.dirname(index_path), exist_ok=True)
    proc = subprocess.run(
        [GO_BINARY, "build", "--store", store_path, "--index", index_path],
        cwd=ROOT_REPO,
        capture_output=True,
        text=True,
        timeout=180,
    )
    if proc.returncode != 0:
        raise RuntimeError("go build index failed: %s" % (proc.stderr or proc.stdout)[:300])
    return index_path, proc.stdout.strip()


def build_exception_store():
    extra_map, extra_ordered = lib.load_exception_chunks()
    del extra_map
    store_path, stats = build_store(
        extra_chunks=extra_ordered, store_path=EXCEPTION_STORE_PATH, index_path=EXCEPTION_INDEX_PATH
    )
    index_path, note = build_go_index(store_path=store_path, index_path=EXCEPTION_INDEX_PATH)
    return store_path, index_path, stats, note


if __name__ == "__main__":
    path, stats = build_store()
    print("tinyrag store: %s (%d documents, %d chunks, %d nodes, %d edges)" % (
        path, stats["documents"], stats["chunks"], stats["nodes"], stats["edges"]
    ))
    index_path, note = build_go_index()
    print("go index: %s" % index_path)
    print(note)
