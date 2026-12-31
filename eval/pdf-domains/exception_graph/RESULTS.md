# Exception split with chunk-graph v0.1.0

Two chunk-graph builds over the 242-chunk exception store (162 original chunks + 80 rule/exception chunks):
the pattern pass alone, and pattern plus the qwen4 LLM pass. Questions and labels are unchanged.

## Graph builds: edges and exception-chunk coverage

| Build | Edges | AMENDMENT | CONDITION | DEFINITION | EXAMPLE | EXCEPTION | LIMITATION | REFERENCE | REQUIREMENT | SUPERSEDES | Chunks with edge | Exception chunks with >=1 edge | Exception chunks linked directly to own rule | Rule chunks with >=1 edge |
|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|
| Pattern pass only | 76 | 4 | 37 | 4 | 0 | 16 | 1 | 14 | 0 | 0 | 117/242 | 34/40 | 3/40 | 26/40 |
| Pattern + LLM | 323 | 10 | 39 | 9 | 8 | 26 | 19 | 201 | 8 | 3 | 225/242 | 39/40 | 19/40 | 36/40 |

LLM build stats: cache_hits=0, calls=241, dropped=51, errors=3.
Edges by pass in the LLM build: llm=247, pattern=76.

## Exception split (40 questions, k=5)

| Mode | n | flagged | top-5 exception hit | pulled top-5 | pulled in evidence | ranks 2/3/4/5 | doc hit@1 | pulled chunks mean |
|---|---|---|---|---|---|---|---|---|
| Keyword (Go BM25, --no-graph) | 40 | 40/40 | 0.000 (0/40) | 0/40 | 0.000 (0/40) | 0/0/0/0 | 1.000 | 0.00 |
| Pattern graph (expand on) | 40 | 40/40 | 0.125 (5/40) | 5/40 | 0.200 (8/40) | 1/3/1/0 | 1.000 | 2.48 |
| Pattern graph (--no-expand) | 40 | 40/40 | 0.000 (0/40) | 0/40 | 0.000 (0/40) | 0/0/0/0 | 1.000 | 0.00 |
| LLM graph (expand on) | 40 | 40/40 | 0.200 (8/40) | 8/40 | 0.550 (22/40) | 6/0/2/0 | 1.000 | 3.85 |
| LLM graph (--no-expand) | 40 | 40/40 | 0.000 (0/40) | 0/40 | 0.000 (0/40) | 0/0/0/0 | 1.000 | 0.00 |

For qualification-seeking questions, pulled EXCEPTION, LIMITATION and CONDITION chunks are placed directly after the first lexical hit inside top 5. Other questions keep lexical hits first with pulled chunks after all lexical hits. The ranks 2/3/4/5 column is the strict exception-chunk rank inside top 5.
Plain result: top-5 exception hit is 0/40 keyword, 5/40 pattern graph, 8/40 LLM graph after gating. Pulled exception chunk in the ordered evidence list: 0/40 keyword, 8/40 pattern, 22/40 LLM. Both rule and exception in evidence: 0.000 keyword, 0.200 pattern, 0.550 LLM. Doc hit@1: 1.000 keyword, 1.000 pattern, 1.000 LLM.

No-expand controls on the same graph indexes: pattern --no-expand 0/40 (0.000), LLM --no-expand 0/40 (0.000). The expansion effect is pattern +0.125, LLM +0.200.

### Plain answer

- **Does the graph earn its name on this split?** Yes, with the LLM pass. Pattern-only covers 34/40 exception chunks with at least one edge but only 3/40 have a direct edge to their own rule chunk; it gets 8/40 exception chunks into the pulled evidence. Pattern+LLM covers 39/40 exception chunks with any edge and 19/40 linked directly to their own rule chunk; it gets 22/40 exception chunks into the pulled evidence. Lexical top-5 alone stays 0/40 for every mode.
- **What pattern alone does vs pattern+LLM:** the pattern pass finds qualifier phrases and links chunks to the next chunk in document order. Because a rule chunk precedes its exception chunk, most pattern edges do not point back to the rule; pattern alone gets 8/40 pulled exception chunks. The LLM pass adds semantic edges to nearest same-document neighbours and increases direct own-rule links to 19/40, lifting pulled exception evidence to 22/40. Its edge mix is still REFERENCE-heavy (201 of 323 edges).
- **Still missing from pulled evidence:** LLM graph pulls 22/40 exception chunks. Of the other 18, 18 have no direct edge between the rule and exception chunks, and 0 are missed for other reasons (see cause counts). Pattern graph pulls 8/40; most of its misses have no pattern edge to the exception chunk.
- **Query gate and pull order:** a word-list classifier flags 40/40 exception questions (no misses). For flagged questions, pulled EXCEPTION, LIMITATION and CONDITION chunks go right after the first lexical hit inside top 5. Other questions keep lexical hits in BM25 order with pulled chunks after all lexical hits. Pull order is source hit order then EXCEPTION, LIMITATION, CONDITION, with at most 3 pulls per hit when the hit has a direct EXCEPTION edge (2 otherwise) and 4 total; a lexical chunk is never pulled again. Raising the per-hit cap from 2 to 3 did not change the 40-question numbers.
- **Where the pull still misses top 5:** 14 pulled exception chunks are reached only through non-qualification edge types (REFERENCE, EXAMPLE, DEFINITION) and are not gated into top 5; the cause table shows their relation and evidence rank. The LLM graph reaches 22/40 in pulled evidence but only 8/40 in top 5.

## Original 300 questions on the same 242-chunk exception store

| Mode | n | flagged | R@1 | R@3 | R@5 | MRR | doc hit@1 | mean docs to answer | mean distinct docs top5 |
|---|---|---|---|---|---|---|---|---|---|
| Keyword (Go BM25, --no-graph) | 300 | 8/300 | 0.707 | 0.867 | 0.910 | 0.793 | 0.877 | 1.340 | 2.857 |
| Pattern graph (expand on) | 300 | 8/300 | 0.707 | 0.863 | 0.910 | 0.792 | 0.877 | 1.343 | 2.860 |
| Pattern graph (--no-expand) | 300 | 8/300 | 0.707 | 0.867 | 0.910 | 0.793 | 0.877 | 1.340 | 2.857 |
| LLM graph (expand on) | 300 | 8/300 | 0.707 | 0.867 | 0.910 | 0.792 | 0.877 | 1.340 | 2.857 |
| LLM graph (--no-expand) | 300 | 8/300 | 0.707 | 0.867 | 0.910 | 0.793 | 0.877 | 1.340 | 2.857 |

300-question check against the keyword baseline on the same store: pattern graph R@5 +0.000, LLM graph R@5 +0.000 (MRR -0.001 / -0.001).

**Original 300 with gating:** 8/300 questions are flagged by the classifier; the rest keep lexical-first order. Pattern graph R@5 0.910 / doc hit@1 0.877, LLM graph R@5 0.910 / doc hit@1 0.877, keyword R@5 0.910 / doc hit@1 0.877.

## Remaining misses: cause counts

### Pattern graph (expand on): 35 misses

| Cause | Count | Question IDs |
|---|---|---|
| (a) no relation extracted between rule and exception chunks | 32 | e0001, e0002, e0003, e0007, e0008, e0009, e0010, e0011, e0012, e0013, e0016, e0017, e0019, e0020, e0021, e0023, e0024, e0025, e0026, e0027, e0028, e0029, e0030, e0031, e0032, e0034, e0035, e0036, e0037, e0038, e0039, e0040 |
| (b) rule chunk not in top 5 | 0 |  |
| (c) qualifier inside one chunk (rule chunk == exception chunk) | 0 |  |
| pulled exception exists in evidence after the lexical top 5 | 3 | e0004, e0022, e0033 |
| other: direct relation exists but chunk was not retrieved | 0 |  |

### LLM graph (expand on): 32 misses

| Cause | Count | Question IDs |
|---|---|---|
| (a) no relation extracted between rule and exception chunks | 18 | e0002, e0007, e0010, e0011, e0012, e0013, e0017, e0019, e0020, e0023, e0024, e0025, e0027, e0030, e0031, e0032, e0036, e0037 |
| (b) rule chunk not in top 5 | 0 |  |
| (c) qualifier inside one chunk (rule chunk == exception chunk) | 0 |  |
| pulled exception exists in evidence after the lexical top 5 | 14 | e0003, e0004, e0005, e0008, e0009, e0016, e0018, e0022, e0029, e0033, e0034, e0035, e0038, e0040 |
| other: direct relation exists but chunk was not retrieved | 0 |  |

## All 40 exception questions: rule rank / exception rank per requested mode

| ID | Type | Use case | Question | Keyword | Pattern graph | LLM graph | Pattern no-expand | LLM no-expand |
|---|---|---|---|---|---|---|---|---|
| e0001 | exception | clinical_guidelines | The rule says: "Categorization of Clinical Practice Guideline Recommendations Evidence-based CPGs should be current." What exception applies to this rule? | 1/0 | 1/0 | 1/0 | 1/2 | 1/0 |
| e0002 | limitation | construction_engineering | The rule says: "When cathodic protection is used include Section 26 42 13 GALVANIC (SACRIFICIAL) ANODE CATHODIC PROTECTION (GACP) SYSTEM." What limitation or condition applies to this rule? | 1/0 | 1/0 | 1/0 | 1/0 | 1/0 |
| e0003 | exception | construction_engineering | The rule says: "RPMP: Comply with manufacturer's recommendations for pipe with bell and spigot rubber gasket joints." What exception applies to this rule? | 1/0 | 1/0 | 1/0 | 1/0 | 1/0 |
| e0004 | exception | construction_engineering | The rule says: "Ensure that there is no metal-to-metal contact between dissimilar metals after the joint has been assembled.] Finish joints on piping with cement-mortar lining[ and on piping with cement-mortar coating] as specified in Appendix on Field Joints in AWWA C205.[ Finish joints on piping with [coal-tar enamel][ or ][coal-tar epoxy] coating by cleaning, priming, coating, and wrapping with a cold-applied tape coating matching the requirements of, and applied in accordance with AWWA C209.] b." What exception applies to this rule? | 1/0 | 1/0 | 1/0 | 1/0 | 1/0 |
| e0005 | exception | government_benefits | The rule says: "Some elements of eligibility are deemed because the household qualified for a program that conferred SNAP categorical eligibility." What exception applies to this rule? | 1/0 | 1/3 | 1/0 | 1/0 | 1/0 |
| e0006 | limitation | government_benefits | The rule says: "In no situation can this be the local agency eligibility worker that certified the case or has previously certified or assisted the household due to the potential introduction of bias in the QC process." What limitation or condition applies to this rule? | 1/0 | 1/4 | 1/0 | 1/4 | 1/0 |
| e0007 | exception | government_benefits | The rule says: "This applies even if there was more than one PA unit in the SNAP household." What exception applies to this rule? | 1/0 | 1/0 | 1/0 | 1/0 | 1/0 |
| e0008 | exception | government_benefits | The rule says: "For example, a household that had $3,000 in a bank account and used $2,000 to re-roof its home would not be ineligible based on a transfer of resources." What exception applies to this rule? | 1/0 | 1/0 | 1/0 | 1/0 | 1/0 |
| e0009 | limitation | government_benefits | The rule says: "Reviewers must ask all households if they have any income from self-employment enterprises keeping in mind that it is not unusual for more than one form of income to appear for a self-employment enterprise." What limitation or condition applies to this rule? | 1/0 | 1/0 | 1/0 | 1/0 | 1/0 |
| e0010 | limitation | government_benefits | The rule says: "The reviewer must examine State agency records to determine whether the State agency was aware of any reduction, suspension, or termination of any Federal, State, or local means-tested assistance program as of the sample month." What limitation or condition applies to this rule? | 1/0 | 1/0 | 1/0 | 1/0 | 1/0 |
| e0011 | exception | insurance_claims | The rule says: "The IRF should develop a thorough PAS process for patients admitted to the IRF from home or community-based environments, which should ensure that the patient PAS includes all of the required elements described in 42 CFR § 412.622(a)(3), (4), and (5)." What exception applies to this rule? | 1/0 | 1/0 | 1/0 | 1/0 | 1/0 |
| e0012 | limitation | insurance_claims | The rule says: "This is compliant behavior to meet government requirements and not considered as voluntarily seeking medical care or services; or • A beneficiary who is involved in an accident and receives medical attention at the accident scene, or in transport to the hospital, or at the hospital before being able to make their beliefs and wishes known; or • A beneficiary who is unconscious and receives emergency care and is hospitalized before regaining consciousness or being able to locate his or her legal representative." What limitation or condition applies to this rule? | 1/0 | 1/0 | 1/0 | 1/0 | 1/0 |
| e0013 | limitation | insurance_claims | The rule says: "Included on the MPFSDB are payments for the technical portion of certain diagnostic imaging services (including the technical portion of global imaging services) that are capped at the Outpatient Prospective Payment System (OPPS) amount." What limitation or condition applies to this rule? | 1/0 | 1/0 | 1/0 | 1/0 | 1/0 |
| e0014 | exception | insurance_claims | The rule says: "Medicare also covers inpatient hospital services, like semi-private rooms, meals, general nursing, certain drugs, and other services and supplies that are part of your inpatient treatment." What exception applies to this rule? | 1/0 | 1/3 | 1/0 | 1/2 | 1/0 |
| e0015 | exception | insurance_claims | The rule says: "Medicare covers services you get from doctors and other health care providers, like podiatrists, optometrists, chiropractors, physician assistants, nurse practitioners, clinical nurse specialists, clinical social workers, physical therapists, occupational therapists, speech-language pathologists, and clinical psychologists." What exception applies to this rule? | 1/0 | 1/3 | 1/0 | 1/4 | 1/0 |
| e0016 | exception | insurance_claims | The rule says: "Certain doctors and other health care providers who don’t want to work with the Medicare Program may “opt out” of Medicare." What exception applies to this rule? | 1/0 | 1/0 | 1/0 | 1/0 | 1/0 |
| e0017 | exception | legal_contracts | The rule says: "Letters of Credit that have not been drawn upon shall not bear interest (but fees shall accrue in respect of outstanding Letters of Credit as provided in Section 2.12(b) hereof)." What exception applies to this rule? | 1/0 | 1/0 | 1/0 | 1/0 | 1/0 |
| e0018 | exception | legal_contracts | The rule says: "Revolving Loan in an amount equal to such payment to be maintained as an ABR Loan be made by Lenders to be disbursed on the Drawing Date under such Letter of Credit, and Lenders holding the Commitments shall be unconditionally obligated to fund such Revolving Loan (all whether or not the conditions specified in Section 4.02 are then satisfied or the commitments of Lenders to make Revolving Loans hereunder have been terminated for any reason) as provided for in Section 2.06(d)(iii) below." What exception applies to this rule? | 1/0 | 1/2 | 1/0 | 1/0 | 1/0 |
| e0019 | exception | legal_contracts | The rule says: "Without limiting the generality of the foregoing, the making of a Loan or issuance of a Letter of Credit shall not be construed as a waiver of any Default, regardless of whether the Administrative Agent, any Lender or the Issuing Bank may have had notice or knowledge of such Default at the time." What exception applies to this rule? | 1/0 | 1/0 | 1/0 | 1/0 | 1/0 |
| e0020 | exception | legal_contracts | The rule says: "Each Lender hereby represents that it is not relying on or looking to any margin stock (as defined in Regulation U of the Board) for the repayment of the Borrowings provided for herein." What exception applies to this rule? | 1/0 | 1/0 | 1/0 | 1/0 | 1/0 |
| e0021 | limitation | legal_contracts | The rule says: "If the claim relates to the Licensed Properties, Licensor may take on such defense." What limitation or condition applies to this rule? | 1/0 | 1/0 | 1/0 | 1/2 | 1/0 |
| e0022 | limitation | legal_contracts | The rule says: "SCHEDULE K CURRENCY All amounts payable pursuant to this Agreement shall be in United States dollars." What limitation or condition applies to this rule? | 1/0 | 1/0 | 1/0 | 1/0 | 1/0 |
| e0023 | limitation | standards_rfcs | The rule says: "10 A federal information system is an information system used or operated by an agency, a contractor of an agency, or another organization on behalf of an agency." What limitation or condition applies to this rule? | 1/0 | 1/0 | 1/0 | 1/0 | 1/0 |
| e0024 | exception | standards_rfcs | The rule says: "Refer to the principles of continuous protection and secure failure and recovery that parallel this principle to provide the ability to detect and recover from failure." What exception applies to this rule? | 1/0 | 1/0 | 1/0 | 1/0 | 1/0 |
| e0025 | exception | standards_rfcs | The rule says: "(Section 8.8.2.2) An edge-case requirement on If-Match and If-Unmodified-Since has been removed that required a validator not to be sent in a 2xx response if validation fails because the change request has already been applied." What exception applies to this rule? | 1/0 | 1/0 | 1/0 | 1/0 | 1/0 |
| e0026 | limitation | standards_rfcs | The rule says: "Future registrations of transfer codings SHOULD NOT define parameters called "q" (case-insensitively) in order to avoid ambiguities." What limitation or condition applies to this rule? | 1/0 | 1/0 | 1/0 | 1/2 | 1/0 |
| e0027 | limitation | standards_rfcs | The rule says: "The mechanisms provided with the "https" scheme, such as authenticated encryption, provide protection against modification of messages." What limitation or condition applies to this rule? | 1/0 | 1/0 | 1/0 | 1/0 | 1/0 |
| e0028 | exception | standards_rfcs | The rule says: "Note, however, this might be complicated by the presence of a Content-Encoding and by the fact that HTTP allows the use of some charsets that do not use octets 13 and 10 to represent CR and LF, respectively." What exception applies to this rule? | 1/0 | 1/0 | 1/0 | 1/2 | 1/0 |
| e0029 | limitation | tax_guidance | The rule says: "Pay you receive from your employer Your employer doesn’t have to use the same ac- employer during that period." What limitation or condition applies to this rule? | 1/0 | 1/0 | 1/0 | 1/0 | 1/0 |
| e0030 | exception | tax_guidance | The rule says: "If your landlord increases your rent in (Form 1040), line 16." What exception applies to this rule? | 1/0 | 1/0 | 1/0 | 1/0 | 1/0 |
| e0031 | exception | tax_guidance | The rule says: "The standard deduction amounts for Even if your spouse was born before January 2, most people are shown in Table 6." What exception applies to this rule? | 1/0 | 1/0 | 1/0 | 1/0 | 1/0 |
| e0032 | exception | technical_manuals | The rule says: "The only exception would be that 14 CFR part 43, Appendix (A major change occurred on February 8, 1996, when the B, allows for a certificated repair station to RTS an aircraft telecommunications Act of 1996 was signed into law.) after a major repair by using a signed and dated work order and a signed maintenance release." What exception applies to this rule? | 1/0 | 1/0 | 1/0 | 1/0 | 1/0 |
| e0033 | exception | technical_manuals | The rule says: "1 by R, we get an equivalent form of Ohm’s Law, which is: Resistance of a Conductor Equation 2 While wire of any size or resistance value may be used, the E = I (R) word “conductor” usually refers to materials that offer low resistance to current flow, and the word “insulator” describes Finally, if we divide equation 2 by I, we solve for resistance, materials that offer high resistance to current." What exception applies to this rule? | 1/0 | 1/0 | 1/0 | 1/0 | 1/0 |
| e0034 | exception | technical_manuals | The rule says: "The aircraft is of lift opposing gravity and supporting the aircraft’s weight banked too much for the ROT, so the horizontal lift component is reduced." What exception applies to this rule? | 1/0 | 1/0 | 1/0 | 1/0 | 1/0 |
| e0035 | exception | technical_manuals | The rule says: "Aircraft weighing 12,500 pounds or less, manufactured after • Upper limit of green arc (V N0)—the maximum 1945, and certificated by the FAA are required to have ASIs structural cruising speed." What exception applies to this rule? | 1/0 | 1/0 | 1/0 | 1/0 | 1/0 |
| e0036 | limitation | technical_manuals | The rule says: "The The meridians are also useful for designating time zones." What limitation or condition applies to this rule? | 1/0 | 1/0 | 1/0 | 1/0 | 1/0 |
| e0037 | exception | technical_manuals | The rule says: "Compute the errors-in-variables estimate c∗k of the function that produces values of force given values of the transducer response." What exception applies to this rule? | 1/0 | 1/0 | 1/0 | 1/0 | 1/0 |
| e0038 | limitation | workplace_safety | The rule says: "If no respondent reasonable attorney fees, timely petition for review is filed, the not exceeding $1,000." What limitation or condition applies to this rule? | 1/0 | 1/0 | 1/0 | 1/0 | 1/0 |
| e0039 | limitation | workplace_safety | The rule says: "Although virtually all products are considered chemicals under this definition, the HCS identifies certain categories of chemicals that are not covered by the standard." What limitation or condition applies to this rule? | 1/0 | 1/0 | 1/0 | 1/2 | 1/0 |
| e0040 | limitation | workplace_safety | The rule says: "Summarizes information on permissible exposure limits, chemical and physical properties, and health hazards." What limitation or condition applies to this rule? | 1/0 | 1/0 | 1/0 | 1/0 | 1/0 |

## Per-use-case exception recall@5

| Use case | n | Keyword | Pattern graph | LLM graph | Pattern no-expand | LLM no-expand |
|---|---|---|---|---|---|---|
| clinical_guidelines | 1 | 0.000 | 0.000 | 0.000 | 1.000 | 0.000 |
| construction_engineering | 3 | 0.000 | 0.000 | 0.000 | 0.000 | 0.000 |
| government_benefits | 6 | 0.000 | 0.333 | 0.000 | 0.167 | 0.000 |
| insurance_claims | 6 | 0.000 | 0.333 | 0.000 | 0.333 | 0.000 |
| legal_contracts | 6 | 0.000 | 0.167 | 0.000 | 0.167 | 0.000 |
| standards_rfcs | 6 | 0.000 | 0.000 | 0.000 | 0.333 | 0.000 |
| tax_guidance | 3 | 0.000 | 0.000 | 0.000 | 0.000 | 0.000 |
| technical_manuals | 6 | 0.000 | 0.000 | 0.000 | 0.000 | 0.000 |
| workplace_safety | 3 | 0.000 | 0.000 | 0.000 | 0.333 | 0.000 |
