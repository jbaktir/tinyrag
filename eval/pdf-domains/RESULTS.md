# Cross-domain PDF retrieval benchmark: results

Tinyrag retrieval scored against LLM-chunked PDFs from 11 use cases.
Every question stays in the table. Nothing is filtered or cherry-picked.

## Run facts

- Date (UTC): 2026-12-31T21:37:18Z
- Manifest SHA-256: `5d4c1f8d8eec92fa1cdd001426167694a91a838bcc647531bc518cb8cea9bc79`
- Corpus: 32 PDFs, 7489 pages (full documents), 261.3 MB
- **This cap is a limit, not a choice.** The first pass reads only the first 10 pages and at most 5000 characters of each document. The rest of every long PDF is not indexed. It is a known limit of this first pass; a second pass must index full documents. Full page counts are in the manifest.
- Chunks: 162 (deterministic_fallback=26, llm=136); graph built from these chunks with tinyrag's offline extractor: 1371 nodes, 400 edges.
- Chunking route/model: local_qwen4 / qwen4 (LLM calls: 34, prompt tokens: 33461, completion tokens: 38752)
- Question route/model: local_qwen4 / qwen4 (LLM calls: 39, prompt tokens: 49848, completion tokens: 36146)
- Questions: 300 total (single-domain 288, cross-domain 12; LLM-generated 276, fallback template 20).
- Exception/limitation split: 40 questions across 9 use cases (24 exception, 16 limitation), mined offline from full extracted text; 80 extra rule/exception chunks added to the exception store. Original 300 questions still run on the original 162 chunks.
- Retrieval top k=5, final ranked evidence list per question.

## Harness change this turn

This run adds (1) the exception/limitation split mined offline from full extracted text and (2) document-level metrics next to chunk metrics. The 300 original questions still run on the original 162 chunks in the same four modes (`python_no_graph` remains the previous baseline). The 40 exception questions run on the original 162 chunks plus 80 mined rule/exception chunks, in the same modes.

## Modes, time and memory

| Mode | Questions | Total time (s) | Mean ms/question | Peak RSS per query (MB) |
|---|---|---|---|---|
| Go: no-graph (BM25 only, control) | 300 | 2.62 | 8.75 | 27.59 |
| Go: graph on (BM25 + graph) | 300 | 4.50 | 15.01 | 27.59 |
| Python v0.1: graph on (hashed lexical + graph) | 300 | 99.43 | 331.44 | 32.33 |
| Python v0.1: no-graph (previous baseline) | 300 | 71.19 | 237.29 | 32.37 |

Peak RSS is the largest single `ask` process memory (Go binary mapped index or Python process), measured with `wait4` rusage for each query. Total time includes process start per query. Timing was on the same box and same run.

Exception split time and memory:

| Mode | Questions | Total time (s) | Mean ms/question | Peak RSS per query (MB) |
|---|---|---|---|---|
| Go: no-graph (BM25 only, control) | 40 | 0.34 | 8.62 | 29.84 |
| Go: graph on (BM25 + graph) | 40 | 0.81 | 20.23 | 29.84 |
| Python v0.1: graph on (hashed lexical + graph) | 40 | 16.16 | 403.95 | 32.73 |
| Python v0.1: no-graph (previous baseline) | 40 | 10.31 | 257.66 | 32.71 |

## Overall by mode

Document metrics: `doc hit@1` = top-1 retrieved chunk is from a labelled document; `mean docs to answer` = mean number of distinct documents among retrieved top-k chunks up to and including the first full hit (a miss counts all distinct documents in top-k); `mean distinct docs top5` = mean distinct documents in the retrieved top-5.

| Mode | Scope | n | recall@1 | recall@3 | recall@5 | MRR | mean rank of first correct chunk | doc hit@1 | mean docs to answer | mean distinct docs top5 |
|---|---|---|---|---|---|---|---|---|---|---|
| Go: no-graph (BM25 only, control) | All | 300 | 0.710 | 0.873 | 0.913 | 0.797 | 1.757 | 0.877 | 1.313 | 2.863 |
| Go: no-graph (BM25 only, control) | Single-domain | 288 | 0.740 | 0.906 | 0.944 | 0.828 | 1.597 | 0.892 | 1.229 | 2.837 |
| Go: no-graph (BM25 only, control) | Cross-domain | 12 | 0.000 | 0.083 | 0.167 | 0.049 | 5.583 | 0.500 | 3.333 | 3.500 |
| Go: graph on (BM25 + graph) | All | 300 | 0.697 | 0.873 | 0.913 | 0.790 | 1.773 | 0.873 | 1.317 | 2.910 |
| Go: graph on (BM25 + graph) | Single-domain | 288 | 0.726 | 0.906 | 0.944 | 0.821 | 1.615 | 0.889 | 1.233 | 2.885 |
| Go: graph on (BM25 + graph) | Cross-domain | 12 | 0.000 | 0.083 | 0.167 | 0.049 | 5.583 | 0.500 | 3.333 | 3.500 |
| Python v0.1: graph on (hashed lexical + graph) | All | 300 | 0.493 | 0.803 | 0.870 | 0.650 | 2.263 | 0.710 | 1.647 | 3.197 |
| Python v0.1: graph on (hashed lexical + graph) | Single-domain | 288 | 0.514 | 0.833 | 0.903 | 0.676 | 2.118 | 0.722 | 1.552 | 3.160 |
| Python v0.1: graph on (hashed lexical + graph) | Cross-domain | 12 | 0.000 | 0.083 | 0.083 | 0.028 | 5.750 | 0.417 | 3.917 | 4.083 |
| Python v0.1: no-graph (previous baseline) | All | 300 | 0.603 | 0.823 | 0.870 | 0.713 | 2.087 | 0.817 | 1.503 | 3.133 |
| Python v0.1: no-graph (previous baseline) | Single-domain | 288 | 0.628 | 0.854 | 0.903 | 0.742 | 1.934 | 0.833 | 1.406 | 3.097 |
| Python v0.1: no-graph (previous baseline) | Cross-domain | 12 | 0.000 | 0.083 | 0.083 | 0.028 | 5.750 | 0.417 | 3.833 | 4.000 |

### Per use case: Go: no-graph (BM25 only, control)

| Use case | n | recall@1 | recall@3 | recall@5 | MRR | mean rank of first correct chunk | doc hit@1 | mean docs to answer | mean distinct docs top5 |
|---|---|---|---|---|---|---|---|---|---|
| tax_guidance | 22 | 0.818 | 1.000 | 1.000 | 0.901 | 1.227 | 0.909 | 1.091 | 3.045 |
| insurance_claims | 19 | 1.000 | 1.000 | 1.000 | 1.000 | 1.000 | 1.000 | 1.000 | 2.842 |
| clinical_guidelines | 22 | 0.727 | 0.864 | 0.909 | 0.804 | 1.773 | 0.909 | 1.227 | 2.409 |
| legal_contracts | 25 | 0.760 | 0.960 | 1.000 | 0.861 | 1.400 | 0.920 | 1.240 | 2.240 |
| workplace_safety | 23 | 0.652 | 0.870 | 0.913 | 0.762 | 1.870 | 0.696 | 1.565 | 3.609 |
| construction_engineering | 34 | 0.735 | 0.941 | 0.941 | 0.838 | 1.500 | 0.882 | 1.294 | 3.324 |
| government_benefits | 25 | 1.000 | 1.000 | 1.000 | 1.000 | 1.000 | 1.000 | 1.000 | 3.520 |
| patents | 22 | 0.682 | 0.955 | 0.955 | 0.811 | 1.546 | 0.727 | 1.409 | 4.045 |
| technical_manuals | 38 | 0.579 | 0.789 | 0.921 | 0.710 | 2.079 | 0.974 | 1.053 | 2.026 |
| standards_rfcs | 39 | 0.692 | 0.872 | 0.923 | 0.795 | 1.718 | 0.846 | 1.308 | 2.333 |
| academic_papers | 19 | 0.632 | 0.789 | 0.842 | 0.715 | 2.158 | 0.947 | 1.368 | 2.421 |
| cross_domain | 12 | 0.000 | 0.083 | 0.167 | 0.049 | 5.583 | 0.500 | 3.333 | 3.500 |

### Per use case: Go: graph on (BM25 + graph)

| Use case | n | recall@1 | recall@3 | recall@5 | MRR | mean rank of first correct chunk | doc hit@1 | mean docs to answer | mean distinct docs top5 |
|---|---|---|---|---|---|---|---|---|---|
| tax_guidance | 22 | 0.773 | 1.000 | 1.000 | 0.879 | 1.273 | 0.909 | 1.091 | 3.091 |
| insurance_claims | 19 | 1.000 | 1.000 | 1.000 | 1.000 | 1.000 | 1.000 | 1.000 | 3.105 |
| clinical_guidelines | 22 | 0.636 | 0.864 | 0.909 | 0.759 | 1.864 | 0.909 | 1.227 | 2.455 |
| legal_contracts | 25 | 0.760 | 0.960 | 1.000 | 0.855 | 1.440 | 0.920 | 1.240 | 2.240 |
| workplace_safety | 23 | 0.652 | 0.870 | 0.913 | 0.762 | 1.870 | 0.696 | 1.565 | 3.609 |
| construction_engineering | 34 | 0.735 | 0.941 | 0.941 | 0.838 | 1.500 | 0.882 | 1.294 | 3.441 |
| government_benefits | 25 | 0.960 | 1.000 | 1.000 | 0.980 | 1.040 | 0.960 | 1.040 | 3.520 |
| patents | 22 | 0.682 | 0.955 | 0.955 | 0.811 | 1.546 | 0.727 | 1.409 | 4.091 |
| technical_manuals | 38 | 0.579 | 0.789 | 0.921 | 0.710 | 2.079 | 0.974 | 1.053 | 2.079 |
| standards_rfcs | 39 | 0.692 | 0.872 | 0.923 | 0.795 | 1.718 | 0.846 | 1.308 | 2.333 |
| academic_papers | 19 | 0.632 | 0.789 | 0.842 | 0.715 | 2.158 | 0.947 | 1.368 | 2.421 |
| cross_domain | 12 | 0.000 | 0.083 | 0.167 | 0.049 | 5.583 | 0.500 | 3.333 | 3.500 |

### Per use case: Python v0.1: graph on (hashed lexical + graph)

| Use case | n | recall@1 | recall@3 | recall@5 | MRR | mean rank of first correct chunk | doc hit@1 | mean docs to answer | mean distinct docs top5 |
|---|---|---|---|---|---|---|---|---|---|
| tax_guidance | 22 | 0.591 | 0.955 | 0.955 | 0.765 | 1.636 | 0.818 | 1.318 | 3.273 |
| insurance_claims | 19 | 0.526 | 1.000 | 1.000 | 0.763 | 1.474 | 0.526 | 1.474 | 3.526 |
| clinical_guidelines | 22 | 0.545 | 0.818 | 0.864 | 0.693 | 2.091 | 0.818 | 1.455 | 2.955 |
| legal_contracts | 25 | 0.480 | 0.840 | 0.920 | 0.651 | 2.200 | 0.800 | 1.560 | 2.720 |
| workplace_safety | 23 | 0.435 | 0.739 | 0.870 | 0.605 | 2.435 | 0.565 | 1.913 | 3.696 |
| construction_engineering | 34 | 0.471 | 0.824 | 0.882 | 0.652 | 2.176 | 0.618 | 1.735 | 3.529 |
| government_benefits | 25 | 0.760 | 0.880 | 0.920 | 0.817 | 1.720 | 0.760 | 1.520 | 3.840 |
| patents | 22 | 0.636 | 0.909 | 0.909 | 0.765 | 1.773 | 0.773 | 1.500 | 3.955 |
| technical_manuals | 38 | 0.289 | 0.711 | 0.842 | 0.500 | 2.842 | 0.763 | 1.447 | 2.316 |
| standards_rfcs | 39 | 0.538 | 0.846 | 0.974 | 0.706 | 1.949 | 0.718 | 1.538 | 3.000 |
| academic_papers | 19 | 0.526 | 0.737 | 0.789 | 0.625 | 2.579 | 0.789 | 1.579 | 2.368 |
| cross_domain | 12 | 0.000 | 0.083 | 0.083 | 0.028 | 5.750 | 0.417 | 3.917 | 4.083 |

### Per use case: Python v0.1: no-graph (previous baseline)

| Use case | n | recall@1 | recall@3 | recall@5 | MRR | mean rank of first correct chunk | doc hit@1 | mean docs to answer | mean distinct docs top5 |
|---|---|---|---|---|---|---|---|---|---|
| tax_guidance | 22 | 0.773 | 0.955 | 0.955 | 0.864 | 1.409 | 0.955 | 1.182 | 3.273 |
| insurance_claims | 19 | 0.895 | 0.947 | 0.947 | 0.921 | 1.316 | 0.895 | 1.158 | 3.263 |
| clinical_guidelines | 22 | 0.591 | 0.864 | 0.864 | 0.720 | 2.000 | 0.864 | 1.364 | 2.909 |
| legal_contracts | 25 | 0.640 | 0.880 | 0.920 | 0.750 | 1.880 | 0.840 | 1.480 | 2.800 |
| workplace_safety | 23 | 0.565 | 0.826 | 0.870 | 0.707 | 2.043 | 0.652 | 1.783 | 3.652 |
| construction_engineering | 34 | 0.618 | 0.853 | 0.882 | 0.728 | 2.000 | 0.794 | 1.559 | 3.441 |
| government_benefits | 25 | 0.840 | 0.920 | 0.920 | 0.867 | 1.560 | 0.840 | 1.360 | 3.760 |
| patents | 22 | 0.727 | 0.909 | 0.909 | 0.818 | 1.636 | 0.864 | 1.364 | 3.864 |
| technical_manuals | 38 | 0.368 | 0.711 | 0.868 | 0.551 | 2.658 | 0.921 | 1.263 | 2.263 |
| standards_rfcs | 39 | 0.564 | 0.872 | 0.974 | 0.727 | 1.846 | 0.744 | 1.436 | 2.923 |
| academic_papers | 19 | 0.579 | 0.737 | 0.789 | 0.660 | 2.474 | 0.842 | 1.474 | 2.316 |
| cross_domain | 12 | 0.000 | 0.083 | 0.083 | 0.028 | 5.750 | 0.417 | 3.833 | 4.000 |

Hit rule: a retrieved chunk hits a label when it has the same chunk id, or overlaps the labelled chunk's character span in the same document, or contains the labelled chunk's ground-truth span. For a cross-domain question, both labelled chunks must be hit in the top k; its first-correct rank is the later of the two labels' first ranks. A miss counts as rank 6 for mean first rank.

## Cross-domain breakdown (all 12 questions)

Each cell gives the rank of the first hit for label 1 / label 2 in that mode, and `docs` says whether retrieved top-5 chunks covered both labelled documents. `0` means miss in top 5. Generator shows whether the question came from the LLM or the template fallback.

| ID | Generator | Question | Labels (use_case#chunk) | go_bm25_no_graph ranks / both docs | go_graph ranks / both docs | python_graph ranks / both docs | python_no_graph ranks / both docs |
|---|---|---|---|---|---|---|---|
| x0001 | fallback_template | How does the rule in academic_papers about Title and publication details relate to Title Page in government_benefits? | academic_papers__epmc_medical_big_data#0000, government_benefits__fns_handbook_310#0000 | 0/0 / no | 0/0 / no | 0/0 / no | 0/0 / no |
| x0002 | llm:local_qwen4 | If a veteran receives PTSD treatment that follows the VA/DoD Clinical Practice Guideline, can that guideline be used to prove the care met a required standard of care when appealing a claim under the rules described in the Medicare & You 2027 handbook, given that the guideline states it is not intended to define or prescribe a standard of care? | clinical_guidelines__va_dod_ptsd_cpg#0000, insurance_claims__medicare_and_you#0000 | 1/0 / no | 1/0 / no | 4/0 / no | 3/0 / no |
| x0003 | fallback_template | How does the rule in construction_engineering about Cover Page relate to Credit Agreement Cover Page — Parties (Part 1) in legal_contracts? | construction_engineering__ufgs_01_30_00#0000, legal_contracts__sec_credit_agreement#0000 | 0/0 / no | 0/0 / no | 0/0 / no | 0/0 / yes |
| x0004 | fallback_template | How does the rule in government_benefits about Table of Contents (Chapter 1, Sections 100-154.2) relate to Patent Front Page Identification in patents? | government_benefits__fns_handbook_310#0001, patents__us8000000#0000 | 3/0 / no | 3/0 / no | 0/0 / no | 0/0 / no |
| x0005 | fallback_template | How does the rule in insurance_claims about What's new & important relate to RFC 9110 Title and Document Metadata in standards_rfcs? | insurance_claims__medicare_and_you#0001, standards_rfcs__rfc9110#0000 | 3/2 / yes | 3/2 / yes | 1/3 / yes | 1/3 / yes |
| x0006 | llm:local_qwen4 | If I'm preparing my 2025 federal income tax return and need to report interest or fees paid under the Credit Agreement dated March 30, 2022, which IRS publication (and catalog number) should I use for guidance, and which institution is named as Administrative Agent in that agreement? | legal_contracts__sec_credit_agreement#0001, tax_guidance__irs_pub17#0000 | 0/1 / no | 0/1 / no | 0/1 / no | 0/1 / no |
| x0007 | fallback_template | How does the rule in patents about Assignee, Application Data and Notice relate to Title Page in technical_manuals? | patents__us8000000#0001, technical_manuals__faa_phak#0000 | 2/0 / no | 2/0 / no | 1/0 / no | 1/0 / no |
| x0008 | fallback_template | How does the rule in standards_rfcs about Abstract relate to Front Matter Page Markers in workplace_safety? | standards_rfcs__rfc9110#0001, workplace_safety__osha_hazard_communication#0000 | 0/0 / no | 0/0 / no | 0/0 / no | 0/0 / no |
| x0009 | fallback_template | How does the rule in tax_guidance about Contents relate to Reviewers, authors and affiliations in academic_papers? | tax_guidance__irs_pub17#0001, academic_papers__epmc_medical_big_data#0001 | 0/0 / no | 0/0 / no | 0/0 / no | 0/0 / no |
| x0010 | llm:local_qwen4 | Both documents spell out limits on their own scope: which specific knowledge area does the FAA Aeronautical Information Manual handbook say it does not cover, and what does the VA/DoD PTSD guideline say about whether it represents VA or DoD policy or guarantees coverage of civilian sector care? | technical_manuals__faa_phak#0001, clinical_guidelines__va_dod_ptsd_cpg#0001 | 0/2 / yes | 0/2 / yes | 0/0 / yes | 0/0 / yes |
| x0011 | llm:local_qwen4 | A contractor is preparing for the Post Award Kickoff (PAK) meeting required under UFGS 01 30 00 and wants to include a briefing on hazard classification for the site. Based on the OSHA 3844 table of contents, which section addresses "What is Hazard Classification?" and on what page does that Introduction begin? | workplace_safety__osha_hazard_communication#0001, construction_engineering__ufgs_01_30_00#0001 | 4/2 / yes | 4/2 / yes | 1/0 / yes | 1/0 / yes |
| x0012 | fallback_template | How does the rule in academic_papers about Abstract: background and problem statement relate to Table of Contents (Bias and QC Universe through Forms) in government_benefits? | academic_papers__epmc_medical_big_data#0002, government_benefits__fns_handbook_310#0002 | 0/2 / no | 0/2 / no | 0/0 / no | 0/0 / no |

Cross-domain questions that need both documents are scored as a miss unless both labelled chunks land in top 5. The rank column shows per-label ranks, so a single-document hit is visible even when the question misses.

### Cross-domain misses: fixes tried and next task

I tried the small retrieval knobs before calling this a bigger job:

- Path depth: Go graph `--hops` 2, 3 and 4 on the 12 cross-domain questions gave the same 2/12 hits and the same 3/12 questions with both documents retrieved.
- Seed count: Python `max_seeds` 2, 4, 6 and 10 gave the same 1/12 hits and the same 3/12 both-document cases; extra seeds were from the same document or isolated nodes.
- Why the graph cannot bridge them: the offline extractor built 1371 nodes and 400 edges over 162 chunks, so most nodes are isolated and there are no useful edges between two different domains. Only 77 of 300 graph-mode queries produced any focus path.
- Bigger cause: 8 of the 12 cross-domain questions are template fallback questions that name `use_case` labels (for example `government_benefits`) which do not appear in the chunks, and many labels are cover/table-of-contents chunks. No small retrieval knob fixes that.

Next task (bigger change, not done here): (1) regenerate cross-domain questions from real facts inside pairs of chunks (no template use_case words), and (2) improve graph building with LLM entity/relation extraction or cross-document entity linking, then rerun this harness. Scoring a chunk on a path between two matched entities only helps after such paths exist.

## Exception and limitation split (40 questions, all shown)

Mined offline from the full extracted text of the same 32 PDFs (the first-pass 5,000-char chunks had qualifiers in only 7 use cases). The split has 40 questions across 9 use cases (24 exception, 16 limitation). Rule and exception spans are new chunks outside the first-pass chunk spans; the exception store has the original 162 chunks plus 80 rule/exception chunks. Each question quotes the rule sentence, so BM25 top-1 is the rule chunk and the exception chunk is outside the keyword top-5 by selection. Selection used keyword retrieval only, never graph results. `exception rank` uses the strict answer-chunk hit (same id, char overlap, or ground-truth text in the retrieved chunk), not any same-document chunk.

### Exception split: keyword vs graph

| Mode | n | R@1 | R@3 | R@5 | MRR | rule R@5 | both rule+exception R@5 | exception chunk retrieved (top5) | doc hit@1 | mean docs to answer | mean distinct docs top5 |
|---|---|---|---|---|---|---|---|---|---|---|---|
| Go: no-graph (BM25 only, control) | 40 | 0.000 | 0.000 | 0.000 | 0.000 | 1.000 | 0.000 | 0/40 (0.000) | 1.000 | 2.800 | 2.800 |
| Go: graph on (BM25 + graph) | 40 | 0.000 | 0.000 | 0.000 | 0.000 | 1.000 | 0.000 | 0/40 (0.000) | 1.000 | 2.850 | 2.850 |
| Python v0.1: graph on (hashed lexical + graph) | 40 | 0.000 | 0.025 | 0.050 | 0.015 | 1.000 | 0.050 | 2/40 (0.050) | 1.000 | 3.675 | 3.750 |
| Python v0.1: no-graph (previous baseline) | 40 | 0.000 | 0.025 | 0.050 | 0.019 | 1.000 | 0.050 | 2/40 (0.050) | 1.000 | 3.650 | 3.750 |

Plain result: on Go, keyword-only BM25 gets the exception chunk into top-5 for 0/40 questions (recall@5 0.000); graph on gets 0/40 (recall@5 0.000). On Python v0.1, no-graph gets 2/40 (0.050) and graph on gets 2/40 (0.050). Graph gain over the keyword baseline in the same runtime: Go +0.000, Python +0.000.

### Exception split per use case (requested three modes)

| Mode | Use case | n | exception R@5 | both rule+exception R@5 | doc hit@1 | mean docs to answer | mean distinct docs top5 |
|---|---|---|---|---|---|---|---|
| Go: no-graph (BM25 only, control) | clinical_guidelines | 1 | 0.000 | 0.000 | 1.000 | 2.000 | 2.000 |
| Go: no-graph (BM25 only, control) | construction_engineering | 3 | 0.000 | 0.000 | 1.000 | 2.667 | 2.667 |
| Go: no-graph (BM25 only, control) | government_benefits | 6 | 0.000 | 0.000 | 1.000 | 2.333 | 2.333 |
| Go: no-graph (BM25 only, control) | insurance_claims | 6 | 0.000 | 0.000 | 1.000 | 2.333 | 2.333 |
| Go: no-graph (BM25 only, control) | legal_contracts | 6 | 0.000 | 0.000 | 1.000 | 1.667 | 1.667 |
| Go: no-graph (BM25 only, control) | standards_rfcs | 6 | 0.000 | 0.000 | 1.000 | 4.500 | 4.500 |
| Go: no-graph (BM25 only, control) | tax_guidance | 3 | 0.000 | 0.000 | 1.000 | 3.333 | 3.333 |
| Go: no-graph (BM25 only, control) | technical_manuals | 6 | 0.000 | 0.000 | 1.000 | 3.000 | 3.000 |
| Go: no-graph (BM25 only, control) | workplace_safety | 3 | 0.000 | 0.000 | 1.000 | 3.000 | 3.000 |
| Go: graph on (BM25 + graph) | clinical_guidelines | 1 | 0.000 | 0.000 | 1.000 | 2.000 | 2.000 |
| Go: graph on (BM25 + graph) | construction_engineering | 3 | 0.000 | 0.000 | 1.000 | 3.000 | 3.000 |
| Go: graph on (BM25 + graph) | government_benefits | 6 | 0.000 | 0.000 | 1.000 | 2.333 | 2.333 |
| Go: graph on (BM25 + graph) | insurance_claims | 6 | 0.000 | 0.000 | 1.000 | 2.500 | 2.500 |
| Go: graph on (BM25 + graph) | legal_contracts | 6 | 0.000 | 0.000 | 1.000 | 1.667 | 1.667 |
| Go: graph on (BM25 + graph) | standards_rfcs | 6 | 0.000 | 0.000 | 1.000 | 4.500 | 4.500 |
| Go: graph on (BM25 + graph) | tax_guidance | 3 | 0.000 | 0.000 | 1.000 | 3.333 | 3.333 |
| Go: graph on (BM25 + graph) | technical_manuals | 6 | 0.000 | 0.000 | 1.000 | 3.000 | 3.000 |
| Go: graph on (BM25 + graph) | workplace_safety | 3 | 0.000 | 0.000 | 1.000 | 3.000 | 3.000 |
| Python v0.1: graph on (hashed lexical + graph) | clinical_guidelines | 1 | 0.000 | 0.000 | 1.000 | 3.000 | 3.000 |
| Python v0.1: graph on (hashed lexical + graph) | construction_engineering | 3 | 0.000 | 0.000 | 1.000 | 4.000 | 4.000 |
| Python v0.1: graph on (hashed lexical + graph) | government_benefits | 6 | 0.000 | 0.000 | 1.000 | 3.500 | 3.500 |
| Python v0.1: graph on (hashed lexical + graph) | insurance_claims | 6 | 0.167 | 0.167 | 1.000 | 3.167 | 3.500 |
| Python v0.1: graph on (hashed lexical + graph) | legal_contracts | 6 | 0.000 | 0.000 | 1.000 | 2.500 | 2.500 |
| Python v0.1: graph on (hashed lexical + graph) | standards_rfcs | 6 | 0.000 | 0.000 | 1.000 | 4.667 | 4.667 |
| Python v0.1: graph on (hashed lexical + graph) | tax_guidance | 3 | 0.000 | 0.000 | 1.000 | 4.333 | 4.333 |
| Python v0.1: graph on (hashed lexical + graph) | technical_manuals | 6 | 0.167 | 0.167 | 1.000 | 4.000 | 4.167 |
| Python v0.1: graph on (hashed lexical + graph) | workplace_safety | 3 | 0.000 | 0.000 | 1.000 | 4.000 | 4.000 |

### Exception split: graph-miss causes

Definition of a graph miss: exception chunk not in top 5 in Go graph mode (40 misses). Cause order: same-chunk first, then rule chunk not in top 5, then graph relation/path check.
Graph extraction on the 40 rule chunks and 40 exception chunks: rule chunks with entity nodes 34, with relation edges 1; exception chunks with entity nodes 32, with relation edges 0. A chunk enters graph evidence only through an edge on a focus path, so zero exception-chunk edges means the graph cannot add any answer chunk here.

| Cause | Count | Question IDs |
|---|---|---|
| (a) no relation extracted between the two chunks | 40 | e0001, e0002, e0003, e0004, e0005, e0006, e0007, e0008, e0009, e0010, e0011, e0012, e0013, e0014, e0015, e0016, e0017, e0018, e0019, e0020, e0021, e0022, e0023, e0024, e0025, e0026, e0027, e0028, e0029, e0030, e0031, e0032, e0033, e0034, e0035, e0036, e0037, e0038, e0039, e0040 |
| (b) rule chunk was never a top hit (not in top 5) | 0 |  |
| (c) qualifier sits inside one chunk (same rule/exception chunk), so no relation is needed | 0 |  |
| other: relation exists but chunk was not retrieved | 0 |  |

### Exception split: all 40 questions and per-mode ranks (rule rank / exception rank)

| ID | Type | Use case | Qualifier | Question | Rule chunk | Exception chunk | Ground truth | BM25 rule/exc | Graph rule/exc | Py graph rule/exc | Exc retrieved BM25/Graph/Py | Graph miss cause |
|---|---|---|---|---|---|---|---|---|---|---|---|---|
| e0001 | exception | clinical_guidelines | except | The rule says: "Categorization of Clinical Practice Guideline Recommendations Evidence-based CPGs should be current." What exception applies to this rule? | clinical_guidelines__va_dod_oa_cpg#10001 | clinical_guidelines__va_dod_oa_cpg#20001 | Except for an original version of a new CPG, staying current typically requires revision of a CPG’s previous versions based on new evidence or as scheduled subject to time-based expirations.(91) For example, the U.S. | 1/0 | 1/0 | 1/0 | no/no/no | a_no_relation_between_chunks |
| e0002 | limitation | construction_engineering | subject to | The rule says: "When cathodic protection is used include Section 26 42 13 GALVANIC (SACRIFICIAL) ANODE CATHODIC PROTECTION (GACP) SYSTEM." What limitation or condition applies to this rule? | construction_engineering__ufgs_33_11_00#10010 | construction_engineering__ufgs_33_11_00#20010 | When piping is beneath open piers and other exposed locations is subject to freezing temperatures, include requirements for insulation and protective coverings in the project specification. | 1/0 | 1/0 | 1/0 | no/no/no | a_no_relation_between_chunks |
| e0003 | exception | construction_engineering | unless | The rule says: "RPMP: Comply with manufacturer's recommendations for pipe with bell and spigot rubber gasket joints." What exception applies to this rule? | construction_engineering__ufgs_33_11_00#10007 | construction_engineering__ufgs_33_11_00#20007 | Maximum allowable deflections from a straight line or grade is 4 degrees and determined by the diameter, unless a lesser amount is recommended by the manufacturer. | 1/0 | 1/0 | 1/0 | no/no/no | a_no_relation_between_chunks |
| e0004 | exception | construction_engineering | unless | The rule says: "Ensure that there is no metal-to-metal contact between dissimilar metals after the joint has been assembled.] Finish joints on piping with cement-mortar lining[ and on piping with cement-mortar coating] as specified in Appendix on Field Joints in AWWA C205.[ Finish joints on piping with [coal-tar enamel][ or ][coal-tar epoxy] coating by cleaning, priming, coating, and wrapping with a cold-applied tape coating matching the requirements of, and applied in accordance with AWWA C209.] b." What exception applies to this rule? | construction_engineering__ufgs_33_11_00#10015 | construction_engineering__ufgs_33_11_00#20015 | Allowable Offsets: For pipe with bell-and-spigot rubber-gasket joints, maximum allowable deflections from a straight line or grade, as required by vertical curves, horizontal curves, or offsets is 5 degrees unless a lesser amount is recommended by the manufacturer. | 1/0 | 1/0 | 1/0 | no/no/no | a_no_relation_between_chunks |
| e0005 | exception | government_benefits | except | The rule says: "Some elements of eligibility are deemed because the household qualified for a program that conferred SNAP categorical eligibility." What exception applies to this rule? | government_benefits__fns_handbook_310#10038 | government_benefits__fns_handbook_310#20038 | These include: • resource limits, • gross and net income limits, • sponsored non-citizen information, • residency, and • Social Security number, except when CE has been conferred by GA benefits. | 1/0 | 1/0 | 1/0 | no/no/no | a_no_relation_between_chunks |
| e0006 | limitation | government_benefits | subject to | The rule says: "In no situation can this be the local agency eligibility worker that certified the case or has previously certified or assisted the household due to the potential introduction of bias in the QC process." What limitation or condition applies to this rule? | government_benefits__fns_handbook_310#10031 | government_benefits__fns_handbook_310#20031 | In some instances, when the interview cannot be completed, e.g., all members who could be interviewed have died; the case is not subject to review as provided in Section 336. | 1/0 | 1/0 | 1/0 | no/no/no | a_no_relation_between_chunks |
| e0007 | exception | government_benefits | except | The rule says: "This applies even if there was more than one PA unit in the SNAP household." What exception applies to this rule? | government_benefits__fns_handbook_310#10043 | government_benefits__fns_handbook_310#20043 | The reviewer is not required to review the household's resources if it was categorically eligible, except to determine if the resources provided any income to the household such as interest or rent. | 1/0 | 1/0 | 1/0 | no/no/no | a_no_relation_between_chunks |
| e0008 | exception | government_benefits | except | The rule says: "For example, a household that had $3,000 in a bank account and used $2,000 to re-roof its home would not be ineligible based on a transfer of resources." What exception applies to this rule? | government_benefits__fns_handbook_310#10042 | government_benefits__fns_handbook_310#20042 | Note: Transfer of property must be examined for CE households at certification (except for those conferred through receipt of PA/SSI payments). | 1/0 | 1/0 | 1/0 | no/no/no | a_no_relation_between_chunks |
| e0009 | limitation | government_benefits | see section | The rule says: "Reviewers must ask all households if they have any income from self-employment enterprises keeping in mind that it is not unusual for more than one form of income to appear for a self-employment enterprise." What limitation or condition applies to this rule? | government_benefits__fns_handbook_310#10023 | government_benefits__fns_handbook_310#20023 | QC must apply the State policy regarding which forms of earned income are considered self-employments and the treatment of that income (see Section 1065.1). | 1/0 | 1/0 | 1/0 | no/no/no | a_no_relation_between_chunks |
| e0010 | limitation | government_benefits | subject to | The rule says: "The reviewer must examine State agency records to determine whether the State agency was aware of any reduction, suspension, or termination of any Federal, State, or local means-tested assistance program as of the sample month." What limitation or condition applies to this rule? | government_benefits__fns_handbook_310#10039 | government_benefits__fns_handbook_310#20039 | If another agency determines the penalty was caused by the failure of the household to perform a required action, the penalty must be accepted, and it is not subject to further examination by QC. | 1/0 | 1/0 | 1/0 | no/no/no | a_no_relation_between_chunks |
| e0011 | exception | insurance_claims | unless | The rule says: "The IRF should develop a thorough PAS process for patients admitted to the IRF from home or community-based environments, which should ensure that the patient PAS includes all of the required elements described in 42 CFR § 412.622(a)(3), (4), and (5)." What exception applies to this rule? | insurance_claims__cms_benefit_policy_manual_ch1#10009 | insurance_claims__cms_benefit_policy_manual_ch1#20009 | However, such admissions may not necessarily involve the use of medical records from a prior hospital stay in another inpatient hospital setting unless such records are pertinent to the individual patient’s situation. | 1/0 | 1/0 | 1/0 | no/no/no | a_no_relation_between_chunks |
| e0012 | limitation | insurance_claims | is defined as | The rule says: "This is compliant behavior to meet government requirements and not considered as voluntarily seeking medical care or services; or • A beneficiary who is involved in an accident and receives medical attention at the accident scene, or in transport to the hospital, or at the hospital before being able to make their beliefs and wishes known; or • A beneficiary who is unconscious and receives emergency care and is hospitalized before regaining consciousness or being able to locate his or her legal representative." What limitation or condition applies to this rule? | insurance_claims__cms_benefit_policy_manual_ch1#10006 | insurance_claims__cms_benefit_policy_manual_ch1#20006 | “Nonexcepted” medical treatment is defined as medical care or treatment other than excepted medical treatment. | 1/0 | 1/0 | 1/3 | no/no/yes | a_no_relation_between_chunks |
| e0013 | limitation | insurance_claims | subject to | The rule says: "Included on the MPFSDB are payments for the technical portion of certain diagnostic imaging services (including the technical portion of global imaging services) that are capped at the Outpatient Prospective Payment System (OPPS) amount." What limitation or condition applies to this rule? | insurance_claims__cms_claims_processing_manual_ch1#10028 | insurance_claims__cms_claims_processing_manual_ch1#20028 | Limiting charges are included on the annual disclosure reports of providers who may be subject to the nonparticipant fee schedule amount, if they elect not to participate for a calendar year. | 1/0 | 1/0 | 1/0 | no/no/no | a_no_relation_between_chunks |
| e0014 | exception | insurance_claims | unless | The rule says: "Medicare also covers inpatient hospital services, like semi-private rooms, meals, general nursing, certain drugs, and other services and supplies that are part of your inpatient treatment." What exception applies to this rule? | insurance_claims__medicare_and_you#10014 | insurance_claims__medicare_and_you#20014 | Medicare doesn’t cover private-duty nursing, a television or phone in your room (if there’s a separate charge for these items), personal care items (like razors or slipper socks), or a private room unless it’s necessary to diagnose or treat your illness, injury, condition, or disease. | 1/0 | 1/0 | 1/0 | no/no/no | a_no_relation_between_chunks |
| e0015 | exception | insurance_claims | except | The rule says: "Medicare covers services you get from doctors and other health care providers, like podiatrists, optometrists, chiropractors, physician assistants, nurse practitioners, clinical nurse specialists, clinical social workers, physical therapists, occupational therapists, speech-language pathologists, and clinical psychologists." What exception applies to this rule? | insurance_claims__medicare_and_you#10003 | insurance_claims__medicare_and_you#20003 | Except for certain preventive services (for which you may pay nothing if your doctor or other health care provider accepts assignment), you pay 20% of the Medicare-approved amount for most services. | 1/0 | 1/0 | 1/0 | no/no/no | a_no_relation_between_chunks |
| e0016 | exception | insurance_claims | except | The rule says: "Certain doctors and other health care providers who don’t want to work with the Medicare Program may “opt out” of Medicare." What exception applies to this rule? | insurance_claims__medicare_and_you#10008 | insurance_claims__medicare_and_you#20008 | Medicare doesn’t pay for any covered items or services you get from an opt-out doctor or other provider, except in the case of an emergency or urgent need. | 1/0 | 1/0 | 1/0 | no/no/no | a_no_relation_between_chunks |
| e0017 | exception | legal_contracts | notwithstanding | The rule says: "Letters of Credit that have not been drawn upon shall not bear interest (but fees shall accrue in respect of outstanding Letters of Credit as provided in Section 2.12(b) hereof)." What exception applies to this rule? | legal_contracts__sec_credit_agreement#10017 | legal_contracts__sec_credit_agreement#20017 | Notwithstanding any other provision of this Agreement, no Issuing Bank shall be under any obligation to issue any Letter of Credit if (i) any order, judgment or decree of any Governmental Authori | 1/0 | 1/0 | 1/0 | no/no/no | a_no_relation_between_chunks |
| e0018 | exception | legal_contracts | provided that | The rule says: "Revolving Loan in an amount equal to such payment to be maintained as an ABR Loan be made by Lenders to be disbursed on the Drawing Date under such Letter of Credit, and Lenders holding the Commitments shall be unconditionally obligated to fund such Revolving Loan (all whether or not the conditions specified in Section 4.02 are then satisfied or the commitments of Lenders to make Revolving Loans hereunder have been terminated for any reason) as provided for in Section 2.06(d)(iii) below." What exception applies to this rule? | legal_contracts__sec_credit_agreement#10026 | legal_contracts__sec_credit_agreement#20026 | Any notice given by Issuing Bank pursuant to this Section 2.06(d)(ii) may be oral if promptly confirmed in writing; provided that the lack of such a confirmation shall not affect the conclusiveness or binding effect of such notice. | 1/0 | 1/0 | 1/0 | no/no/no | a_no_relation_between_chunks |
| e0019 | exception | legal_contracts | except | The rule says: "Without limiting the generality of the foregoing, the making of a Loan or issuance of a Letter of Credit shall not be construed as a waiver of any Default, regardless of whether the Administrative Agent, any Lender or the Issuing Bank may have had notice or knowledge of such Default at the time." What exception applies to this rule? | legal_contracts__sec_credit_agreement#10014 | legal_contracts__sec_credit_agreement#20014 | (b) Except as provided in the first sentence of Section 2.09(f) (with respect to any commitment increase), neither this Agreement nor any other Loan Document nor any provision hereof or ther | 1/0 | 1/0 | 1/0 | no/no/no | a_no_relation_between_chunks |
| e0020 | exception | legal_contracts | notwithstanding | The rule says: "Each Lender hereby represents that it is not relying on or looking to any margin stock (as defined in Regulation U of the Board) for the repayment of the Borrowings provided for herein." What exception applies to this rule? | legal_contracts__sec_credit_agreement#10020 | legal_contracts__sec_credit_agreement#20020 | Anything contained in this Agreement to the contrary notwithstanding, neither the Issuing Bank nor any Lender shall be obligated to extend credit to the Borrowers in violation of any Requirement of Law. | 1/0 | 1/0 | 1/0 | no/no/no | a_no_relation_between_chunks |
| e0021 | limitation | legal_contracts | subject to | The rule says: "If the claim relates to the Licensed Properties, Licensor may take on such defense." What limitation or condition applies to this rule? | legal_contracts__sec_license_topps#10023 | legal_contracts__sec_license_topps#20023 | In all other cases, Licensor may participate in such action subject to applicable civil procedure laws. | 1/0 | 1/0 | 1/0 | no/no/no | a_no_relation_between_chunks |
| e0022 | limitation | legal_contracts | subject to | The rule says: "SCHEDULE K CURRENCY All amounts payable pursuant to this Agreement shall be in United States dollars." What limitation or condition applies to this rule? | legal_contracts__sec_license_topps#10014 | legal_contracts__sec_license_topps#20014 | ADVANCE AND GUARANTEED COMPENSATION TOTAL GUARANTEED COMPENSATION: [INFORMATION SUBJECT TO A REQUEST FOR CONFIDENTIAL TREATMENT] PAYABLE AS: 1. | 1/0 | 1/0 | 1/0 | no/no/no | a_no_relation_between_chunks |
| e0023 | limitation | standards_rfcs | subject to | The rule says: "10 A federal information system is an information system used or operated by an agency, a contractor of an agency, or another organization on behalf of an agency." What limitation or condition applies to this rule? | standards_rfcs__nist_sp80053r5#10015 | standards_rfcs__nist_sp80053r5#20015 | 11 Information systems that have been designated as national security systems, as defined in 44 U.S.C., Section 3542, are not subject to the requirements in [FISMA]. | 1/0 | 1/0 | 1/0 | no/no/no | a_no_relation_between_chunks |
| e0024 | exception | standards_rfcs | unless | The rule says: "Refer to the principles of continuous protection and secure failure and recovery that parallel this principle to provide the ability to detect and recover from failure." What exception applies to this rule? | standards_rfcs__nist_sp80053r5#10021 | standards_rfcs__nist_sp80053r5#20021 | The security engineering approach to this principle states that security mechanisms deny requests unless the request is found to be well-formed and consistent with the security policy. | 1/0 | 1/0 | 1/0 | no/no/no | a_no_relation_between_chunks |
| e0025 | exception | standards_rfcs | does not apply | The rule says: "(Section 8.8.2.2) An edge-case requirement on If-Match and If-Unmodified-Since has been removed that required a validator not to be sent in a 2xx response if validation fails because the change request has already been applied." What exception applies to this rule? | standards_rfcs__rfc9110#10018 | standards_rfcs__rfc9110#20018 | (Sections 13.1.1 and 13.1.4) The fact that If-Unmodified-Since does not apply to a resource without a concept of modification time has been clarified. | 1/0 | 1/0 | 1/0 | no/no/no | a_no_relation_between_chunks |
| e0026 | limitation | standards_rfcs | see section | The rule says: "Future registrations of transfer codings SHOULD NOT define parameters called "q" (case-insensitively) in order to avoid ambiguities." What limitation or condition applies to this rule? | standards_rfcs__rfc9112#10005 | standards_rfcs__rfc9112#20005 | Values to be added to this namespace require IETF Review (see Section 4.8 of [RFC8126]) and MUST conform to the purpose of transfer coding defined in this specification. | 1/0 | 1/0 | 1/0 | no/no/no | a_no_relation_between_chunks |
| e0027 | limitation | standards_rfcs | see section | The rule says: "The mechanisms provided with the "https" scheme, such as authenticated encryption, provide protection against modification of messages." What limitation or condition applies to this rule? | standards_rfcs__rfc9112#10011 | standards_rfcs__rfc9112#20011 | Care is needed, however, to ensure that connection closure cannot be used to truncate messages (see Section 9.8). | 1/0 | 1/0 | 1/0 | no/no/no | a_no_relation_between_chunks |
| e0028 | exception | standards_rfcs | unless | The rule says: "Note, however, this might be complicated by the presence of a Content-Encoding and by the fact that HTTP allows the use of some charsets that do not use octets 13 and 10 to represent CR and LF, respectively." What exception applies to this rule? | standards_rfcs__rfc9112#10010 | standards_rfcs__rfc9112#20010 | Conversion will break any cryptographic checksums applied to the original content unless the original content is already in canonical form. | 1/0 | 1/0 | 1/0 | no/no/no | a_no_relation_between_chunks |
| e0029 | limitation | tax_guidance | subject to | The rule says: "Pay you receive from your employer Your employer doesn’t have to use the same ac- employer during that period." What limitation or condition applies to this rule? | tax_guidance__irs_pub17#10004 | tax_guidance__irs_pub17#20004 | These payments while you’re sick or injured is part of your salary counting period for each fringe benefit, but must are treated as wages and are subject to income or wages. | 1/0 | 1/0 | 1/0 | no/no/no | a_no_relation_between_chunks |
| e0030 | exception | tax_guidance | unless | The rule says: "If your landlord increases your rent in (Form 1040), line 16." What exception applies to this rule? | tax_guidance__irs_pub17#10011 | tax_guidance__irs_pub17#20011 | For more information, 5b and 5c, respectively, unless they are paid on the form of a tax surcharge because of in- see Pub. | 1/0 | 1/0 | 1/0 | no/no/no | a_no_relation_between_chunks |
| e0031 | exception | tax_guidance | unless | The rule says: "The standard deduction amounts for Even if your spouse was born before January 2, most people are shown in Table 6." What exception applies to this rule? | tax_guidance__irs_pub501#10003 | tax_guidance__irs_pub501#20003 | 1961, your spouse isn’t considered 65 or older Taxpayer identification numbers for at the end of 2025 unless your spouse was 65 adoptees. | 1/0 | 1/0 | 1/0 | no/no/no | a_no_relation_between_chunks |
| e0032 | exception | technical_manuals | except | The rule says: "The only exception would be that 14 CFR part 43, Appendix (A major change occurred on February 8, 1996, when the B, allows for a certificated repair station to RTS an aircraft telecommunications Act of 1996 was signed into law.) after a major repair by using a signed and dated work order and a signed maintenance release." What exception applies to this rule? | technical_manuals__faa_amt_general#10030 | technical_manuals__faa_amt_general#20030 | The Federal Communications Commission (FCC) formerly • Information in item 1 comes directly from the aircraft required that any communication transmitter installed in dataplate, except for the tail number. | 1/0 | 1/0 | 1/0 | no/no/no | a_no_relation_between_chunks |
| e0033 | exception | technical_manuals | only if | The rule says: "1 by R, we get an equivalent form of Ohm’s Law, which is: Resistance of a Conductor Equation 2 While wire of any size or resistance value may be used, the E = I (R) word “conductor” usually refers to materials that offer low resistance to current flow, and the word “insulator” describes Finally, if we divide equation 2 by I, we solve for resistance, materials that offer high resistance to current." What exception applies to this rule? | technical_manuals__faa_amt_general#10020 | technical_manuals__faa_amt_general#20020 | There is no This relationship is true only if the resistance in the distinct dividing line between conductors and insulators; under circuit remains constant. | 1/0 | 1/0 | 1/4 | no/no/yes | a_no_relation_between_chunks |
| e0034 | exception | technical_manuals | unless | The rule says: "The aircraft is of lift opposing gravity and supporting the aircraft’s weight banked too much for the ROT, so the horizontal lift component is reduced." What exception applies to this rule? | technical_manuals__faa_phak#10028 | technical_manuals__faa_phak#20028 | Consequently, the aircraft loses altitude unless is greater than the centrifugal force. | 1/0 | 1/0 | 1/0 | no/no/no | a_no_relation_between_chunks |
| e0035 | exception | technical_manuals | except | The rule says: "Aircraft weighing 12,500 pounds or less, manufactured after • Upper limit of green arc (V N0)—the maximum 1945, and certificated by the FAA are required to have ASIs structural cruising speed." What exception applies to this rule? | technical_manuals__faa_phak#10025 | technical_manuals__faa_phak#20025 | Do not exceed this speed marked in accordance with a standard color-coded marking except in smooth air. | 1/0 | 1/0 | 1/0 | no/no/no | a_no_relation_between_chunks |
| e0036 | limitation | technical_manuals | is defined as | The rule says: "The The meridians are also useful for designating time zones." What limitation or condition applies to this rule? | technical_manuals__faa_phak#10018 | technical_manuals__faa_phak#20018 | A angular distance from the equator to the pole is one-fourth day is defined as the time required for the Earth to make one of a circle or 90°. | 1/0 | 1/0 | 1/0 | no/no/no | a_no_relation_between_chunks |
| e0037 | exception | technical_manuals | except | The rule says: "Compute the errors-in-variables estimate c∗k of the function that produces values of force given values of the transducer response." What exception applies to this rule? | technical_manuals__nist_tn1900#10001 | technical_manuals__nist_tn1900#20001 | All the simulated errors mentioned above are drawn from Gaussian distributions, except the {wij,k }, which are drawn from Student’s t distributions with m(n − 1) degrees of free­ dom, rescaled to have the correct standard deviations. | 1/0 | 1/0 | 1/0 | no/no/no | a_no_relation_between_chunks |
| e0038 | limitation | workplace_safety | subject to | The rule says: "If no respondent reasonable attorney fees, timely petition for review is filed, the not exceeding $1,000." What limitation or condition applies to this rule? | workplace_safety__cfr_29_1926#10022 | workplace_safety__cfr_29_1926#20022 | An order under resulting final order is not subject to this section is subject to discretionary judicial review. | 1/0 | 1/0 | 1/0 | no/no/no | a_no_relation_between_chunks |
| e0039 | limitation | workplace_safety | as amended | The rule says: "Although virtually all products are considered chemicals under this definition, the HCS identifies certain categories of chemicals that are not covered by the standard." What limitation or condition applies to this rule? | workplace_safety__osha_hazard_communication#10011 | workplace_safety__osha_hazard_communication#20011 | These categories are: ▪ Any hazardous waste as defined by the Solid Waste Disposal Act, as amended by the Resource Conservation and Recovery Act of 1976 (42 U.S.C. | 1/0 | 1/0 | 1/0 | no/no/no | a_no_relation_between_chunks |
| e0040 | limitation | workplace_safety | subject to | The rule says: "Summarizes information on permissible exposure limits, chemical and physical properties, and health hazards." What limitation or condition applies to this rule? | workplace_safety__osha_hazard_communication#10015 | workplace_safety__osha_hazard_communication#20015 | It provides recommendations for medical surveillance, respiratory protection, and personal protection and sanitation practices for specific chemicals subject to federal occupational safety and health regulations. | 1/0 | 1/0 | 1/0 | no/no/no | a_no_relation_between_chunks |

## Academic papers: worst misses (graph-on Go mode order)

| ID | Type | Question | Label chunk | Ranks by mode | Why it missed |
|---|---|---|---|---|---|
| q0272 | lookup | Who is the corresponding author of the medical big data access control paper and what is their contact email? | academic_papers__epmc_medical_big_data#0001 (pages 1-1) | go_bm25_no_graph=0; go_graph=0; python_graph=0; python_no_graph=0 | Dense two-column author block; question words 'corresponding author' and 'contact email' do not match the laid-out text ('CORRESPONDENCE', names, email). Label is inside the 5000-char cap (chars 766-1912), so the page cap did not cut it out; this is layout + paraphrase mismatch. |
| q0273 | table_or_number | Can you list the five authors of this paper along with the institutions they are affiliated with? | academic_papers__epmc_medical_big_data#0001 (pages 1-1) | go_bm25_no_graph=0; go_graph=0; python_graph=0; python_no_graph=0 | Same two-column author/affiliation chunk as q0272, scattered across the horizontal layout. The question asks for 'five authors' and 'institutions' but the chunk text is jumbled names and numbers; BM25 ranks other chunks' generic words higher. Label is inside the page cap (chars 766-1912). |
| q0280 | lookup | Which author should I contact about this review, and what is their email address? | academic_papers__epmc_digital_health_literacy#0001 (pages 1-1) | go_bm25_no_graph=0; go_graph=0; python_graph=0; python_no_graph=0 | Author/correspondence front matter is split into short scattered lines; the question asks 'which author should I contact' and 'email address' while the chunk says 'CORRESPONDENCE' and mixes two columns. Label is inside the page cap (chars 766-1757). |
| q0286 | rule_or_definition | What kinds of articles were excluded from this scoping review? | academic_papers__epmc_digital_health_literacy#0004 (pages 1-1) | go_bm25_no_graph=4; go_graph=4; python_graph=5; python_no_graph=5 | Question uses 'excluded', chunk says 'excluding' mixed into copyright/licence boilerplate from the other column; rank 4 in Go modes (hit, but weakest hit). Label is inside the page cap (chars 3151-3941). |
| q0284 | lookup | Which databases were searched for the scoping review on digital health literacy in older adults? | academic_papers__epmc_digital_health_literacy#0003 (pages 1-1) | go_bm25_no_graph=3; go_graph=3; python_graph=2; python_no_graph=2 | Question asks 'which databases were searched'; chunk says 'data from literature indexed in PubMed, Web of Science...' with no word 'database' or 'searched'. Lexical gap; rank 3 in Go modes. Label is inside the page cap (chars 2507-3151). |

## Where it is weak

- **exception_limitation split** / Go: no-graph (BM25 only, control): exception-chunk recall@5 is 0.000 (0 of 40), both rule+exception recall@5 is 0.000, keyword top-hit rule chunk baseline.
- **exception_limitation split** / Go: graph on (BM25 + graph): exception-chunk recall@5 is 0.000 (0 of 40), both rule+exception recall@5 is 0.000, keyword top-hit rule chunk baseline.
- **exception_limitation split** / Python v0.1: graph on (hashed lexical + graph): exception-chunk recall@5 is 0.050 (2 of 40), both rule+exception recall@5 is 0.050, keyword top-hit rule chunk baseline.
- **academic_papers** / Python v0.1: graph on (hashed lexical + graph): recall@5 is 0.789 (15 of 19 questions hit by rank 5, n=19). Below 0.8.
- **academic_papers** / Python v0.1: no-graph (previous baseline): recall@5 is 0.789 (15 of 19 questions hit by rank 5, n=19). Below 0.8.
- **cross_domain** / Go: no-graph (BM25 only, control): recall@5 is 0.167 (2 of 12 questions hit by rank 5, n=12). Below 0.8.
- **cross_domain** / Go: graph on (BM25 + graph): recall@5 is 0.167 (2 of 12 questions hit by rank 5, n=12). Below 0.8.
- **cross_domain** / Python v0.1: graph on (hashed lexical + graph): recall@5 is 0.083 (1 of 12 questions hit by rank 5, n=12). Below 0.8.
- **cross_domain** / Python v0.1: no-graph (previous baseline): recall@5 is 0.083 (1 of 12 questions hit by rank 5, n=12). Below 0.8.

Other limits and facts a reader must know:

- **Page and character cap is a first-pass limit, not a design choice.** Only the first pages and first 5,000 characters of each document are chunked and indexed. A second pass must index full documents.
- 26 chunks came from the deterministic fallback chunker, not the LLM. Their chunker field records this.
- The graph uses tinyrag's offline rule extractor on chunks, not LLM extraction. It is sparse and noisy on dense PDF prose.
- Chunk boundaries and ground truth were made by one model (qwen4). Questions were made by qwen4. A bad ground truth or an ambiguous question stays in the scores.
- Some corpus files were swapped because the fixed source blocked automated fetch or had no PDF. Swaps and reasons:
  - `insurance_claims__cms_claims_processing_manual_ch1`: NFIP Flood Insurance Manual (fema.gov) returned HTTP 403 to automated fetch; swapped for an official CMS Medicare claims manual chapter in the same use case. (from: NFIP Flood Insurance Manual)
  - `insurance_claims__cms_benefit_policy_manual_ch1`: NFIP Dwelling Form (fema.gov) returned HTTP 403 to automated fetch; swapped for an official CMS Medicare benefit policy chapter in the same use case. (from: NFIP Dwelling Form (Standard Flood Insurance Policy F-122))
  - `clinical_guidelines__nhlbi_asthma_2020`: CDC MMWR PDF (cdc.gov) returned HTTP 403 to automated fetch; swapped for an official NIH/NHLBI clinical guideline in the same use case. (from: CDC MMWR Recommendations and Reports)
  - `government_benefits__cms_smm_transmittal_74`: CMS State Medicaid Manual chapter downloads are .doc files inside ZIP archives, not PDF; swapped for an official State Medicaid Manual transmittal PDF in the same use case. (from: CMS State Medicaid Manual chapter)
  - `government_benefits__hhs_poverty_2025`: SSA Blue Book (ssa.gov) returned HTTP 403 to automated fetch; swapped for an official HHS benefits eligibility guideline PDF in the same use case. (from: SSA Blue Book: Disability Evaluation Under Social Security)
  - `patents__us10500000`: US Patent 9,000,000 PDF was image-only/scanned (8 of 12 pages with little text); replaced with another post-2000 US patent that has a real text PDF. (from: US Patent 9,000,000 B2)
  - `technical_manuals__nist_tn1900`: NASA NTRS (ntrs.nasa.gov) timed out from this box; swapped for an official NIST technical report in the same technical-report slot. (from: NASA technical report (NTRS))
  - `academic_papers__epmc_medical_big_data`: Europe PMC PDF render endpoint returned HTTP 403; used the open-access publisher PDF of the same Europe PMC-indexed article. (from: Europe PMC PDF endpoint (publisher PDF of same article used))
  - `academic_papers__epmc_digital_health_literacy`: Europe PMC PDF render endpoint returned HTTP 403; used the open-access publisher PDF of the same Europe PMC-indexed article. (from: Europe PMC PDF endpoint (publisher PDF of same article used))
- Pages with little text (flagged, not OCRed):
  - `insurance_claims__medicare_and_you`: pages [60, 100, 118, 127]
  - `insurance_claims__cms_benefit_policy_manual_ch1`: pages [55]
  - `legal_contracts__sec_credit_agreement`: pages [199, 206, 211, 212]
  - `workplace_safety__osha_hazard_communication`: pages [1, 2, 3, 51, 52, 81, 106, 141, 176, 193, 209, 218, 235, 236, 248, 300, 315, 328, 343, 359, 360, 391]
  - `construction_engineering__ufgs_01_30_00`: pages [2, 15]
  - `construction_engineering__ufgs_33_11_00`: pages [5]
  - `construction_engineering__caltrans_2026_specs`: pages [22, 84, 103, 104, 105, 106, 107, 108, 109, 110, 111, 112, 113, 114, 115, 116, 134, 154, 158, 164, 218, 266, 300, 390, 404, 408, 436, 454, 460, 648]
  - `government_benefits__fns_handbook_310`: pages [306]
  - `patents__us8000000`: pages [2, 3, 4, 5, 6, 8, 9, 10]
  - `patents__us10500000`: pages [3, 4, 5, 6, 7, 9]
  - `technical_manuals__faa_phak`: pages [1, 97, 244, 256, 310, 327, 375, 380, 387, 452, 454, 455, 456, 460, 512]
  - `technical_manuals__faa_amt_general`: pages [1, 84, 210, 211, 441]

## By question type (primary modes)

| Type | n | Go no-graph R@5 | Go graph R@5 | Python graph R@5 | Go no-graph MRR | Go graph MRR |
|---|---|---|---|---|---|---|
| comparing_sections | 22 | 0.955 | 0.955 | 0.864 | 0.924 | 0.924 |
| lookup | 132 | 0.932 | 0.932 | 0.886 | 0.798 | 0.793 |
| rule_or_definition | 67 | 0.985 | 0.985 | 0.955 | 0.855 | 0.847 |
| table_or_number | 67 | 0.925 | 0.925 | 0.895 | 0.829 | 0.814 |
| two_document_multi_hop | 12 | 0.167 | 0.167 | 0.083 | 0.049 | 0.049 |

<!-- chunk-graph-exception:start -->

## Chunk-graph rerun on the exception split (v0.1.0)

Graph builds over the 242-chunk exception store. Edge coverage of the 40 exception chunks: pattern pass only 34/40 (linked directly to own rule 3/40), pattern+LLM 39/40 (linked directly to own rule 19/40). Last offline-extractor run had 0/40.

A query classifier flags qualification-seeking questions and puts pulled EXCEPTION, LIMITATION and CONDITION chunks right after the first lexical hit. On the exception split it flags 40/40 and reaches 8/40 top-5 with the LLM graph (5/40 pattern-only); pulled ranks 2/3/4/5 are 6/0/2/0. Other questions keep lexical-first order, so the original 300 stays at R@5 0.910 and doc hit@1 0.877. See `exception_graph/RESULTS.md` for classifier misses and both metrics.

| Mode | Flagged | Exception top-5 | Pulled ranks 2/3/4/5 | Exception in evidence | 300 R@5 | 300 doc hit@1 |
|---|---|---|---|---|---|---|
| Keyword (Go BM25, --no-graph) | 40/40 | 0.000 (0/40) | 0/0/0/0 | 0.000 (0/40) | 0.910 | 0.877 |
| Pattern graph (expand on) | 40/40 | 0.125 (5/40) | 1/3/1/0 | 0.200 (8/40) | 0.910 | 0.877 |
| Pattern graph (--no-expand) | 40/40 | 0.000 (0/40) | 0/0/0/0 | 0.000 (0/40) | 0.910 | 0.877 |
| LLM graph (expand on) | 40/40 | 0.200 (8/40) | 6/0/2/0 | 0.550 (22/40) | 0.910 | 0.877 |
| LLM graph (--no-expand) | 40/40 | 0.000 (0/40) | 0/0/0/0 | 0.000 (0/40) | 0.910 | 0.877 |

Full tables, edge counts per type, cause counts and all 40 rows: `exception_graph/RESULTS.md`.

<!-- chunk-graph-exception:end -->
