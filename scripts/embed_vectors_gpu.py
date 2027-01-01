#!/usr/bin/env python3
"""Embed a chunks JSONL file with bge-small on a GPU into a TINYVEC1 file.

Usage (inside a GPU container that has sentence-transformers, with the model
folder and work folder mounted):
  python3 scripts/embed_vectors_gpu.py CHUNKS.jsonl HF_MODEL_DIR OUT.tiny

CHUNKS.jsonl lines need `id` and `text`. Output vectors are L2-normalized
float16 values in the TINYVEC1 format read by `tinyrag build --embed-vectors`.
"""
import json
import struct
import sys

import numpy as np
from sentence_transformers import SentenceTransformer


def main():
    if len(sys.argv) != 4:
        sys.exit("usage: python3 scripts/embed_vectors_gpu.py CHUNKS.jsonl HF_MODEL_DIR OUT.tiny")
    chunks_path, model_dir, out_path = sys.argv[1:4]
    rows = [json.loads(line) for line in open(chunks_path) if line.strip()]
    model = SentenceTransformer(model_dir, device="cuda", local_files_only=True)
    vectors = model.encode([row["text"] for row in rows], batch_size=256,
                           normalize_embeddings=True, convert_to_numpy=True,
                           show_progress_bar=True).astype(np.float16)
    with open(out_path, "wb") as handle:
        handle.write(b"TINYVEC1" + struct.pack("<II", len(rows), vectors.shape[1]))
        for row, vector in zip(rows, vectors):
            chunk_id = row["id"].encode()
            handle.write(struct.pack("<I", len(chunk_id)))
            handle.write(chunk_id)
            handle.write(vector.tobytes())
    print("wrote", out_path, len(rows), vectors.shape)
    return 0


if __name__ == "__main__":
    sys.exit(main())
