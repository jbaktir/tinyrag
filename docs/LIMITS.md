# tinyrag limits and trust notes

This file lists what tinyrag v0.2.0 does not do, what was measured, and what was not verified. Numbers come from this Linux box (x86_64, Go 1.27.5, RIE v1.38, 2026-12-31). Re-run `scripts/bench.sh`, `scripts/local_rie.sh`, and `scripts/gate.sh` to reproduce.

## Eval and trust

- **The gold set is a small synthetic fixture.** `corpus/` has 5 short markdown documents (10 chunks) written for this repo. `eval/gold.jsonl` has 18 questions: 12 single-hop and 6 multi-hop. Questions share words with the graph relation types, so the 1.00 vs 0.67 gap is a mechanism check, not a general quality claim. A larger, held-out gold set is not in this repo.
- **Exact-evidence scoring.** A question counts as correct only when the answer does not abstain, the answer text contains the gold answer string, and the cited chunks cover every gold chunk. The no-graph baseline uses the same evidence budget and the same extractive answerer.
- **Retrieval eval semantics.** `tinyrag eval --docs DIR | --store STORE --gold GOLD.jsonl` scores chunk retrieval on a gold JSONL. `recall@k` is the share of questions where at least one gold chunk is in the top k retrieved chunks; `MRR` is the mean reciprocal rank of the first gold chunk. Retrieval uses an evidence budget of at least 5 chunks so recall@5 is measured. `gold_chunks` are used as given (an id missing from the index counts as a miss). `answer_span` matches chunks by case-insensitive, whitespace-normalized substring over chunk text; a span that matches no chunk is counted in `unresolved` and scores as a miss. The checked-in example has only 3 questions over 2 documents; it checks the command, not retrieval quality.
- **The offline answerer returns one sentence.** It scores sentences in the evidence chunks and returns the best one. It can be terse or right for a partly wrong reason; scoring checks only the gold answer string and the cited chunks.
- **Extraction is rules-based in offline mode.** Capitalised name phrases plus a small cue-verb list. It misses pronouns, coreference, facts without a cue verb, and lowercase names. The optional LLM extractor exists but was not run against a real model here.
- **No embeddings in v0.2.0.** BM25 is lexical. Synonyms, paraphrase, and word forms beyond simple prefix/stem matches are invisible. `retrieve.Scorer` is the documented seam; see `go/examples/scorer_example_test.go`.

## Portable graph file and related-chunk pull

- **The graph builder is a separate system.** Tinyrag only consumes a finished `graph.jsonl` at build time. This repo does not include the builder. Chunking, extraction, the graph build and any embeddings happen offline, outside Lambda; the Lambda only loads the prebuilt index and answers.
- **Fallback extraction is unchanged.** When no `--graph` file is given, tinyrag builds the graph with its own offline text rules exactly as in v0.2.0. The related-chunk pull only runs for indexes marked as built from a graph file, so fallback indexes keep their old behaviour and numbers.
- **The pull is a simple 1-hop rule, not a legal reasoner.** For each lexical hit, tinyrag pulls chunks on edges touching it, capped at 2 per hit (3 when the hit has a direct `EXCEPTION` edge) and 4 total. A word-list classifier in `internal/qualify` flags qualification-seeking questions; for those, pulled `EXCEPTION`, `LIMITATION` and `CONDITION` chunks go right after the first lexical hit inside top 5. Other questions keep lexical hits first in BM25 order, with pulled chunks after all lexical hits in source hit order and type order `EXCEPTION`, `LIMITATION`, `CONDITION`, then other types. A chunk already in the lexical list is never pulled again. It does not check whether the relation is logically relevant, resolve contradictions, or follow 2-hop exception chains. If the graph file leaves out an exception edge, the exception chunk is not pulled. The classifier flags 8/300 ordinary questions and 40/40 exception questions; non-qualification edges such as `REFERENCE` are not gated, so 14/22 pulled exception chunks still stay outside top 5.
- **The pull depends on edge direction for chunks already found lexically.** A chunk that is already a lexical hit is only tagged as pulled when the edge points from the top-hit source node chunk to the target node chunk. A new chunk reached from either side is pulled. This avoids boosting a rule chunk just because its exception was also a lexical hit.
- **The exception fixture is synthetic and small.** 10 questions over 4 short documents and a hand-written graph file. Expand scores 1.00, keyword-only 0.00, and `--no-expand` 0.00. This proves the pull and citation path works; it does not prove general exception recall on real documents. The separate PDF eval will later add exception-type questions.
- **Graph file validation is strict.** Unknown chunk ids, undeclared edge nodes, duplicate ids or edges, missing fields, and bad JSON all fail the build with the file and line number. Extra fields are ignored; comments start with `#`.
- **No graph edits at query time.** The index is read-only and static. A new graph file needs a rebuild of the index.

## Runtime limits

- **Path candidate cap is 256.** Retrieval scores at most `max_paths * 32` (default 8 * 32 = 256) graph paths per question. A relevant path outside the first 256 discovered paths is missed. On the dense 10k-chunk synthetic graph, ask latency is about 11 ms p50, not single-digit.
- **No production surface.** No auth, rate limits, or concurrency control. Markdown, plain text, and `.txt/.md/.markdown` folders only. No streaming answers.
- **Cold start varies.** HTTP cold-start runs on this box ranged from 4.8 ms to 37.3 ms across sessions (median 8.32 ms in the latest bench run). The Lambda RIE cold invoke includes RIE overhead that real Lambda replaces with its own init.

- **Lambda size ceiling (2027-01-01).** On real AWS Lambda (us-east-1, `provided.al2023`, arm64, 256 MB, always-free tier, $0), real indexes from open-rag-bench, FinanceBench, pdfQA and the 32-PDF corpus ran at 997, 10,071, 51,026, 102,648, 116,650, 177,633, 207,079 and 211,489 chunks. Every size deployed and answered 20 to 25 matching real questions with 0 errors and 0 abstains. Cold init stayed flat at 55 to 69 ms; max memory grew from 24 MB to 148 MB; warm p50 grew from 13 ms to 4.1 s (p95 5.8 s). The largest that fits is 323 documents, 211,489 chunks, a 170.2 MB index and a 49.5 MB zip (47.23 MiB) baked into the deployment zip, not fetched from S3. Zip size breaks first: unzipped size (177.4 MB) is under the 250 MB limit, and memory (148 of 256 MB) and query time (p95 5.8 s of the 10 s timeout) still have room. Document hit on the 25-question set was 92 to 95% at 1k to 10k chunks (open-rag-bench) and 32 to 36% on FinanceBench at 51k to 211k chunks. No S3 or other billable service was used; past the always-free tier, more than 1M requests or 400,000 GB-s a month would cost money.
- **RIE port forwarding.** This RIE build listens on 8080 (Runtime API 9001); `scripts/local_rie.sh` adds a loopback proxy 9000 -> 8080 so the documented 9000 invocation URL works.

## Build-time memory

The 256 MB gate applies to the serving binary, which maps the index read-only. Offline steps use more memory, but both `build` and `ingest` now stream the store.

| Step (10,000-chunk corpus, 5,000 docs, store 30.2 MB) | Peak RSS | Note |
|---|---|---|
| `tinyrag build` before streaming | 223.0 MiB (228,332 kB) | full store decoded, Louvain, full store save, index build |
| `tinyrag build` in v0.2.0 | **65.5 MiB (67,040 kB)** | stores streamed; index byte-identical |
| `tinyrag index` in v0.2.0 | 65.4 MiB (66,956 kB) | index only, no communities |
| `tinyrag ingest` before streaming | 193.0 MiB (197,612 kB) | full store decoded and re-marshaled |
| `tinyrag ingest` in v0.2.0 (fresh) | **45.8 MiB (46,908 kB)** | docs decoded one at a time, spooled to disk, folded incrementally |
| `tinyrag ingest` in v0.2.0 (unchanged rerun) | 49.9 MiB (51,084 kB) | was 202.8 MiB (207,620 kB) before streaming |
| `tinyrag ask` in v0.2.0 | 11.8 MiB (12,044 kB) | mapped index, 10k-chunk corpus |
| Lambda handler under RIE, fixture, 256 MB setting | 11.6 MiB (11,868 kB) | `/proc` VmHWM |

`build` streams the store in three steps: communities read only seed, nodes, and edges; the community rewrite copies the other JSON fields as a stream and clears summaries; the index build reads only chunks, nodes, and edges while skipping per-document entity and relation records without decoding them. `ingest` streams old documents, entities, and relations one document at a time, writes the three map sections to temp spool files, folds nodes and edges incrementally, and writes the new store atomically. Its output is byte-identical to the old ingest: the fixture store sha256 is `043c92b28db75136d667c9d4c7790879922147d50fee3a80a88f43fb7dd13aeb`, the 10k-chunk store sha256 is `b8cb71309df4eea4ae729dfc48bfa2472bb03bf7090ede7d32f40307e3f6e5de`, and fresh, unchanged rerun, update, add, and remove runs matched the old binary. `tinyrag qa` and retrieval eval use `LoadForIndex` and a temporary folder; they do not run Louvain.

Remaining build-time limits: the folded node/edge map stays in memory (29k edges for the 10k fixture), the index build still decodes all chunk text into memory before writing, and ingest makes several passes over the old store JSON. A corpus with millions of chunks would need a true per-document index writer and a different store layout.

## Unverified or not done

- **Real AWS Lambda ran on 2026-12-31.** The arm64 zip (2.76 MiB, 2,896,536 B) ran on `provided.al2023` in us-east-1 at 256 MB on the AWS always-free tier, cost $0: cold init 55 ms plus 2.7 ms run, warm p50 1.6 ms over 30 sequential invokes, max memory 20 to 23 MB as Lambda reports it. This was one small fixture index and two questions, not a broad benchmark. `gcloud run deploy` was not run; the Cloud Run image is built and run under Docker locally (17.1 MB, health and ask OK).
- **RIE here is amd64 only.** The RIE run used the amd64 build of the same source. The arm64 `bootstrap` ran on real AWS Lambda, not under RIE on this box; this box has no arm64 emulator.
- **LLM path untested against a real model.** The box GPU was busy. `internal/llm/llm_test.go`, `internal/answer/llm_answer_test.go`, and `cmd/tinyrag/main_test.go` test bearer auth from `VLLM_API_KEY`, loud HTTP 401 failures, citation checking, token accounting, and fallback against stub OpenAI servers, but no real model answer was generated. A missing model key or endpoint still falls back to offline; a 401 stops the command with an error.
- **No cross-domain eval here.** `eval/pdf-domains/` belongs to the other chat and was not created or edited. `tinyrag qa --docs DIR --question "..."` and `tinyrag eval --docs DIR --gold GOLD.jsonl` are the documented commands for that harness; `examples/qa_folder.sh`, `examples/eval_retrieval.sh`, and the Go tests run them on checked-in fixtures.
