import json
import os
import tempfile
import unittest

from graphrag.graph import GraphStore, fresh_store
from graphrag.textutil import sha256_text


def add_doc(store, doc_id, chunks, entities, relations):
    store.add_document(
        doc_id,
        sha256_text(doc_id + json.dumps(chunks)),
        chunks,
        entities,
        relations,
        extractor="offline-rules",
        source_path=doc_id + ".md",
    )


class GraphStoreTest(unittest.TestCase):
    def test_merges_repeated_entities_and_relations(self):
        store = GraphStore()
        add_doc(
            store,
            "a",
            [{"id": "a#0000", "doc_id": "a", "index": 0, "heading": "A", "text": "Helios uses Orbit."}],
            [{"name": "Helios", "type": "entity", "chunk_ids": ["a#0000"]}, {"name": "Orbit", "type": "entity", "chunk_ids": ["a#0000"]}],
            [{"source": "Helios", "type": "USES", "target": "Orbit", "chunk_id": "a#0000", "evidence": "Helios uses Orbit."}],
        )
        add_doc(
            store,
            "b",
            [
                {"id": "b#0000", "doc_id": "b", "index": 0, "heading": "B", "text": "Helios uses Orbit daily."},
                {"id": "b#0001", "doc_id": "b", "index": 1, "heading": "B", "text": "Orbit is a queue."},
            ],
            [{"name": "helios", "type": "entity", "chunk_ids": ["b#0000"]}, {"name": "Orbit", "type": "service", "chunk_ids": ["b#0000"]}],
            [{"source": "helios", "type": "USES", "target": "Orbit", "chunk_id": "b#0000", "evidence": "Helios uses Orbit daily."}],
        )
        self.assertEqual(len(store.data["nodes"]), 2)
        helios = store.data["nodes"]["helios"]
        self.assertEqual(helios["chunks"], ["a#0000", "b#0000"])
        self.assertEqual(helios["mentions"], 2)
        orbit = store.data["nodes"]["orbit"]
        self.assertEqual(orbit["type"], "service")
        edge = store.data["edges"]["helios|USES|orbit"]
        self.assertEqual(edge["weight"], 2)
        self.assertEqual(edge["chunks"], ["a#0000", "b#0000"])
        self.assertEqual(len(edge["evidence"]), 2)

    def test_self_loops_are_ignored(self):
        store = GraphStore()
        add_doc(
            store,
            "a",
            [{"id": "a#0000", "doc_id": "a", "index": 0, "heading": "", "text": "Helios uses helios."}],
            [],
            [{"source": "Helios", "type": "USES", "target": "helios", "chunk_id": "a#0000", "evidence": ""}],
        )
        self.assertEqual(store.data["edges"], {})
        self.assertEqual(len(store.data["nodes"]), 1)

    def test_save_and_load_roundtrip(self):
        store = GraphStore()
        store.data["seed"] = 7
        add_doc(
            store,
            "a",
            [{"id": "a#0000", "doc_id": "a", "index": 0, "heading": "", "text": "Mira uses Onyx."}],
            [{"name": "Mira", "type": "entity", "chunk_ids": ["a#0000"]}, {"name": "Onyx", "type": "entity", "chunk_ids": ["a#0000"]}],
            [{"source": "Mira", "type": "USES", "target": "Onyx", "chunk_id": "a#0000", "evidence": "Mira uses Onyx."}],
        )
        with tempfile.TemporaryDirectory() as tmp:
            path = os.path.join(tmp, "store.json")
            store.save(path)
            with open(path, "r", encoding="utf-8") as handle:
                first = json.load(handle)
            loaded = GraphStore.load(path)
            loaded.save(path)
            with open(path, "r", encoding="utf-8") as handle:
                second = json.load(handle)
        self.assertEqual(first, second)
        self.assertEqual(loaded.data["seed"], 7)
        self.assertEqual(loaded.stats()["nodes"], 2)
        self.assertEqual(loaded.stats()["chunks"], 1)

    def test_remove_document_recomputes(self):
        store = GraphStore()
        add_doc(
            store,
            "a",
            [{"id": "a#0000", "doc_id": "a", "index": 0, "heading": "", "text": "Helios uses Orbit."}],
            [{"name": "Helios", "type": "entity", "chunk_ids": ["a#0000"]}, {"name": "Orbit", "type": "entity", "chunk_ids": ["a#0000"]}],
            [{"source": "Helios", "type": "USES", "target": "Orbit", "chunk_id": "a#0000", "evidence": "Helios uses Orbit."}],
        )
        add_doc(
            store,
            "b",
            [{"id": "b#0000", "doc_id": "b", "index": 0, "heading": "", "text": "Sable issues tokens."}],
            [{"name": "Sable", "type": "entity", "chunk_ids": ["b#0000"]}],
            [],
        )
        self.assertTrue(store.remove_document("b"))
        self.assertFalse(store.remove_document("b"))
        self.assertNotIn("sable", store.data["nodes"])
        self.assertEqual(set(store.data["nodes"].keys()), {"helios", "orbit"})

    def test_find_paths(self):
        store = GraphStore()
        chunks_a = [{"id": "a#0000", "doc_id": "a", "index": 0, "heading": "", "text": "Helios uses Orbit."}]
        chunks_b = [{"id": "b#0000", "doc_id": "b", "index": 0, "heading": "", "text": "Orbit depends on Sable."}]
        add_doc(
            store,
            "a",
            chunks_a,
            [{"name": "Helios", "type": "entity", "chunk_ids": ["a#0000"]}, {"name": "Orbit", "type": "entity", "chunk_ids": ["a#0000"]}],
            [{"source": "Helios", "type": "USES", "target": "Orbit", "chunk_id": "a#0000", "evidence": "Helios uses Orbit."}],
        )
        add_doc(
            store,
            "b",
            chunks_b,
            [{"name": "Orbit", "type": "entity", "chunk_ids": ["b#0000"]}, {"name": "Sable", "type": "entity", "chunk_ids": ["b#0000"]}],
            [{"source": "Orbit", "type": "DEPENDS_ON", "target": "Sable", "chunk_id": "b#0000", "evidence": "Orbit depends on Sable."}],
        )
        paths = store.find_paths(["helios"], max_hops=2, max_paths=10)
        two_hop = [path for path in paths if path["hops"] == 2]
        self.assertEqual(len(two_hop), 1)
        self.assertEqual(two_hop[0]["node_names"], ["Helios", "Orbit", "Sable"])
        self.assertEqual(two_hop[0]["chunks"], ["a#0000", "b#0000"])
        self.assertIn("-[USES]->", two_hop[0]["text"])
        self.assertIn("-[DEPENDS_ON]->", two_hop[0]["text"])

    def test_parallel_relation_types_are_separate_paths(self):
        store = GraphStore()
        add_doc(
            store,
            "a",
            [{"id": "a#0000", "doc_id": "a", "index": 0, "heading": "", "text": "Priya Nair maintains Sable. Priya Nair leads Sable."}],
            [
                {"name": "Priya Nair", "type": "entity", "chunk_ids": ["a#0000"]},
                {"name": "Sable", "type": "entity", "chunk_ids": ["a#0000"]},
            ],
            [
                {"source": "Priya Nair", "type": "MAINTAINS", "target": "Sable", "chunk_id": "a#0000", "evidence": ""},
                {"source": "Priya Nair", "type": "LEADS", "target": "Sable", "chunk_id": "a#0000", "evidence": ""},
            ],
        )
        paths = store.find_paths(["sable"], max_hops=1, max_paths=10)
        types = sorted(path["edges"][0]["type"] for path in paths)
        self.assertEqual(types, ["LEADS", "MAINTAINS"])

    def test_fresh_store_shape(self):
        data = fresh_store(99)
        self.assertEqual(data["seed"], 99)
        self.assertEqual(data["nodes"], {})
        self.assertEqual(data["summaries"], {})


if __name__ == "__main__":
    unittest.main()
