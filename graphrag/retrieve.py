"""Hybrid retrieval: local embedding search plus graph traversal from seed entities."""

import re

from graphrag.embeddings import cosine, embed_text, rank_chunks
from graphrag.textutil import content_words, term_matches

MAX_FOCUS_PATHS = 3


def _has_phrase(text_lower, name_lower):
    pattern = r"(?<![a-z0-9])" + re.escape(name_lower) + r"(?![a-z0-9])"
    return re.search(pattern, text_lower) is not None


def find_seed_nodes(store, query, max_seeds=2):
    """Link query text to graph nodes by exact name/alias match, then name tokens."""
    query_lower = query.lower()
    query_terms = content_words(query)
    scored = []
    for node_id, node in store.data["nodes"].items():
        names = [node["name"]] + list(node.get("aliases", []))
        best = 0.0
        for name in names:
            if _has_phrase(query_lower, name.lower()):
                best = max(best, 1.0 + len(name) / 100.0)
        if best <= 0.0:
            name_terms = content_words(node["name"])
            if name_terms and all(any(term_matches(term, qterm) for qterm in query_terms) for term in name_terms):
                best = 0.6
        if best > 0.0:
            scored.append((best, node_id))
    scored.sort(key=lambda item: (-item[0], item[1]))
    return [node_id for _, node_id in scored[:max_seeds]]


def path_relevance(path, query_terms):
    """Count distinct query terms found in non-seed node names and relation types."""
    tokens = []
    for name in path["node_names"][1:]:
        tokens.extend(content_words(name))
    for edge in path["edges"]:
        tokens.extend(token for token in edge["type"].lower().split("_") if token)
    hits = 0
    for query_term in set(query_terms):
        if any(term_matches(query_term, token) for token in tokens):
            hits += 1
    return hits


def retrieve(store, query, k_chunks=4, hops=2, max_chunks=4, use_graph=True, max_paths=8):
    chunks = store.all_chunks()
    query_vector = embed_text(query)
    cosine_scores = {}
    for chunk in chunks:
        cosine_scores[chunk["id"]] = cosine(query_vector, embed_text(chunk["text"]))
    vector_hits = rank_chunks(query, chunks, top_k=k_chunks)
    evidence = {}
    for hit in vector_hits:
        evidence[hit["chunk_id"]] = {
            "chunk_id": hit["chunk_id"],
            "doc_id": hit["chunk"]["doc_id"],
            "heading": hit["chunk"]["heading"],
            "text": hit["chunk"]["text"],
            "score": float(hit["score"]),
            "sources": ["vector"],
        }
    result = {
        "query": query,
        "use_graph": bool(use_graph),
        "chunks_considered": len(chunks),
        "vector_hits": [{"chunk_id": hit["chunk_id"], "score": hit["score"]} for hit in vector_hits],
        "seeds": [],
        "seed_names": [],
        "paths": [],
        "focus_paths": [],
        "evidence": [],
    }
    if not use_graph:
        result["evidence"] = sorted(evidence.values(), key=lambda item: (-item["score"], item["chunk_id"]))[:max_chunks]
        return result

    seeds = find_seed_nodes(store, query)
    result["seeds"] = seeds
    result["seed_names"] = [store.data["nodes"][node_id]["name"] for node_id in seeds if node_id in store.data["nodes"]]
    query_terms = content_words(query)
    raw_paths = store.find_paths(seeds, max_hops=hops, max_paths=2000)
    scored_paths = []
    for path in raw_paths:
        relevance = path_relevance(path, query_terms)
        scored_paths.append((relevance, path))
    scored_paths.sort(key=lambda item: (-item[0], item[1]["hops"], item[1]["text"]))
    focus = []
    if scored_paths and scored_paths[0][0] >= 1:
        top_relevance = scored_paths[0][0]
        best = [item for item in scored_paths if item[0] == top_relevance]
        fewest_hops = min(item[1]["hops"] for item in best)
        focus = [item for item in best if item[1]["hops"] == fewest_hops][:MAX_FOCUS_PATHS]
    result["paths"] = [
        {
            "hops": path["hops"],
            "relevance": relevance,
            "node_names": path["node_names"],
            "chunks": path["chunks"],
            "text": path["text"],
        }
        for relevance, path in focus
    ]
    result["focus_paths"] = [path for _, path in focus]

    for rank, (relevance, path) in enumerate(focus):
        bonus = 0.45 - 0.05 * rank
        for chunk_id in path["chunks"]:
            chunk = store.chunk_by_id(chunk_id)
            if chunk is None:
                continue
            base = cosine_scores.get(chunk_id, 0.0)
            item = evidence.get(chunk_id)
            if item is None:
                evidence[chunk_id] = {
                    "chunk_id": chunk_id,
                    "doc_id": chunk["doc_id"],
                    "heading": chunk["heading"],
                    "text": chunk["text"],
                    "score": max(base, 0.05) + bonus,
                    "sources": ["graph"],
                }
            else:
                item["score"] = base + bonus + 0.15
                if "graph" not in item["sources"]:
                    item["sources"].append("graph")
    ranked = sorted(evidence.values(), key=lambda item: (-item["score"], item["chunk_id"]))[:max_chunks]
    for item in ranked:
        item["score"] = round(item["score"], 4)
    result["evidence"] = ranked
    return result
