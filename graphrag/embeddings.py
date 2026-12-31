"""Local, deterministic embeddings: hashed bag of words and bigrams.

No model download, no network. This is a lexical vector, not a semantic one:
it rewards shared words and word bigrams only. See the README limits section.
"""

import hashlib
import math

from graphrag.textutil import content_words

DIM = 512


def _bucket(token, dim):
    digest = hashlib.blake2b(token.encode("utf-8"), digest_size=8).digest()
    value = int.from_bytes(digest, "big")
    return value % dim, (1.0 if (value >> 63) & 1 else -1.0)


def embed_text(text, dim=DIM):
    vector = [0.0] * dim
    words = content_words(text)
    counts = {}
    for word in words:
        counts[word] = counts.get(word, 0) + 1
    for i in range(len(words) - 1):
        bigram = words[i] + " " + words[i + 1]
        counts[bigram] = counts.get(bigram, 0) + 1
    for token, count in counts.items():
        weight = math.log(1.0 + count)
        if " " in token:
            weight *= 0.4
        index, sign = _bucket(token, dim)
        vector[index] += sign * weight
    norm = math.sqrt(sum(v * v for v in vector))
    if norm == 0.0:
        return vector
    return [v / norm for v in vector]


def cosine(a, b):
    if not a or not b:
        return 0.0
    return sum(x * y for x, y in zip(a, b))


def rank_chunks(query, chunks, top_k=4, dim=DIM):
    """Score chunks by cosine similarity. Ties break by chunk id."""
    query_vector = embed_text(query, dim)
    scored = []
    for chunk in chunks:
        score = cosine(query_vector, embed_text(chunk["text"], dim))
        scored.append((score, chunk["id"], chunk))
    scored.sort(key=lambda item: (-item[0], item[1]))
    out = []
    for score, chunk_id, chunk in scored[:top_k]:
        if score <= 0.0:
            continue
        out.append({"chunk_id": chunk_id, "score": round(score, 4), "chunk": chunk})
    return out
