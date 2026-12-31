import os
import tempfile
import unittest

from graphrag.answer import ABSTAIN_TEXT, answer_question
from graphrag.embeddings import cosine, embed_text, rank_chunks
from graphrag.graph import GraphStore
from graphrag.pipeline import ingest_corpus
from graphrag.retrieve import retrieve

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
CORPUS = os.path.join(ROOT, "corpus")


class FixtureStoreTest(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.tmp = tempfile.TemporaryDirectory()
        cls.store_path = os.path.join(cls.tmp.name, "store.json")
        ingest_corpus(CORPUS, cls.store_path)
        cls.store = GraphStore.load(cls.store_path)

    @classmethod
    def tearDownClass(cls):
        cls.tmp.cleanup()

    def test_embeddings_are_deterministic_and_normalized(self):
        first = embed_text("Helios uses Orbit")
        second = embed_text("Helios uses Orbit")
        self.assertEqual(first, second)
        self.assertAlmostEqual(cosine(first, first), 1.0, places=6)
        self.assertEqual(cosine(first, embed_text("zzzz qqqq")), 0.0)

    def test_vector_search_finds_relevant_chunk(self):
        hits = rank_chunks("Who wrote the Orbit retry design?", self.store.all_chunks(), top_k=3)
        self.assertTrue(hits)
        self.assertEqual(hits[0]["chunk_id"], "orbit#0001")

    def test_seed_linking(self):
        result = retrieve(self.store, "Which service does Helios depend on for access control?")
        self.assertEqual(result["seed_names"], ["Helios"])
        self.assertTrue(any(path["node_names"][-1] == "Sable" for path in result["paths"]))
        self.assertTrue(result["paths"][0]["text"].startswith("Helios"))

    def test_single_hop_answer_cites_chunk_and_path(self):
        result = answer_question(self.store, "Who maintains Orbit?")
        self.assertFalse(result["abstained"])
        self.assertIn("Tessa Ward", result["answer"])
        self.assertIn("orbit#0000", result["citations"])
        self.assertTrue(result["paths"])
        self.assertIn("Tessa Ward", result["paths"][0])
        evidence_ids = {item["chunk_id"] for item in result["evidence"]}
        for chunk_id in result["citations"]:
            self.assertIn(chunk_id, evidence_ids)

    def test_multi_hop_answer_uses_graph_path(self):
        result = answer_question(self.store, "Which company employs the engineer who maintains Orbit?")
        self.assertFalse(result["abstained"])
        self.assertIn("Kestrel Labs", result["answer"])
        self.assertIn("orbit#0000", result["citations"])
        self.assertIn("people#0000", result["citations"])
        self.assertTrue(any("EMPLOYS" in path for path in result["paths"]))

    def test_no_graph_mode_has_no_paths(self):
        result = answer_question(self.store, "Which company employs the engineer who maintains Orbit?", use_graph=False)
        self.assertEqual(result["paths"], [])
        self.assertEqual(result["retrieval"]["seeds"], [])
        evidence_ids = {item["chunk_id"] for item in result["evidence"]}
        for chunk_id in result["citations"]:
            self.assertIn(chunk_id, evidence_ids)

    def test_off_topic_question_abstains(self):
        result = answer_question(self.store, "What is the capital of France?")
        self.assertTrue(result["abstained"])
        self.assertEqual(result["answer"], ABSTAIN_TEXT)
        self.assertEqual(result["citations"], [])
        self.assertEqual(result["paths"], [])

    def test_offline_answer_is_deterministic(self):
        question = "Which dashboard shows the queue depth of the service maintained by Tessa Ward?"
        first = answer_question(self.store, question)
        second = answer_question(self.store, question)
        first.pop("latency_ms")
        second.pop("latency_ms")
        self.assertEqual(first, second)

    def test_budget_is_respected(self):
        result = answer_question(self.store, "Which region does Orbit run in?", max_chunks=2, k_chunks=3)
        self.assertLessEqual(len(result["evidence"]), 2)
        result = answer_question(self.store, "Which region does Orbit run in?", max_chunks=4, k_chunks=4, use_graph=False)
        self.assertLessEqual(len(result["evidence"]), 4)

    def test_missing_store_documents_abstains(self):
        empty = GraphStore()
        result = answer_question(empty, "Who maintains Orbit?")
        self.assertTrue(result["abstained"])
        self.assertEqual(result["citations"], [])


if __name__ == "__main__":
    unittest.main()
