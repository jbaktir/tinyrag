import json
import os
import threading
import unittest
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from unittest import mock

from graphrag.llm import DEFAULT_BASE_URL, LLMClient, LLMError, resolve_mode


class StubHandler(BaseHTTPRequestHandler):
    requests = []

    def _send(self, code, payload):
        data = json.dumps(payload).encode("utf-8")
        self.send_response(code)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(data)))
        self.end_headers()
        self.wfile.write(data)

    def do_GET(self):
        if self.path == "/v1/models":
            self._send(200, {"data": [{"id": "stub-model"}]})
        else:
            self._send(404, {"error": "not found"})

    def do_POST(self):
        length = int(self.headers.get("Content-Length") or 0)
        body = json.loads(self.rfile.read(length).decode("utf-8") or "{}")
        StubHandler.requests.append(body)
        if body.get("model") == "broken":
            self._send(500, {"error": "boom"})
            return
        payload = {"choices": [{"message": {"content": "stub reply"}}]}
        if body.get("model") != "no-usage":
            payload["usage"] = {"prompt_tokens": 12, "completion_tokens": 3}
        self._send(200, payload)

    def log_message(self, format, *args):
        pass


class LLMClientStubTest(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.server = ThreadingHTTPServer(("127.0.0.1", 0), StubHandler)
        cls.port = cls.server.server_address[1]
        cls.thread = threading.Thread(target=cls.server.serve_forever, daemon=True)
        cls.thread.start()

    @classmethod
    def tearDownClass(cls):
        cls.server.shutdown()
        cls.server.server_close()

    def make_client(self, model=None):
        return LLMClient(base_url="http://127.0.0.1:%d/v1" % self.port, model=model, timeout=5)

    def test_models_and_available(self):
        client = self.make_client()
        self.assertEqual(client.models(), ["stub-model"])
        self.assertTrue(client.available())
        self.assertEqual(client.resolve_model(), "stub-model")

    def test_chat_uses_model_from_models_endpoint(self):
        StubHandler.requests = []
        client = self.make_client()
        reply = client.chat("system text", "user text", max_tokens=50)
        self.assertEqual(reply["content"], "stub reply")
        self.assertEqual(reply["model"], "stub-model")
        self.assertEqual(reply["prompt_tokens"], 12)
        self.assertEqual(reply["completion_tokens"], 3)
        self.assertFalse(reply["estimated_tokens"])
        self.assertGreaterEqual(reply["latency_ms"], 0.0)
        sent = StubHandler.requests[-1]
        self.assertEqual(sent["messages"][0]["role"], "system")
        self.assertEqual(sent["max_tokens"], 50)
        self.assertEqual(sent["temperature"], 0.0)

    def test_token_estimate_when_usage_is_missing(self):
        client = self.make_client(model="no-usage")
        reply = client.chat("one two three", "four five six")
        self.assertTrue(reply["estimated_tokens"])
        self.assertGreater(reply["prompt_tokens"], 0)
        self.assertGreater(reply["completion_tokens"], 0)
        self.assertEqual(client.stats["estimated_token_calls"], 1)

    def test_stats_and_delta(self):
        client = self.make_client()
        before = client.snapshot()
        client.chat("a b c", "d e f")
        delta = client.delta_since(before)
        self.assertEqual(delta["calls"], 1)
        self.assertEqual(delta["prompt_tokens"], 12)
        self.assertEqual(delta["completion_tokens"], 3)

    def test_http_error_raises_llm_error(self):
        client = self.make_client(model="broken")
        with self.assertRaises(LLMError):
            client.chat("a", "b")


class ModeResolutionTest(unittest.TestCase):
    def test_offline_mode_never_uses_network(self):
        mode, note = resolve_mode("offline")
        self.assertEqual(mode, "offline")
        self.assertIn("offline", note)

    def test_llm_mode_falls_back_when_endpoint_is_down(self):
        factory = lambda: LLMClient(base_url="http://127.0.0.1:1/v1", timeout=1)
        mode, note = resolve_mode("llm", client_factory=factory)
        self.assertEqual(mode, "offline")
        self.assertIn("fallback to offline", note)

    def test_auto_mode_uses_models_endpoint(self):
        with mock.patch.dict(os.environ, {"GRAPHRAG_BASE_URL": "http://127.0.0.1:1/v1", "GRAPHRAG_TIMEOUT": "1"}):
            mode, note = resolve_mode("auto")
        self.assertEqual(mode, "offline")
        self.assertIn("fallback to offline", note)

    def test_default_base_url(self):
        self.assertEqual(DEFAULT_BASE_URL, "http://127.0.0.1:18020/v1")


if __name__ == "__main__":
    unittest.main()
