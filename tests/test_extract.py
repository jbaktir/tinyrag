import unittest

from graphrag.extract import extract_entities_from_text, extract_offline, extract_with_llm, parse_extraction_json


class OfflineExtractorTest(unittest.TestCase):
    def test_simple_relation(self):
        result = extract_offline("Helios uses Orbit for job scheduling.")
        names = sorted(item["name"] for item in result["entities"])
        self.assertEqual(names, ["Helios", "Orbit"])
        self.assertEqual(len(result["relations"]), 1)
        relation = result["relations"][0]
        self.assertEqual((relation["source"], relation["type"], relation["target"]), ("Helios", "USES", "Orbit"))
        self.assertEqual(result["method"], "offline-rules")

    def test_passive_relation_flips(self):
        result = extract_offline("Orbit is maintained by Tessa Ward.")
        relation = result["relations"][0]
        self.assertEqual((relation["source"], relation["type"], relation["target"]), ("Tessa Ward", "MAINTAINS", "Orbit"))

    def test_coordinated_objects(self):
        result = extract_offline("Kestrel Labs employs Tessa Ward and Priya Nair.")
        pairs = sorted((rel["source"], rel["type"], rel["target"]) for rel in result["relations"])
        self.assertIn(("Kestrel Labs", "EMPLOYS", "Tessa Ward"), pairs)
        self.assertIn(("Kestrel Labs", "EMPLOYS", "Priya Nair"), pairs)

    def test_sentence_initial_stopwords_are_dropped(self):
        result = extract_offline("The Sable token incident happened in March.")
        names = [item["name"] for item in result["entities"]]
        self.assertIn("Sable", names)
        self.assertNotIn("The Sable", names)
        self.assertEqual(result["relations"], [])

    def test_no_entities_no_relations(self):
        result = extract_offline("the weather was warm and calm today.")
        self.assertEqual(result["entities"], [])
        self.assertEqual(result["relations"], [])

    def test_deterministic(self):
        text = "Helios uses Orbit. Orbit depends on Sable. Sable runs on the Okafor cluster."
        self.assertEqual(extract_offline(text), extract_offline(text))

    def test_unicode_span_u0130_uses_original_text_offsets(self):
        # U+0130 lowercases to two characters in Python, so an offset taken
        # from text.lower() is not an offset in text.
        text = "\u0130stanbul The Acme Labs uses Orbit"
        spans = extract_entities_from_text(text)
        self.assertTrue(spans)
        for name, start, end in spans:
            self.assertEqual(text[start:end], name)

    def test_unicode_span_u2126_uses_original_text_offsets(self):
        # U+2126 (Ohm sign) is the matching Go case: strings.ToLower shrinks it
        # from three bytes to two, so offsets must stay on the original text.
        text = "\u2126\u2126\u2126 The Acme Labs uses Orbit"
        spans = extract_entities_from_text(text)
        self.assertTrue(spans)
        for name, start, end in spans:
            self.assertEqual(text[start:end], name)

    def test_booking_org_type(self):
        result = extract_offline("Helios is built by Kestrel Labs.")
        types = {item["name"]: item["type"] for item in result["entities"]}
        self.assertEqual(types["Kestrel Labs"], "ORG")


class ParseExtractionTest(unittest.TestCase):
    def test_plain_json(self):
        raw = '{"entities": [{"name": "Helios", "type": "ORG"}], "relations": [{"source": "Helios", "type": "uses", "target": "Orbit", "evidence": "Helios uses Orbit"}]}'
        result, error = parse_extraction_json(raw)
        self.assertIsNone(error)
        self.assertEqual(result["entities"][0]["name"], "Helios")
        self.assertEqual(result["relations"][0]["type"], "USES")
        self.assertEqual(result["relations"][0]["evidence"], "Helios uses Orbit")

    def test_fenced_and_prose(self):
        raw = 'Sure! Here is the graph:\n```json\n{"entities": [{"name": "Mira"}], "relations": [{"source": "Mira", "target": "Onyx"}]}\n```\nHope this helps.'
        result, error = parse_extraction_json(raw)
        self.assertIsNone(error)
        self.assertEqual(result["entities"][0]["type"], "entity")
        self.assertEqual(result["relations"][0]["type"], "RELATED_TO")

    def test_garbage_returns_empty_with_error(self):
        result, error = parse_extraction_json("I cannot do that.")
        self.assertIsNotNone(error)
        self.assertEqual(result["entities"], [])
        self.assertEqual(result["relations"], [])

    def test_empty_output(self):
        result, error = parse_extraction_json("   ")
        self.assertIsNotNone(error)
        self.assertEqual(result["relations"], [])

    def test_wrong_types_are_skipped(self):
        raw = '{"entities": ["Helios", {"name": 5}, {"name": "Orbit"}], "relations": [{"source": "Helios", "target": "Helios"}, {"source": 1, "target": "Orbit"}, "bad", {"source": "Helios", "type": "USES", "target": "Orbit"}]}'
        result, error = parse_extraction_json(raw)
        self.assertIsNone(error)
        self.assertEqual([item["name"] for item in result["entities"]], ["Orbit"])
        self.assertEqual(len(result["relations"]), 1)
        self.assertEqual(result["relations"][0]["type"], "USES")

    def test_duplicates_are_removed(self):
        raw = '{"entities": [{"name": "Helios"}, {"name": "helios"}], "relations": [{"source": "Helios", "type": "USES", "target": "Orbit"}, {"source": "helios", "type": "USES", "target": "orbit"}]}'
        result, error = parse_extraction_json(raw)
        self.assertIsNone(error)
        self.assertEqual(len(result["entities"]), 1)
        self.assertEqual(len(result["relations"]), 1)


class FakeClient:
    def __init__(self, reply=None, error=None):
        self.reply = reply
        self.error = error

    def chat(self, system, user, max_tokens=100):
        if self.error:
            raise RuntimeError(self.error)
        return {"content": self.reply, "prompt_tokens": 10, "completion_tokens": 5, "latency_ms": 1.0, "model": "fake", "estimated_tokens": False}


class LLMExtractorTest(unittest.TestCase):
    def test_llm_extraction_ok(self):
        client = FakeClient(reply='{"entities": [{"name": "Orbit", "type": "service"}], "relations": [{"source": "Helios", "type": "uses", "target": "Orbit"}]}')
        result, error, reply = extract_with_llm("Helios uses Orbit.", client)
        self.assertIsNone(error)
        self.assertEqual(result["method"], "llm")
        self.assertEqual(result["relations"][0]["type"], "USES")
        self.assertEqual(result["relations"][0]["evidence"], "Helios uses Orbit.")
        self.assertEqual(reply["prompt_tokens"], 10)

    def test_llm_extraction_bad_json(self):
        client = FakeClient(reply="not json at all")
        result, error, reply = extract_with_llm("Helios uses Orbit.", client)
        self.assertIsNotNone(error)
        self.assertEqual(result["relations"], [])
        self.assertIsNotNone(reply)

    def test_llm_call_failure(self):
        client = FakeClient(error="connection refused")
        result, error, reply = extract_with_llm("Helios uses Orbit.", client)
        self.assertIsNone(result)
        self.assertIsNone(reply)
        self.assertIn("connection refused", error)


if __name__ == "__main__":
    unittest.main()
