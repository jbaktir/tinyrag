import unittest

from graphrag.chunking import chunk_document

SAMPLE = """# Alpha

Helios uses Orbit. Orbit stores state in Mira. Mira keeps the job state for Helios. Orbit delivers events to Mira.

## Beta

Tessa Ward maintains Orbit. Priya Nair maintains Sable. Sable runs on the Okafor cluster.
"""


class ChunkingTest(unittest.TestCase):
    def test_ids_and_order(self):
        chunks = chunk_document("doc", SAMPLE, max_chars=120, overlap_chars=30)
        self.assertGreaterEqual(len(chunks), 2)
        for index, chunk in enumerate(chunks):
            self.assertEqual(chunk["id"], "doc#%04d" % index)
            self.assertEqual(chunk["index"], index)
            self.assertEqual(chunk["doc_id"], "doc")
            self.assertLessEqual(len(chunk["text"]), 120)

    def test_headings_follow_sections(self):
        chunks = chunk_document("doc", SAMPLE, max_chars=120, overlap_chars=20)
        headings = [chunk["heading"] for chunk in chunks]
        self.assertIn("Alpha", headings)
        self.assertIn("Beta", headings)
        beta = [chunk for chunk in chunks if chunk["heading"] == "Beta"]
        self.assertTrue(any("Tessa Ward maintains Orbit" in chunk["text"] for chunk in beta))

    def test_deterministic(self):
        first = chunk_document("doc", SAMPLE, max_chars=90, overlap_chars=20)
        second = chunk_document("doc", SAMPLE, max_chars=90, overlap_chars=20)
        self.assertEqual(first, second)

    def test_overlap_between_chunks(self):
        text = (
            "# Notes\n\n"
            "Kestrel Labs builds Helios and owns Sable. Helios depends on Sable. "
            "Sable issues tokens for Orbit and Helios.\n\n"
            "Tessa Ward leads Helios and maintains Orbit. Priya Nair leads Sable."
        )
        chunks = chunk_document("notes", text, max_chars=130, overlap_chars=60)
        self.assertGreaterEqual(len(chunks), 2)
        last_sentence = chunks[0]["text"].split(".")[-2].strip()
        self.assertIn(last_sentence.split(" ")[0], chunks[1]["text"])

    def test_short_document_single_chunk(self):
        chunks = chunk_document("tiny", "# T\n\nHelios uses Orbit.", max_chars=200, overlap_chars=20)
        self.assertEqual(len(chunks), 1)
        self.assertEqual(chunks[0]["id"], "tiny#0000")
        self.assertEqual(chunks[0]["heading"], "T")

    def test_long_paragraph_is_split(self):
        sentence = "Helios uses Orbit for job scheduling and stores job state in Mira. "
        text = "# Big\n\n" + sentence * 12
        chunks = chunk_document("big", text, max_chars=150, overlap_chars=20)
        self.assertGreater(len(chunks), 3)
        for chunk in chunks:
            self.assertLessEqual(len(chunk["text"]), 150)

    def test_bad_arguments(self):
        with self.assertRaises(ValueError):
            chunk_document("doc", SAMPLE, max_chars=10, overlap_chars=5)
        with self.assertRaises(ValueError):
            chunk_document("doc", SAMPLE, max_chars=100, overlap_chars=100)


if __name__ == "__main__":
    unittest.main()
