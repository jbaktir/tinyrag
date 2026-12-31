# Cross-domain PDF retrieval benchmark for tinyrag

This folder holds a public-PDF retrieval benchmark that proves how well tinyrag
pulls the right chunk from many unrelated domains. It uses 11 use cases and
32 official PDFs, chunks them on meaning with an LLM, writes verified ground
truth per chunk, makes realistic user questions, and scores tinyrag's retriever
in graph and no-graph modes. It also has an offline-mined exception/limitation
split and document-level metrics next to chunk metrics.

## What is committed and what is not

Committed: `scripts/`, `manifest.json`, `chunks/`, `questions.jsonl`,
`exception_chunks.jsonl`, `exception_questions.jsonl`, `exception_meta.json`,
`exception_graph/` (chunk-graph inputs, graphs, build meta and results),
`results.json`, `RESULTS.md`, `chunk_meta.json`, `question_meta.json`,
`tests/`, `README.md`.

Not committed (gitignored, generated):

- `corpus/` - 32 PDFs, 261.3 MB, 7,489 full pages.
- `text/` - extracted page text (`extract_text.py`).
- `work/` - tinyrag store JSON, Go index `graph.idx`, scratch files.

`scripts/fetch_pdfs.py` rebuilds the corpus: it downloads all 32 PDFs into
`corpus/<use_case>/<name>.pdf` and checks each file's sha256 against
`manifest.json` (it skips a file whose sha256 already matches). The manifest
SHA-256 printed at the top of `RESULTS.md` proves a rebuilt corpus matches the
one used for these scores. Every source swap is recorded in `manifest.json` and
listed in `RESULTS.md`. If PDFs are already on disk but `manifest.json` is
missing, `fetch_pdfs.py --adopt-existing` writes the manifest from them.

## Folders and files

- `scripts/fetch_pdfs.py` - downloads the fixed corpus into `corpus/` and writes
  `manifest.json` (URL, title, use case, publisher, license, pages, sha256,
  fetch date, bytes, swap notes).
- `scripts/extract_text.py` - extracts page text with `[[PAGE n]]` markers using
  `pdftotext -layout`, records extractor and low-text/scanned pages in
  `manifest.json` and `text/<use_case>/<name>.json`.
- `scripts/chunk_llm.py` - meaning-based chunking with ground truth. Uses a free
  route only: local qwen4 (when up) or free NVIDIA/pi models. Never blocks on a
  model; falls back to a deterministic paragraph-window chunker and records which
  chunker produced each chunk (`chunker` field).
- `scripts/make_questions.py` - 1 to 3 real user questions per ground-truth chunk
  (cap near 300 total), including lookup, rule/definition, table/number, comparing
  sections, and a separate cross-domain split (two documents from different use
  cases). Writes `questions.jsonl` with chunk-id labels.
- `scripts/build_store.py` - puts the benchmark chunks verbatim into a tinyrag
  store JSON, builds the graph with tinyrag's offline extractor, and builds the
  Go binary index. For the exception split it builds a second store/index from
  the original 162 chunks plus the exception/rule chunks.
- `scripts/make_exception_questions.py` - offline qualifier miner over the full
  extracted text. Builds 40 exception/limitation questions across 9 use cases
  (more than 8 required): each question quotes a rule sentence, has a rule chunk
  and a separate exception chunk holding a verified ground-truth sentence, and
  is selected only when BM25 top-1 is the rule chunk and the exception chunk is
  outside top 5. Selection never looks at graph results. Writes
  `exception_questions.jsonl`, `exception_chunks.jsonl`, `exception_meta.json`.
- `scripts/eval_retrieval.py` - runs the same 300 questions in four modes: Go
  BM25 only (`--no-graph`, control), Go graph on, Python v0.1 graph on, and
  Python v0.1 no-graph (previous baseline). Scores recall@1, recall@3, recall@5,
  MRR and mean rank of the first correct chunk per use case and overall; adds
  document metrics (top-1 right document, mean distinct documents to answer,
  mean distinct documents in top 5); records total time, mean ms/question and
  peak RSS per query; writes cross-domain breakdown, worst academic misses,
  the exception/limitation split, graph-miss cause counts, `results.json` and
  `RESULTS.md`.
- `scripts/build_exception_graphs.py` - writes `exception_graph/chunks.jsonl`
  (242 chunks in natural document order, chunk ids/labels unchanged) and can
  build the chunk-graph graphs twice (`--build-graphs` for the pattern pass,
  `--build-graphs --build-llm` for pattern plus qwen4). Without flags it only
  analyses existing graphs into `exception_graph/build_meta.json`.
- `scripts/eval_exception_graph.py` - builds tinyrag indexes with `--graph` for
  both chunk-graph builds, runs Go ask over the 40 exception questions and the
  original 300 with expansion on and `--no-expand`, compares against the
  keyword baseline on the same 242-chunk store, classifies remaining misses
  and writes `exception_graph/results.json`, `exception_graph/RESULTS.md` and
  a section in the main `RESULTS.md`.
- `RESULTS.md` - the honest report. Every question stays in the scores.

## One command to rerun end to end

```bash
cd /home/joe/PROJECTS/tinyrag
bws-box-env bash eval/pdf-domains/scripts/run_all.sh
```

`bws-box-env` loads keys (LLM_API_KEY, NVIDIA_API_KEY, ...) into memory only.
Without it, the scripts still run: qwen4 is tried first, then NVIDIA if
`NVIDIA_API_KEY` is set, then the deterministic fallback chunker / template
questions. Keys are never written to disk and never printed. The checked-in
chunks and questions came from local qwen4; rerunning without LLM access will
regenerate different fallback chunks/questions.

## Rerun retrieval scoring only

With `corpus/` and `text/` already present, and Go dependencies built:

```bash
cd /home/joe/PROJECTS/tinyrag
bash scripts/gate.sh                 # builds dist/tinyrag and runs checks
python3 eval/pdf-domains/scripts/eval_retrieval.py
```

`eval_retrieval.py` rebuilds the store, graph and Go index from the committed
chunks/questions, then scores the four modes and rewrites `results.json` and
`RESULTS.md`.

## Chunk-graph exception split

With chunk-graph v0.1.0 at `/home/joe/PROJECTS/chunk-graph`:

```bash
cd /home/joe/PROJECTS/tinyrag
python3 eval/pdf-domains/scripts/build_exception_graphs.py --build-graphs
bws-box-env python3 eval/pdf-domains/scripts/build_exception_graphs.py --build-graphs --build-llm \
  --repo /home/joe/PROJECTS/chunk-graph --endpoint http://127.0.0.1:18020/v1 --model qwen4
python3 eval/pdf-domains/scripts/eval_exception_graph.py
```

The committed graphs and results are already in `exception_graph/`. The eval
script only rebuilds indexes and scores the committed graphs; it does not call
the LLM. A word-list query classifier flags qualification-seeking questions and
puts pulled EXCEPTION, LIMITATION and CONDITION chunks right after the first
lexical hit; other questions keep lexical-first order. The original 300 stays
at R@5 0.910 and doc hit@1 0.877 (8/300 flagged). The classifier flags 40/40
exception questions and reaches 8/40 top-5 with the LLM graph (5/40 pattern),
ranks 2/3/4/5 = 6/0/2/0, and 22/40 pulled in evidence. `exception_graph/RESULTS.md`
reports both numbers, the relation types that stay outside top 5 and miss causes.

`scripts/run_all.sh` calls `make_exception_questions.py` before "eval_retrieval.py". The exception split can also be rebuilt offline with
`python3 eval/pdf-domains/scripts/make_exception_questions.py` (needs `text/`
extracted and the Go binary).

Useful environment variables:

- `PDFDOMAINS_LLM_MODEL` - NVIDIA/pi model id (default `nvidia/nemotron-3-nano-omni-30b-a3b-reasoning`).

## Unit tests only

```bash
cd /home/joe/PROJECTS/tinyrag
python3 -m unittest discover -s eval/pdf-domains/tests -v
```

## Scoring rule and limits

- Hit: same chunk id, or char-span overlap in the same document, or the retrieved
  chunk contains the labelled chunk's ground-truth span.
- Cross-domain questions need both labelled chunks in the top k; scored separately.
- **This cap is a limit, not a choice.** The first pass chunks/retrieves only the
  first 10 pages and at most 5000 characters of each document, to keep LLM calls
  cheap. The rest of long PDFs is not indexed; a second pass must index full
  documents. Full page counts are in `manifest.json`.
- `RESULTS.md` lists every use case under 0.8 recall@5, every swap/reason, the
  chunker/model names, date and manifest hash, the cross-domain breakdown, the
  worst academic misses and the full exception/limitation split (all 40
  questions with ranks and graph-miss causes).
- **Exception split limit:** the first-pass 5,000-char chunks had qualifier
  spans in only 7 use cases, so the exception split mines the full extracted
  text and adds 80 rule/exception chunks outside the first-pass spans. The main
  `eval_retrieval.py` run keeps the 300 original questions on the original 162
  chunks; the chunk-graph rerun in `exception_graph/RESULTS.md` scores both the
  40 exception questions and the original 300 on the combined 242-chunk store
  so the keyword baseline and graph modes share one store. This is a special
  split, not the full-document second pass.
- **Chunk-graph generalization limit:** the LLM pass earns its name on the 40
  exception questions (22/40 pulled evidence, 8/40 in top 5 vs 0/40 keyword;
  pattern only 5/40 top 5). A query gate flags 40/40 exception questions and
  8/300 ordinary questions; the 300 stays at R@5 0.910 and doc hit@1 0.877.
  14 pulled exception chunks are reached only through non-qualification edge
  types and stay outside top 5.
- **Hit rule for the exception split:** strict answer-chunk hit (same id, char
  overlap, or ground-truth text in retrieved chunk), not any same-document chunk.
  `both` also requires the rule chunk in top 5.
