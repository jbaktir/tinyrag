"""Unit tests for the cross-domain PDF benchmark harness (synthetic fixtures only)."""

import os
import sys
import tempfile
import unittest

HERE = os.path.dirname(os.path.abspath(__file__))
SCRIPTS_DIR = os.path.abspath(os.path.join(HERE, "..", "scripts"))
sys.path.insert(0, SCRIPTS_DIR)

import pdfdomains_lib as lib
import chunk_llm


class TestManifestRoundTrip(unittest.TestCase):
    def test_manifest_round_trip(self):
        sample = {
            "corpus": "test",
            "document_count": 1,
            "total_bytes": 123,
            "documents": [
                {
                    "id": "tax_guidance__demo",
                    "use_case": "tax_guidance",
                    "name": "demo",
                    "url": "https://example.org/demo.pdf",
                    "title": "Demo",
                    "publisher": "Test Publisher",
                    "license": "Public domain",
                    "pages": 12,
                    "sha256": "a" * 64,
                    "bytes": 123,
                    "fetch_date": "2026-12-31",
                }
            ],
        }
        with tempfile.TemporaryDirectory() as tmp:
            path = os.path.join(tmp, "manifest.json")
            loaded = lib.manifest_round_trip(sample, path)
        self.assertEqual(loaded, sample)
        self.assertEqual(loaded["documents"][0]["sha256"], "a" * 64)
        self.assertEqual(loaded["document_count"], 1)


class TestChunkIdLinking(unittest.TestCase):
    def test_chunk_id_format_and_split(self):
        value = lib.chunk_id("patents__us8000000", 7)
        self.assertEqual(value, "patents__us8000000#0007")
        doc_id, index = lib.split_chunk_id(value)
        self.assertEqual(doc_id, "patents__us8000000")
        self.assertEqual(index, 7)

    def test_question_labels_link_to_chunks(self):
        chunks = {
            "tax_guidance__demo#0000": {"chunk_id": "tax_guidance__demo#0000", "doc_id": "tax_guidance__demo"},
            "patents__demo#0001": {"chunk_id": "patents__demo#0001", "doc_id": "patents__demo"},
        }
        labels = [chunks["tax_guidance__demo#0000"]["chunk_id"], chunks["patents__demo#0001"]["chunk_id"]]
        for label in labels:
            self.assertIn(label, chunks)

    def test_deterministic_chunker_assigns_chunk_ids(self):
        doc = {"id": "tax_guidance__demo", "use_case": "tax_guidance", "title": "Demo"}
        blocks = [
            {"text": "The standard deduction is $14,600 for single filers in 2025. " * 3, "char_start": 0, "char_end": 200, "page_start": 1, "page_end": 1, "heading": "Deductions"},
            {"text": "The additional standard deduction applies to taxpayers age 65 or older. " * 3, "char_start": 205, "char_end": 400, "page_start": 1, "page_end": 2, "heading": "Deductions"},
        ]
        chunks = chunk_llm.deterministic_chunks(doc, blocks)
        self.assertGreaterEqual(len(chunks), 1)
        for index, chunk in enumerate(chunks):
            self.assertEqual(chunk["id"], "tax_guidance__demo#%04d" % index)
            self.assertTrue(chunk["ground_truth"])
            self.assertTrue(chunk["chunker"].startswith("deterministic_fallback"))
            self.assertLessEqual(chunk["page_start"], chunk["page_end"])


class TestHitRule(unittest.TestCase):
    def setUp(self):
        self.label = {
            "chunk_id": "tax_guidance__demo#0001",
            "doc_id": "tax_guidance__demo",
            "char_start": 100,
            "char_end": 300,
            "text": "The standard deduction for single filers is $14,600.",
            "ground_truth": "The standard deduction for single filers is $14,600.",
        }

    def test_same_chunk_id_hits(self):
        retrieved = dict(self.label)
        self.assertTrue(lib.retrieved_hits_label(retrieved, self.label))

    def test_overlapping_span_in_same_doc_hits(self):
        retrieved = {
            "chunk_id": "tax_guidance__demo#0002",
            "doc_id": "tax_guidance__demo",
            "char_start": 250,
            "char_end": 500,
            "text": "Other text.",
            "ground_truth": "Other.",
        }
        self.assertTrue(lib.retrieved_hits_label(retrieved, self.label))

    def test_contains_ground_truth_span_hits(self):
        retrieved = {
            "chunk_id": "tax_guidance__demo#0009",
            "doc_id": "tax_guidance__demo",
            "char_start": 5000,
            "char_end": 5400,
            "text": "Some intro. The standard deduction for single filers is $14,600. More text.",
            "ground_truth": "Different.",
        }
        self.assertTrue(lib.retrieved_hits_label(retrieved, self.label))

    def test_other_document_does_not_hit(self):
        retrieved = {
            "chunk_id": "patents__demo#0001",
            "doc_id": "patents__demo",
            "char_start": 100,
            "char_end": 300,
            "text": self.label["text"],
            "ground_truth": self.label["ground_truth"],
        }
        self.assertFalse(lib.retrieved_hits_label(retrieved, self.label))


class TestMetrics(unittest.TestCase):
    def test_ranks_and_metrics(self):
        ranks = [1, 2, 4, 0]  # 0 = miss in top 5
        stats = lib.summarize_ranks(ranks, 6)
        self.assertEqual(stats["n"], 4)
        self.assertEqual(stats["hits"], 3)
        self.assertAlmostEqual(stats["recall@1"], 0.25)
        self.assertAlmostEqual(stats["recall@3"], 0.5)
        self.assertAlmostEqual(stats["recall@5"], 0.75)
        self.assertAlmostEqual(stats["mrr"], (1.0 + 0.5 + 0.25 + 0.0) / 4.0, places=4)
        # mean rank counts miss as k+1 = 6
        self.assertAlmostEqual(stats["mean_first_rank"], (1 + 2 + 4 + 6) / 4.0, places=4)

    def test_cross_domain_needs_both_labels(self):
        first = {"chunk_id": "a#0000", "doc_id": "a", "char_start": 0, "char_end": 10, "text": "alpha", "ground_truth": "alpha"}
        second = {"chunk_id": "b#0000", "doc_id": "b", "char_start": 0, "char_end": 10, "text": "beta", "ground_truth": "beta"}
        chunk_map = {"a#0000": first, "b#0000": second}
        rank, per_label = lib.find_first_hit_rank(["a#0000", "b#0000"], [first, second], chunk_map)
        self.assertEqual(rank, 2)
        self.assertEqual(per_label, [1, 2])
        rank, _ = lib.find_first_hit_rank(["a#0000", "c#0000"], [first, second], chunk_map)
        self.assertEqual(rank, 0)

    def test_first_hit_rank_single_label(self):
        label = {"chunk_id": "a#0001", "doc_id": "a", "char_start": 100, "char_end": 200, "text": "x", "ground_truth": "x"}
        other = {"chunk_id": "a#0000", "doc_id": "a", "char_start": 0, "char_end": 50, "text": "y", "ground_truth": "y"}
        chunk_map = {"a#0000": other, "a#0001": label}
        rank, per_label = lib.find_first_hit_rank(["a#0000", "a#0001"], [label], chunk_map)
        self.assertEqual(rank, 2)
        self.assertEqual(per_label, [2])


class TestDocumentMetrics(unittest.TestCase):
    def test_document_metrics(self):
        import eval_retrieval
        chunk_map = {
            "a#0000": {"chunk_id": "a#0000", "doc_id": "a", "char_start": 0, "char_end": 10, "text": "alpha"},
            "a#0001": {"chunk_id": "a#0001", "doc_id": "a", "char_start": 20, "char_end": 30, "text": "beta"},
            "b#0000": {"chunk_id": "b#0000", "doc_id": "b", "char_start": 0, "char_end": 10, "text": "gamma"},
        }
        rows = [
            {"labels": ["a#0001"], "retrieved": ["a#0000", "a#0001"], "rank": 2},
            {"labels": ["a#0001"], "retrieved": ["b#0000", "a#0000", "a#0001"], "rank": 3},
            {"labels": ["a#0001"], "retrieved": ["b#0000"], "rank": 0},
        ]
        metrics = eval_retrieval.document_metrics_for_rows(rows, chunk_map, 5)
        self.assertAlmostEqual(metrics["doc_hit_at_1"], 1.0 / 3.0)
        self.assertAlmostEqual(metrics["mean_docs_to_answer"], (1 + 2 + 1) / 3.0)
        self.assertAlmostEqual(metrics["mean_distinct_docs_top_k"], (1 + 2 + 1) / 3.0)


class TestExceptionSplit(unittest.TestCase):
    def test_exception_questions_link_and_verify(self):
        questions = lib.load_exception_questions()
        chunks, ordered = lib.load_exception_chunks()
        if not questions:
            self.skipTest("exception split not built")
        self.assertEqual(len(questions), 40)
        self.assertGreaterEqual(len(set(q["use_case"] for q in questions)), 8)
        for question in questions:
            self.assertIn(question["type"], ("exception", "limitation"))
            self.assertIn(question["rule_chunk_id"], chunks)
            self.assertIn(question["exception_chunk_id"], chunks)
            self.assertNotEqual(question["rule_chunk_id"], question["exception_chunk_id"])
            chunk = chunks[question["exception_chunk_id"]]
            self.assertIn(lib.normalize_ws(question["ground_truth"]), lib.normalize_ws(chunk["text"]))
            self.assertIn(question["qualifier"], lib.normalize_ws(question["ground_truth"]))
            self.assertEqual(chunks[question["exception_chunk_id"]].get("doc_id"), question["doc_id"])
        self.assertGreaterEqual(len(ordered), 2 * len(questions))


class TestJsonParse(unittest.TestCase):
    def test_extract_json_array_from_fenced_reply(self):
        reply = "```json\n[{\"blocks\": [0, 1], \"ground_truth\": \"A fact.\"}]\n```"
        parsed = chunk_llm.extract_json_array(reply)
        self.assertEqual(parsed[0]["blocks"], [0, 1])


if __name__ == "__main__":
    unittest.main()
