import os
import tempfile
import unittest
from unittest import mock

from graphrag import pipeline
from graphrag.graph import GraphStore
from graphrag.pipeline import ingest_corpus

DOC_ONE = "# Helios\n\nHelios uses Orbit for job scheduling.\n"
DOC_TWO = "# Orbit\n\nOrbit is maintained by Tessa Ward. Orbit depends on Sable.\n"
DOC_THREE = "# Sable\n\nSable is maintained by Priya Nair. Sable runs on the Okafor cluster.\n"


class IncrementalIngestTest(unittest.TestCase):
    def write(self, folder, name, text):
        path = os.path.join(folder, name)
        with open(path, "w", encoding="utf-8") as handle:
            handle.write(text)
        return path

    def test_add_skip_update_remove(self):
        with tempfile.TemporaryDirectory() as tmp:
            corpus = os.path.join(tmp, "corpus")
            os.makedirs(corpus)
            store_path = os.path.join(tmp, "store.json")
            self.write(corpus, "helios.md", DOC_ONE)
            self.write(corpus, "orbit.md", DOC_TWO)

            calls = {"n": 0}
            real_extract = pipeline.extract_offline

            def counting_extract(text):
                calls["n"] += 1
                return real_extract(text)

            with mock.patch.object(pipeline, "extract_offline", side_effect=counting_extract):
                report = ingest_corpus(corpus, store_path, max_chars=200, overlap_chars=20)
                self.assertEqual(sorted(report["added"]), ["helios", "orbit"])
                self.assertEqual(calls["n"], 2)
                store = GraphStore.load(store_path)
                self.assertIn("sable", store.data["nodes"])
                self.assertIn("helios|USES|orbit", store.data["edges"])

                # unchanged corpus: nothing extracted, nothing rebuilt
                calls["n"] = 0
                report = ingest_corpus(corpus, store_path, max_chars=200, overlap_chars=20)
                self.assertEqual(sorted(report["skipped"]), ["helios", "orbit"])
                self.assertEqual(report["added"], [])
                self.assertEqual(calls["n"], 0)

                # add one document: only the new one is extracted
                self.write(corpus, "sable.md", DOC_THREE)
                report = ingest_corpus(corpus, store_path, max_chars=200, overlap_chars=20)
                self.assertEqual(report["added"], ["sable"])
                self.assertEqual(sorted(report["skipped"]), ["helios", "orbit"])
                self.assertEqual(calls["n"], 1)
                store = GraphStore.load(store_path)
                self.assertIn("okafor", store.data["nodes"])
                self.assertEqual(len(store.data["documents"]), 3)

                # modify one document: only that one is re-extracted, graph reflects new text
                calls["n"] = 0
                self.write(corpus, "sable.md", "# Sable\n\nSable is maintained by Tessa Ward. Sable runs on the Okafor cluster.\n")
                report = ingest_corpus(corpus, store_path, max_chars=200, overlap_chars=20)
                self.assertEqual(report["updated"], ["sable"])
                self.assertEqual(calls["n"], 1)
                store = GraphStore.load(store_path)
                self.assertIn("tessa_ward|MAINTAINS|sable", store.data["edges"])
                self.assertNotIn("priya_nair|MAINTAINS|sable", store.data["edges"])
                self.assertEqual(store.data["nodes"]["okafor"]["mentions"], 1)

                # delete one document: its contributions disappear, the rest stays
                calls["n"] = 0
                os.remove(os.path.join(corpus, "helios.md"))
                report = ingest_corpus(corpus, store_path, max_chars=200, overlap_chars=20)
                self.assertEqual(report["removed"], ["helios"])
                self.assertEqual(calls["n"], 0)
                store = GraphStore.load(store_path)
                self.assertNotIn("helios", store.data["nodes"])
                self.assertIn("orbit", store.data["nodes"])
                self.assertEqual(sorted(store.data["documents"].keys()), ["orbit", "sable"])

    def test_ingest_clears_stale_communities(self):
        with tempfile.TemporaryDirectory() as tmp:
            corpus = os.path.join(tmp, "corpus")
            os.makedirs(corpus)
            store_path = os.path.join(tmp, "store.json")
            self.write(corpus, "helios.md", DOC_ONE)
            self.write(corpus, "orbit.md", DOC_TWO)
            ingest_corpus(corpus, store_path, max_chars=200, overlap_chars=20)
            store = GraphStore.load(store_path)
            store.data["communities"] = {"members": {"0": ["helios"]}}
            store.data["summaries"] = {"0": {"text": "old"}}
            store.save(store_path)
            self.write(corpus, "sable.md", DOC_THREE)
            ingest_corpus(corpus, store_path, max_chars=200, overlap_chars=20)
            store = GraphStore.load(store_path)
            self.assertEqual(store.data["communities"], {})
            self.assertEqual(store.data["summaries"], {})

    def test_llm_failure_falls_back_to_offline_rules(self):
        class FailingClient:
            def chat(self, system, user, max_tokens=100):
                raise RuntimeError("model down")

        with tempfile.TemporaryDirectory() as tmp:
            corpus = os.path.join(tmp, "corpus")
            os.makedirs(corpus)
            store_path = os.path.join(tmp, "store.json")
            self.write(corpus, "orbit.md", DOC_TWO)
            report = ingest_corpus(corpus, store_path, mode="llm", client=FailingClient(), max_chars=200, overlap_chars=20)
            self.assertGreaterEqual(report["fallbacks"], 1)
            self.assertEqual(report["fallback_reasons"][0].split(":")[0], "orbit#0000")
            store = GraphStore.load(store_path)
            self.assertIn("tessa_ward|MAINTAINS|orbit", store.data["edges"])


if __name__ == "__main__":
    unittest.main()
