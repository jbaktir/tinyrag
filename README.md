# tinyrag

**A tiny graph RAG in Go: one static binary, the graph mapped read-only, cited answers or an honest abstain, built for AWS Lambda and Cloud Run.**

```bash
bash scripts/gate.sh
```

The gate builds the binaries, runs the Python and Go unit tests and benchmarks, runs the fixture corpus example, the folder question example and the retrieval eval example on checked-in fixtures, and runs the standalone RIE memory gate when `aws-lambda-rie` is installed. CI calls the same gate.

`tinyrag` turns a small corpus into a graph, answers questions from a prebuilt binary index, and scores itself against a no-graph baseline. The Go runtime in `go/` is the deployment target: standard library only, zero third-party modules, `CGO_ENABLED=0`. The first version (Python, standard library only) stays in `graphrag/` as the readable reference.

**Offline build, online answer.** Chunking, extraction, the graph build and chunk embeddings happen offline, outside Lambda. The Lambda loads the prebuilt index and the small embedding model, embeds the question inside the binary, and answers. Retrieval can be BM25, dense (bge-small) or hybrid. The graph can come from a separate graph-building system through `tinyrag build --graph graph.jsonl`; when no graph file is given, tinyrag falls back to its own offline text extraction.

## Related repos

- [chunk-graph](https://github.com/jbaktir/chunk-graph) builds `graph.jsonl` from text chunks. Tinyrag loads it with `tinyrag build --graph graph.jsonl`.
- [pdf-rag-bench](https://github.com/jbaktir/pdf-rag-bench) has 32 real PDFs, 300 questions and gold chunks. It measures recall@k and MRR, and calls `tinyrag eval --docs DIR --gold GOLD.jsonl`.

The chain: chunk-graph builds `graph.jsonl`, tinyrag answers, pdf-rag-bench measures.

## What it does

```
corpus/*.md
   | ingest     chunk by heading and paragraph, extract entities + relations
   |            (offline rules, or optional local LLM), fold into nodes/edges,
   |            incremental by sha256
   v
store.json       JSON graph, communities, summaries
   | build      seeded Louvain communities -> binary index graph.idx
   |            (strings blob, node/edge/chunk tables, BM25 postings, sorted edges)
   v
graph.idx        mapped read-only at query time (no JSON parsing, no heap copy)
   | ask        BM25, dense or hybrid + seed linking + up to 2 hops + path focus
   |            -> cited sentence or an honest abstain
   v
eval             exact-evidence score: graph+lexical vs no-graph, same budget
```

## Why Go

- AWS Lambda has a native Go runtime (`provided.al2023`), so there is no custom runtime shim.
- Go builds one static arm64 binary (6.81 MiB here; 2.79 MiB zipped with the fixture index) that starts in milliseconds.
- Go's standard library covers JSON, HTTP, SHA-256 and tests. This repo has no third-party modules.
- Compile time is short, memory stays low, and agents can read and maintain the code.

Rust is not used. The rule is: Rust only if the 256 MB memory gate fails and numbers prove Rust wins. On this box the handler peaks around 12 MiB under RIE, and the dense hybrid handler peaked at 122 MB on real Lambda at the 256 MB setting, so Rust is not justified. The pure-Go bge-small query embedder fits in the same static binary with zero third-party modules. Rust would enter only after a measured failure: a much lower memory cap that Go cannot meet after profiling, or a sub-millisecond startup requirement.

## Quickstart: fixture corpus

Requirements: Go 1.22 or newer. Nothing else for offline mode.

```bash
bash scripts/build.sh
./dist/tinyrag ingest corpus --store /tmp/store.json
./dist/tinyrag build --store /tmp/store.json --index /tmp/graph.idx
./dist/tinyrag summarize --store /tmp/store.json
./dist/tinyrag ask "Which company employs the engineer who maintains Orbit?" --index /tmp/graph.idx
./dist/tinyrag eval --index /tmp/graph.idx --gold eval/gold.jsonl
./dist/tinyrag bench --index /tmp/graph.idx --gold eval/gold.jsonl --iterations 500
```

CLI steps: `ingest`, `build`, `index`, `summarize`, `ask`, `qa`, `eval`, `export`, `bench`, `version`. Each step runs alone.

## Portable graph file (`graph.jsonl`) and related-chunk pull

A separate graph builder can own the graph. Tinyrag consumes its finished graph file when it builds the index. The file is a portable line-per-line JSON format (JSONL): one object per line, blank lines and lines starting with `#` are skipped.

| Line kind | Required fields | Meaning |
|---|---|---|
| node | `kind: "node"`, `id`, `type`, `label`, `chunk_ids` | one graph node; `chunk_ids` are the chunks it comes from |
| edge | `kind: "edge"`, `source`, `target`, `type`, `chunk_ids` | one directed edge from `source` node to `target` node; `chunk_ids` are the chunks the edge connects (source chunk first is a good convention) |

```json
{"kind":"node","id":"orbit-rule","type":"rule","label":"Orbit queue rule","chunk_ids":["orbit#0000"]}
{"kind":"node","id":"orbit-cap","type":"limitation","label":"Orbit nightly cap","chunk_ids":["orbit#0001"]}
{"kind":"edge","source":"orbit-rule","target":"orbit-cap","type":"LIMITATION","chunk_ids":["orbit#0000","orbit#0001"]}
```

The loader is strict. A bad line fails the build with a message that names the file and line number: invalid JSON, missing field, unknown kind, duplicate id, duplicate edge, undeclared edge node, or an unknown chunk id all fail.

```bash
# build from a separate graph file; chunks still come from the store
./dist/tinyrag ingest examples/exception-corpus --store /tmp/store.json
./dist/tinyrag build --store /tmp/store.json --graph examples/exception-graph.jsonl --index /tmp/graph.idx
./dist/tinyrag ask "How many Orbit tenant jobs can run per night?" --index /tmp/graph.idx
```

`tinyrag index --graph FILE` does the same without communities. If `--graph` is absent, tinyrag works exactly as before and extraction from text stays as the fallback. The index records whether its graph came from a graph file, so a fallback index keeps its old behaviour.

**Related-chunk pull.** For an index built from a graph file, each lexical hit pulls chunks on edges touching it (1-hop). A cheap word-list classifier in `internal/qualify` marks qualification-seeking questions (words such as except, exception, unless, exempt, excluded, limit, limitation, condition, only if, subject to, qualify, eligibility, and negated forms). For a flagged question, pulled `EXCEPTION`, `LIMITATION` and `CONDITION` chunks go right after the first lexical hit, inside top 5, with the relation shown. Other questions keep lexical hits in BM25 rank order at the start of the evidence list, with pulled chunks after all lexical hits. Pulled chunks are ordered by source hit then `EXCEPTION`, `LIMITATION`, `CONDITION`, then other types in edge order (no alphabetical type tie-break). Caps: at most 2 pulls per hit, or 3 when that hit has a direct `EXCEPTION` edge (`retrieve.MaxPulledPerHit`, `retrieve.MaxPulledPerHitException`), and 4 in total (`retrieve.MaxPulledChunks`). A chunk already in the lexical list is never pulled again; a directed edge from a top hit to it is kept only as relation metadata and does not change its kind or rank. Every evidence chunk has `kind` (`lexical` or `pulled`) and `sources`; pulled chunks carry `pulled_by` (`relation_type` and `source_chunk`), and `citation_details` carries the same `kind`, relation type and source chunk. Example text output: `Citations: orbit#0001 [pulled] (LIMITATION from orbit#0000), ...`. Path expansion still runs after this pull and is unchanged.

Add `--no-expand` to `ask`, `eval`, or `qa` to turn the pull off for comparison. `--no-graph` also turns it off and is the keyword-only baseline.

Checked-in example run by the gate (`examples/exception-corpus/`, `examples/exception-graph.jsonl`, `examples/exception-gold.jsonl`, 10 questions):

```bash
bash scripts/build.sh
bash examples/graph_example.sh
```

Measured on the 10-question exception fixture: **expand 1.00 (10/10)** with citations showing the exception/limitation chunk, **keyword-only 0.00 (0/10)**, and **`--no-expand` 0.00 (0/10)**. The top lexical hit is the rule chunk for every question; the answer sits in the linked exception or limitation chunk. `go test ./internal/eval` checks this fixture; `go test ./internal/graph` checks bad graph lines; `go test ./internal/qualify` checks the classifier word list; `go test ./internal/retrieve` checks the per-hit and total caps, type order, lexical-first ranking, the gated top-5 path, `--no-expand`, and that fallback indexes do not expand. See `docs/LIMITS.md` for what this does not prove.

## Cross-domain folder command

One command indexes a folder of `.txt` / `.md` / `.markdown` files in a temporary folder and answers one question from it. It never writes into the docs folder. Stdout is one JSON answer object (`answer`, `abstained`, `citations`, `paths`, `evidence`, `retrieval`, `mode`, `tokens`, `latency_ms`). This is the entry point for outside harnesses such as a PDF-domain eval; `eval/pdf-domains/` is owned by that other work and is not touched here.

```bash
./dist/tinyrag qa --docs examples/docs --question "Which system stores Cedar audit logs?"
```

Runnable checked-in example (two lines, after `scripts/build.sh`; the gate runs this too):

```bash
bash scripts/build.sh
bash examples/qa_folder.sh
```

Expected answer: `Ledger stores Cedar audit logs.` with citations `["ledger#0000"]`. `go test ./internal/folderqa` runs the same fixture through the Go API; `examples/qa_folder.sh` runs the CLI and checks the JSON.

## Retrieval eval (recall@k and MRR)

`tinyrag eval` has two modes. With `--index` and `eval/gold.jsonl` it runs the fixture exact-evidence comparison (below). With `--docs DIR` or `--store STORE.json` it scores chunk retrieval on a gold set; the cross-domain PDF harness calls this mode.

```bash
./dist/tinyrag eval --docs DIR --gold GOLD.jsonl
./dist/tinyrag eval --store STORE.json --gold GOLD.jsonl
```

It indexes the folder (or store) in a temporary folder, ranks evidence chunks (graph + BM25 by default; add `--no-graph` for lexical only), and prints the JSON report on stdout plus a small table on stderr (`--json` hides the table; `--out FILE` also writes the JSON).

**Gold-set JSONL format.** One JSON object per line. Blank lines and lines starting with `#` are skipped.

| Field | Required | Meaning |
|---|---|---|
| `id` | no | question id; defaults to `q01`, `q02`, ... |
| `question` | yes | question text |
| `gold_chunks` | one of these | array of labelled relevant chunk ids, for example `["ledger#0000"]` |
| `answer_span` | one of these | text that appears in the relevant chunks; chunks whose text contains the span (case-insensitive, whitespace normalized) become the gold chunks |

If both `gold_chunks` and `answer_span` are present, `gold_chunks` wins. Chunk ids have the form `docid#0000` and appear in the `retrieved` arrays of the JSON rows. An `answer_span` that matches no chunk is counted in `unresolved` and scores as a miss.

**Metrics.** `recall@1`, `recall@3`, `recall@5`: share of questions where at least one gold chunk is in the top k retrieved chunks. `MRR`: mean reciprocal rank of the first gold chunk. Retrieval uses an evidence budget of at least 5 chunks so recall@5 is measured. JSON fields: `n`, `graph`, `unresolved`, `recall_at_1`, `recall_at_3`, `recall_at_5`, `mrr`, and `rows` (each row has `id`, `question`, `gold_chunks`, `resolved`, `rank`, `reciprocal_rank`, `hit_at_1`, `hit_at_3`, `hit_at_5`, `retrieved`).

Checked-in tiny example (`examples/eval-retrieval.jsonl` over `examples/docs`, run by the gate):

```bash
bash scripts/build.sh
bash examples/eval_retrieval.sh
```

Example table (stderr) and JSON (stdout):

```
retrieval eval: n=3 source=docs:examples/docs graph=true unresolved=0
metric    score
recall@1  1.0000
recall@3  1.0000
recall@5  1.0000
MRR       1.0000
  ok   c1     rank=1 gold=ledger#0000
  ok   c2     rank=1 gold=cedar#0000
  ok   c3     rank=1 gold=cedar#0000
```

```json
{
  "gold": "examples/eval-retrieval.jsonl",
  "source": "docs:examples/docs",
  "n": 3,
  "graph": true,
  "unresolved": 0,
  "recall_at_1": 1,
  "recall_at_3": 1,
  "recall_at_5": 1,
  "mrr": 1
}
```

The JSON also has the `rows` array (left out here for brevity). The example has three questions: two use `gold_chunks` and one uses `answer_span`. `go test ./internal/eval` runs the same fixture through the Go API.

## Dense and hybrid retrieval

The query embedder is pure Go (no cgo, no third-party modules): `BAAI/bge-small-en-v1.5`, 12 layers, 384 hidden size, 12 heads, CLS pooling, L2-normalized output, with the query prefix `Represent this sentence for searching relevant passages: `. Weights are quantized per row to int8 with fp32 scales in a custom `TINYEMB1` file (33,915,843 B = 32.35 MiB). Chunk embeddings are made offline by the index builder; the question is embedded at query time inside the binary. This is the smallest free model tested that wins on pdf-rag-bench; pointwise int8 vectors keep the query embedder fast enough for Lambda. It was validated against GPU `sentence-transformers` bge-small vectors (cosine 0.9998 on chunks and queries).

Build the model file offline (the model file is not committed):

```bash
python3 scripts/build_embed_model.py HF_MODEL_DIR data/embed.tiny
```

`HF_MODEL_DIR` is a local `BAAI/bge-small-en-v1.5` folder with `config.json`, `vocab.txt` and `model.safetensors`; the script needs numpy and safetensors (offline only). `data/*.tiny` is gitignored.

Build an index with embeddings and query it:

```bash
./dist/tinyrag build --store /tmp/store.json --index /tmp/graph.idx --embed-model data/embed.tiny
./dist/tinyrag ask "Which company employs the engineer who maintains Orbit?" --index /tmp/graph.idx \
  --embed-model data/embed.tiny --retrieval hybrid --hybrid-weight 0.5
./dist/tinyrag eval --store /tmp/store.json --gold eval/gold.jsonl \
  --embed-model data/embed.tiny --retrieval hybrid --k-chunks 5 --chunks 5
```

| Retrieval mode | Ranking | Graph pull |
|---|---|---|
| `bm25` (default) | BM25 only; old indexes and commands are unchanged | 1-hop pull and gated exception placement as before |
| `dense` | cosine similarity between the query vector and chunk vectors | off in dense-only use; graph evidence is appended after dense hits when graph is on |
| `hybrid` | per-query min-max normalized BM25 and dense scores, weighted sum; `--hybrid-weight` is the BM25 weight (default 0.5) | lexical/fused hits first, then graph/pulled chunks, for fallback indexes; an external graph keeps the gated exception placement inside top 5 |

`--embed-vectors FILE` (TINYVEC1, fp16 vectors keyed by chunk id) lets a GPU builder supply chunk vectors offline; `--embed-model` makes the Go builder embed chunks itself. For indexes built from a portable graph file, pulled chunks still never outrank lexical hits; the exception gate places a pulled exception chunk right after the first lexical hit for qualification questions. `retrieve.DenseScorer` and `retrieve.HybridScorer` implement `retrieve.Scorer`; `retrieve.QueryEmbedder` is set in `retrieve.Options`, and an explicit `opts.Scorer` still wins. The index format is version 3 (176-byte header) with an int8 dense section plus one fp32 scale per chunk; version 2 indexes still open and read as BM25 indexes.

CLI flags: `--embed-model`, `--retrieval bm25|dense|hybrid`, `--hybrid-weight` on `build`, `index`, `ask`, `eval`, `qa`. `tinyrag qa` and `bootstrap` read the config file; `bootstrap` also reads `TINYRAG_EMBED_MODEL` and `TINYRAG_RETRIEVAL`.

## Config

Config is an optional plain JSON file: `tinyrag.json` in the working folder, or `--config PATH`, or `TINYRAG_CONFIG`. `tinyrag.example.json` is a checked-in example. A missing file gives the defaults with no warning. A bad optional value falls back to its default with one warning on stderr; bad JSON falls back all fields with one warning; unknown keys are ignored.

| Key | Default | Meaning |
|---|---|---|
| `index` | `"data/graph.idx"` | binary index path |
| `mode` | `"offline"` | `offline`, `llm`, or `auto` |
| `k_chunks` | `4` | lexical hits from the scorer |
| `hops` | `2` | max graph hops from seed entities |
| `max_chunks` | `4` | max evidence chunks (shared with baseline) |
| `max_paths` | `8` | max graph paths (path candidate cap is `max_paths * 32`) |
| `max_tokens` | `120` | max tokens for an LLM answer |
| `embed_model` | `""` | path to the `TINYEMB1` embedder file; empty turns embeddings off |
| `retrieval` | `"bm25"` | `bm25`, `dense`, or `hybrid` |
| `hybrid_weight` | `0.5` | BM25 weight in hybrid fusion (0 < weight <= 1) |

Precedence: CLI flag, then environment (`TINYRAG_INDEX`, `TINYRAG_MODE`, `TINYRAG_CONFIG`, `TINYRAG_EMBED_MODEL`, `TINYRAG_RETRIEVAL`), then config file, then defaults. `bootstrap`, `tinyrag ask`, `tinyrag eval`, and `tinyrag qa` read the config.

## Extension points and examples

Every extension point has a runnable example that a test runs:

| Seam | Where | Runnable example |
|---|---|---|
| Chunk scorer (embedding seam) | `retrieve.Scorer` in `Options.Scorer`; built-in `DenseScorer` and `HybridScorer` | `cd go && go test ./examples -run Example_scorer -v` (`go/examples/scorer_example_test.go`) |
| Config file | `internal/config` | `cd go && go test ./examples -run Example_config -v` (`go/examples/config_example_test.go`) |
| Folder command for harnesses | `tinyrag qa` / `internal/folderqa` | `bash examples/qa_folder.sh` (run by the gate and by `internal/folderqa` tests) |
| Retrieval eval for harnesses | `tinyrag eval --docs/--store` / `internal/eval/retrieval.go` | `bash examples/eval_retrieval.sh` (run by the gate; gold format in "Retrieval eval") |
| Optional LLM answerer | `mode=llm` / `mode=auto` over `net/http` | `go test ./internal/answer -run TestLLMAnswer` (stub OpenAI server; no real model run) |
| Portable graph file + related-chunk pull | `tinyrag build --graph FILE` / `internal/graph/graphfile.go` | `bash examples/graph_example.sh` (run by the gate; fixture in `examples/exception-*`) |

The BM25 default is `retrieve.BM25Scorer`; dense and hybrid are built in behind the same seam (`DenseScorer`, `HybridScorer`). To add another scorer, implement `Scorer` and pass it in `Options.Scorer`. Runtime packages `index`, `retrieve`, and `answer` never import `encoding/json`; a test enforces this.

## Measured numbers

Measured 2026-12-31 on the Linux box: AMD Ryzen 9 3900X (24 threads), 62 GiB RAM, x86_64, Go 1.27.5, Docker 29.7, standalone AWS Lambda RIE v1.38. Synthetic benchmark corpora come from `scripts/gen_bench_corpus.py` (deterministic, overlapping entities). Re-run with `scripts/bench.sh`; raw results go to `/tmp/tinyrag-bench/summary.json`.

### Binary and package size

| Artifact | Build | Size |
|---|---|---|
| Lambda `bootstrap` (arm64) | `CGO_ENABLED=0 GOOS=linux GOARCH=arm64`, `-trimpath -ldflags "-s -w"` | **7,143,584 B (6.81 MiB)** |
| Lambda zip (`dist/function.zip`, fixture BM25) | zip of arm64 `bootstrap` + fixture `data/graph.idx` | **2,925,790 B (2.79 MiB)** |
| Dense hybrid Lambda zip (pdf-rag-bench index) | arm64 `bootstrap` + `tinyrag.json` + `data/graph.idx` (491,850 B) + `data/embed.tiny` (33,915,843 B) | **33,521,697 B (31.97 MiB; 41,551,380 B uncompressed)** |
| `bge-small-en-v1.5` `TINYEMB1` model file | int8 per-row quantized, fp32 scales | **33,915,843 B (32.35 MiB)** |
| Local server binary (linux amd64) | same flags | 7,733,408 B (7.38 MiB) |
| CLI binary (linux amd64) | same flags | 7,712,928 B (7.36 MiB) |
| Cloud Run image | multi-stage build, distroless static nonroot | 17.1 MB |

The fixture zip is far below the 50 MB Lambda zip limit. The dense hybrid zip at the pdf-rag-bench index size is 31.97 MiB (below 50 MB, with about 18 MB of zip headroom); see `docs/LIMITS.md` for the dense size limit on larger corpora.

### Peak memory (`/usr/bin/time -v`, Maximum resident set size)

| Run | Corpus / index | Peak RSS | Limit | Result |
|---|---|---|---|---|
| `tinyrag ask` | fixture: 5 docs, 10 chunks, index 9 KB | 10.2 MiB (10,484 kB eval run) | — | — |
| `tinyrag ask` | 1,000 docs, 2,000 chunks, index 1.16 MiB | **8.4 MiB (8,564 kB)** | < 64 MB | **PASS** |
| `tinyrag ask` | 10,000 chunks (5,000 docs), index 5.59 MiB | **11.8 MiB (12,044 kB)** | < 128 MB | **PASS** |
| Lambda handler under RIE | fixture, 18 questions, 256 MB function setting | **11.6 MiB (11,868 kB), read from /proc** | 256 MB hard gate | **PASS** |

Streaming cut offline memory on the same 10,000-chunk corpus (5,000 docs, store 30.2 MB, bench runs): **`build` fell from 223.0 MiB (228,332 kB) to 65.5 MiB (67,040 kB)** and **`ingest` fell from 193.0 MiB (197,612 kB) to 45.8 MiB (46,908 kB)**. Both outputs stay byte-identical (the index sha256 and the fixture/10k store sha256 match the old binary; see [docs/LIMITS.md](docs/LIMITS.md)). `build` streams nodes/edges for communities, streams the community rewrite, and reads only chunks/nodes/edges for the index. `ingest` decodes old documents, entities and relations one document at a time, spools map sections to temp files, and folds nodes/edges incrementally. `tinyrag index` alone peaks at 65.4 MiB (66,956 kB). Offline steps are not part of the serving gate.

### Latency

| Measurement | Result |
|---|---|
| Fixture in-process ask, graph (`tinyrag bench`, 1,000 iterations) | **p50 0.5 ms, p95 3.6 ms, mean 0.85 ms** |
| Fixture in-process ask, no graph | p50 0.1 ms, p95 0.1 ms, mean 0.14 ms |
| Fixture `eval`, mean per question | **graph 0.9 ms, no-graph 0.1 ms** (v0.1 Python: 3.7 ms graph, 2.2 ms no-graph) |
| HTTP server warm, 360 requests | p50 0.95 ms, p95 4.18 ms, mean 1.47 ms |
| HTTP server cold start (spawn to `/api/health` 200, 20 runs) | **median 8.32 ms**, min 4.78 ms, max 21.54 ms |
| Lambda handler via RIE, 18 questions | first invoke (cold, includes RIE + spawn) 43.1 ms; **warm p50 7.96 ms, p95 15.71 ms**, mean 10.68 ms |
| 10k-chunk dense synthetic graph, one question | graph p50 about 11 ms, no-graph p50 about 6.5 ms |
| Dense/hybrid retrieval with bge-small (x86, warm) | query embedding dominates: pdfqa p50 539 ms dense / 522 ms hybrid; FinanceBench 116,650 chunks 760 ms dense / 910 ms hybrid; open-rag-bench 23k chunks 447 ms dense / 506 ms hybrid |
| Real AWS Lambda arm64 dense hybrid (pdf-rag-bench index) | cold init 384.6 ms + cold run 1950.0 ms (client wall 2.69 s); warm p50 1930.5 ms over 30 sequential invokes; max memory 122 MB of 256 MB |

Go benchmarks (`cd go && go test -run=^$ -bench=. -benchtime=1s -benchmem ./internal/answer/`):

```
BenchmarkRetrieve-24       1384    797115 ns/op   117868 B/op   2389 allocs/op
BenchmarkAsk-24            1491   1021536 ns/op   133521 B/op   2584 allocs/op
BenchmarkAskNoGraph-24     7800    150050 ns/op    18914 B/op    208 allocs/op
```

## Evaluation (honest table)

**The corpus is synthetic.** `corpus/` has 5 short markdown documents written for this repo (10 chunks), and `eval/gold.jsonl` has 18 questions: 12 single-hop and 6 multi-hop. One document pair per question is labelled in `gold_chunks`: the minimum chunk set that justifies the answer (both bridge chunks for a multi-hop question). This is a small smoke fixture, not a general benchmark.

Scoring is **exact evidence**: a question counts as correct only when the system does not abstain, the answer text contains the gold answer string, and the cited chunks cover **every** gold chunk. The no-graph baseline uses the same evidence budget (`k_chunks=4`, `max_chunks=4`) and the same extractive answerer; only graph traversal, seed linking and path focus are turned off.

Offline mode (`./dist/tinyrag eval --index /tmp/graph.idx --gold eval/gold.jsonl`), 2026-12-31:

| System | Accuracy | Exact evidence | Evidence recall | Single-hop | Multi-hop | Mean latency |
|---|---|---|---|---|---|---|
| graph + BM25 (Go) | **1.00** (18/18) | 1.00 | 1.00 | 1.00 (12/12) | 1.00 (6/6) | 0.9 ms |
| no graph (BM25 only, Go) | **0.67** (12/18) | 0.67 | 0.83 | 1.00 (12/12) | **0.00** (0/6) | 0.1 ms |
| graph + hashed words (Python v0.1 reference) | 1.00 (18/18) | 1.00 | 1.00 | 1.00 (12/12) | 1.00 (6/6) | 3.7 ms |
| no graph (Python v0.1 reference) | 0.67 (12/18) | 0.67 | 0.83 | 1.00 (12/12) | 0.00 (0/6) | 2.2 ms |

Why the graph wins here: every single-hop question passes in both modes, because the fact is in one sentence. All 6 multi-hop questions fail without the graph, because the second hop lives in another chunk. The graph mode follows the entity chain and cites both bridge chunks. The fixture questions share words with the graph relation types, so treat the gap as a mechanism check, not a quality claim.

## Retrieval benchmark results (dense and hybrid)

All rows use the same questions as the earlier runs. Historical pdf-rag-bench numbers (from `eval/pdf-domains/RESULTS.md` and `pdf-rag-bench/RESULTS.md`, which use a richer span-overlap hit rule) are kept here so the old loss is visible:

| Old pdf-rag-bench row (300 q, 162 chunks) | recall@1 | recall@3 | recall@5 | MRR |
|---|---|---|---|---|
| Python v0.1 tinyrag no-graph (old loss) | 0.603 | 0.823 | 0.870 | 0.713 |
| Go no-graph BM25 control | 0.710 | 0.873 | 0.913 | 0.797 |
| Go graph BM25 (tinyrag today) | 0.697 | 0.873 | 0.913 | 0.790 |
| pdf-rag-bench deterministic BM25 baseline | 0.683 | 0.860 | 0.903 | 0.773 |

The rerun below scores exact gold chunk ids for pdf-rag-bench (gold = `labels` in `questions.jsonl`) and the exception fixture, and uses the external harness rules for the other two (open-rag-bench and pdfqa: any chunk of the gold document; FinanceBench: gold page marker or gold document). Hybrid uses weight 0.5, k=5, max_chunks=5.

| Benchmark | System | recall@1 | recall@3 | recall@5 | MRR |
|---|---|---|---|---|---|
| pdf-rag-bench (300 q, 162 chunks) | plain BM25 (no graph) | 0.6867 | 0.8900 | 0.9300 | 0.7931 |
| pdf-rag-bench | tinyrag today (BM25 + graph) | 0.6700 | 0.8900 | 0.9300 | 0.7836 |
| pdf-rag-bench | tinyrag dense (no graph) | 0.6067 | 0.7867 | 0.8267 | 0.6982 |
| pdf-rag-bench | **tinyrag hybrid** | **0.7300** | 0.8833 | **0.9333** | **0.8118** |
| open-rag-bench (769 q, 100 PDFs, 22,956 chunks) | plain BM25 (no graph) | 0.9532 | 0.9896 | 0.9961 | 0.9718 |
| open-rag-bench | tinyrag today (BM25 + graph) | 0.9519 | 0.9896 | 0.9961 | 0.9712 |
| open-rag-bench | tinyrag dense (no graph) | 0.9610 | 0.9870 | 0.9909 | 0.9736 |
| open-rag-bench | **tinyrag hybrid** | **0.9792** | **0.9935** | **0.9974** | **0.9870** |
| FinanceBench (150 q, 84 docs, 116,650 chunks) | plain BM25 (no graph) | 0.2200 | 0.4000 | 0.4733 | 0.3152 |
| FinanceBench | tinyrag today (BM25 + graph) | 0.2267 | 0.4067 | 0.4733 | 0.3202 |
| FinanceBench | **tinyrag dense (no graph)** | **0.4400** | **0.6733** | **0.7800** | **0.5629** |
| FinanceBench | tinyrag hybrid | 0.3067 | 0.4400 | 0.5667 | 0.3923 |
| Exception fixture (10 q, 4 docs) | plain BM25 (no graph) | 0.0000 | 0.9000 | 1.0000 | 0.3750 |
| Exception fixture | tinyrag today (BM25 + graph) | 0.0000 | 0.9000 | 1.0000 | 0.3750 |
| Exception fixture | **tinyrag dense (no graph)** | **0.4000** | **1.0000** | **1.0000** | **0.6833** |
| Exception fixture | tinyrag hybrid (graph) | 0.0000 | **1.0000** | **1.0000** | **0.4167** |

Plain reading of the numbers, including regressions:

- pdf-rag-bench: hybrid beats plain BM25 and tinyrag today on recall@1 (+0.0433 / +0.0600), recall@5 (+0.0033), and MRR (+0.0187 / +0.0282). Hybrid recall@3 is 0.8833, slightly below 0.8900 (-0.0067). Dense alone loses to BM25 on all three recalls here, so dense is not the default.
- open-rag-bench: hybrid improves all four metrics over tinyrag today and plain BM25. Dense alone improves recall@1, MRR and doc hit@1, but recall@3 (0.9870) and recall@5 (0.9909) are slightly below BM25 (0.9896 / 0.9961).
- FinanceBench: both dense and hybrid beat the BM25 baselines; dense is clearly best (recall@1 0.4400, recall@5 0.7800). Hybrid is below dense there (0.3067 / 0.5667) because BM25 is weak on this corpus.
- Exception fixture: expansion accuracy stays 1.00 (the gate check). For exact gold chunks, dense improves recall@1 to 0.40; hybrid lifts recall@3 from 0.90 to 1.00 and MRR from 0.375 to 0.4167, while recall@1 stays 0 because the top lexical hit is the rule chunk and the pulled exception chunk follows it by design.

Reproduce pdf-rag-bench and the exception fixture from this repo:

```bash
bash scripts/build.sh
# Exception fixture, exact gold chunks (build model first; see Dense and hybrid retrieval)
./dist/tinyrag ingest examples/exception-corpus --store /tmp/exc-store.json
./dist/tinyrag build --store /tmp/exc-store.json --graph examples/exception-graph.jsonl \
  --index /tmp/exc.idx --embed-model data/embed.tiny
python3 scripts/eval_ask.py ./dist/tinyrag /tmp/exc.idx examples/exception-gold.jsonl --no-graph
python3 scripts/eval_ask.py ./dist/tinyrag /tmp/exc.idx examples/exception-gold.jsonl
python3 scripts/eval_ask.py ./dist/tinyrag /tmp/exc.idx examples/exception-gold.jsonl --no-graph --retrieval dense --embed-model data/embed.tiny
python3 scripts/eval_ask.py ./dist/tinyrag /tmp/exc.idx examples/exception-gold.jsonl --retrieval hybrid --embed-model data/embed.tiny

# pdf-rag-bench: labels become tinyrag gold_chunks; store from eval/pdf-domains/work/tinyrag_store.json
python3 -c 'import json; [print(json.dumps({"id": q["question_id"], "question": q["question"], "gold_chunks": q["labels"]})) for q in map(json.loads, open("../pdf-rag-bench/questions.jsonl"))]' > /tmp/pdfbench_gold.jsonl
./dist/tinyrag eval --store eval/pdf-domains/work/tinyrag_store.json --gold /tmp/pdfbench_gold.jsonl \
  --k-chunks 5 --chunks 5 --out /tmp/r-bm25.json >/dev/null
./dist/tinyrag eval --store eval/pdf-domains/work/tinyrag_store.json --gold /tmp/pdfbench_gold.jsonl \
  --k-chunks 5 --chunks 5 --retrieval hybrid --embed-model data/embed.tiny --out /tmp/r-hybrid.json >/dev/null
```

For the external benchmarks, build each `work/<bench>/store.json` with `tinyrag-external-eval` as before, then build an index with chunk vectors and score it with `scripts/eval_server.py`:

```bash
# chunks JSONL: one line {"id": chunk_id, "text": chunk_text} from store.json
python3 - <<'PY'
import json
s = json.load(open("work/financebench/store.json"))
with open("/tmp/financebench.jsonl", "w") as out:
    for doc in s["documents"].values():
        for c in doc["chunks"]:
            out.write(json.dumps({"id": c["id"], "text": c["text"]}) + "\n")
PY
# GPU container with sentence-transformers; scripts/embed_vectors_gpu.py writes TINYVEC1 fp16 vectors
docker run --rm --gpus all --entrypoint python3 \
  -v "$HOME/.cache/huggingface/hub:/hub:ro" -v /tmp:/work \
  michaelf34/infinity:latest /work/tinyrag/scripts/embed_vectors_gpu.py \
  /work/financebench.jsonl /hub/models--BAAI--bge-small-en-v1.5/snapshots/5c38ec7c405ec4b44b94cc5a9bb96e735b38267a /work/financebench.tiny
../../tinyrag/dist/tinyrag build --store work/financebench/store.json \
  --index work/financebench/emb.idx --embed-vectors /tmp/financebench.tiny
python3 ../../tinyrag/scripts/eval_server.py --bench financebench \
  --index work/financebench/emb.idx --questions results/questions/financebench.jsonl \
  --mode hybrid --embed-model /tmp/embed.tiny
```

Use `--bench open_ragbench` with `work/orb_100` and `--bench pdfqa` with `work/pdfqa` for the other two. The external chunk vectors were made with GPU `sentence-transformers` bge-small (same model), and query vectors come from the Go embedder; Go and GPU embedding cosine agreement was 0.9998. `tinyrag build --embed-model data/embed.tiny` also works without a GPU, but is much slower for 100k chunks.

## HTTP server and deploy

The same binary serves HTTP:

```bash
./dist/bootstrap-linux-amd64 -serve :8080 -index /tmp/graph.idx
curl -s localhost:8080/api/health
curl -s -X POST localhost:8080/api/ask -H 'Content-Type: application/json' \
  -d '{"question":"Who maintains Orbit?","use_graph":true}'
```

`PORT=8080 ./dist/bootstrap-linux-amd64` also works (Cloud Run style). Open `http://127.0.0.1:8080/` for a small web page.

### AWS Lambda (zip, `provided.al2023`, arm64, 256 MB)

`scripts/build.sh` writes `dist/bootstrap` (stripped arm64 static binary) and `dist/function.zip`. The handler accepts direct events `{"question": "..."}` and API Gateway HTTP API v2 / REST v1 events for `/api/ask`, `/api/health` and `/`.

```bash
aws lambda create-function \
  --function-name tinyrag \
  --runtime provided.al2023 --architectures arm64 --handler bootstrap \
  --memory-size 256 --timeout 10 \
  --role arn:aws:iam::<ACCOUNT_ID>:role/<LAMBDA_ROLE> \
  --zip-file fileb://dist/function.zip

aws lambda update-function-code --function-name tinyrag --zip-file fileb://dist/function.zip
```

The zip holds `bootstrap` at the root and the fixture index at `data/graph.idx`, which is the default `TINYRAG_INDEX` path (Lambda runs in `/var/task`). Set `TINYRAG_INDEX` in the function configuration to point at a different index.

### Google Cloud Run (container, distroless, 256 MiB, min 0, max 1)

`Dockerfile` builds the server and the fixture index in a Go builder stage, then copies only the static binary and `graph.idx` into `gcr.io/distroless/static-debian12:nonroot`. It listens on `$PORT` (default 8080).

```bash
gcloud builds submit --tag gcr.io/$PROJECT_ID/tinyrag
gcloud run deploy tinyrag --image gcr.io/$PROJECT_ID/tinyrag \
  --region us-central1 --platform managed --allow-unauthenticated \
  --memory 256Mi --cpu 1 --min-instances 0 --max-instances 1 --port 8080
```

**Real AWS Lambda ran on 2026-12-31** with the fixture BM25 index (us-east-1, `provided.al2023`, arm64, 256 MB, always-free tier, $0): cold init 55 ms plus 2.7 ms run, warm p50 1.6 ms over 30 sequential invokes, max memory 20 to 23 MB as Lambda reports it. The zip was 2.76 MiB (2,896,536 B). **Dense hybrid real AWS Lambda ran on 2027-01-01** on the same function settings and account (us-east-1, `provided.al2023`, arm64, 256 MB, always-free tier, $0), with the pdf-rag-bench index (162 chunks, 491,850 B) and the bge-small model in the zip: zip **33,521,697 B (31.97 MiB)**; cold init **384.6 ms** plus cold run **1950.0 ms** (client wall 2.69 s; one extra cold init 445.7 ms in the first batch); warm p50 **1930.5 ms** over 30 sequential invokes (max 3667.6 ms); max memory **122 MB** of 256 MB; 0 errors; the first pdf-rag-bench question cited the gold chunk `tax_guidance__irs_pub17#0000`. No S3 or other billable service was used; the function stays in the always-free tier. Cloud Run is not deployed yet; its image is built and run locally with Docker (17.1 MB, health and ask OK). Both targets use free-tier settings only.

## Run it locally with RIE

No Docker needed. The standalone AWS Lambda Runtime Interface Emulator runs the same `bootstrap` binary and exposes the Lambda runtime API on 9001 and invocations on 8080 in this build. The script forwards loopback 9000 to 8080 so the standard invocations URL works.

```bash
# one-time: standalone RIE (x86_64 build; use aws-lambda-rie-arm64 on arm64)
mkdir -p ~/.local/bin
curl -sSL -o ~/.local/bin/aws-lambda-rie \
  https://github.com/aws/aws-lambda-runtime-interface-emulator/releases/download/v1.38/aws-lambda-rie-x86_64
chmod +x ~/.local/bin/aws-lambda-rie

# build, make fixture index, start RIE, run 18 questions, print latency and
# peak RSS from /proc, check the 256 MB gate
bash scripts/local_rie.sh
```

Exact manual steps:

```bash
bash scripts/build.sh
./dist/tinyrag ingest corpus --store /tmp/store.json
./dist/tinyrag build --store /tmp/store.json --index /tmp/graph.idx
TINYRAG_INDEX=/tmp/graph.idx AWS_LAMBDA_FUNCTION_MEMORY_SIZE=256 \
  ~/.local/bin/aws-lambda-rie ./dist/bootstrap-local &

curl -s -X POST http://127.0.0.1:9000/2015-03-31/functions/function/invocations \
  -H 'Content-Type: application/json' \
  -d '{"question":"Who maintains Orbit?"}'
```

Repeated runs here measured peak RSS between 11.0 and 12.6 MB (VmHWM/VmRSS sampled from `/proc/<pid>/status` for the `bootstrap` process under RIE), well under the 256 MB gate. **The RIE run here used the amd64 build.** The arm64 `bootstrap` ran on real AWS Lambda on 2026-12-31 (us-east-1, `provided.al2023`, arm64, 256 MB, always-free tier, $0): cold init 55 ms plus 2.7 ms run, warm p50 1.6 ms over 30 sequential invokes, max memory 20 to 23 MB. See [docs/LIMITS.md](docs/LIMITS.md).

## Optional local LLM

`--mode llm` / `--mode auto` use an OpenAI-compatible endpoint over `net/http` (default `http://127.0.0.1:18020/v1`, overrides `--base-url`, `--model`, `TINYRAG_BASE_URL`). The client reads the bearer key from `VLLM_API_KEY` and sends `Authorization: Bearer <key>` on `/models` and `/chat/completions`. `--mode offline` is the default and never touches the network. A missing endpoint falls back to offline with a printed reason. An HTTP 401 fails loudly with an error that names `VLLM_API_KEY`; it does not silently fall back to offline. LLM answers must cite evidence chunk ids or the offline answer is used. Citation checking, bearer auth, 401 handling, and fallback are tested against stub OpenAI servers (`go/internal/llm/llm_test.go`, `go/internal/answer/llm_answer_test.go`, `go/cmd/tinyrag/main_test.go`). The Go LLM path was not run against a real model (the box GPU was busy). The offline path, which is the deployment path, is fully tested.

## Tests

```bash
cd go && go vet ./... && go test ./...
cd go && go test -run=^$ -bench=. -benchtime=1s -benchmem ./internal/answer/
bash scripts/gate.sh
```

Test files mirror the source file names. Index tests include table tests for the header and corruption cases, a build-then-load round trip, and a guard that the runtime packages (`index`, `retrieve`, `answer`) do not import `encoding/json` and answer from the mapped index alone. The eval is also a Go test (`internal/eval`): graph accuracy 1.00, no-graph about 0.67, shared budget.

## Repo layout

```
go/                      Go runtime (the deployment target)
  cmd/tinyrag            CLI: ingest, build, index, summarize, ask, qa, eval, export, bench
  cmd/bootstrap          Lambda handler and HTTP server (same binary, -serve or $PORT)
  internal/index         format.go, view.go (mmap view), bm25.go, paths.go
  internal/retrieve      retrieve.go, seeds.go, paths.go, scorer.go (the embedding seam), dense.go (dense + hybrid scorers)
  internal/embed         model.go, tokenizer.go, embed.go, vectors.go (pure-Go bge-small query embedder, TINYVEC1)
  internal/answer        answer.go (offline), llm_answer.go (optional model answer)
  internal/graph         graph.go (store), paths.go, folder.go (incremental fold), stream.go and stream_ingest.go (streaming store reads/writes)
  internal/folderqa      one-shot folder index + question for outside harnesses
  internal/config        optional plain JSON config with defaults
  internal/eval          eval.go (exact evidence), retrieval.go (recall@k and MRR)
  internal/lambda, httpapi, export, llm, pipeline, chunk, extract, community, summarize, textutil
  examples               runnable example tests for the extension points
examples/docs/           checked-in two-file fixture for tinyrag qa and retrieval eval
examples/qa_folder.sh    runnable README example for tinyrag qa
examples/eval-retrieval.jsonl  checked-in 3-question retrieval gold set (gold_chunks + answer_span)
examples/eval_retrieval.sh     runnable README example for tinyrag eval (docs and store modes)
examples/exception-corpus/     rule + exception/limitation fixture docs for the graph.jsonl example
examples/exception-graph.jsonl hand-written portable graph fixture
examples/exception-gold.jsonl  10-question exception gold set
examples/graph_example.sh      runnable README example for --graph and related-chunk pull
tinyrag.example.json     example config
corpus/                  synthetic fixture corpus (5 docs)
eval/gold.jsonl          18 synthetic gold questions
graphrag/                Python v0.1 reference (readable, not the deployment target)
tests/                   Python v0.1 tests
scripts/                 build.sh, gate.sh, local_rie.sh, rie_bench.py, bench.sh, gen_bench_corpus.py,
                         build_embed_model.py, embed_vectors_gpu.py, eval_ask.py, eval_server.py
docs/LIMITS.md           honest limits and trust notes
Dockerfile               Cloud Run image (distroless)
.github/workflows/ci.yml Python (3.11, 3.12, 3.13) + gate job on push and pull_request
```

## Python v0.1 (readable reference)

The original Python standard-library version stays in `graphrag/` with its tests, so the pipeline stays easy to read and compare. It still runs:

```bash
python3 -m graphrag ingest corpus
python3 -m graphrag build
python3 -m graphrag ask "Who maintains Orbit?"
python3 -m graphrag eval
python3 -m unittest discover -s tests
```

Python rules still apply there: absolute imports only, no type hints.

## Limits

The full honest list is in [docs/LIMITS.md](docs/LIMITS.md). The short version:

- **Synthetic fixture eval.** 18 questions over 5 documents; the graph-vs-no-graph gap is a mechanism check, not a quality claim. The 10-question exception fixture is also synthetic and only proves the pull mechanism.
- **Portable graph file is static.** Tinyrag loads the graph file at build time; it does not run the graph builder or update the graph at query time. The builder lives in its own repo.
- **Dense and hybrid have limits.** bge-small is an English 512-token model; dense alone loses to BM25 on pdf-rag-bench (recall@1 0.6067 vs 0.6867), and hybrid recall@3 on pdf-rag-bench is 0.8833 vs 0.8900. The dense hybrid Lambda zip fits at the pdf-rag-bench index size (31.97 MiB) but larger dense indexes add about 388 B per chunk plus the 32.35 MiB model and will exceed the 50 MB zip limit; see `docs/LIMITS.md`.
- **Offline memory.** On the 10k-chunk corpus, `build` dropped from 223.0 MiB to 65.5 MiB and `ingest` from 193.0 MiB to 45.8 MiB. Both still keep the folded graph or chunks in memory; see `docs/LIMITS.md`.
- **Path cap.** At most `max_paths * 32` = 256 candidate graph paths per question.
- **No Cloud Run deploy yet.** Lambda ran on real AWS (2026-12-31, always-free tier, $0); Cloud Run is tested locally only (Docker).
- **RIE here is amd64 only.** The arm64 binary ran on real AWS Lambda, not under RIE on this box.
- **LLM path untested against a real model.** It is stub-tested, sends `VLLM_API_KEY` as a bearer key, and fails loudly on HTTP 401; other endpoint errors still fall back to offline.

## What comes next

1. Real free-tier Cloud Run deploy with cloud cold-start and memory numbers (the free-tier Lambda arm64 256 MB deploy ran on 2026-12-31).
2. A reranker (dense and hybrid are now built in behind `retrieve.Scorer`) and a typed path score.
3. A larger gold set (60+ questions, 30+ docs) with a held-out half, run by the other eval chat through `tinyrag qa`.
4. Run the Go LLM path against the local model and publish token counts and latency.
5. Optional arm64 emulation, Docker image, and RIE checks in CI.
