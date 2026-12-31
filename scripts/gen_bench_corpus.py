#!/usr/bin/env python3
"""Generate a deterministic synthetic corpus for memory and latency runs.

Usage: gen_bench_corpus.py OUT_DIR DOCS CHUNKS_PER_DOC [SEED]

Each document has one heading per chunk and one short paragraph per chunk.
Entities and relation words overlap across documents, so the graph is shared.
"""

import os
import random
import sys

FIRST = ["Helios", "Orbit", "Mira", "Sable", "Onyx", "Beacon", "Piper", "Kestrel", "Harbor", "Okafor",
         "Tessa", "Priya", "Nadia", "Lumen", "Cedar", "Falcon", "Rowan", "Iris", "Atlas", "Quartz"]
SECOND = ["Alpha", "Beta", "Gamma", "Delta", "Echo", "Flint", "Grove", "Hollow", "Ivory", "Juniper",
          "Kite", "Lark", "Moss", "Noble", "Opal", "Pine", "Reed", "Stone", "Tide", "Vale"]
RELATIONS = [
    ("uses", False), ("maintains", False), ("depends on", False), ("runs in", False),
    ("stores", False), ("leads", False), ("employs", False), ("is used by", True),
    ("is maintained by", True), ("is built by", True), ("is part of", False),
]


def entity_names(seed, count):
    rng = random.Random(seed + 9000)
    names = []
    for index in range(count):
        names.append("%s%s%d" % (rng.choice(FIRST), rng.choice(SECOND), index))
    return names


def main():
    if len(sys.argv) < 4:
        print(__doc__.strip())
        return 2
    out_dir = sys.argv[1]
    docs = int(sys.argv[2])
    chunks_per_doc = int(sys.argv[3])
    seed = int(sys.argv[4]) if len(sys.argv) > 4 else 7
    os.makedirs(out_dir, exist_ok=True)
    rng = random.Random(seed)
    pool = entity_names(seed, 240)
    for doc_index in range(docs):
        lines = []
        doc_entities = rng.sample(pool, min(6, len(pool)))
        for chunk_index in range(chunks_per_doc):
            lines.append("# %s notes %d" % (doc_entities[chunk_index % len(doc_entities)], chunk_index))
            lines.append("")
            sentences = []
            for sentence_index in range(3):
                a = rng.choice(doc_entities)
                b = rng.choice(pool)
                while b == a:
                    b = rng.choice(pool)
                cue, passive = rng.choice(RELATIONS)
                if passive:
                    sentences.append("%s %s %s." % (a, cue, b))
                else:
                    sentences.append("%s %s %s for the %s workload." % (a, cue, b, rng.choice(["nightly", "batch", "edge", "core"])))
            lines.append(" ".join(sentences))
            lines.append("")
        path = os.path.join(out_dir, "doc_%05d.md" % doc_index)
        with open(path, "w", encoding="utf-8") as handle:
            handle.write("\n".join(lines))
    print("wrote %d documents (%d chunks expected) to %s" % (docs, docs * chunks_per_doc, out_dir))
    return 0


if __name__ == "__main__":
    sys.exit(main())
