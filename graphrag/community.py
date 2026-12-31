"""Small Louvain community detection on an undirected weighted graph.

Pure Python, deterministic for a given seed. The adjacency dict is
symmetric: adj[a][b] == adj[b][a] == total weight between a and b.
"""

import random


def _renumber(partition):
    groups = {}
    for node in sorted(partition):
        groups.setdefault(partition[node], []).append(node)
    ordered = sorted(groups.values(), key=lambda members: (-len(members), members[0]))
    assignments = {}
    for cid, members in enumerate(ordered):
        for node in members:
            assignments[node] = cid
    return assignments


def _one_level(adj, resolution, rng, max_passes):
    keys = sorted(adj.keys(), key=lambda key: str(key))
    order = list(keys)
    rng.shuffle(order)
    community = {node: index for index, node in enumerate(keys)}
    degree = {}
    total_m2 = 0.0
    for node in keys:
        # self-loops (adj[node][node]) hold twice the internal weight and
        # must stay in the degree sum, or the total weight shrinks each level.
        weight_sum = sum(adj[node].values())
        degree[node] = weight_sum
        total_m2 += weight_sum
    if total_m2 <= 0.0:
        return community, False
    community_total = {}
    for node in keys:
        cid = community[node]
        community_total[cid] = community_total.get(cid, 0.0) + degree[node]

    moved_any = False
    for _ in range(max_passes):
        improved = False
        for node in order:
            current = community[node]
            weights_to = {}
            for other, weight in adj[node].items():
                if other == node:
                    continue
                cid = community[other]
                weights_to[cid] = weights_to.get(cid, 0.0) + weight
            community_total[current] -= degree[node]
            best_cid = current
            best_gain = weights_to.get(current, 0.0) - resolution * degree[node] * community_total.get(current, 0.0) / total_m2
            for cid in sorted(weights_to.keys()):
                if cid == current:
                    continue
                gain = weights_to[cid] - resolution * degree[node] * community_total.get(cid, 0.0) / total_m2
                if gain > best_gain + 1e-12:
                    best_gain = gain
                    best_cid = cid
            community_total[best_cid] = community_total.get(best_cid, 0.0) + degree[node]
            if best_cid != current:
                community[node] = best_cid
                improved = True
                moved_any = True
        if not improved:
            break
    return community, moved_any


def _aggregate(adj, community):
    groups = {}
    for node, cid in community.items():
        groups.setdefault(cid, [])
    next_adj = {cid: {} for cid in groups}
    for node in sorted(adj.keys(), key=lambda key: str(key)):
        cid_node = community[node]
        for other, weight in adj[node].items():
            cid_other = community[other]
            if cid_node == cid_other:
                # keep internal weight as a self-loop; ordered pairs count twice
                if weight > 0.0:
                    next_adj[cid_node][cid_node] = next_adj[cid_node].get(cid_node, 0.0) + weight
            else:
                next_adj[cid_node][cid_other] = next_adj[cid_node].get(cid_other, 0.0) + weight
    return next_adj


def modularity(adjacency, assignments, resolution=1.0):
    total_m2 = 0.0
    for node in adjacency:
        for other, weight in adjacency[node].items():
            if other == node:
                continue
            total_m2 += weight
    if total_m2 <= 0.0:
        return 0.0
    internal = {}
    total = {}
    for node in adjacency:
        cid = assignments.get(node)
        for other, weight in adjacency[node].items():
            if other == node:
                continue
            total[cid] = total.get(cid, 0.0) + weight
            if assignments.get(other) == cid:
                internal[cid] = internal.get(cid, 0.0) + weight
    q = 0.0
    for cid in total:
        q += internal.get(cid, 0.0) / total_m2 - resolution * (total[cid] / total_m2) ** 2
    return q


def louvain(adjacency, seed=42, resolution=1.0, max_levels=10, max_passes=20):
    rng = random.Random(seed)
    original = sorted(adjacency.keys(), key=lambda key: str(key))
    membership = {node: node for node in original}
    current = {}
    for node in original:
        neighbors = {}
        for other, weight in adjacency[node].items():
            if weight <= 0:
                continue
            if other == node:
                # adjacency self-loops are doubled so they match the degree sum
                neighbors[other] = neighbors.get(other, 0.0) + 2.0 * float(weight)
            else:
                neighbors[other] = neighbors.get(other, 0.0) + float(weight)
        current[node] = neighbors
    levels = 0
    for _ in range(max_levels):
        if not current:
            break
        community, moved = _one_level(current, resolution, rng, max_passes)
        levels += 1
        for node in membership:
            membership[node] = community[membership[node]]
        if not moved:
            break
        current = _aggregate(current, community)
    raw = {}
    for node in original:
        raw[node] = membership[node]
    assignments = _renumber(raw)
    score = modularity(adjacency, assignments, resolution)
    return {"assignments": assignments, "modularity": round(score, 4), "levels": levels}


def detect_communities(store, seed=None, resolution=1.0):
    if seed is None:
        seed = store.data.get("seed", 42)
    adjacency = store.adjacency()
    result = louvain(adjacency, seed=seed, resolution=resolution)
    assignments = result["assignments"]
    members = {}
    for node_id, cid in sorted(assignments.items(), key=lambda item: item[1]):
        members.setdefault(str(cid), []).append(node_id)
    for cid in members:
        members[cid] = sorted(members[cid], key=lambda node_id: store.data["nodes"][node_id]["name"].lower())
    store.data["communities"] = {
        "algorithm": "louvain",
        "seed": seed,
        "resolution": resolution,
        "modularity": result["modularity"],
        "levels": result["levels"],
        "assignments": assignments,
        "members": members,
    }
    store.data["summaries"] = {}
    return store.data["communities"]


def build_communities(store, seed=None, resolution=1.0):
    communities = detect_communities(store, seed=seed, resolution=resolution)
    return {
        "communities": len(communities["members"]),
        "modularity": communities["modularity"],
        "levels": communities["levels"],
        "seed": communities["seed"],
        "resolution": communities["resolution"],
        "sizes": {cid: len(members) for cid, members in communities["members"].items()},
    }
