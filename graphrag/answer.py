"""Answer generation with citations. No answer without evidence."""

import re
import time

from graphrag.retrieve import retrieve
from graphrag.textutil import content_words, split_sentences, term_matches, tokenize

ABSTAIN_TEXT = "I cannot answer from the corpus evidence."

ANSWER_SYSTEM = (
    "You answer a question from evidence only. Reply in one short sentence. "
    "Cite every source chunk you use by its id in square brackets, for example [doc#0000]. "
    "If the evidence does not answer the question, reply exactly: INSUFFICIENT EVIDENCE."
)

CITATION_RE = re.compile(r"\[([A-Za-z0-9_.\-]+#\d+)\]")


def _named_in(sentence_lower, name):
    lowered = name.lower()
    if len(lowered) < 3:
        return False
    pattern = r"(?<![a-z0-9])" + re.escape(lowered) + r"(?![a-z0-9])"
    return re.search(pattern, sentence_lower) is not None


def _retrieval_summary(retrieval):
    return {
        "seeds": retrieval.get("seed_names", []),
        "vector_hits": [hit["chunk_id"] for hit in retrieval.get("vector_hits", [])],
        "paths": [path["text"] for path in retrieval.get("paths", [])],
        "evidence": [item["chunk_id"] for item in retrieval.get("evidence", [])],
    }


def _abstain(retrieval, mode, started, fallback=None):
    return {
        "answer": ABSTAIN_TEXT,
        "abstained": True,
        "citations": [],
        "paths": [],
        "mode": mode,
        "evidence": retrieval.get("evidence", []),
        "retrieval": _retrieval_summary(retrieval),
        "tokens": {"prompt": 0, "completion": 0, "estimated": False},
        "latency_ms": round((time.perf_counter() - started) * 1000.0, 1),
        "fallback": fallback,
    }


def offline_answer(store, query, retrieval, started):
    query_terms = content_words(query)
    evidence = retrieval.get("evidence", [])
    if not evidence or not query_terms:
        return _abstain(retrieval, "offline-extractive", started)

    # Graph focus: the endpoint of a relevant path is the usual answer of a
    # multi-hop question. The chunk that supports the last hop is preferred.
    endpoint_names = []
    intermediate_names = []
    last_hop_chunks = set()
    last_edge_terms = []
    if retrieval.get("use_graph"):
        for path in retrieval.get("paths", []):
            names = path.get("node_names", [])
            if len(names) >= 2 and names[-1] not in endpoint_names:
                endpoint_names.append(names[-1])
            for name in names[1:-1]:
                if name not in endpoint_names and name not in intermediate_names:
                    intermediate_names.append(name)
        for path in retrieval.get("focus_paths", []):
            edges = path.get("edges", [])
            if edges:
                for chunk_id in edges[-1].get("chunks", []):
                    last_hop_chunks.add(chunk_id)
                for token in edges[-1].get("type", "").lower().split("_"):
                    if token and token not in last_edge_terms:
                        last_edge_terms.append(token)

    candidates = []
    for rank, item in enumerate(evidence):
        for s_index, sentence in enumerate(split_sentences(item["text"])):
            words = tokenize(sentence)
            matched = set()
            for term in query_terms:
                if any(term_matches(term, word) for word in words):
                    matched.add(term)
            if not matched:
                continue
            sentence_lower = sentence.lower()
            graph_bonus = 0.0
            if retrieval.get("use_graph"):
                if any(_named_in(sentence_lower, name) for name in endpoint_names):
                    graph_bonus = 2.5
                elif any(_named_in(sentence_lower, name) for name in intermediate_names):
                    graph_bonus = 0.5
                if item["chunk_id"] in last_hop_chunks:
                    graph_bonus += 0.75
                if any(term_matches(term, word) for term in last_edge_terms for word in words):
                    graph_bonus += 1.0
            total = float(len(matched)) + graph_bonus
            candidates.append((total, rank, s_index, sentence, item))
    if not candidates:
        return _abstain(retrieval, "offline-extractive", started)

    candidates.sort(key=lambda item: (-item[0], item[1], item[2]))
    best = candidates[0]
    sentence = best[3]
    chunk_item = best[4]
    sentence_lower = sentence.lower()

    citations = [chunk_item["chunk_id"]]
    paths_used = []
    if retrieval.get("use_graph"):
        for path in retrieval.get("paths", []):
            shares_chunk = any(chunk_id in citations for chunk_id in path.get("chunks", []))
            names_sentence = any(_named_in(sentence_lower, name) for name in path.get("node_names", []))
            if not shares_chunk and not names_sentence:
                continue
            paths_used.append(path["text"])
            for chunk_id in path.get("chunks", []):
                if chunk_id not in citations and store.chunk_by_id(chunk_id) is not None:
                    citations.append(chunk_id)

    return {
        "answer": sentence,
        "abstained": False,
        "citations": citations,
        "paths": paths_used,
        "mode": "offline-extractive",
        "evidence": evidence,
        "retrieval": _retrieval_summary(retrieval),
        "tokens": {"prompt": 0, "completion": 0, "estimated": False},
        "latency_ms": round((time.perf_counter() - started) * 1000.0, 1),
        "fallback": None,
    }


def _build_llm_prompt(query, retrieval):
    lines = ["Question: " + query, "Evidence chunks:"]
    for item in retrieval.get("evidence", []):
        text = item["text"].replace("\n", " ")
        if len(text) > 360:
            text = text[:360].rsplit(" ", 1)[0] + " ..."
        lines.append("[%s] %s" % (item["chunk_id"], text))
    paths = retrieval.get("paths", [])
    if paths:
        lines.append("Graph paths:")
        for path in paths[:6]:
            chunk_note = ", ".join(path.get("chunks", []))
            lines.append("- %s (%s)" % (path["text"], chunk_note))
    lines.append("Answer:")
    return "\n".join(lines)


def llm_answer(store, query, retrieval, client, started, max_tokens=120):
    evidence_ids = [item["chunk_id"] for item in retrieval.get("evidence", [])]
    if not evidence_ids:
        return _abstain(retrieval, "llm", started)
    user = _build_llm_prompt(query, retrieval)
    try:
        reply = client.chat(ANSWER_SYSTEM, user, max_tokens=max_tokens)
    except Exception as error:
        return offline_answer(store, query, retrieval, started)
    content = " ".join((reply["content"] or "").split())
    tokens = {
        "prompt": reply["prompt_tokens"],
        "completion": reply["completion_tokens"],
        "estimated": reply["estimated_tokens"],
    }
    if not content:
        result = offline_answer(store, query, retrieval, started)
        result["fallback"] = "empty model reply"
        return result
    if "INSUFFICIENT EVIDENCE" in content.upper():
        result = _abstain(retrieval, "llm", started)
        result["tokens"] = tokens
        result["latency_ms"] = round((time.perf_counter() - started) * 1000.0, 1)
        return result
    citations = []
    for match in CITATION_RE.findall(content):
        if match in evidence_ids and match not in citations:
            citations.append(match)
    if not citations:
        result = offline_answer(store, query, retrieval, started)
        result["fallback"] = "model reply had no valid chunk citation"
        result["tokens"] = tokens
        return result
    answer_text = CITATION_RE.sub("", content)
    answer_text = re.sub(r"\s+([.,;:])", r"\1", answer_text)
    answer_text = " ".join(answer_text.split()).strip()
    paths_used = []
    lowered = answer_text.lower()
    for path in retrieval.get("paths", []):
        if any(chunk_id in citations for chunk_id in path.get("chunks", [])) or any(
            _named_in(lowered, name) for name in path.get("node_names", [])
        ):
            paths_used.append(path["text"])
    return {
        "answer": answer_text,
        "abstained": False,
        "citations": citations,
        "paths": paths_used,
        "mode": "llm",
        "model": reply["model"],
        "evidence": retrieval.get("evidence", []),
        "retrieval": _retrieval_summary(retrieval),
        "tokens": tokens,
        "latency_ms": round((time.perf_counter() - started) * 1000.0, 1),
        "fallback": None,
    }


def answer_question(store, query, mode="offline", client=None, k_chunks=4, hops=2, max_chunks=4, use_graph=True, max_tokens=120):
    started = time.perf_counter()
    retrieval = retrieve(
        store,
        query,
        k_chunks=k_chunks,
        hops=hops,
        max_chunks=max_chunks,
        use_graph=use_graph,
    )
    if mode == "llm" and client is not None:
        return llm_answer(store, query, retrieval, client, started, max_tokens=max_tokens)
    return offline_answer(store, query, retrieval, started)
