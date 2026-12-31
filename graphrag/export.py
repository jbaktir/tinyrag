"""Exports: plain Cypher text (no driver needed), optional NetworkX GEXF, optional Neo4j."""

import os
import re

REPORT_KEYS = ["written", "skipped"]


def to_networkx(store):
    try:
        import networkx as nx
    except ImportError:
        raise RuntimeError("networkx is not installed (pip install networkx)")
    graph = nx.MultiDiGraph()
    for node_id in sorted(store.data["nodes"]):
        node = store.data["nodes"][node_id]
        graph.add_node(
            node_id,
            name=node["name"],
            type=node["type"],
            chunks=",".join(node["chunks"]),
            mentions=node["mentions"],
        )
    for key in sorted(store.data["edges"]):
        edge = store.data["edges"][key]
        graph.add_edge(
            edge["source"],
            edge["target"],
            key=key,
            type=edge["type"],
            weight=edge["weight"],
            chunks=",".join(edge["chunks"]),
        )
    return graph


def export_networkx(store, out_path):
    graph = to_networkx(store)
    import networkx as nx

    simple = nx.DiGraph()
    for node_id, data in graph.nodes(data=True):
        simple.add_node(node_id, **data)
    for source, target, data in graph.edges(data=True):
        if simple.has_edge(source, target):
            existing = simple[source][target]
            existing["type"] = existing["type"] + "|" + data["type"]
            existing["weight"] = existing["weight"] + data["weight"]
        else:
            simple.add_edge(source, target, type=data["type"], weight=data["weight"], chunks=data["chunks"])
    folder = os.path.dirname(os.path.abspath(out_path))
    os.makedirs(folder, exist_ok=True)
    nx.write_gexf(simple, out_path)
    return out_path


def _cypher_string(value):
    return "'" + str(value).replace("\\", "\\\\").replace("'", "\\'") + "'"


def _rel_type(relation):
    cleaned = re.sub(r"[^A-Za-z0-9_]+", "_", relation or "").strip("_").upper()
    if not cleaned:
        return "RELATED_TO"
    if not cleaned[0].isalpha():
        cleaned = "REL_" + cleaned
    return cleaned


def to_cypher(store):
    lines = [
        "// graphrag-from-scratch Neo4j export (one statement per line)",
        "CREATE CONSTRAINT entity_id IF NOT EXISTS FOR (n:Entity) REQUIRE n.id IS UNIQUE;",
    ]
    for node_id in sorted(store.data["nodes"]):
        node = store.data["nodes"][node_id]
        lines.append(
            "MERGE (n:Entity {id: %s}) SET n.name = %s, n.type = %s, n.mentions = %d, n.chunks = %s;"
            % (
                _cypher_string(node["id"]),
                _cypher_string(node["name"]),
                _cypher_string(node["type"]),
                int(node["mentions"]),
                _cypher_string(",".join(node["chunks"])),
            )
        )
    for key in sorted(store.data["edges"]):
        edge = store.data["edges"][key]
        lines.append(
            "MATCH (a:Entity {id: %s}), (b:Entity {id: %s}) MERGE (a)-[r:%s]->(b) SET r.type = %s, r.weight = %d, r.chunks = %s;"
            % (
                _cypher_string(edge["source"]),
                _cypher_string(edge["target"]),
                _rel_type(edge["type"]),
                _cypher_string(edge["type"]),
                int(edge["weight"]),
                _cypher_string(",".join(edge["chunks"])),
            )
        )
    return "\n".join(lines) + "\n"


def export_neo4j(store, uri, user, password):
    try:
        from neo4j import GraphDatabase
    except ImportError:
        raise RuntimeError("neo4j driver is not installed (pip install neo4j)")
    statements = []
    for line in to_cypher(store).splitlines():
        stripped = line.strip()
        if not stripped or stripped.startswith("//"):
            continue
        statements.append(stripped)
    driver = GraphDatabase.driver(uri, auth=(user, password))
    try:
        with driver.session() as session:
            for statement in statements:
                session.run(statement)
    finally:
        driver.close()
    return {"statements": len(statements), "uri": uri}


def export_store(store, out_dir, formats="all"):
    wanted = [item.strip().lower() for item in formats.split(",") if item.strip()]
    if "all" in wanted:
        wanted = ["networkx", "neo4j"]
    report = {"written": [], "skipped": {}}
    os.makedirs(out_dir, exist_ok=True)
    if "networkx" in wanted:
        path = os.path.join(out_dir, "graph.gexf")
        try:
            export_networkx(store, path)
            report["written"].append(path)
        except RuntimeError as error:
            report["skipped"]["networkx"] = str(error)
    if "neo4j" in wanted:
        path = os.path.join(out_dir, "graph.cypher")
        with open(path, "w", encoding="utf-8") as handle:
            handle.write(to_cypher(store))
        report["written"].append(path)
    return report
