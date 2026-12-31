import json
import os
import tempfile
import unittest

from graphrag.eval import load_gold, run_comparison, run_eval, score_answer, summarize_scores
from graphrag.pipeline import ingest_corpus

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
CORPUS = os.path.join(ROOT, "corpus")
GOLD = os.path.join(ROOT, "eval", "gold.jsonl")

ITEM = {
    "id": "q",
    "type": "multi-hop",
    "question": "Which company employs the engineer who maintains Orbit?",
    "answer_contains": ["Kestrel Labs"],
    "gold_chunks": ["orbit#0000", "people#0000"],
}


class ScoreTest(unittest.TestCase):
    def test_correct_with_exact_evidence(self):
        result = {"answer": "Kestrel Labs employs Tessa Ward and Priya Nair.", "abstained": False, "citations": ["people#0000", "orbit#0000"]}
        row = score_answer(ITEM, result)
        self.assertTrue(row["correct"])
        self.assertTrue(row["evidence_complete"])
        self.assertTrue(row["contains_answer"])
        self.assertEqual(row["evidence_recall"], 1.0)

    def test_missing_gold_chunk_is_not_correct(self):
        result = {"answer": "Kestrel Labs employs Tessa Ward.", "abstained": False, "citations": ["orbit#0000"]}
        row = score_answer(ITEM, result)
        self.assertFalse(row["correct"])
        self.assertFalse(row["evidence_complete"])
        self.assertEqual(row["evidence_recall"], 0.5)

    def test_wrong_answer_text_is_not_correct(self):
        result = {"answer": "Orbit is a message queue.", "abstained": False, "citations": ["orbit#0000", "people#0000"]}
        row = score_answer(ITEM, result)
        self.assertFalse(row["correct"])
        self.assertTrue(row["evidence_complete"])
        self.assertFalse(row["contains_answer"])

    def test_abstain_is_not_correct(self):
        result = {"answer": "I cannot answer from the corpus evidence.", "abstained": True, "citations": []}
        row = score_answer(ITEM, result)
        self.assertFalse(row["correct"])
        self.assertFalse(row["answered"])
        self.assertEqual(row["evidence_recall"], 0.0)

    def test_summarize_scores_by_type(self):
        rows = [
            {"type": "single-hop", "correct": True, "evidence_complete": True, "contains_answer": True, "answered": True, "evidence_recall": 1.0, "latency_ms": 2.0, "tokens": {"prompt": 0, "completion": 0}},
            {"type": "multi-hop", "correct": False, "evidence_complete": False, "contains_answer": True, "answered": True, "evidence_recall": 0.5, "latency_ms": 4.0, "tokens": {"prompt": 0, "completion": 0}},
        ]
        summary = summarize_scores(rows)
        self.assertEqual(summary["n"], 2)
        self.assertEqual(summary["accuracy"], 0.5)
        self.assertEqual(summary["by_type"]["single-hop"]["accuracy"], 1.0)
        self.assertEqual(summary["by_type"]["multi-hop"]["accuracy"], 0.0)
        self.assertEqual(summary["mean_latency_ms"], 3.0)


class GoldFileTest(unittest.TestCase):
    def test_shipped_gold_set(self):
        items = load_gold(GOLD)
        self.assertGreaterEqual(len(items), 10)
        self.assertLessEqual(len(items), 20)
        ids = [item["id"] for item in items]
        self.assertEqual(len(ids), len(set(ids)))
        types = {item["type"] for item in items}
        self.assertEqual(types, {"single-hop", "multi-hop"})
        json.dumps(items)

    def test_bad_gold_lines_raise(self):
        with tempfile.TemporaryDirectory() as tmp:
            path = os.path.join(tmp, "gold.jsonl")
            with open(path, "w", encoding="utf-8") as handle:
                handle.write('{"id": "x", "question": "q"}\n')
            with self.assertRaises(ValueError):
                load_gold(path)
            with open(path, "w", encoding="utf-8") as handle:
                handle.write("not json\n")
            with self.assertRaises(ValueError):
                load_gold(path)
            with open(path, "w", encoding="utf-8") as handle:
                handle.write("")
            with self.assertRaises(ValueError):
                load_gold(path)


class ComparisonTest(unittest.TestCase):
    def test_fixture_comparison_graph_beats_no_graph(self):
        with tempfile.TemporaryDirectory() as tmp:
            store_path = os.path.join(tmp, "store.json")
            ingest_corpus(CORPUS, store_path)
            report = run_comparison(store_path, GOLD)
            graph = report["graph"]["aggregate"]
            no_graph = report["no_graph"]["aggregate"]
            self.assertEqual(graph["n"], 18)
            self.assertEqual(graph["accuracy"], 1.0)
            self.assertEqual(graph["exact_evidence_rate"], 1.0)
            self.assertLess(no_graph["accuracy"], graph["accuracy"])
            self.assertAlmostEqual(no_graph["accuracy"], 12.0 / 18.0, places=3)
            self.assertEqual(no_graph["accuracy"], no_graph["exact_evidence_rate"])
            self.assertEqual(graph["by_type"]["multi-hop"]["accuracy"], 1.0)
            self.assertEqual(no_graph["by_type"]["multi-hop"]["accuracy"], 0.0)
            self.assertEqual(graph["by_type"]["single-hop"]["accuracy"], 1.0)
            self.assertEqual(no_graph["by_type"]["single-hop"]["accuracy"], 1.0)

            again = run_eval(store_path, GOLD, use_graph=True)
            first_rows = [{k: v for k, v in row.items() if k != "latency_ms"} for row in report["graph"]["rows"]]
            second_rows = [{k: v for k, v in row.items() if k != "latency_ms"} for row in again["rows"]]
            self.assertEqual(first_rows, second_rows)


if __name__ == "__main__":
    unittest.main()
