# Changelog

All notable changes to tinyrag. Format follows Keep a Changelog. Fixed headings: Added, Changed, Fixed, Removed. Never edit a released section; add new work under `## [Unreleased]`.

## [Unreleased]

### Added

- Pure-Go dense retrieval in `internal/embed` (no cgo, no third-party modules): `BAAI/bge-small-en-v1.5` query embedder with BERT WordPiece tokenizer, 12-layer forward pass, CLS pooling, L2 normalization, query prefix, mmap read-only `TINYEMB1` model (33,915,843 B = 32.35 MiB, per-row int8 weights with fp32 scales), and `TINYVEC1` fp16 chunk-vector loader. Offline model builder in `scripts/build_embed_model.py`; `data/*.tiny` is gitignored.
- Index format version 3 (176-byte header) with an optional dense section (`FlagDense`, int8 vectors plus one fp32 scale per chunk); version 2 indexes still read as BM25 indexes. `tinyrag build --embed-model MODEL` embeds chunks with Go; `--embed-vectors FILE` loads offline GPU vectors.
- Dense and hybrid scorers behind the `retrieve.Scorer` seam: `DenseScorer` (cosine) and `HybridScorer` (per-query min-max BM25 + dense weighted sum, BM25 weight default 0.5); `retrieve.QueryEmbedder` in `Options`, explicit `opts.Scorer` still wins. Flags `--embed-model`, `--retrieval bm25|dense|hybrid`, `--hybrid-weight` on `build`, `index`, `ask`, `eval`, `qa`; config keys `embed_model`, `retrieval`, `hybrid_weight`; env `TINYRAG_EMBED_MODEL`, `TINYRAG_RETRIEVAL`; `folderqa` and `bootstrap` wiring.
- Reproducible dense/hybrid eval helpers: `scripts/eval_ask.py` (exact gold chunks from `tinyrag ask`), `scripts/eval_server.py` (external benchmark hit rules over HTTP), `scripts/embed_vectors_gpu.py` (GPU chunk vectors in `TINYVEC1`), and `scripts/build_embed_model.py`.
- Benchmark rerun (same questions, 2027-01-01) in README: pdf-rag-bench hybrid recall@1 0.7300 / recall@5 0.9333 vs old Python tinyrag 0.603/0.870 and Go BM25 0.6867/0.9300; open-rag-bench hybrid 0.9792 / 0.9974; FinanceBench dense 0.4400 / 0.7800 and hybrid 0.3067 / 0.5667 vs BM25 0.2200 / 0.4733; exception fixture hybrid recall@3 1.0000, MRR 0.4167 vs 0.9000 / 0.3750. Regressions are listed plainly (hybrid pdf recall@3 0.8833 vs 0.8900; dense alone below BM25 on pdf-rag-bench; dense open-rag-bench recall@5 0.9909 vs 0.9961; hybrid below dense on FinanceBench).
- Real AWS Lambda dense hybrid measurement (2027-01-01, us-east-1, `provided.al2023`, arm64, 256 MB, always-free tier, $0): pdf-rag-bench index zip 33,521,697 B (31.97 MiB), cold init 384.6 ms plus 1950.0 ms run, warm p50 1930.5 ms over 30 sequential invokes, max memory 122 MB of 256 MB, 0 errors.
- MIT `LICENSE`, matching the other public repos.
- README "Related repos" section linking chunk-graph and pdf-rag-bench.
- `.gitattributes` marks `eval/**` as documentation so GitHub reports Go as the primary language (the deployment target).

- Portable `graph.jsonl` input for `tinyrag build --graph FILE` and `tinyrag index --graph FILE`: one node or edge JSON object per line; a bad line fails with the file and line number. Without the file, tinyrag falls back to text extraction exactly as before. The index records the external-graph flag; the loader lives in `internal/graph/graphfile.go`.
- Related-chunk pull for graph-file indexes: each lexical hit pulls up to 2 chunks (4 total) on touching edges; lexical hits keep BM25 order and pulled chunks follow after all lexical hits, ordered by source hit then EXCEPTION, LIMITATION, CONDITION, then other types in edge order. Existing lexical chunks are never pulled again. Every evidence chunk has `kind` (`lexical` or `pulled`), pulled chunks carry `pulled_by` (`relation_type`, `source_chunk`), and answers carry `citation_details` with the same kind. `--no-expand` turns the pull off for comparison.
- Exception fixture and runnable example: `examples/exception-corpus/`, `examples/exception-graph.jsonl`, `examples/exception-gold.jsonl` (10 questions), and `examples/graph_example.sh` (run by the gate). Expand 1.00, keyword-only 0.00, `--no-expand` 0.00.
- `eval/pdf-domains/`: cross-domain PDF retrieval benchmark (32 official PDFs in 11 use cases, 162 chunks, 300 questions, 12 cross-domain). Committed scripts, manifest, chunks, questions, results and `RESULTS.md`; the 261 MB `corpus/` and generated `text/`/`work/` are gitignored and rebuilt by `scripts/fetch_pdfs.py` (manifest SHA-256 proves the corpus). `eval_retrieval.py` scores Go (BM25 control, graph on) and Python v0.1 (graph on, no-graph baseline) with time and peak memory, per-use-case tables, document-level metrics, cross-domain breakdown and worst academic misses.
- Exception/limitation split in `eval/pdf-domains/`: `make_exception_questions.py` mines qualifier spans offline from full extracted text and builds 40 questions across 9 use cases with rule chunk, exception chunk and verified ground-truth sentence. Evaluation reports keyword-only vs graph exception recall@5, exception-chunk retrieval, per-question ranks and graph-miss cause counts (no relation, rule not top hit, or qualifier in one chunk).
- Chunk-graph v0.1.0 rerun on the exception split in `eval/pdf-domains/exception_graph/`: `build_exception_graphs.py` writes the 242-chunk input and builds pattern-only and pattern+LLM (qwen4) graphs; `eval_exception_graph.py` scores tinyrag `--graph` and `--no-expand` over the 40 exception questions and original 300 on the same store, reporting lexical and pulled chunks separately. Pattern covers 34/40 exception chunks with an edge (3/40 linked to own rule), pattern+LLM covers 39/40 (19/40 linked to own rule); after the query gate, top-5 exception hits are 0/40 keyword, 5/40 pattern, 8/40 LLM (pulled evidence 0/40, 8/40, 22/40), and the 300 stays at R@5 0.910 / doc hit@1 0.877 for every mode. Committed graphs, reports, meta and results.

### Changed

- README now documents dense/hybrid retrieval (model choice, flags, config, index format) and adds the full before/after results table with the old BM25 loss rows; `docs/LIMITS.md` records dense model limits, dense hybrid Lambda size/runtime, and the 50 MB zip headroom limit on larger dense corpora.
- `docs/LIMITS.md` records the real Lambda size ladder on 2027-01-01 (256 MB, always-free tier, $0): 997 to 211,489 chunks, flat cold init 55 to 69 ms, warm p50 13 ms to 4.1 s, max memory 24 to 148 MB; the largest that fits is 323 documents/211,489 chunks (170.2 MB index, 49.5 MB zip), zip size breaks first.
- README and `docs/LIMITS.md` record the real AWS Lambda run on 2026-12-31 (us-east-1, `provided.al2023`, arm64, 256 MB, always-free tier, $0): cold init 55 ms plus 2.7 ms run, warm p50 1.6 ms over 30 sequential invokes, max memory 20 to 23 MB; zip size corrected to 2.76 MiB (2,896,536 B).
- README states plainly that chunking, extraction, graph build and embeddings happen offline outside Lambda; the Lambda only loads the prebuilt index and answers. `docs/LIMITS.md` documents the static graph file, pull cap/order, strict loader, and synthetic-fixture limits.

### Fixed

- For non-external-graph indexes in dense/hybrid mode, evidence keeps lexical/fused hits first and appends graph/pulled chunks after them, so the graph bonus cannot lower hybrid recall@1. External-graph exception placement inside top 5 is unchanged; pulled chunks still never outrank lexical hits.
- Related-chunk pull no longer outranks lexical hits. Evidence is lexical hits first in BM25 order, then pulled chunks after all lexical hits (cap 2 per hit, 3 when a hit has a direct EXCEPTION edge, 4 total, existing lexical chunks skipped), so the original 300 stays at R@5 0.910 and doc hit@1 0.877 with expansion on. Evidence and citations carry `kind` (`lexical` or `pulled`).
- Query gate for qualification-seeking questions (`internal/qualify`, word list with test): flagged questions place pulled `EXCEPTION`, `LIMITATION` and `CONDITION` chunks right after the first lexical hit inside top 5. The classifier flags 40/40 exception questions and 8/300 ordinary questions. Exception top-5 hits are 8/40 with the LLM graph (5/40 pattern), ranks 2/3/4/5 are 6/0/2/0; pulled evidence is 22/40. Raising the per-hit cap to 3 on direct EXCEPTION edges did not move those numbers; 14 pulled exception chunks use other relation types and stay outside top 5.
- `ExtractEntitiesFromText` no longer slices lowercased text with original byte offsets. Unicode case folding can change byte length (U+0130 expands, U+2126 and U+FB01 shrink), which panicked `tinyrag ingest` on real text. Offsets and case-insensitive cue matching now run on the original string only; chunk text is unchanged.
- The Python reference `extract_entities_from_text` now finds the cleaned entity span on the original text instead of on `text.lower()`. Case folding changes length for U+0130 (İ, expands to two characters) and U+2126 (Ω), so the lowercased offsets landed on the wrong characters and mis-ordered relations; regression tests cover both characters.
- LLM client sends `Authorization: Bearer <VLLM_API_KEY>` on `/models` and `/chat/completions`, and HTTP 401 now fails loudly with an error instead of silently falling back to offline.

### Removed

## [0.2.0] - 2026-12-31

First tagged release (`v0.2.0`): the Go runtime for AWS Lambda, Cloud Run and local HTTP, plus the Python v0.1 reference, streaming ingest and index build, the folder question command, and the retrieval eval command.

**Trust notes for this release.** The evaluation corpus (`corpus/`, `eval/gold.jsonl`) is **synthetic**: 5 short documents and 18 questions written for this repo. The graph-vs-no-graph gap is a mechanism check, not a general quality claim. **No real AWS Lambda deploy has run.** The handler is tested under the standalone RIE on this x86_64 box; the arm64 `bootstrap` was cross-compiled only. No Cloud Run deploy has run either. See `docs/LIMITS.md`.

Real numbers measured on this Linux box (x86_64, Ryzen 9 3900X, 62 GiB RAM, Go 1.27.5, Docker 29.7, standalone RIE v1.38, 2026-12-31). Reproduce with `scripts/bench.sh`, `scripts/local_rie.sh`, and `scripts/gate.sh`.

| Measurement | Result |
|---|---|
| arm64 Lambda `bootstrap` | 7,012,512 B (6.69 MiB) |
| Lambda zip `dist/function.zip` | 2,885,160 B (2.75 MiB) |
| CLI binary (amd64) / server binary (amd64) | 7,520,416 B / 7,594,144 B |
| Cloud Run image (distroless) | 17.1 MB |
| Peak RSS, ask, 1,000 docs / 2,000 chunks | 8.4 MiB (8,564 kB) |
| Peak RSS, ask, 10,000 chunks / 5,000 docs | 11.8 MiB (12,044 kB) |
| Peak RSS, Lambda handler under RIE, 256 MB setting | 11.6 MiB (11,868 kB), read from `/proc`; 256 MB gate PASS |
| Fixture ask latency, in-process (1,000 runs) | graph p50 0.5 ms, p95 3.6 ms, mean 0.85 ms; no-graph p50 0.1 ms |
| HTTP server warm, 360 requests | p50 0.95 ms, p95 4.18 ms, mean 1.47 ms |
| HTTP server cold start (spawn to health 200, 20 runs) | median 8.32 ms, min 4.78 ms, max 21.54 ms |
| Lambda handler via RIE, 18 questions | first invoke 43.1 ms; warm p50 7.96 ms, p95 15.71 ms, mean 10.68 ms |
| Eval on the synthetic fixture (exact evidence) | graph 1.00 (18/18) vs no-graph 0.67 (12/18); multi-hop 6/6 vs 0/6 |
| Build memory, 10,000-chunk corpus | 193.0 MiB before streaming -> **65.5 MiB (67,040 kB) after** |
| Ingest memory, 10,000-chunk corpus | 193.0 MiB before streaming -> **45.8 MiB (46,908 kB) after** |
| Retrieval eval example (`examples/eval-retrieval.jsonl`) | recall@1 1.00, recall@3 1.00, recall@5 1.00, MRR 1.00 (3 checked-in questions) |

### Added

- Go runtime in `go/` (standard library only, zero third-party modules): ingest, offline extraction, JSON graph store, seeded Louvain communities, summaries, binary index build, BM25 plus graph retrieval, cited answers with abstain, eval, export, and benchmarks.
- Binary index `TINYRAG2` mapped read-only with `syscall.Mmap` on unix; runtime packages (`index`, `retrieve`, `answer`) never import `encoding/json`, enforced by a test.
- Lambda handler and plain HTTP server in one `bootstrap` binary (`-serve`, `$PORT`, `AWS_LAMBDA_RUNTIME_API`); API Gateway v2/v1 and direct events.
- `Dockerfile` for Cloud Run (distroless static, 17.1 MB local image) and arm64 Lambda zip build in `scripts/build.sh`.
- Standalone RIE runner (`scripts/local_rie.sh`) that checks the 256 MB memory gate from `/proc`.
- `tinyrag qa --docs DIR --question "..."` (package `internal/folderqa`): one command indexes a folder of text files in a temp folder and prints one JSON answer. Checked-in example in `examples/docs/` and `examples/qa_folder.sh`.
- `tinyrag eval --docs DIR | --store STORE --gold GOLD.jsonl [--no-graph] [--json]`: retrieval eval that prints recall@1, recall@3, recall@5 and MRR as JSON (stdout) and a small table (stderr). Gold lines take `question` plus `gold_chunks` or `answer_span`; checked-in example `examples/eval-retrieval.jsonl` and `examples/eval_retrieval.sh`.
- Optional plain JSON config file (`tinyrag.json`, `--config`, `TINYRAG_CONFIG`, checked-in `tinyrag.example.json`) with a defaults table in README; a bad optional value falls back to its default with one warning.
- `retrieve.Scorer` interface and `BM25Scorer` default (the embedding seam), with a runnable example test in `go/examples/scorer_example_test.go`; config example test in `go/examples/config_example_test.go`.
- `docs/LIMITS.md` with the honest limits and trust notes, and this `CHANGELOG.md`.
- Python standard-library reference in `graphrag/`: ingest, extract, graph, Louvain communities, summaries, retrieval, extractive answers, eval, and tests; synthetic fixture corpus (5 documents) and 18-question gold set with graph vs no-graph eval.

### Changed

- `tinyrag build` and `tinyrag index` stream the store (`internal/graph/stream.go`): build peak RSS on the 10k-chunk corpus dropped from 223.0 MiB to 65.5 MiB, with a byte-identical index. Runtime mmap path is unchanged.
- `tinyrag ingest` streams the store (`internal/graph/stream_ingest.go`, `internal/graph/folder.go`): old documents, entities and relations are decoded one document at a time, spooled to temp sections, and folded incrementally; peak RSS on the same 10k-chunk corpus dropped from 193.0 MiB to 45.8 MiB. Output is byte-identical to the old ingest (`sha256` verified on the fixture and incremental add/update/remove runs).
- Split multi-concept files: `internal/index/{bm25,paths}.go`, `internal/graph/{paths,folder,stream,stream_ingest}.go`, `internal/answer/llm_answer.go`, `internal/eval/retrieval.go`, `internal/retrieve/{seeds,paths,scorer}.go`; tests split to mirror file names.
- `README.md` rewritten to the ten simplicity rules; `ARCHITECTURE.md` folded into README and `docs/LIMITS.md`.
- `scripts/gate.sh` is the one gate command: build, unit tests, fixture examples, folder example, retrieval eval example, and the RIE memory gate when installed. CI calls the same script.

### Fixed

- `tinyrag qa` copies its answer result out of the mapped index before closing the view, so returned evidence strings never point at unmapped memory.
- `tinyrag eval` retrieval mode treats an `answer_span` that matches no chunk as an unresolved miss instead of failing the whole run.

### Removed

- `ARCHITECTURE.md` (content moved to `README.md` and `docs/LIMITS.md`).

## [0.1.0] - 2026-12-31

### Added

- Python standard-library graph RAG reference in `graphrag/`: ingest, extract, graph, Louvain communities, summaries, retrieval, extractive answers, eval, and tests.
