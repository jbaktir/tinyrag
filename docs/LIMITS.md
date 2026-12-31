# tinyrag limits and trust notes

This file lists what tinyrag v0.3 does not do, what was measured, and what was not verified. Numbers come from this Linux box (x86_64, Go 1.27.5, RIE v1.38, 2026-12-31). Re-run `scripts/bench.sh`, `scripts/local_rie.sh`, and `scripts/gate.sh` to reproduce.

## Eval and trust

- **The gold set is a small synthetic fixture.** `corpus/` has 5 short markdown documents (10 chunks) written for this repo. `eval/gold.jsonl` has 18 questions: 12 single-hop and 6 multi-hop. Questions share words with the graph relation types, so the 1.00 vs 0.67 gap is a mechanism check, not a general quality claim. A larger, held-out gold set is not in this repo.
- **Scoring is exact evidence.** A question counts as correct only when the answer does not abstain, the answer text contains the gold answer string, and the cited chunks cover every gold chunk. The no-graph baseline uses the same evidence budget and the same extractive answerer.
- **The offline answerer returns one sentence.** It scores sentences in the evidence chunks and returns the best one. It can be terse or right for a partly wrong reason; scoring checks only the gold answer string and the cited chunks.
- **Extraction is rules-based in offline mode.** Capitalised name phrases plus a small cue-verb list. It misses pronouns, coreference, facts without a cue verb, and lowercase names. The optional LLM extractor exists but was not run against a real model here.
- **No embeddings in v0.2 or v0.3.** BM25 is lexical. Synonyms, paraphrase, and word forms beyond simple prefix/stem matches are invisible. `retrieve.Scorer` is the documented seam; see `go/examples/scorer_example_test.go`.

## Runtime limits

- **Path candidate cap is 256.** Retrieval scores at most `max_paths * 32` (default 8 * 32 = 256) graph paths per question. A relevant path outside the first 256 discovered paths is missed. On the dense 10k-chunk synthetic graph, ask latency is about 11 ms p50, not single-digit.
- **No production surface.** No auth, rate limits, or concurrency control. Markdown, plain text, and `.txt/.md/.markdown` folders only. No streaming answers.
- **Cold start varies.** HTTP cold-start runs on this box ranged from 5.7 ms to 37.3 ms across sessions (median 15.8 ms in the latest bench run). The Lambda RIE cold invoke includes RIE overhead that real Lambda replaces with its own init.
- **RIE port forwarding.** This RIE build listens on 8080 (Runtime API 9001); `scripts/local_rie.sh` adds a loopback proxy 9000 -> 8080 so the documented 9000 invocation URL works.

## Build-time memory

The 256 MB gate applies to the serving binary, which maps the index read-only. Offline steps use more memory.

| Step (10,000-chunk corpus, 5,000 docs, store 30.2 MB) | Peak RSS | Note |
|---|---|---|
| `tinyrag build` before v0.3 | 223.0 MiB (228,332 kB) | full store decoded, Louvain, full store save, index build |
| `tinyrag build` in v0.3 | **72.6 MiB (74,344 kB)** | stores streamed; index byte-identical |
| `tinyrag index` in v0.3 | 65.4 MiB (66,956 kB) | index only, no communities |
| `tinyrag ingest` in v0.3 | 193.0 MiB (197,612 kB) | still loads and saves the full JSON store |
| `tinyrag ask` in v0.3 | 11.7 MiB (11,972 kB) | mapped index, 10k-chunk corpus |
| Lambda handler under RIE, fixture, 256 MB setting | 11.8 MiB (12,084 kB) | `/proc` VmHWM |

`build` now streams the store in three steps: communities read only seed, nodes, and edges; the community rewrite copies the other JSON fields as a stream and clears summaries; the index build reads only chunks, nodes, and edges while skipping per-document entity and relation records without decoding them. `ingest` is not yet streaming, so a much larger corpus still needs care there. `tinyrag qa` uses `LoadForIndex` and a temporary folder; it does not run Louvain.

## Unverified or not done

- **No real cloud deploy yet.** This box has no AWS or GCP CLI or credentials. `aws lambda create-function` and `gcloud run deploy` were not run. The Lambda handler is proven under the standalone RIE; the Cloud Run image is built and run under Docker locally (17.1 MB, health and ask OK). Real cloud cold starts, real Lambda arm64 execution, and cloud memory numbers are unknown.
- **amd64 RIE only.** The arm64 `bootstrap` was cross-compiled with `GOOS=linux GOARCH=arm64` but never executed: this box has no arm64 emulator (`qemu-aarch64` is not installed and Docker's arm64 platform fails with `exec format error`). The RIE run used the amd64 build of the same source.
- **LLM path untested against a real model.** The box GPU was busy. `internal/answer/llm_answer_test.go` tests citation checking, token accounting, and fallback against a stub OpenAI server, but no real model answer was generated.
- **No cross-domain eval here.** `eval/pdf-domains/` belongs to the other chat and was not created or edited. `tinyrag qa --docs DIR --question "..."` is the documented command for that harness; `examples/qa_folder.sh` and `internal/folderqa` tests run it on the checked-in two-file fixture.
- **Index build still keeps chunks in memory.** Streaming skips document entity/relation records, but the chunk text for the index is decoded into memory before building. That is about 73 MiB peak for 10,000 chunks; a corpus with millions of chunks would need a true two-pass or per-document index writer.
