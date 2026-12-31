#!/usr/bin/env python3
"""Extract page text with page markers and record low-text (scanned) pages.

Uses pdftotext (poppler-utils) if available. Writes eval/pdf-domains/text/<use_case>/<name>.json
and updates manifest entries with extractor, low-text page list and page count.
"""

import json
import os
import subprocess
import sys

HERE = os.path.dirname(os.path.abspath(__file__))
ROOT = os.path.abspath(os.path.join(HERE, ".."))
MANIFEST_PATH = os.path.join(ROOT, "manifest.json")
TEXT_DIR = os.path.join(ROOT, "text")
MIN_PAGE_CHARS = 100
SCANNED_RATIO = 0.5


def save_json(path, data):
    os.makedirs(os.path.dirname(path), exist_ok=True)
    tmp = path + ".tmp"
    with open(tmp, "w", encoding="utf-8") as handle:
        json.dump(data, handle, indent=2, sort_keys=True, ensure_ascii=False)
        handle.write("\n")
    os.replace(tmp, path)


def page_count(path):
    result = subprocess.run(["pdfinfo", path], capture_output=True, text=True, timeout=120)
    for line in result.stdout.splitlines():
        if line.startswith("Pages:"):
            return int(line.split(":", 1)[1].strip())
    raise RuntimeError("pdfinfo found no page count for %s" % path)


def extract_pages(path):
    result = subprocess.run(
        ["pdftotext", "-layout", "-enc", "UTF-8", path, "-"],
        capture_output=True,
        timeout=600,
    )
    if result.returncode != 0:
        raise RuntimeError("pdftotext failed for %s: %s" % (path, result.stderr.decode("utf-8", "replace")[:200]))
    raw = result.stdout.decode("utf-8", "replace")
    pages = raw.split("\f")
    if pages and not pages[-1].strip():
        pages = pages[:-1]
    return pages


def build_marked_text(pages):
    """Join pages with explicit page markers and record page char offsets."""
    parts = []
    markers = []
    cursor = 0
    for index, text in enumerate(pages):
        marker = "[[PAGE %d]]\n" % (index + 1)
        markers.append({"page": index + 1, "marker_start": cursor, "text_start": cursor + len(marker)})
        parts.append(marker)
        parts.append(text)
        cursor += len(marker) + len(text)
        if not text.endswith("\n"):
            parts.append("\n")
            cursor += 1
    return "".join(parts), markers


def main():
    with open(MANIFEST_PATH, "r", encoding="utf-8") as handle:
        manifest = json.load(handle)
    ok = True
    for entry in manifest["documents"]:
        pdf_path = os.path.join(ROOT, entry["path"])
        pages = extract_pages(pdf_path)
        expected = entry.get("pages")
        if expected is None:
            expected = page_count(pdf_path)
            entry["pages"] = expected
        low_pages = []
        for index, text in enumerate(pages):
            compact = "".join(text.split())
            if len(compact) < MIN_PAGE_CHARS:
                low_pages.append(index + 1)
        ratio = len(low_pages) / float(len(pages) or 1)
        scanned = ratio >= SCANNED_RATIO
        marked, markers = build_marked_text(pages)
        record = {
            "id": entry["id"],
            "use_case": entry["use_case"],
            "name": entry["name"],
            "title": entry["title"],
            "url": entry["url"],
            "sha256": entry["sha256"],
            "page_count": len(pages),
            "extractor": "pdftotext -layout (poppler-utils)",
            "low_text_pages": low_pages,
            "low_text_ratio": round(ratio, 3),
            "scanned_suspect": scanned,
            "min_page_chars": MIN_PAGE_CHARS,
            "page_markers": markers,
            "text": marked,
        }
        out_path = os.path.join(TEXT_DIR, entry["use_case"], entry["name"] + ".json")
        save_json(out_path, record)
        entry["extractor"] = record["extractor"]
        entry["low_text_pages"] = low_pages
        entry["low_text_ratio"] = record["low_text_ratio"]
        entry["scanned_suspect"] = scanned
        print("%-52s pages=%-4d low_text=%-3d ratio=%.2f%s" % (
            entry["id"], len(pages), len(low_pages), ratio, "  SCANNED?" if scanned else ""
        ))
        if scanned:
            ok = False
            print("  ERROR: %s looks scanned/unusable; replace the PDF and rerun." % entry["id"], file=sys.stderr)
    save_json(MANIFEST_PATH, manifest)
    return 0 if ok else 2


if __name__ == "__main__":
    sys.exit(main())
