"""Graph store: plain Python dicts plus JSON persistence.

Layout of data:
  documents      doc_id -> {id, path, sha256, extractor, chunks}
  doc_entities   doc_id -> [{name, type, chunk_ids}]
  doc_relations  doc_id -> [{source, type, target, chunk_id, evidence}]
  nodes          node_id -> {id, name, type, aliases, chunks, mentions}
  edges          "source|TYPE|target" -> {key, source, target, type, weight, chunks, evidence}
  communities    louvain result
  summaries      community id -> summary

Nodes and edges are folded from the per-document records. Adding or removing
one document only re-folds the aggregates; unchanged documents are never
re-extracted.
"""

import json
import os

from graphrag.textutil import normalize_name, slugify

STORE_VERSION = 1


def fresh_store(seed=42):
    return {
        "version": STORE_VERSION,
        "seed": seed,
        "documents": {},
        "doc_entities": {},
        "doc_relations": {},
        "nodes": {},
        "edges": {},
        "communities": {},
        "summaries": {},
    }


class GraphStore:
    def __init__(self, data=None, path=None):
        self.path = path
        self.data = data if data is not None else fresh_store()
        self._adj = None
        self._out_edges = None

    @classmethod
    def load(cls, path):
        if not os.path.exists(path):
            return cls(path=path)
        with open(path, "r", encoding="utf-8") as handle:
            data = json.load(handle)
        store = cls(data=data, path=path)
        store.recompute()
        return store

    def save(self, path=None):
        target = path or self.path
        if not target:
            raise ValueError("no store path given")
        folder = os.path.dirname(os.path.abspath(target))
        os.makedirs(folder, exist_ok=True)
        tmp = target + ".tmp"
        with open(tmp, "w", encoding="utf-8") as handle:
            json.dump(self.data, handle, indent=2, sort_keys=True, ensure_ascii=False)
            handle.write("\n")
        os.replace(tmp, target)

    def invalidate(self):
        self._adj = None
        self._out_edges = None

    # ---- documents -------------------------------------------------------

    def document_sha(self, doc_id):
        document = self.data["documents"].get(doc_id)
        if not document:
            return None
        return document.get("sha256")

    def add_document(self, doc_id, sha256, chunks, entity_records, relation_records, extractor, source_path=""):
        self.data["documents"][doc_id] = {
            "id": doc_id,
            "path": source_path,
            "sha256": sha256,
            "extractor": extractor,
            "chunks": chunks,
        }
        self.data["doc_entities"][doc_id] = entity_records
        self.data["doc_relations"][doc_id] = relation_records
        self.data["communities"] = {}
        self.data["summaries"] = {}
        self.recompute()

    def remove_document(self, doc_id):
        existed = doc_id in self.data["documents"]
        self.data["documents"].pop(doc_id, None)
        self.data["doc_entities"].pop(doc_id, None)
        self.data["doc_relations"].pop(doc_id, None)
        if existed:
            self.data["communities"] = {}
            self.data["summaries"] = {}
            self.recompute()
        return existed

    def recompute(self):
        nodes = {}
        name_counts = {}
        edges = {}

        def ensure_node(name, entity_type="entity"):
            node_id = slugify(name)
            if not name or node_id == "node":
                return None
            node = nodes.get(node_id)
            if node is None:
                node = {
                    "id": node_id,
                    "name": name,
                    "type": entity_type or "entity",
                    "aliases": [],
                    "chunks": [],
                    "mentions": 0,
                }
                nodes[node_id] = node
            elif (entity_type or "entity") != "entity" and node["type"] == "entity":
                node["type"] = entity_type
            counts = name_counts.setdefault(node_id, {})
            counts[name] = counts.get(name, 0) + 1
            return node

        for doc_id in sorted(self.data.get("doc_entities", {})):
            for record in self.data["doc_entities"][doc_id]:
                name = (record.get("name") or "").strip()
                if not name:
                    continue
                node = ensure_node(name, record.get("type"))
                if node is None:
                    continue
                for chunk_id in record.get("chunk_ids", []):
                    if chunk_id not in node["chunks"]:
                        node["chunks"].append(chunk_id)
                node["mentions"] += max(1, len(record.get("chunk_ids", [])))

        doc_relations = self.data.get("doc_relations", {})
        for doc_id in sorted(doc_relations):
            for record in doc_relations[doc_id]:
                source = (record.get("source") or "").strip()
                target = (record.get("target") or "").strip()
                if not source or not target:
                    continue
                source_node = ensure_node(source)
                target_node = ensure_node(target)
                if source_node is None or target_node is None:
                    continue
                if source_node["id"] == target_node["id"]:
                    continue
                rel_type = record.get("type") or "RELATED_TO"
                key = "%s|%s|%s" % (source_node["id"], rel_type, target_node["id"])
                edge = edges.get(key)
                if edge is None:
                    edge = {
                        "key": key,
                        "source": source_node["id"],
                        "target": target_node["id"],
                        "type": rel_type,
                        "weight": 0,
                        "chunks": [],
                        "evidence": [],
                    }
                    edges[key] = edge
                edge["weight"] += 1
                chunk_id = record.get("chunk_id")
                if chunk_id and chunk_id not in edge["chunks"]:
                    edge["chunks"].append(chunk_id)
                evidence = (record.get("evidence") or "").strip()
                if evidence and evidence not in edge["evidence"] and len(edge["evidence"]) < 5:
                    edge["evidence"].append(evidence)

        for node_id, node in nodes.items():
            counts = name_counts.get(node_id, {})
            if counts:
                canonical = sorted(counts.items(), key=lambda item: (-item[1], item[0]))[0][0]
                node["name"] = canonical
                node["aliases"] = sorted(name for name in counts if name != canonical)
            node["chunks"] = sorted(set(node["chunks"]))

        self.data["nodes"] = nodes
        self.data["edges"] = edges
        self.invalidate()

    # ---- queries ---------------------------------------------------------

    def all_chunks(self):
        chunks = []
        for doc_id in sorted(self.data["documents"]):
            chunks.extend(self.data["documents"][doc_id]["chunks"])
        return chunks

    def chunk_by_id(self, chunk_id):
        doc_id = chunk_id.split("#", 1)[0]
        document = self.data["documents"].get(doc_id)
        if not document:
            return None
        for chunk in document["chunks"]:
            if chunk["id"] == chunk_id:
                return chunk
        return None

    def adjacency(self):
        if self._adj is not None:
            return self._adj
        adj = {node_id: {} for node_id in self.data["nodes"]}
        for edge in self.data["edges"].values():
            source = edge["source"]
            target = edge["target"]
            weight = float(edge["weight"])
            adj.setdefault(source, {})
            adj.setdefault(target, {})
            adj[source][target] = adj[source].get(target, 0.0) + weight
            adj[target][source] = adj[target].get(source, 0.0) + weight
        self._adj = adj
        return adj

    def out_edges(self):
        if self._out_edges is not None:
            return self._out_edges
        mapping = {node_id: [] for node_id in self.data["nodes"]}
        for key in sorted(self.data["edges"]):
            edge = self.data["edges"][key]
            mapping.setdefault(edge["source"], []).append(key)
            mapping.setdefault(edge["target"], []).append(key)
        self._out_edges = mapping
        return mapping

    def degree(self, node_id):
        adj = self.adjacency()
        return sum(adj.get(node_id, {}).values())

    def neighbors(self, node_id):
        adj = self.adjacency()
        return sorted(adj.get(node_id, {}).keys())

    def stats(self):
        total_chunks = sum(len(doc["chunks"]) for doc in self.data["documents"].values())
        return {
            "documents": len(self.data["documents"]),
            "chunks": total_chunks,
            "nodes": len(self.data["nodes"]),
            "edges": len(self.data["edges"]),
            "communities": len(self.data.get("communities", {}).get("members", {})),
            "summaries": len(self.data.get("summaries", {})),
        }

    def find_paths(self, seed_ids, max_hops=2, max_paths=8):
        """Breadth-first paths from seeds. Deterministic. Returns list of dicts."""
        out_edges = self.out_edges()
        nodes = self.data["nodes"]
        edges = self.data["edges"]
        paths = []
        seen_states = set()
        queue = []
        for seed in seed_ids:
            if seed not in nodes:
                continue
            queue.append((seed, [seed], []))
            seen_states.add((seed, "seed"))
        head = 0
        while head < len(queue):
            current, node_path, edge_path = queue[head]
            head += 1
            depth = len(edge_path)
            if depth >= max_hops:
                continue
            candidates = []
            for key in out_edges.get(current, []):
                edge = edges[key]
                other = edge["target"] if edge["source"] == current else edge["source"]
                if other in node_path:
                    continue
                candidates.append((-edge["weight"], nodes[other]["name"].lower(), key, other))
            candidates.sort()
            for neg_weight, other_name, key, other in candidates:
                edge = edges[key]
                forward = edge["source"] == current
                new_nodes = node_path + [other]
                new_edges = edge_path + [key]
                # key on the edge sequence so parallel relation types both appear
                state = tuple(new_edges)
                if state in seen_states:
                    continue
                seen_states.add(state)
                queue.append((other, new_nodes, new_edges))
                if len(paths) < max_paths * 4:
                    paths.append({"node_ids": new_nodes, "edge_keys": new_edges})

        results = []
        for item in paths:
            node_ids = item["node_ids"]
            path_edges = []
            path_chunks = []
            pieces = [nodes[node_ids[0]]["name"]]
            for index, key in enumerate(item["edge_keys"]):
                edge = edges[key]
                previous = node_ids[index]
                following = node_ids[index + 1]
                forward = edge["source"] == previous and edge["target"] == following
                path_edges.append(
                    {
                        "key": key,
                        "source": edge["source"],
                        "target": edge["target"],
                        "type": edge["type"],
                        "forward": forward,
                        "weight": edge["weight"],
                        "chunks": list(edge["chunks"]),
                    }
                )
                for chunk_id in edge["chunks"]:
                    if chunk_id not in path_chunks:
                        path_chunks.append(chunk_id)
                if forward:
                    pieces.append("-[%s]->" % edge["type"])
                else:
                    pieces.append("<-[%s]-" % edge["type"])
                pieces.append(nodes[following]["name"])
            text = " ".join(pieces)
            results.append(
                {
                    "hops": len(path_edges),
                    "node_ids": node_ids,
                    "node_names": [nodes[node_id]["name"] for node_id in node_ids],
                    "edges": path_edges,
                    "chunks": path_chunks,
                    "text": text,
                }
            )
        return results[:max_paths]
