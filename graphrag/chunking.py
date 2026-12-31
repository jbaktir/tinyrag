"""Deterministic markdown chunking.

Each chunk has a stable id: "<doc_id>#<index:04d>".
Chunks keep the nearest heading and about `overlap_chars` of the previous chunk.
"""

from graphrag.textutil import split_paragraphs, split_sentences


def _hard_split(text, max_chars):
    pieces = []
    rest = text
    while len(rest) > max_chars:
        cut = rest.rfind(" ", 0, max_chars)
        if cut <= 0:
            cut = max_chars
        pieces.append(rest[:cut].strip())
        rest = rest[cut:].strip()
    if rest:
        pieces.append(rest)
    return pieces


def _pack_sentences(paragraph, max_chars):
    pieces = []
    current = ""
    for sentence in split_sentences(paragraph):
        if len(sentence) > max_chars:
            if current:
                pieces.append(current)
                current = ""
            pieces.extend(_hard_split(sentence, max_chars))
            continue
        candidate = (current + " " + sentence).strip()
        if current and len(candidate) > max_chars:
            pieces.append(current)
            current = sentence
        else:
            current = candidate
    if current:
        pieces.append(current)
    return pieces


def _tail_overlap(text, overlap_chars):
    if overlap_chars <= 0:
        return ""
    sentences = split_sentences(text)
    picked = []
    total = 0
    for sentence in reversed(sentences):
        if total + len(sentence) + 1 > overlap_chars:
            break
        picked.insert(0, sentence)
        total += len(sentence) + 1
    if picked:
        return " ".join(picked)
    if len(text) <= overlap_chars:
        return text
    cut = text.rfind(" ", 0, overlap_chars)
    if cut <= 0:
        cut = overlap_chars
    return text[:cut].strip()


def _markdown_units(text):
    """Return a list of (heading, paragraph) pairs in document order."""
    blocks = []
    heading = ""
    buffer = []
    for raw in text.splitlines():
        line = raw.rstrip()
        if line.lstrip().startswith("#"):
            if buffer:
                blocks.append((heading, "\n".join(buffer).strip()))
                buffer = []
            new_heading = line.lstrip().lstrip("#").strip()
            if new_heading:
                heading = new_heading
            continue
        buffer.append(line)
    if buffer:
        blocks.append((heading, "\n".join(buffer).strip()))

    units = []
    for block_heading, block_text in blocks:
        for paragraph in split_paragraphs(block_text):
            units.append((block_heading, paragraph))
    return units


def chunk_document(doc_id, text, max_chars=420, overlap_chars=80):
    if max_chars < 40:
        raise ValueError("max_chars must be at least 40")
    if overlap_chars < 0 or overlap_chars >= max_chars:
        raise ValueError("overlap_chars must be >= 0 and < max_chars")

    chunks = []
    parts = []
    part_len = 0
    current_heading = ""

    def flush():
        nonlocal parts, part_len
        if not parts:
            return
        body = "\n\n".join(parts).strip()
        if body:
            index = len(chunks)
            chunks.append(
                {
                    "id": "%s#%04d" % (doc_id, index),
                    "doc_id": doc_id,
                    "index": index,
                    "heading": current_heading,
                    "text": body,
                }
            )
        parts = []
        part_len = 0

    for heading, paragraph in _markdown_units(text):
        pieces = [paragraph]
        if len(paragraph) > max_chars:
            pieces = _pack_sentences(paragraph, max_chars)
        for piece in pieces:
            if parts and heading != current_heading:
                flush()
            if parts and part_len + len(piece) + 2 > max_chars:
                previous = "\n\n".join(parts)
                flush()
                overlap = _tail_overlap(previous, overlap_chars)
                if overlap and len(overlap) + len(piece) + 2 <= max_chars:
                    current_heading = heading
                    parts = [overlap]
                    part_len = len(overlap)
            if not parts:
                current_heading = heading
            parts.append(piece)
            part_len += len(piece) + 2
    flush()
    return chunks
