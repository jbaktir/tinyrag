# tinyrag architecture

tinyrag has two implementations of one pipeline:

- `graphrag/` — Python v0.1, the readable reference. Standard library only.
- `go/` — Go v0.2, the deployment target. Standard library only, `CGO_ENABLED=0`.

Both share `corpus/` and `eval/gold.jsonl`. The Go runtime is what AWS Lambda and Cloud Run run.

## Why Go

Joe's decision after comparing Go, Rust, TypeScript, Python and C:

1. **Native Lambda runtime.** AWS Lambda supports Go directly on `provided.al2023`, so the handler is a plain `bootstrap` binary with a loop over the Runtime API. No custom runtime shim, no container needed under the 50 MB zip limit.
2. **One static arm64 binary.** `CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build` gives a 6.7 MiB stripped binary, 2.7 MiB zipped.
3. **Tiny memory and fast cold start.** The serving binary maps the index read-only and does no JSON parsing. Measured peak RSS under RIE is about 11–12 MB; HTTP cold start is a median 7.8 ms.
4. **Standard library covers the job.** `encoding/json`, `net/http`, `crypto/sha256`, `syscall.Mmap` (on unix) and `testing` remove the need for third-party modules. `go.mod` has zero `require` lines.
5. **Fast builds and easy maintenance.** A full build and test run takes seconds, and the code is small enough to read.

### Where Rust would enter

Rust is **not** used. The rule from Joe: Rust only if the 256 MB memory gate fails and numbers prove Rust wins. On this box the Go handler peaked at about 12 MB under RIE at the 256 MB setting, a 20x margin, so the gate passed and Rust is not justified.

Rust would become the right choice only if one of these happened and was measured first:

- The hard memory gate dropped far below Go's measured runtime RSS (for example a 10–16 MB cap) and Go could not meet it after profiling.
- An always-on embedding model needed native SIMD or zero-copy tensor work that Go could not do within the memory or latency budget.
- Startup needed to be well under 1 ms and only a no-runtime-allocator binary could reach it.

Until then, the Go runtime is the product.

## Packages

| Path | Role |
|---|---|
| `go/cmd/tinyrag` | CLI: `ingest`, `build`, `index`, `summarize`, `ask`, `eval`, `export`, `bench`, `version` |
| `go/cmd/bootstrap` | Lambda handler and HTTP server. `-serve :8080`, `$PORT` mode, or the Lambda runtime loop when `AWS_LAMBDA_RUNTIME_API` is set |
| `go/internal/textutil` | tokenizer, content words, sentence and paragraph splitter, normalize/slugify, stem/token match, token estimate |
| `go/internal/chunk` | deterministic markdown chunker: heading and paragraph units, sentence packing, tail overlap, stable ids `doc#0001` |
| `go/internal/extract` | offline rule extractor (capitalised name phrases + cue verbs, passive flips) and defensive JSON parsing for model output |
| `go/internal/graph` | JSON store: documents, doc entities/relations, folded nodes/edges, incremental add/remove, stats, BFS paths |
| `go/internal/community` | seeded Louvain (splitmix64 RNG), modularity, community assignments |
| `go/internal/summarize` | one summary per community: offline template or local model |
| `go/internal/pipeline` | ingest: list corpus files, sha256 skip/update/remove, extract per chunk, batch re-fold, save |
| `go/internal/llm` | small blocking OpenAI-compatible client over `net/http` (optional) |
| `go/internal/index` | binary index format, mmap view, BM25, graph path search |
| `go/internal/retrieve` | BM25 chunk search + seed linking + path scoring + evidence ranking |
| `go/internal/answer` | offline extractive answerer with citations and abstain; optional LLM answer with citation checks |
| `go/internal/eval` | gold loading, exact-evidence scoring, graph vs no-graph comparison |
| `go/internal/httpapi` | shared handlers for `/`, `/api/health`, `/api/ask` |
| `go/internal/lambda` | API Gateway v2/v1 and direct-event handling, runtime API loop |

## Data flow

1. **Ingest** reads `.md`, `.markdown`, `.txt` files in sorted order. `doc_id` is the slug of the file stem. A `sha256` of the file text decides add/update/skip; files missing from the corpus are removed. Chunks get stable ids. Offline extraction produces entities and relations per chunk. Documents are folded into nodes and edges once per run (not per document). Ingest clears communities and summaries.
2. **Build** runs seeded Louvain on the undirected weighted adjacency map, saves communities into the JSON store, and writes the binary index (unless only `tinyrag index` is used, which skips Louvain).
3. **Summarize** writes one template summary per community (or calls the local model).

## Binary index format

The index is little-endian and self-describing. All strings live in one blob and are referenced as `(offset, length)`.

```
header (136 bytes: magic "TINYRAG2", version, counts, section offsets, blob length)
blob         all strings
nodes        fixed 64-byte records, sorted by node id (name, id, type, alias range,
             chunk range, mentions, incident edge range, weighted degree)
nodeChunks   u32 chunk indexes per node
aliases      (offset, length) refs per node
edges        fixed 40-byte records, sorted by key (key, type, source, target,
             weight, chunk range)
edgeChunks   u32 chunk indexes per edge
chunks       fixed 40-byte records, sorted by chunk id (id, doc id, heading,
             text refs, per-document index)
terms        fixed 16-byte records, sorted by term (BM25 dictionary entry:
             term ref, first posting, posting count)
postings     (chunk index, term frequency) pairs
chunkTokens  u32 token count per chunk (BM25 document length)
nodeEdges    u32 edge indexes per node, pre-sorted by (-weight, other name, edge key)
```

Why these choices:

- **Fixed records + one blob** keep the build simple and the load path free of parsing. `Open` validates the header and section bounds, then maps the file.
- **Pre-sorted tables** make id lookup a binary search over the mapped bytes (nodes by id, chunks by id, terms by string) with no hash map on the heap.
- **Pre-sorted incident edges** make path search deterministic without sorting at query time.
- **BM25 postings** keep lexical search a direct lookup per query term.

`internal/index` imports no JSON package. The mapped bytes are exposed as Go strings with `unsafe.String` over slices of the mapping; the heap gets only small per-query result structs. A test (`TestGraphIsNeverParsedAtRuntime`) parses the runtime packages' imports and fails if `encoding/json` appears in `index`, `retrieve` or `answer`.

On unix the view uses `syscall.Mmap(PROT_READ, MAP_PRIVATE)`; there is a read-into-memory fallback for non-unix builds that are never deployed.

## Query path

1. **BM25** scores chunks for the unique content words of the question (k1 = 1.2, b = 0.75). Scores are normalized by the top score so the evidence budget behaves like v0.1's cosine scale. Ties break by chunk id, which is chunk index order because chunks are stored sorted by id.
2. **Seed linking** matches node names and aliases as whole phrases (score 1.0 + length/100), then all name tokens (0.6). Top 2 seeds.
3. **Paths** are breadth-first from seeds up to `hops` edges, at most `max_paths * 32` candidates. A path's relevance is the number of distinct question terms found in non-seed node names and relation type tokens. Focus paths are the top-relevance, fewest-hop paths, up to 3.
4. **Evidence** starts with the top 4 BM25 chunks; focus path chunks join with a small bonus (0.45 − 0.05·rank, plus 0.15 when already a lexical hit). Both modes keep `max_chunks = 4`.
5. **Answer**: the offline answerer scores sentences in the evidence chunks by matched question terms plus graph bonuses (endpoint node 2.5, intermediate 0.5, last-hop chunk 0.75, last-edge term 1.0). It returns the best sentence, cites the chosen chunk plus chunks of paths that share a chunk or name an entity in the sentence, and abstains when no evidence or no sentence matches.
6. **No-graph baseline** turns off steps 2–4's graph part and keeps BM25, the same budget and the same answerer.

### The embedding seam

v0.2 keeps BM25 and has no embedding model. To add one later, replace or rerank the chunk scores inside `internal/retrieve.Retrieve` (the `view.BM25` call and `rawScores` map). The index format has one blob and fixed record tables, so an added vector table (chunk index -> float32 range in the blob or a new section) fits without changing the view API. Nothing else in retrieval or answering needs to know how the lexical score was produced.

## Lambda and HTTP share one path

`internal/httpapi` holds `/`, `/api/health` and `/api/ask`. `httpapi.Handler` serves them with `net/http`; `internal/lambda.HandleInvoke` maps API Gateway v2/v1 events and direct `{"question": ...}` events onto the same `AskPayload` function. `cmd/bootstrap` maps the index once, then chooses: `-serve` flag, `$PORT` (Cloud Run), `AWS_LAMBDA_RUNTIME_API` (Lambda runtime loop), or usage.

That means the warm Lambda process, the Cloud Run container and the local RIE run all execute the same retrieval and answer code over the same mapped index.

## Memory and performance notes

- Serving memory is dominated by the Go runtime plus the mapped index pages touched. Ask peaked at 8.6 MiB for a 1,000-doc corpus and 12.0 MiB for 10,000 chunks. The 5.6 MiB index is not copied onto the heap.
- BM25 uses a flat `[]float64` score slice per query and resolves chunk ids only for the top hits.
- Path search stops once enough candidate paths are collected (cap `max_paths * 32`), so dense graphs do not explode.
- Ingest and build are offline and JSON-based; their peak memory grows with the corpus (about 185 MiB ingest and 223 MiB build for 10,000 chunks). They are not part of the Lambda/Cloud Run memory gate.

## Limits

The honest limits list lives in the README. The main architectural limits are: lexical BM25 only (no semantic embeddings), rule-based extraction, one-sentence extractive answers, a capped path candidate pool, and batch JSON ingest/build for very large corpora.
