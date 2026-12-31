#!/usr/bin/env python3
"""LLM chunking with ground truth, plus a deterministic fallback chunker.

For each document:
  - read extracted page text (with [[PAGE n]] markers)
  - build paragraph blocks with exact page spans and char offsets
  - send numbered blocks to a free LLM route (local qwen4 if up, else free NVIDIA/pi route)
    and ask it to group consecutive blocks into meaning-based chunks and write a
    1-2 sentence ground_truth for each chunk
  - validate the reply; invalid/failed parts fall back to a deterministic paragraph-window chunker
  - write chunks/<use_case>/<name>.jsonl

No model is required. The script never blocks on a model and never prints or stores keys.
"""

import argparse
import json
import os
import re
import sys
import time
import urllib.error
import urllib.request

HERE = os.path.dirname(os.path.abspath(__file__))
sys.path.insert(0, HERE)

import pdfdomains_lib as lib

MAX_PAGES_PER_DOC = 10
MAX_DOC_CHARS = 5000
MAX_CHUNK_CHARS = 950
MAX_LLM_CALLS = 90
LLM_TIMEOUT = 90

DEFAULT_NVIDIA_MODEL = "nvidia/nemotron-3-nano-omni-30b-a3b-reasoning"
NVIDIA_BASE = "https://integrate.api.nvidia.com/v1"


def _post_json(url, payload, api_key, timeout):
    data = json.dumps(payload).encode("utf-8")
    headers = {"Content-Type": "application/json", "Accept": "application/json"}
    if api_key:
        headers["Authorization"] = "Bearer " + api_key
    request = urllib.request.Request(url, data=data, headers=headers, method="POST")
    with urllib.request.urlopen(request, timeout=timeout) as response:
        return json.loads(response.read().decode("utf-8"))


def _get_json(url, api_key, timeout):
    headers = {"Accept": "application/json"}
    if api_key:
        headers["Authorization"] = "Bearer " + api_key
    request = urllib.request.Request(url, headers=headers, method="GET")
    with urllib.request.urlopen(request, timeout=timeout) as response:
        return json.loads(response.read().decode("utf-8"))


class LLMRouter:
    def __init__(self, max_calls=MAX_LLM_CALLS):
        self.max_calls = max_calls
        self.calls = 0
        self.route = None
        self.model = None
        self.base_url = None
        self.api_key = ""
        self.prompt_tokens = 0
        self.completion_tokens = 0
        self.failures = []
        self._detect()

    def _detect(self):
        local_base = os.environ.get("GRAPHRAG_BASE_URL") or "http://127.0.0.1:18020/v1"
        local_key = os.environ.get("GRAPHRAG_API_KEY") or os.environ.get("LLM_API_KEY") or ""
        local_model = os.environ.get("GRAPHRAG_MODEL") or "qwen4"
        try:
            data = _get_json(local_base.rstrip("/") + "/models", local_key, 3)
            ids = [item.get("id") for item in data.get("data", []) if isinstance(item, dict) and item.get("id")]
            if ids:
                self.route = "local_qwen4"
                self.base_url = local_base.rstrip("/")
                self.model = local_model if local_model in ids else ids[0]
                self.api_key = local_key
                return
        except Exception:
            pass
        nvidia_key = os.environ.get("NVIDIA_API_KEY") or os.environ.get("NVIDIA_API_KEY_1") or ""
        nvidia_model = os.environ.get("PDFDOMAINS_LLM_MODEL") or DEFAULT_NVIDIA_MODEL
        if nvidia_key:
            self.route = "nvidia_free"
            self.base_url = NVIDIA_BASE
            self.model = nvidia_model
            self.api_key = nvidia_key
            return
        self.route = "none"

    def available(self):
        return self.route not in (None, "none") and self.calls < self.max_calls

    def chat(self, system, user, max_tokens=2500):
        if not self.available():
            return None, "no LLM route or call cap reached"
        payload = {
            "model": self.model,
            "messages": [
                {"role": "system", "content": system},
                {"role": "user", "content": user},
            ],
            "temperature": 0,
            "max_tokens": max_tokens,
            "stream": False,
        }
        try:
            data = _post_json(self.base_url + "/chat/completions", payload, self.api_key, LLM_TIMEOUT)
        except Exception as error:
            self.failures.append(str(error)[:160])
            return None, str(error)[:160]
        self.calls += 1
        usage = data.get("usage") or {}
        if isinstance(usage.get("prompt_tokens"), int):
            self.prompt_tokens += usage["prompt_tokens"]
        if isinstance(usage.get("completion_tokens"), int):
            self.completion_tokens += usage["completion_tokens"]
        try:
            content = data["choices"][0]["message"].get("content") or ""
        except Exception:
            return None, "no message content"
        return content, None


def extract_json_array(text):
    if not text:
        return None
    cleaned = text.strip()
    cleaned = re.sub(r"^```(?:json)?", "", cleaned, flags=re.I).strip()
    cleaned = re.sub(r"```$", "", cleaned).strip()
    candidates = []
    start = cleaned.find("[")
    end = cleaned.rfind("]")
    if start >= 0 and end > start:
        candidates.append(cleaned[start:end + 1])
    try:
        whole = json.loads(cleaned)
    except Exception:
        whole = None
    if isinstance(whole, dict):
        for key in ("chunks", "items", "results", "questions"):
            if isinstance(whole.get(key), list):
                candidates.append(whole[key])
        if whole.get("question"):
            candidates.append([whole])
    if isinstance(whole, list):
        candidates.append(whole)
    for candidate in candidates:
        if isinstance(candidate, str):
            try:
                candidate = json.loads(candidate)
            except Exception:
                continue
        if isinstance(candidate, list):
            return candidate
    return None


HEADING_RE = re.compile(
    r"^(?:(?:chapter|section|part|article|appendix|schedule|exhibit)\b|"
    r"\d+(?:\.\d+)*\.?\s+[A-Z]|[A-Z][A-Z0-9 ,&/()'.-]{5,}$)"
)


def is_heading(text):
    line = " ".join((text or "").split())
    if not line or len(line) > 110:
        return False
    if line.endswith((".", ";", ",")):
        return False
    if HEADING_RE.match(line):
        return True
    return False


def page_for_offset(markers, offset):
    page = 1
    for item in markers:
        if item["marker_start"] <= offset:
            page = item["page"]
        else:
            break
    return page


def build_blocks(text_record, max_pages, max_chars):
    """Paragraph blocks with heading detection and exact offsets into the full marked text."""
    text = text_record["text"]
    markers = text_record["page_markers"]
    page_limit_marker = None
    for item in markers:
        if item["page"] > max_pages:
            page_limit_marker = item["marker_start"]
            break
    limit = len(text)
    if page_limit_marker is not None:
        limit = min(limit, page_limit_marker)
    if limit > max_chars:
        cut = text.rfind("\n\n", 0, min(limit, max_chars))
        if cut < max_chars * 0.5:
            cut = text.rfind("\n", 0, min(limit, max_chars))
        if cut > 0:
            limit = cut
        else:
            limit = min(limit, max_chars)
    window = text[:limit]
    blocks = []
    heading = ""
    for match in re.finditer(r"[^\n](?:.*?)(?=\n\s*\n|\Z)", window, flags=re.S):
        raw = match.group(0)
        start = match.start()
        end = match.end()
        stripped = raw.strip()
        if not stripped:
            continue
        lead = len(raw) - len(raw.lstrip())
        start += lead
        end = start + len(stripped)
        if is_heading(stripped) and len(stripped) < 110:
            heading = " ".join(stripped.split())
            continue
        blocks.append({
            "text": stripped,
            "char_start": start,
            "char_end": end,
            "page_start": page_for_offset(markers, start),
            "page_end": page_for_offset(markers, max(start, end - 1)),
            "heading": heading,
        })
    # Merge tiny fragments and hard-split very long paragraphs.
    cooked = []
    carry = None
    for block in blocks:
        if len(block["text"]) < 120 and carry is not None:
            carry["text"] = carry["text"] + "\n\n" + block["text"]
            carry["char_end"] = block["char_end"]
            carry["page_end"] = block["page_end"]
            if len(carry["text"]) > 700:
                cooked.append(carry)
                carry = None
            continue
        if carry is not None:
            cooked.append(carry)
            carry = None
        if len(block["text"]) > 1600:
            pieces = re.split(r"(?<=[.!?])\s+", block["text"])
            current = ""
            cursor = block["char_start"]
            for sentence in pieces:
                candidate = (current + " " + sentence).strip()
                if current and len(candidate) > 900:
                    piece_text = current
                    piece = dict(block)
                    piece["text"] = piece_text
                    piece["char_start"] = cursor
                    p_end = cursor + len(piece_text)
                    piece["char_end"] = min(p_end, block["char_end"])
                    piece["page_end"] = page_for_offset(markers, max(piece["char_start"], piece["char_end"] - 1))
                    cooked.append(piece)
                    cursor = piece["char_end"]
                    current = sentence
                else:
                    current = candidate
            if current:
                piece = dict(block)
                piece["text"] = current
                piece["char_start"] = cursor
                piece["char_end"] = block["char_end"]
                piece["page_end"] = block["page_end"]
                cooked.append(piece)
        else:
            cooked.append(block)
        carry = None
    if carry is not None:
        cooked.append(carry)
    return cooked, window, limit


def extractive_ground_truth(text):
    cleaned = re.sub(r"\[\[PAGE \d+\]\]", " ", text or "")
    sentences = re.split(r"(?<=[.!?])\s+", " ".join(cleaned.split()))
    picked = []
    total = 0
    for sentence in sentences:
        if len(sentence) < 25:
            continue
        picked.append(sentence)
        total += len(sentence)
        if len(picked) >= 2 or total >= 200:
            break
    if not picked:
        picked = [" ".join(text.split())[:180]]
    return " ".join(picked)[:320]


def clean_ground_truth(value, fallback_text):
    if not isinstance(value, str):
        return extractive_ground_truth(fallback_text), "extractive_fallback"
    text = " ".join(value.split()).strip()
    if len(text) < 20:
        return extractive_ground_truth(fallback_text), "extractive_fallback"
    sentences = re.split(r"(?<=[.!?])\s+", text)
    if len(sentences) > 2:
        text = " ".join(sentences[:2])
    return text, "llm"


def make_chunk(doc, index, blocks, heading, ground_truth, gt_method, chunker, model):
    raw_text = "\n\n".join(block["text"] for block in blocks).strip()
    text = re.sub(r"\[\[PAGE \d+\]\]\n?", "", raw_text).strip()
    return {
        "id": lib.chunk_id(doc["id"], index),
        "chunk_id": lib.chunk_id(doc["id"], index),
        "doc_id": doc["id"],
        "use_case": doc["use_case"],
        "index": index,
        "title": doc["title"],
        "heading": heading or blocks[0].get("heading") or doc["title"],
        "text": text,
        "ground_truth": ground_truth,
        "ground_truth_method": gt_method,
        "chunker": chunker,
        "chunker_model": model,
        "page_start": blocks[0]["page_start"],
        "page_end": blocks[-1]["page_end"],
        "char_start": blocks[0]["char_start"],
        "char_end": blocks[-1]["char_end"],
        "char_count": len(text),
    }


def deterministic_chunks(doc, blocks, start_index=0, reason=""):
    chunks = []
    index = start_index
    current = []
    current_len = 0
    current_heading = ""
    def flush():
        nonlocal current, current_len, index
        if not current:
            return
        text = "\n\n".join(block["text"] for block in current)
        chunks.append(make_chunk(
            doc, index, current, current_heading,
            extractive_ground_truth(text), "extractive_fallback",
            "deterministic_fallback" + ((":" + reason) if reason else ""), "",
        ))
        index += 1
        current = []
        current_len = 0
    for block in blocks:
        if current and block.get("heading") and block["heading"] != current_heading:
            flush()
        if current and current_len + len(block["text"]) + 2 > MAX_CHUNK_CHARS:
            flush()
        if not current:
            current_heading = block.get("heading") or ""
        current.append(block)
        current_len += len(block["text"]) + 2
    flush()
    return chunks


CHUNK_SYSTEM = (
    "You split document text into retrieval chunks and write verified ground truth. "
    "Reply with strict JSON only, no markdown, no explanation."
)


def llm_chunk_window(router, doc, blocks, window_index):
    lines = [
        "Document: %s" % doc["title"],
        "Group consecutive numbered blocks into meaning-based chunks.",
        "Rules:",
        "- Use only block numbers in the given order, no gaps, every block exactly once.",
        "- Keep a section with its heading block(s); use 1 to 6 blocks per chunk.",
        "- Each chunk must be self-contained and under about 900 characters.",
        "- For each chunk write ground_truth as a plain STRING of 1 to 2 self-contained sentences fully supported by that chunk alone. Do NOT make ground_truth an object or a list.",
        "- Return ONLY a top-level JSON array. No wrapper object, no prose. Example:",
        '[{"heading": "Deductions", "blocks": [0, 1], "ground_truth": "Taxpayers can claim the standard deduction instead of itemizing. The 2025 amount is $15,000 for single filers."}]',
        "",
        "Blocks:",
    ]
    for local_index, block in enumerate(blocks):
        text = " ".join(block["text"].split())
        if len(text) > 700:
            text = text[:700].rstrip() + " ..."
        lines.append("[%d] page %d-%d: %s" % (local_index, block["page_start"], block["page_end"], text))
    user = "\n".join(lines)
    content, error = router.chat(CHUNK_SYSTEM, user, max_tokens=2200)
    if error:
        return None, error
    parsed = extract_json_array(content)
    if not isinstance(parsed, list) or not parsed:
        return None, "unparsable chunk JSON"
    chunks = []
    used = set()
    order_ok = True
    last_end = -1
    for item in parsed:
        if not isinstance(item, dict):
            order_ok = False
            continue
        indices = item.get("blocks")
        if not isinstance(indices, list):
            indices = item.get("block_ids")
        if not isinstance(indices, list):
            indices = item.get("block_indices")
        if not isinstance(indices, list) or not indices:
            order_ok = False
            continue
        if not all(isinstance(i, int) and 0 <= i < len(blocks) for i in indices):
            order_ok = False
            continue
        if indices != sorted(indices):
            order_ok = False
            continue
        if indices[0] <= last_end:
            order_ok = False
            continue
        if indices[-1] - indices[0] > 16:
            order_ok = False
            continue
        selected = [blocks[i] for i in indices]
        heading = item.get("heading") or item.get("title") or item.get("section")
        if not isinstance(heading, str) or not heading.strip():
            heading = selected[0].get("heading") or doc["title"]
        text = "\n\n".join(block["text"] for block in selected)
        if len(text) > 2000:
            order_ok = False
            continue
        gt_value = item.get("ground_truth")
        if gt_value is None:
            gt_value = item.get("ground_truth_statement") or item.get("summary")
        if isinstance(gt_value, (dict, list)):
            gt_value = None
        gt, gt_method = clean_ground_truth(gt_value, text)
        chunks.append((selected, heading.strip(), gt, gt_method, indices))
        used.update(indices)
        last_end = indices[-1]
    if not order_ok or not chunks:
        return None, "invalid chunk grouping"
    if len(used) != len(blocks):
        missing = [i for i in range(len(blocks)) if i not in used]
        return None, "blocks missing from LLM grouping: %s" % missing[:8]
    return chunks, None


def chunk_document(doc, text_record, router):
    blocks, window, limit = build_blocks(text_record, MAX_PAGES_PER_DOC, MAX_DOC_CHARS)
    if not blocks:
        return []
    # Split blocks into windows that fit a single LLM prompt.
    windows = []
    current = []
    size = 0
    for block in blocks:
        length = len(block["text"])
        if current and size + length > 5200:
            windows.append(current)
            current = []
            size = 0
        current.append(block)
        size += length
    if current:
        windows.append(current)

    chunks = []
    fallback_reasons = []
    for window_blocks in windows:
        result, error = None, "LLM route unavailable or call cap reached"
        if router.available():
            result, error = llm_chunk_window(router, doc, window_blocks, len(chunks))
        if not result and router.available():
            result, error = llm_chunk_window(router, doc, window_blocks, len(chunks))
        if result:
            base_index = len(chunks)
            # Reuse global block offsets while keeping local indices mapping.
            for local_chunk_index, item in enumerate(result):
                selected, heading, gt, gt_method, indices = item
                chunks.append(make_chunk(
                    doc, len(chunks), selected, heading, gt, gt_method,
                    "llm:%s" % router.route, router.model,
                ))
        else:
            fallback_reasons.append(error or "unknown")
            chunks.extend(deterministic_chunks(doc, window_blocks, len(chunks), reason="llm_failed"))
    return chunks, fallback_reasons


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("--limit", type=int, default=0, help="only process first N documents (debug)")
    parser.add_argument("--force", action="store_true", help="re-chunk documents that already have chunks")
    args = parser.parse_args()

    router = LLMRouter(max_calls=MAX_LLM_CALLS)
    print("chunk route: %s model: %s (max calls %d)" % (router.route, router.model, router.max_calls))
    docs = lib.load_documents()
    if args.limit:
        docs = docs[:args.limit]
    meta = {
        "chunk_route": router.route,
        "chunk_model": router.model,
        "max_pages_per_doc": MAX_PAGES_PER_DOC,
        "max_doc_chars": MAX_DOC_CHARS,
        "max_chunk_chars": MAX_CHUNK_CHARS,
        "max_llm_calls": MAX_LLM_CALLS,
        "documents": [],
    }
    total_chunks = 0
    total_llm_chunks = 0
    total_fallback_chunks = 0
    for doc in docs:
        out_path = lib.chunks_path(doc)
        if os.path.exists(out_path) and not args.force:
            rows = lib.read_jsonl(out_path)
            total_chunks += len(rows)
            llm_count = sum(1 for row in rows if str(row.get("chunker", "")).startswith("llm:"))
            total_llm_chunks += llm_count
            total_fallback_chunks += len(rows) - llm_count
            meta["documents"].append({
                "id": doc["id"], "chunks": len(rows), "llm_chunks": llm_count,
                "fallback_chunks": len(rows) - llm_count, "status": "skipped_existing",
            })
            print("skip existing chunks: %s (%d)" % (doc["id"], len(rows)))
            continue
        text_record = lib.load_text(doc)
        result = chunk_document(doc, text_record, router)
        if isinstance(result, tuple):
            chunks, fallback_reasons = result
        else:
            chunks, fallback_reasons = result, []
        lib.write_jsonl(out_path, chunks)
        llm_count = sum(1 for row in chunks if str(row.get("chunker", "")).startswith("llm:"))
        total_chunks += len(chunks)
        total_llm_chunks += llm_count
        total_fallback_chunks += len(chunks) - llm_count
        meta["documents"].append({
            "id": doc["id"],
            "use_case": doc["use_case"],
            "chunks": len(chunks),
            "llm_chunks": llm_count,
            "fallback_chunks": len(chunks) - llm_count,
            "fallback_reasons": fallback_reasons[:3],
            "chars_processed": sum(len(row["text"]) for row in chunks),
            "pages": [min(row["page_start"] for row in chunks), max(row["page_end"] for row in chunks)] if chunks else [],
        })
        print("%-52s chunks=%-3d llm=%-3d fallback=%-3d%s" % (
            doc["id"], len(chunks), llm_count, len(chunks) - llm_count,
            ("  reasons=" + "; ".join(fallback_reasons[:2])) if fallback_reasons else "",
        ))
    meta.update({
        "total_chunks": total_chunks,
        "total_llm_chunks": total_llm_chunks,
        "total_fallback_chunks": total_fallback_chunks,
        "llm_calls": router.calls,
        "prompt_tokens": router.prompt_tokens,
        "completion_tokens": router.completion_tokens,
        "failures": router.failures[:10],
        "date": time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime()),
    })
    meta_path = os.path.join(lib.ROOT, "chunk_meta.json")
    with open(meta_path, "w", encoding="utf-8") as handle:
        json.dump(meta, handle, indent=2, sort_keys=True)
        handle.write("\n")
    print("chunks: %d (llm %d, fallback %d), calls %d" % (
        total_chunks, total_llm_chunks, total_fallback_chunks, router.calls
    ))
    return 0


if __name__ == "__main__":
    sys.exit(main())
