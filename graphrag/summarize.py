"""Community summaries: offline template or small local LLM prompt."""

from graphrag.textutil import estimate_tokens

SUMMARY_SYSTEM = (
    "You summarize one community of a knowledge graph in two short sentences. "
    "Use only the given entities, relations and source ids. Do not add facts that are not listed. "
    "Mention the most connected entity first."
)


def _internal_edges(store, member_set):
    edges = []
    for key in sorted(store.data["edges"]):
        edge = store.data["edges"][key]
        if edge["source"] in member_set and edge["target"] in member_set:
            edges.append(edge)
    return edges


def _community_material(store, cid, member_ids):
    nodes = store.data["nodes"]
    member_set = set(member_ids)
    ordered_members = sorted(member_ids, key=lambda node_id: (-store.degree(node_id), nodes[node_id]["name"].lower()))
    names = [nodes[node_id]["name"] for node_id in ordered_members]
    edges = _internal_edges(store, member_set)
    edge_lines = []
    chunks = []
    for edge in edges:
        source_name = nodes[edge["source"]]["name"]
        target_name = nodes[edge["target"]]["name"]
        edge_lines.append("%s -[%s]-> %s" % (source_name, edge["type"], target_name))
        for chunk_id in edge["chunks"]:
            if chunk_id not in chunks:
                chunks.append(chunk_id)
    if not chunks:
        for node_id in ordered_members:
            for chunk_id in nodes[node_id]["chunks"]:
                if chunk_id not in chunks:
                    chunks.append(chunk_id)
    chunks = sorted(chunks)[:6]
    return {"cid": cid, "names": names, "edges": edge_lines, "chunks": chunks}


def offline_summary(store, cid, member_ids):
    material = _community_material(store, cid, member_ids)
    names = material["names"]
    lines = ["Community %s has %d entities: %s." % (cid, len(names), ", ".join(names))]
    if material["edges"]:
        shown = material["edges"][:8]
        lines.append("Relations: %s." % "; ".join(shown))
    if material["chunks"]:
        lines.append("Sources: %s." % ", ".join(material["chunks"]))
    return " ".join(lines)


def llm_summary(store, cid, member_ids, client, max_tokens=110):
    material = _community_material(store, cid, member_ids)
    user = (
        "Community %s\nEntities: %s\nRelations: %s\nSources: %s"
        % (
            cid,
            ", ".join(material["names"][:10]),
            "; ".join(material["edges"][:8]) or "none",
            ", ".join(material["chunks"]) or "none",
        )
    )
    reply = client.chat(SUMMARY_SYSTEM, user, max_tokens=max_tokens)
    text = " ".join(reply["content"].split())
    if not text:
        raise ValueError("empty summary from model")
    return text, reply, material


def summarize_store(store, mode="offline", client=None, max_tokens=110):
    communities = store.data.get("communities") or {}
    members = communities.get("members") or {}
    if not members:
        raise ValueError("no communities in the store; run 'graphrag build' first")
    summaries = {}
    report = {
        "communities": len(members),
        "method": "offline-template" if mode == "offline" else "llm",
        "llm_calls": 0,
        "fallbacks": 0,
        "prompt_tokens": 0,
        "completion_tokens": 0,
        "estimated_tokens": False,
        "latency_ms": 0.0,
        "fallback_reasons": [],
    }
    for cid in sorted(members.keys(), key=lambda value: int(value)):
        member_ids = members[cid]
        offline_text = offline_summary(store, cid, member_ids)
        text = offline_text
        method = "offline-template"
        tokens = {"prompt_tokens": estimate_tokens(SUMMARY_SYSTEM), "completion_tokens": estimate_tokens(offline_text)}
        if mode == "llm" and client is not None:
            try:
                text, reply, _ = llm_summary(store, cid, member_ids, client, max_tokens=max_tokens)
                method = "llm"
                report["llm_calls"] += 1
                report["prompt_tokens"] += reply["prompt_tokens"]
                report["completion_tokens"] += reply["completion_tokens"]
                report["latency_ms"] += reply["latency_ms"]
                if reply["estimated_tokens"]:
                    report["estimated_tokens"] = True
                tokens = {"prompt_tokens": reply["prompt_tokens"], "completion_tokens": reply["completion_tokens"]}
            except Exception as error:
                report["fallbacks"] += 1
                report["fallback_reasons"].append("community %s: %s" % (cid, error))
                text = offline_text
                method = "offline-template"
        internal_chunks = []
        for edge_key in sorted(store.data["edges"]):
            edge = store.data["edges"][edge_key]
            if edge["source"] in set(member_ids) and edge["target"] in set(member_ids):
                for chunk_id in edge["chunks"]:
                    if chunk_id not in internal_chunks:
                        internal_chunks.append(chunk_id)
        summaries[cid] = {
            "community": int(cid),
            "text": text,
            "method": method,
            "nodes": member_ids,
            "chunks": sorted(internal_chunks),
            "prompt_tokens": tokens["prompt_tokens"],
            "completion_tokens": tokens["completion_tokens"],
        }
    store.data["summaries"] = summaries
    report["estimated_tokens"] = bool(report["estimated_tokens"])
    report["latency_ms"] = round(report["latency_ms"], 1)
    return report
