# graphrag-from-scratch

**A small, readable, local-first graph RAG: chunk, extract a knowledge graph, find communities, retrieve with graph paths plus local search, answer with citations, and score it honestly against a no-graph baseline.**

No framework, no paid API, no server. Python 3.11+ standard library only. Every step is one short file you can read. Offline mode uses a deterministic rule-based extractor and a deterministic extractive answerer, so tests and the demo need no model. A local OpenAI-compatible model is optional.

## Quickstart (60 seconds)

Run from the repo root. Nothing to install for offline mode.

```bash
python3 -m graphrag ingest corpus                 # 5 markdown docs -> 10 chunks -> graph (incremental)
python3 -m graphrag build --export all            # Louvain communities + Cypher export (GEXF if networkx is installed)
python3 -m graphrag summarize                     # one summary per community
python3 -m graphrag ask "Which company employs the engineer who maintains Orbit?"
python3 -m graphrag eval                          # gold QA: graph+vector vs vector-only baseline
./scripts/gate.sh                                 # all tests + offline dry run on the fixture corpus
python3 -m graphrag serve                         # tiny web page on http://127.0.0.1:8765
```

Optional extras (imported only when used): `pip install networkx` for GEXF export, `pip install neo4j` for live Neo4j push.

## Pipeline

```
corpus/*.md
   |
   v
[ingest]  chunk by heading/paragraph (stable ids doc#0001)
          extract entities + relations per chunk   (offline rules  OR  local LLM)
          merge into graph nodes/edges             (same entity name -> one node; repeated edge -> higher weight)
          incremental: unchanged docs (sha256) are skipped; removed docs are dropped
   |
   v
store: plain Python dicts -> data/store.json
   {documents, doc_entities, doc_relations, nodes, edges, communities, summaries}
   |
   v
[build]   Louvain community detection (seeded, deterministic)   + optional export: Cypher / GEXF / Neo4j
   |
   v
[summarize]  one short summary per community (offline template OR local LLM)
   |
   v
[ask]     local embedding search over chunks (hashed bag of words + bigrams)
   +      link question to seed entities -> traverse up to N hops -> rank paths by words shared with the question
   ->     evidence chunks = vector hits + chunks on the best paths (same budget as baseline)
   ->     answer sentence + cited chunk ids + the graph paths used
   ->     no evidence, no answer: abstains instead of guessing
   |
   v
[eval]    gold questions -> exact-evidence score for graph+vector and for the no-graph baseline
```

CLI steps: `ingest`, `build`, `summarize`, `ask`, `eval`, `export`, `serve`. Each step runs alone and reads/writes `data/store.json` (`--store` changes the path). `python3 -m graphrag --help` lists all flags.

## Real output

Offline mode, fixture corpus, default settings:

```text
$ python3 -m graphrag ask "Which company employs the engineer who maintains Orbit?"
mode: offline (offline mode (no model calls))
Q: Which company employs the engineer who maintains Orbit?
Answer: Kestrel Labs employs Tessa Ward and Priya Nair.
Citations: people#0000, orbit#0000
Graph paths:
  - Orbit <-[MAINTAINS]- Tessa Ward <-[EMPLOYS]- Kestrel Labs
Seed entities: Orbit
Evidence chunks:
  [people#0000] vector,graph (score 0.874) Kestrel Labs is a company in Lisbon. Kestrel Labs employs Tessa Ward and Priya Nair. ...
  [orbit#0000] vector,graph (score 0.758) Orbit is a message queue maintained by Tessa Ward. Orbit delivers job events to Mira. ...
  ...
answer mode: offline-extractive | tokens: prompt=0 completion=0 | latency: 4.9 ms
```

`ingest` and `build` on the same corpus:

```text
added: helios_overview, mira, orbit, people, sable
store: 5 documents, 10 chunks, 15 nodes, 34 edges
latency: 6.2 ms

communities: 4 (louvain, seed=42, resolution=1.00, modularity=0.2504, levels=2)
sizes: 0:5, 1:5, 2:4, 3:1
exports written: data/exports/graph.cypher
```

Running `ingest` again with no file changes prints `skipped (unchanged): helios_overview, mira, orbit, people, sable` and extracts nothing.

## Evaluation (honest table)

Gold set: `eval/gold.jsonl`, 18 questions over the 5 fixture documents: 12 single-hop and 6 multi-hop. One fixture document pair per question is labelled in `gold_chunks`: the minimum chunk set that justifies the answer (both bridge chunks for a multi-hop question).

Scoring is **exact evidence**: a question counts as correct only when the system does not abstain, the answer text contains the gold answer string, and the cited chunks cover **every** gold chunk. The no-graph baseline uses the same chunk budget (max 4 evidence chunks, top-4 vector hits) and the same extractive answerer, with graph traversal, seed linking, and path focus turned off.

Offline mode (`python3 -m graphrag eval`), fixture corpus, 2026-12-31:

| System | Accuracy | Exact evidence | Evidence recall | Single-hop | Multi-hop | Mean latency |
|---|---|---|---|---|---|---|
| graph + vector | **1.00** (18/18) | 1.00 | 1.00 | 1.00 (12/12) | 1.00 (6/6) | 3.7 ms |
| no graph (vector only) | **0.67** (12/18) | 0.67 | 0.83 | 1.00 (12/12) | **0.00** (0/6) | 2.2 ms |

Read this table with care:

- Every single-hop question passes in both modes. The vector-only baseline is already enough for facts written in one sentence.
- All 6 multi-hop questions fail without the graph. The baseline returns only the first hop (`Orbit is a message queue maintained by Tessa Ward.` for the question above), because the second hop lives in another chunk and needs the entity chain.
- The graph wins here because the multi-hop questions share words with the relation types in the graph (`maintains`, `employs`, `leads`, `shows`, `depends`, `runs`, `works`). Questions worded without those words are a known limit (see below).
- This is 18 questions over a 5-document fixture corpus written for this repo. It shows the mechanism works. It is not a general benchmark and not an independent test set.

## Local model (optional, OpenAI-compatible)

Default base URL: `http://127.0.0.1:18020/v1` (Joe's box, no key). Overrides: `GRAPHRAG_BASE_URL`, `GRAPHRAG_MODEL`, `GRAPHRAG_TIMEOUT`, `GRAPHRAG_API_KEY`, `GRAPHRAG_MODE`.

```bash
python3 -m graphrag ingest corpus --mode llm       # small per-chunk prompt; JSON extraction
python3 -m graphrag build
python3 -m graphrag summarize --mode llm           # 2-sentence summary per community
python3 -m graphrag ask "..." --mode llm           # answer with [chunk_id] citations, validated
```

- `--mode offline` (default) never touches the network.
- `--mode llm` / `--mode auto` check `/v1/models` first. If no model answers, the command prints `fallback to offline: ...` and runs the offline path. A failed or unparsable reply for one chunk also falls back to the offline extractor for that chunk.
- LLM answers must cite evidence chunk ids. A reply with no valid citation is replaced by the offline extractive answer, with `fallback:` printed.
- Every command prints `tokens: prompt=... completion=... calls=... estimated=...` and `latency: ... ms`. Token counts come from the API `usage` field; if the server omits it, they are estimated from the text and marked `estimated=yes`.

**Status of the real run (2026-12-31): not done.** The endpoint `http://127.0.0.1:18020/v1/models` did not answer. The stopped container `qwen4-qwen4-1` was started once and exited by itself with:

```text
ValueError: Free memory on device cuda:0 (20.54/23.56 GiB) on startup is less than
desired GPU memory utilization (0.92, 21.67 GiB).
```

Another process uses about 2.7 GiB of GPU memory. The container was left stopped as found. No token counts or latency from a real model run exist yet. The LLM code path (models call, chat call, usage accounting, error handling, fallback) is tested against a stub OpenAI-compatible HTTP server in `tests/test_llm.py`. When the GPU is free, run the four `--mode llm` commands above and record the printed tokens and latency.

## What is in the repo

```
graphrag/
  textutil.py    tokenizer, sentence splitter, name normalisation, token estimate
  chunking.py    deterministic markdown chunker with headings and overlap
  llm.py         OpenAI-compatible client, usage accounting, offline fallback
  extract.py     offline rule extractor, LLM prompt, defensive JSON parser
  graph.py       dict graph store, incremental fold, JSON persistence, BFS paths
  community.py   seeded Louvain + modularity
  summarize.py   community summaries (offline template or LLM)
  embeddings.py  local deterministic hashed bag-of-words/bigram embeddings
  retrieve.py    seed linking, path relevance, hybrid evidence selection
  answer.py      extractive answerer with citations and paths; LLM answerer; abstain
  eval.py        gold loader, exact-evidence scoring, graph vs no-graph comparison
  export.py      Cypher text, NetworkX GEXF, optional Neo4j driver push
  serve.py       tiny page: GET /, POST /api/ask
  cli.py         ingest, build, summarize, ask, eval, export, serve
corpus/          5 short markdown documents (fixture)
eval/gold.jsonl  18 gold questions
tests/           73 unittest tests (stdlib unittest, no test framework)
scripts/gate.sh  runs tests + offline dry run on the fixture corpus
```

Exports: `python3 -m graphrag build --export all --out-dir data/exports` writes `graph.cypher` (plain `MERGE`/`MATCH` statements, no driver needed) and `graph.gexf` (needs `pip install networkx`). `python3 -m graphrag export --neo4j-uri bolt://... --neo4j-user neo4j` pushes the Cypher to a running Neo4j with the optional `neo4j` driver (password from `NEO4J_PASSWORD`).

Code rules in this repo: absolute imports only, no type hints, standard library first.

## Limits (what v0.1 cannot do)

- **The extractor decides the graph.** Offline extraction is rules: capitalised name phrases and a small cue-verb list (`uses`, `maintains`, `depends on`, `runs in`, ...). It misses pronouns, coreference, facts with no cue verb, and entities written in lowercase. The LLM extractor is better read but depends on the local model and can still miss or invent relations.
- **Embeddings are lexical, not semantic.** The local embedding is a hashed bag of words and bigrams (512 numbers, no model). It rewards shared words only. Synonyms, paraphrase, and different word forms outside the simple prefix/stem match are invisible. `authenticates` and `depends on` are not linked by meaning.
- **Multi-hop retrieval needs word overlap.** A path is ranked by how many question words appear in its node names and relation types. A question that asks about a chain with unrelated words can pick the wrong second hop. v0.1 has no query rewriting and no reranker.
- **The offline answer is one sentence.** It scores sentences in the retrieved chunks and returns the best one. It can return a true but terse sentence, or a sentence that names the right entity for a partly wrong reason. Scoring only checks the gold answer string and the cited chunks, so this leniency affects the table.
- **Fixture-sized evidence.** The graph win (1.00 vs 0.67) comes from 6 multi-hop questions on 5 documents. Treat it as a smoke test, not a quality claim.
- **Scale.** Ingest is incremental for extraction (unchanged files are skipped by sha256), but the node/edge aggregates are re-folded from per-document records on each change, and retrieval scans all chunks linearly. Fine for hundreds of short documents, not for large corpora.
- **Stale communities after ingest.** `ingest` clears communities and summaries when the graph changes. Run `build` and `summarize` again after adding documents.
- **Louvain is compact.** Ties depend on the seed. A rare entity with no relations (for example `March`) becomes its own one-entity community and gets a thin summary.
- **No production surface.** `serve` binds `127.0.0.1`, has no auth, no rate limits, no concurrency control. It is a local viewer, not a service.
- **Ingestion formats.** Markdown and plain text only. No PDF, HTML, tables, images, or code-aware chunking. No streaming answers.

## What v0.2 needs

1. Run the real local model and publish the LLM-mode token counts, latency, and evaluation numbers next to the offline table.
2. Replace hashed embeddings with a real local embedding model (the box has an embedding service on `127.0.0.1:18021`) and measure the change.
3. Better entity resolution (aliases, case, plurals) and a stronger extractor prompt with sampled validation.
4. A larger, independently written gold set so the graph-vs-no-graph claim is not tied to fixture wording.
5. Rerank merged evidence, and add a typed path score that does not depend only on shared words.
