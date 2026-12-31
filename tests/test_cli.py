import io
import json
import os
import tempfile
import threading
import unittest
import urllib.error
import urllib.request
from contextlib import redirect_stderr, redirect_stdout
from http.server import ThreadingHTTPServer

from graphrag.cli import main
from graphrag.graph import GraphStore
from graphrag.serve import make_handler

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
CORPUS = os.path.join(ROOT, "corpus")
GOLD = os.path.join(ROOT, "eval", "gold.jsonl")


def run_cli(args):
    out = io.StringIO()
    err = io.StringIO()
    with redirect_stdout(out), redirect_stderr(err):
        code = main(args)
    return code, out.getvalue(), err.getvalue()


class CLITest(unittest.TestCase):
    def test_pipeline_end_to_end_offline(self):
        with tempfile.TemporaryDirectory() as tmp:
            store = os.path.join(tmp, "store.json")
            exports = os.path.join(tmp, "exports")

            code, out, err = run_cli(["ingest", CORPUS, "--store", store])
            self.assertEqual(code, 0, err)
            self.assertIn("offline-rules", out)
            self.assertIn("5 documents", out)
            self.assertIn("tokens:", out)

            code, out, err = run_cli(["build", "--store", store, "--export", "all", "--out-dir", exports])
            self.assertEqual(code, 0, err)
            self.assertIn("communities:", out)
            cypher_path = os.path.join(exports, "graph.cypher")
            self.assertTrue(os.path.exists(cypher_path))
            with open(cypher_path, "r", encoding="utf-8") as handle:
                cypher = handle.read()
            self.assertIn("MERGE (n:Entity", cypher)
            self.assertIn("MATCH (a:Entity", cypher)
            self.assertIn("'Tessa Ward'", cypher)

            code, out, err = run_cli(["summarize", "--store", store])
            self.assertEqual(code, 0, err)
            self.assertIn("offline-template", out)
            loaded = GraphStore.load(store)
            self.assertEqual(len(loaded.data["summaries"]), 4)

            code, out, err = run_cli(["ask", "Which company employs the engineer who maintains Orbit?", "--store", store])
            self.assertEqual(code, 0, err)
            self.assertIn("Kestrel Labs", out)
            self.assertIn("Citations:", out)
            self.assertIn("Graph paths:", out)
            self.assertIn("latency:", out)

            code, out, err = run_cli(["ask", "Who maintains Orbit?", "--store", store, "--no-graph", "--json"])
            self.assertEqual(code, 0, err)
            payload = json.loads(out)
            self.assertEqual(payload["paths"], [])
            self.assertIn("orbit#0000", payload["citations"])

            report_path = os.path.join(tmp, "eval.json")
            code, out, err = run_cli(["eval", "--store", store, "--gold", GOLD, "--out", report_path])
            self.assertEqual(code, 0, err)
            self.assertIn("graph+vector", out)
            self.assertIn("no-graph (vector only)", out)
            with open(report_path, "r", encoding="utf-8") as handle:
                report = json.load(handle)
            self.assertEqual(report["graph"]["aggregate"]["accuracy"], 1.0)
            self.assertAlmostEqual(report["no_graph"]["aggregate"]["accuracy"], 12.0 / 18.0, places=3)

    def test_friendly_errors_without_store(self):
        with tempfile.TemporaryDirectory() as tmp:
            missing = os.path.join(tmp, "nope.json")
            code, out, err = run_cli(["build", "--store", missing])
            self.assertEqual(code, 1)
            self.assertIn("run 'graphrag ingest' first", err)
            code, out, err = run_cli(["ask", "Who maintains Orbit?", "--store", missing])
            self.assertEqual(code, 1)
            self.assertIn("store not found", err)

    def test_summarize_before_build_fails_cleanly(self):
        with tempfile.TemporaryDirectory() as tmp:
            store = os.path.join(tmp, "store.json")
            run_cli(["ingest", CORPUS, "--store", store])
            code, out, err = run_cli(["summarize", "--store", store])
            self.assertEqual(code, 1)
            self.assertIn("run 'graphrag build' first", err)

    def test_llm_mode_falls_back_to_offline(self):
        with tempfile.TemporaryDirectory() as tmp:
            store = os.path.join(tmp, "store.json")
            code, out, err = run_cli(
                ["ingest", CORPUS, "--store", store, "--mode", "llm", "--base-url", "http://127.0.0.1:1/v1"]
            )
            self.assertEqual(code, 0, err)
            self.assertIn("fallback to offline", out)
            self.assertIn("offline-rules", out)


class ServeTest(unittest.TestCase):
    def test_page_and_api(self):
        with tempfile.TemporaryDirectory() as tmp:
            store = os.path.join(tmp, "store.json")
            run_cli(["ingest", CORPUS, "--store", store])
            server = ThreadingHTTPServer(("127.0.0.1", 0), make_handler(store, "offline", None, 4, 2, 4))
            port = server.server_address[1]
            thread = threading.Thread(target=server.serve_forever, daemon=True)
            thread.start()
            try:
                with urllib.request.urlopen("http://127.0.0.1:%d/" % port, timeout=5) as response:
                    page = response.read().decode("utf-8")
                self.assertIn("graphrag-from-scratch", page)
                self.assertIn("/api/ask", page)

                request = urllib.request.Request(
                    "http://127.0.0.1:%d/api/ask" % port,
                    data=json.dumps({"question": "Who maintains Orbit?"}).encode("utf-8"),
                    headers={"Content-Type": "application/json"},
                    method="POST",
                )
                with urllib.request.urlopen(request, timeout=5) as response:
                    data = json.loads(response.read().decode("utf-8"))
                self.assertIn("Tessa Ward", data["answer"])
                self.assertIn("orbit#0000", data["citations"])
                self.assertTrue(data["paths"])
                self.assertTrue(data["evidence"])

                bad = urllib.request.Request(
                    "http://127.0.0.1:%d/api/ask" % port,
                    data=json.dumps({"question": ""}).encode("utf-8"),
                    headers={"Content-Type": "application/json"},
                    method="POST",
                )
                with self.assertRaises(urllib.error.HTTPError) as caught:
                    urllib.request.urlopen(bad, timeout=5)
                self.assertEqual(caught.exception.code, 400)
                caught.exception.close()
            finally:
                server.shutdown()
                server.server_close()


if __name__ == "__main__":
    unittest.main()
