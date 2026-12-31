# Changelog

All notable changes to tinyrag. Format follows Keep a Changelog. Fixed headings: Added, Changed, Fixed, Removed. Never edit a released section; add new work under `## [Unreleased]`.

## [Unreleased]

### Added

- `tinyrag qa --docs DIR --question "..."` (package `internal/folderqa`): one command indexes a folder of text files in a temp folder, answers one question, and prints one JSON answer object. Documented in README with a checked-in example.
- `examples/docs/` (two-file fixture) and `examples/qa_folder.sh` (runnable README example, run by the gate and by `internal/folderqa` tests).
- Optional plain JSON config file (`tinyrag.json`, `--config`, `TINYRAG_CONFIG`, checked-in `tinyrag.example.json`) with a defaults table in README; a bad optional value falls back to its default with one warning.
- `retrieve.Scorer` interface and `BM25Scorer` default (the embedding seam), with a runnable example test in `go/examples/scorer_example_test.go`.
- Config example test in `go/examples/config_example_test.go`.
- Stub OpenAI server tests for the LLM answer path (citation check, fallback, abstain).
- `docs/LIMITS.md` with the honest limits and trust notes.
- `CHANGELOG.md`.

### Changed

- `tinyrag build` and `tinyrag index` stream the store (`internal/graph/stream.go`): build peak RSS on the 10k-chunk corpus dropped from 223.0 MiB to 72.6 MiB, with a byte-identical index. Runtime mmap path is unchanged.
- Split multi-concept files: `internal/index/{bm25,paths}.go`, `internal/graph/{paths,stream}.go`, `internal/answer/llm_answer.go`, `internal/retrieve/{seeds,paths,scorer}.go`; tests split to mirror file names.
- `README.md` rewritten to the ten simplicity rules; `ARCHITECTURE.md` folded into README and `docs/LIMITS.md`.
- `scripts/gate.sh` is the one gate command: build, unit tests, fixture examples, folder example, and the RIE memory gate when installed. CI calls the same script.
- Version bumped to 0.3.0.

### Fixed

- `tinyrag qa` copies its answer result out of the mapped index before closing the view, so returned evidence strings never point at unmapped memory.

## [0.2.0] - 2026-12-31

### Added

- Go runtime in `go/` (standard library only, zero third-party modules): ingest, offline extraction, JSON graph store, seeded Louvain communities, summaries, binary index build, BM25 plus graph retrieval, cited answers with abstain, eval, export, and benchmarks.
- Binary index `TINYRAG2` mapped read-only with `syscall.Mmap` on unix; runtime packages never import `encoding/json`, enforced by a test.
- Lambda handler and plain HTTP server in one `bootstrap` binary (`-serve`, `$PORT`, `AWS_LAMBDA_RUNTIME_API`); API Gateway v2/v1 and direct events.
- `Dockerfile` for Cloud Run (distroless static, 17.1 MB local image) and arm64 Lambda zip build in `scripts/build.sh`.
- Standalone RIE runner (`scripts/local_rie.sh`) that checks the 256 MB memory gate from `/proc`.
- `README.md` with measured size, memory, latency, and eval tables, deploy one-liners, and RIE instructions; `ARCHITECTURE.md`.

### Changed

- Ingest re-folds the graph once per run instead of once per document.
- Python v0.1 stays in `graphrag/` as the readable reference.

## [0.1.0] - 2026-12-31

### Added

- Python standard-library graph RAG reference in `graphrag/`: ingest, extract, graph, Louvain communities, summaries, retrieval, extractive answers, eval, and tests.
- Synthetic fixture corpus (5 documents) and 18-question gold set with graph vs no-graph eval.
