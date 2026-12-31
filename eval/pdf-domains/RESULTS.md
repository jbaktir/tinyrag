# Cross-domain PDF retrieval benchmark: results

Tinyrag retrieval scored against LLM-chunked PDFs from 11 use cases.
Every question stays in the table. Nothing is filtered or cherry-picked.

## Run facts

- Date (UTC): 2026-12-31T21:02:41Z
- Manifest SHA-256: `5d4c1f8d8eec92fa1cdd001426167694a91a838bcc647531bc518cb8cea9bc79`
- Corpus: 32 PDFs, 7489 pages (full documents), 261.3 MB
- **This cap is a limit, not a choice.** The first pass reads only the first 10 pages and at most 5000 characters of each document. The rest of every long PDF is not indexed. It is a known limit of this first pass; a second pass must index full documents. Full page counts are in the manifest.
- Chunks: 162 (deterministic_fallback=26, llm=136); graph built from these chunks with tinyrag's offline extractor: 1371 nodes, 400 edges.
- Chunking route/model: local_qwen4 / qwen4 (LLM calls: 34, prompt tokens: 33461, completion tokens: 38752)
- Question route/model: local_qwen4 / qwen4 (LLM calls: 39, prompt tokens: 49848, completion tokens: 36146)
- Questions: 300 total (single-domain 288, cross-domain 12; LLM-generated 276, fallback template 20).
- Retrieval top k=5, final ranked evidence list per question.

## Harness change this turn

The previous run used only Python `ask --no-graph`. This run builds the tinyrag graph from the same benchmark chunks (offline extractor) and builds the Go binary index, then runs the same 300 questions in the modes below. `python_no_graph` is kept as the previous baseline.

## Modes, time and memory

| Mode | Questions | Total time (s) | Mean ms/question | Peak RSS per query (MB) |
|---|---|---|---|---|
| Go: no-graph (BM25 only, control) | 300 | 2.71 | 9.05 | 26.81 |
| Go: graph on (BM25 + graph) | 300 | 4.51 | 15.02 | 26.81 |
| Python v0.1: graph on (hashed lexical + graph) | 300 | 105.38 | 351.28 | 32.36 |
| Python v0.1: no-graph (previous baseline) | 300 | 75.71 | 252.38 | 32.35 |

Peak RSS is the largest single `ask` process memory (Go binary mapped index or Python process), measured with `wait4` rusage for each query. Total time includes process start per query. Timing was on the same box and same run.

## Overall by mode

| Mode | Scope | n | recall@1 | recall@3 | recall@5 | MRR | mean rank of first correct chunk |
|---|---|---|---|---|---|---|---|
| Go: no-graph (BM25 only, control) | All | 300 | 0.710 | 0.873 | 0.913 | 0.797 | 1.757 |
| Go: no-graph (BM25 only, control) | Single-domain | 288 | 0.740 | 0.906 | 0.944 | 0.828 | 1.597 |
| Go: no-graph (BM25 only, control) | Cross-domain | 12 | 0.000 | 0.083 | 0.167 | 0.049 | 5.583 |
| Go: graph on (BM25 + graph) | All | 300 | 0.697 | 0.873 | 0.913 | 0.790 | 1.773 |
| Go: graph on (BM25 + graph) | Single-domain | 288 | 0.726 | 0.906 | 0.944 | 0.821 | 1.615 |
| Go: graph on (BM25 + graph) | Cross-domain | 12 | 0.000 | 0.083 | 0.167 | 0.049 | 5.583 |
| Python v0.1: graph on (hashed lexical + graph) | All | 300 | 0.493 | 0.803 | 0.870 | 0.650 | 2.263 |
| Python v0.1: graph on (hashed lexical + graph) | Single-domain | 288 | 0.514 | 0.833 | 0.903 | 0.676 | 2.118 |
| Python v0.1: graph on (hashed lexical + graph) | Cross-domain | 12 | 0.000 | 0.083 | 0.083 | 0.028 | 5.750 |
| Python v0.1: no-graph (previous baseline) | All | 300 | 0.603 | 0.823 | 0.870 | 0.713 | 2.087 |
| Python v0.1: no-graph (previous baseline) | Single-domain | 288 | 0.628 | 0.854 | 0.903 | 0.742 | 1.934 |
| Python v0.1: no-graph (previous baseline) | Cross-domain | 12 | 0.000 | 0.083 | 0.083 | 0.028 | 5.750 |

### Per use case: Go: no-graph (BM25 only, control)

| Use case | n | recall@1 | recall@3 | recall@5 | MRR | mean rank of first correct chunk |
|---|---|---|---|---|---|---|
| tax_guidance | 22 | 0.818 | 1.000 | 1.000 | 0.901 | 1.227 |
| insurance_claims | 19 | 1.000 | 1.000 | 1.000 | 1.000 | 1.000 |
| clinical_guidelines | 22 | 0.727 | 0.864 | 0.909 | 0.804 | 1.773 |
| legal_contracts | 25 | 0.760 | 0.960 | 1.000 | 0.861 | 1.400 |
| workplace_safety | 23 | 0.652 | 0.870 | 0.913 | 0.762 | 1.870 |
| construction_engineering | 34 | 0.735 | 0.941 | 0.941 | 0.838 | 1.500 |
| government_benefits | 25 | 1.000 | 1.000 | 1.000 | 1.000 | 1.000 |
| patents | 22 | 0.682 | 0.955 | 0.955 | 0.811 | 1.546 |
| technical_manuals | 38 | 0.579 | 0.789 | 0.921 | 0.710 | 2.079 |
| standards_rfcs | 39 | 0.692 | 0.872 | 0.923 | 0.795 | 1.718 |
| academic_papers | 19 | 0.632 | 0.789 | 0.842 | 0.715 | 2.158 |
| cross_domain | 12 | 0.000 | 0.083 | 0.167 | 0.049 | 5.583 |

### Per use case: Go: graph on (BM25 + graph)

| Use case | n | recall@1 | recall@3 | recall@5 | MRR | mean rank of first correct chunk |
|---|---|---|---|---|---|---|
| tax_guidance | 22 | 0.773 | 1.000 | 1.000 | 0.879 | 1.273 |
| insurance_claims | 19 | 1.000 | 1.000 | 1.000 | 1.000 | 1.000 |
| clinical_guidelines | 22 | 0.636 | 0.864 | 0.909 | 0.759 | 1.864 |
| legal_contracts | 25 | 0.760 | 0.960 | 1.000 | 0.855 | 1.440 |
| workplace_safety | 23 | 0.652 | 0.870 | 0.913 | 0.762 | 1.870 |
| construction_engineering | 34 | 0.735 | 0.941 | 0.941 | 0.838 | 1.500 |
| government_benefits | 25 | 0.960 | 1.000 | 1.000 | 0.980 | 1.040 |
| patents | 22 | 0.682 | 0.955 | 0.955 | 0.811 | 1.546 |
| technical_manuals | 38 | 0.579 | 0.789 | 0.921 | 0.710 | 2.079 |
| standards_rfcs | 39 | 0.692 | 0.872 | 0.923 | 0.795 | 1.718 |
| academic_papers | 19 | 0.632 | 0.789 | 0.842 | 0.715 | 2.158 |
| cross_domain | 12 | 0.000 | 0.083 | 0.167 | 0.049 | 5.583 |

### Per use case: Python v0.1: graph on (hashed lexical + graph)

| Use case | n | recall@1 | recall@3 | recall@5 | MRR | mean rank of first correct chunk |
|---|---|---|---|---|---|---|
| tax_guidance | 22 | 0.591 | 0.955 | 0.955 | 0.765 | 1.636 |
| insurance_claims | 19 | 0.526 | 1.000 | 1.000 | 0.763 | 1.474 |
| clinical_guidelines | 22 | 0.545 | 0.818 | 0.864 | 0.693 | 2.091 |
| legal_contracts | 25 | 0.480 | 0.840 | 0.920 | 0.651 | 2.200 |
| workplace_safety | 23 | 0.435 | 0.739 | 0.870 | 0.605 | 2.435 |
| construction_engineering | 34 | 0.471 | 0.824 | 0.882 | 0.652 | 2.176 |
| government_benefits | 25 | 0.760 | 0.880 | 0.920 | 0.817 | 1.720 |
| patents | 22 | 0.636 | 0.909 | 0.909 | 0.765 | 1.773 |
| technical_manuals | 38 | 0.289 | 0.711 | 0.842 | 0.500 | 2.842 |
| standards_rfcs | 39 | 0.538 | 0.846 | 0.974 | 0.706 | 1.949 |
| academic_papers | 19 | 0.526 | 0.737 | 0.789 | 0.625 | 2.579 |
| cross_domain | 12 | 0.000 | 0.083 | 0.083 | 0.028 | 5.750 |

### Per use case: Python v0.1: no-graph (previous baseline)

| Use case | n | recall@1 | recall@3 | recall@5 | MRR | mean rank of first correct chunk |
|---|---|---|---|---|---|---|
| tax_guidance | 22 | 0.773 | 0.955 | 0.955 | 0.864 | 1.409 |
| insurance_claims | 19 | 0.895 | 0.947 | 0.947 | 0.921 | 1.316 |
| clinical_guidelines | 22 | 0.591 | 0.864 | 0.864 | 0.720 | 2.000 |
| legal_contracts | 25 | 0.640 | 0.880 | 0.920 | 0.750 | 1.880 |
| workplace_safety | 23 | 0.565 | 0.826 | 0.870 | 0.707 | 2.043 |
| construction_engineering | 34 | 0.618 | 0.853 | 0.882 | 0.728 | 2.000 |
| government_benefits | 25 | 0.840 | 0.920 | 0.920 | 0.867 | 1.560 |
| patents | 22 | 0.727 | 0.909 | 0.909 | 0.818 | 1.636 |
| technical_manuals | 38 | 0.368 | 0.711 | 0.868 | 0.551 | 2.658 |
| standards_rfcs | 39 | 0.564 | 0.872 | 0.974 | 0.727 | 1.846 |
| academic_papers | 19 | 0.579 | 0.737 | 0.789 | 0.660 | 2.474 |
| cross_domain | 12 | 0.000 | 0.083 | 0.083 | 0.028 | 5.750 |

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

## Academic papers: worst misses (graph-on Go mode order)

| ID | Type | Question | Label chunk | Ranks by mode | Why it missed |
|---|---|---|---|---|---|
| q0272 | lookup | Who is the corresponding author of the medical big data access control paper and what is their contact email? | academic_papers__epmc_medical_big_data#0001 (pages 1-1) | go_bm25_no_graph=0; go_graph=0; python_graph=0; python_no_graph=0 | Dense two-column author block; question words 'corresponding author' and 'contact email' do not match the laid-out text ('CORRESPONDENCE', names, email). Label is inside the 5000-char cap (chars 766-1912), so the page cap did not cut it out; this is layout + paraphrase mismatch. |
| q0273 | table_or_number | Can you list the five authors of this paper along with the institutions they are affiliated with? | academic_papers__epmc_medical_big_data#0001 (pages 1-1) | go_bm25_no_graph=0; go_graph=0; python_graph=0; python_no_graph=0 | Same two-column author/affiliation chunk as q0272, scattered across the horizontal layout. The question asks for 'five authors' and 'institutions' but the chunk text is jumbled names and numbers; BM25 ranks other chunks' generic words higher. Label is inside the page cap (chars 766-1912). |
| q0280 | lookup | Which author should I contact about this review, and what is their email address? | academic_papers__epmc_digital_health_literacy#0001 (pages 1-1) | go_bm25_no_graph=0; go_graph=0; python_graph=0; python_no_graph=0 | Author/correspondence front matter is split into short scattered lines; the question asks 'which author should I contact' and 'email address' while the chunk says 'CORRESPONDENCE' and mixes two columns. Label is inside the page cap (chars 766-1757). |
| q0286 | rule_or_definition | What kinds of articles were excluded from this scoping review? | academic_papers__epmc_digital_health_literacy#0004 (pages 1-1) | go_bm25_no_graph=4; go_graph=4; python_graph=5; python_no_graph=5 | Question uses 'excluded', chunk says 'excluding' mixed into copyright/licence boilerplate from the other column; rank 4 in Go modes (hit, but weakest hit). Label is inside the page cap (chars 3151-3941). |
| q0284 | lookup | Which databases were searched for the scoping review on digital health literacy in older adults? | academic_papers__epmc_digital_health_literacy#0003 (pages 1-1) | go_bm25_no_graph=3; go_graph=3; python_graph=2; python_no_graph=2 | Question asks 'which databases were searched'; chunk says 'data from literature indexed in PubMed, Web of Science...' with no word 'database' or 'searched'. Lexical gap; rank 3 in Go modes. Label is inside the page cap (chars 2507-3151). |

## Where it is weak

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
