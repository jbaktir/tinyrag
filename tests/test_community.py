import unittest

from graphrag.community import build_communities, detect_communities, louvain, modularity
from graphrag.graph import GraphStore
from graphrag.summarize import offline_summary, summarize_store


def clique_adjacency(groups, bridge):
    adjacency = {}
    for group in groups:
        for node in group:
            adjacency.setdefault(node, {})
    for group in groups:
        for i in range(len(group)):
            for j in range(i + 1, len(group)):
                a, b = group[i], group[j]
                adjacency[a][b] = 1.0
                adjacency[b][a] = 1.0
    a, b = bridge
    adjacency[a][b] = adjacency[a].get(b, 0.0) + 1.0
    adjacency[b][a] = adjacency[b].get(a, 0.0) + 1.0
    return adjacency


def make_store(groups, bridge):
    store = GraphStore()
    for index, group in enumerate(groups):
        doc_id = "doc%d" % index
        chunk_id = doc_id + "#0000"
        chunk = {"id": chunk_id, "doc_id": doc_id, "index": 0, "heading": "", "text": "group %d" % index}
        doc_entities = [{"name": node.capitalize(), "type": "entity", "chunk_ids": [chunk_id]} for node in group]
        doc_relations = [
            {
                "source": group[i].capitalize(),
                "type": "LINKED",
                "target": group[j].capitalize(),
                "chunk_id": chunk_id,
                "evidence": "group %d" % index,
            }
            for i in range(len(group))
            for j in range(i + 1, len(group))
        ]
        store.add_document(doc_id, "sha%d" % index, [chunk], doc_entities, doc_relations, extractor="test")
    a, b = bridge
    store.add_document(
        "bridge",
        "shabridge",
        [{"id": "bridge#0000", "doc_id": "bridge", "index": 0, "heading": "", "text": "bridge"}],
        [],
        [{"source": a.capitalize(), "type": "BRIDGE", "target": b.capitalize(), "chunk_id": "bridge#0000", "evidence": "bridge"}],
        extractor="test",
    )
    return store


class LouvainTest(unittest.TestCase):
    def test_two_cliques_with_bridge(self):
        groups = [["a1", "a2", "a3", "a4"], ["b1", "b2", "b3", "b4"]]
        adjacency = clique_adjacency(groups, ("a1", "b1"))
        result = louvain(adjacency, seed=42)
        assignments = result["assignments"]
        self.assertEqual(len(set(assignments.values())), 2)
        self.assertEqual(len({assignments[node] for node in groups[0]}), 1)
        self.assertEqual(len({assignments[node] for node in groups[1]}), 1)
        self.assertNotEqual(assignments["a1"], assignments["b1"])
        self.assertGreater(result["modularity"], 0.3)
        self.assertLessEqual(result["modularity"], 1.0)

    def test_deterministic_for_seed(self):
        groups = [["a1", "a2", "a3"], ["b1", "b2", "b3"], ["c1", "c2", "c3"]]
        adjacency = clique_adjacency(groups, ("a2", "b2"))
        adjacency["a3"]["c1"] = 1.0
        adjacency["c1"]["a3"] = 1.0
        adjacency["b3"]["c3"] = 1.0
        adjacency["c3"]["b3"] = 1.0
        first = louvain(adjacency, seed=11)
        second = louvain(adjacency, seed=11)
        self.assertEqual(first, second)

    def test_empty_graph(self):
        result = louvain({}, seed=42)
        self.assertEqual(result["assignments"], {})
        self.assertEqual(result["modularity"], 0.0)

    def test_isolated_node_is_its_own_community(self):
        groups = [["a1", "a2"], ["b1", "b2"]]
        adjacency = clique_adjacency(groups, ("a1", "b1"))
        adjacency["lonely"] = {}
        result = louvain(adjacency, seed=42)
        assignments = result["assignments"]
        self.assertNotEqual(assignments["lonely"], assignments["a1"])
        self.assertNotEqual(assignments["lonely"], assignments["b1"])

    def test_modularity_of_single_community_is_zero(self):
        adjacency = clique_adjacency([["a", "b", "c"]], ("a", "c"))
        self.assertAlmostEqual(modularity(adjacency, {"a": 0, "b": 0, "c": 0}), 0.0, places=6)


class CommunityPipelineTest(unittest.TestCase):
    def test_detect_build_and_summarize(self):
        store = make_store([["alpha", "beta", "gamma"], ["delta", "epsilon", "zeta"]], ("alpha", "delta"))
        store.data["seed"] = 42
        info = build_communities(store)
        self.assertEqual(info["communities"], 2)
        self.assertGreater(info["modularity"], 0.2)
        self.assertEqual(store.data["communities"]["algorithm"], "louvain")
        self.assertEqual(sorted(info["sizes"].values()), [3, 3])

        report = summarize_store(store, mode="offline")
        self.assertEqual(report["communities"], 2)
        self.assertEqual(report["method"], "offline-template")
        self.assertEqual(len(store.data["summaries"]), 2)
        texts = " ".join(summary["text"] for summary in store.data["summaries"].values())
        self.assertIn("Alpha", texts)
        self.assertIn("Delta", texts)
        self.assertIn("Sources:", texts)
        for summary in store.data["summaries"].values():
            self.assertEqual(summary["method"], "offline-template")

    def test_summarize_without_build_fails(self):
        store = GraphStore()
        with self.assertRaises(ValueError):
            summarize_store(store, mode="offline")

    def test_offline_summary_template(self):
        store = make_store([["alpha", "beta"]], ("alpha", "beta"))
        text = offline_summary(store, 0, ["alpha", "beta"])
        self.assertIn("Community 0", text)
        self.assertIn("Alpha -[LINKED]-> Beta", text)
        self.assertIn("doc0#0000", text)


if __name__ == "__main__":
    unittest.main()
