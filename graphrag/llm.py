"""OpenAI-compatible chat client with token accounting and clean offline fallback.

Endpoint defaults to Joe's local box: http://127.0.0.1:18020/v1 (no key).
Environment overrides: GRAPHRAG_BASE_URL, GRAPHRAG_MODEL, GRAPHRAG_TIMEOUT,
GRAPHRAG_API_KEY, GRAPHRAG_MODE.
"""

import json
import os
import time
import urllib.error
import urllib.request

from graphrag.textutil import estimate_tokens

DEFAULT_BASE_URL = "http://127.0.0.1:18020/v1"
DEFAULT_TIMEOUT = 120.0


class LLMError(Exception):
    pass


class LLMClient:
    def __init__(self, base_url=None, model=None, timeout=None, api_key=None):
        self.base_url = (
            base_url or os.environ.get("GRAPHRAG_BASE_URL") or DEFAULT_BASE_URL
        ).rstrip("/")
        self.model = model or os.environ.get("GRAPHRAG_MODEL") or None
        self.timeout = float(
            timeout or os.environ.get("GRAPHRAG_TIMEOUT") or DEFAULT_TIMEOUT
        )
        self.api_key = api_key or os.environ.get("GRAPHRAG_API_KEY") or ""
        self._resolved_model = None
        self.stats = {
            "calls": 0,
            "prompt_tokens": 0,
            "completion_tokens": 0,
            "estimated_token_calls": 0,
            "latency_ms": 0.0,
        }

    def snapshot(self):
        return dict(self.stats)

    def delta_since(self, snapshot):
        out = {}
        for key, value in self.stats.items():
            if key == "latency_ms":
                out[key] = round(value - snapshot.get(key, 0.0), 1)
            else:
                out[key] = value - snapshot.get(key, 0)
        return out

    def _headers(self):
        headers = {"Content-Type": "application/json", "Accept": "application/json"}
        if self.api_key:
            headers["Authorization"] = "Bearer " + self.api_key
        return headers

    def _request(self, path, payload=None, method="GET"):
        url = self.base_url + path
        data = None
        if payload is not None:
            data = json.dumps(payload).encode("utf-8")
        request = urllib.request.Request(
            url, data=data, headers=self._headers(), method=method
        )
        try:
            with urllib.request.urlopen(request, timeout=self.timeout) as response:
                body = response.read().decode("utf-8")
        except urllib.error.HTTPError as error:
            detail = ""
            try:
                detail = error.read().decode("utf-8")[:300]
            except Exception:
                detail = str(error)
            finally:
                try:
                    error.close()
                except Exception:
                    pass
            raise LLMError("HTTP %s from %s: %s" % (error.code, url, detail))
        except Exception as error:
            raise LLMError("Cannot reach %s: %s" % (url, error))
        try:
            return json.loads(body)
        except Exception as error:
            raise LLMError("Invalid JSON from %s: %s" % (url, error))

    def models(self):
        data = self._request("/models")
        items = data.get("data") if isinstance(data, dict) else None
        if not isinstance(items, list):
            return []
        return [item.get("id") for item in items if isinstance(item, dict) and item.get("id")]

    def available(self):
        try:
            return len(self.models()) > 0
        except LLMError:
            return False

    def resolve_model(self):
        if self.model:
            return self.model
        if self._resolved_model:
            return self._resolved_model
        ids = self.models()
        if not ids:
            raise LLMError("No model listed at %s/models" % self.base_url)
        self._resolved_model = ids[0]
        return self._resolved_model

    def chat(self, system, user, max_tokens=300, temperature=0.0):
        payload = {
            "model": self.resolve_model(),
            "messages": [
                {"role": "system", "content": system},
                {"role": "user", "content": user},
            ],
            "temperature": temperature,
            "max_tokens": max_tokens,
            "stream": False,
        }
        start = time.perf_counter()
        data = self._request("/chat/completions", payload, method="POST")
        latency_ms = (time.perf_counter() - start) * 1000.0
        try:
            content = data["choices"][0]["message"]["content"] or ""
        except Exception:
            raise LLMError("Response has no choices[0].message.content")
        usage = data.get("usage") or {}
        prompt_tokens = usage.get("prompt_tokens")
        completion_tokens = usage.get("completion_tokens")
        estimated = False
        if not isinstance(prompt_tokens, int):
            prompt_tokens = estimate_tokens(system + "\n" + user)
            estimated = True
        if not isinstance(completion_tokens, int):
            completion_tokens = estimate_tokens(content)
            estimated = True
        self.stats["calls"] += 1
        self.stats["prompt_tokens"] += prompt_tokens
        self.stats["completion_tokens"] += completion_tokens
        self.stats["latency_ms"] += latency_ms
        if estimated:
            self.stats["estimated_token_calls"] += 1
        return {
            "content": content,
            "model": payload["model"],
            "prompt_tokens": prompt_tokens,
            "completion_tokens": completion_tokens,
            "latency_ms": round(latency_ms, 1),
            "estimated_tokens": estimated,
        }


def default_mode():
    return (os.environ.get("GRAPHRAG_MODE") or "offline").strip().lower()


def resolve_mode(mode, client_factory=None):
    """Return (mode, note). mode is 'llm' or 'offline'.

    'offline' never touches the network.
    'llm' and 'auto' check /models; if it does not answer, fall back to offline.
    """
    requested = (mode or default_mode()).strip().lower()
    if requested in ("offline", "none", "fake"):
        return "offline", "offline mode requested"
    base_url = None
    if requested == "llm":
        base_url = os.environ.get("GRAPHRAG_BASE_URL") or DEFAULT_BASE_URL
    client = client_factory() if client_factory else LLMClient(base_url=base_url)
    if client.available():
        try:
            model = client.resolve_model()
        except LLMError as error:
            return "offline", "fallback to offline: %s" % error
        return "llm", "using model %s at %s" % (model, client.base_url)
    return "offline", "fallback to offline: no model answers at %s/models" % client.base_url
