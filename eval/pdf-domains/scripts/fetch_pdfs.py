#!/usr/bin/env python3
"""Download the fixed cross-domain PDF corpus and write manifest.json.

Re-runnable: if the local file sha256 matches the manifest, the download is skipped.
"""

import datetime
import hashlib
import json
import os
import subprocess
import sys
import time
import urllib.error
import urllib.request

HERE = os.path.dirname(os.path.abspath(__file__))
ROOT = os.path.abspath(os.path.join(HERE, ".."))
CORPUS_DIR = os.path.join(ROOT, "corpus")
MANIFEST_PATH = os.path.join(ROOT, "manifest.json")

BROWSER_UA = "Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/124.0 Safari/537.36"
SEC_UA = "TinyRAG CrossDomain Benchmark research@example.com"

DOCUMENTS = [
    # 1. Tax guidance
    {
        "id": "tax_guidance__irs_pub17",
        "use_case": "tax_guidance",
        "name": "irs_pub17",
        "title": "IRS Publication 17: Your Federal Income Tax (For Individuals)",
        "publisher": "Internal Revenue Service",
        "url": "https://www.irs.gov/pub/irs-pdf/p17.pdf",
        "license": "Public domain (U.S. Government work)",
    },
    {
        "id": "tax_guidance__irs_pub501",
        "use_case": "tax_guidance",
        "name": "irs_pub501",
        "title": "IRS Publication 501: Dependents, Standard Deduction, and Filing Information",
        "publisher": "Internal Revenue Service",
        "url": "https://www.irs.gov/pub/irs-pdf/p501.pdf",
        "license": "Public domain (U.S. Government work)",
    },
    {
        "id": "tax_guidance__irs_pub505",
        "use_case": "tax_guidance",
        "name": "irs_pub505",
        "title": "IRS Publication 505: Tax Withholding and Estimated Tax",
        "publisher": "Internal Revenue Service",
        "url": "https://www.irs.gov/pub/irs-pdf/p505.pdf",
        "license": "Public domain (U.S. Government work)",
    },
    # 2. Insurance policy and claims
    {
        "id": "insurance_claims__medicare_and_you",
        "use_case": "insurance_claims",
        "name": "medicare_and_you",
        "title": "Medicare & You",
        "publisher": "Centers for Medicare & Medicaid Services",
        "url": "https://www.medicare.gov/publications/10050-medicare-and-you.pdf",
        "license": "Public domain (U.S. Government work)",
    },
    {
        "id": "insurance_claims__cms_claims_processing_manual_ch1",
        "use_case": "insurance_claims",
        "name": "cms_claims_processing_manual_ch1",
        "title": "Medicare Claims Processing Manual, Chapter 1: General Billing Requirements",
        "publisher": "Centers for Medicare & Medicaid Services",
        "url": "https://www.cms.gov/Regulations-and-Guidance/Guidance/Manuals/downloads/clm104c01.pdf",
        "license": "Public domain (U.S. Government work)",
        "swap_reason": "NFIP Flood Insurance Manual (fema.gov) returned HTTP 403 to automated fetch; swapped for an official CMS Medicare claims manual chapter in the same use case.",
        "swapped_from": "NFIP Flood Insurance Manual",
    },
    {
        "id": "insurance_claims__cms_benefit_policy_manual_ch1",
        "use_case": "insurance_claims",
        "name": "cms_benefit_policy_manual_ch1",
        "title": "Medicare Benefit Policy Manual, Chapter 1",
        "publisher": "Centers for Medicare & Medicaid Services",
        "url": "https://www.cms.gov/Regulations-and-Guidance/Guidance/Manuals/downloads/bp102c01.pdf",
        "license": "Public domain (U.S. Government work)",
        "swap_reason": "NFIP Dwelling Form (fema.gov) returned HTTP 403 to automated fetch; swapped for an official CMS Medicare benefit policy chapter in the same use case.",
        "swapped_from": "NFIP Dwelling Form (Standard Flood Insurance Policy F-122)",
    },
    # 3. Clinical guidelines
    {
        "id": "clinical_guidelines__va_dod_ptsd_cpg",
        "use_case": "clinical_guidelines",
        "name": "va_dod_ptsd_cpg",
        "title": "VA/DoD Clinical Practice Guideline for Management of Posttraumatic Stress Disorder and Acute Stress Disorder",
        "publisher": "U.S. Department of Veterans Affairs and Department of Defense",
        "url": "https://www.healthquality.va.gov/HEALTHQUALITY/guidelines/MH/ptsd/VA-DoD-CPG-PTSD-Full-CPG-Edited-111624-V5-81825.pdf",
        "license": "Public domain (U.S. Government work)",
    },
    {
        "id": "clinical_guidelines__va_dod_oa_cpg",
        "use_case": "clinical_guidelines",
        "name": "va_dod_oa_cpg",
        "title": "VA/DoD Clinical Practice Guideline for Management of Osteoarthritis of the Knee, Hip, and Hand",
        "publisher": "U.S. Department of Veterans Affairs and Department of Defense",
        "url": "https://www.healthquality.va.gov/HEALTHQUALITY/guidelines/CD/OA/Osteoarthritis-CPG_2026-Guideline_final_20260618.pdf",
        "license": "Public domain (U.S. Government work)",
    },
    {
        "id": "clinical_guidelines__nhlbi_asthma_2020",
        "use_case": "clinical_guidelines",
        "name": "nhlbi_asthma_2020",
        "title": "2020 Focused Updates to the Asthma Management Guidelines: Clinician's Guide",
        "publisher": "National Heart, Lung, and Blood Institute (NIH)",
        "url": "https://www.nhlbi.nih.gov/sites/default/files/publications/Asthma%20Clinicians%20Guide%20508_02-03-21.pdf",
        "license": "Public domain (U.S. Government work)",
        "swap_reason": "CDC MMWR PDF (cdc.gov) returned HTTP 403 to automated fetch; swapped for an official NIH/NHLBI clinical guideline in the same use case.",
        "swapped_from": "CDC MMWR Recommendations and Reports",
    },
    # 4. Legal contracts (SEC EDGAR)
    {
        "id": "legal_contracts__sec_credit_agreement",
        "use_case": "legal_contracts",
        "name": "sec_credit_agreement",
        "title": "Credit Agreement dated as of March 30, 2022",
        "publisher": "U.S. Securities and Exchange Commission (EDGAR exhibit)",
        "url": "https://www.sec.gov/Archives/edgar/data/1319947/000131994722000026/creditagreement.pdf",
        "license": "Public SEC filing exhibit (filer document, public via EDGAR)",
    },
    {
        "id": "legal_contracts__sec_license_topps",
        "use_case": "legal_contracts",
        "name": "sec_license_topps",
        "title": "Exhibit 10.1: Major League Baseball License Exhibit (The Topps Company, Inc.)",
        "publisher": "U.S. Securities and Exchange Commission (EDGAR exhibit)",
        "url": "https://www.sec.gov/Archives/edgar/data/812076/000081207607000005/exhibit10-1.pdf",
        "license": "Public SEC filing exhibit (filer document, public via EDGAR)",
    },
    {
        "id": "legal_contracts__sec_merger_pepco",
        "use_case": "legal_contracts",
        "name": "sec_merger_pepco",
        "title": "Agreement and Plan of Merger: Pepco Energy Company and Pepco Enterprises, Inc.",
        "publisher": "U.S. Securities and Exchange Commission (EDGAR exhibit)",
        "url": "https://www.sec.gov/Archives/edgar/data/1135971/000113597104000105/b78-5.pdf",
        "license": "Public SEC filing exhibit (filer document, public via EDGAR)",
    },
    # 5. Workplace safety
    {
        "id": "workplace_safety__osha_hazard_communication",
        "use_case": "workplace_safety",
        "name": "osha_hazard_communication",
        "title": "Hazard Communication: Hazard Classification Guidance for Manufacturers, Importers, and Employers (OSHA 3844)",
        "publisher": "Occupational Safety and Health Administration",
        "url": "https://www.osha.gov/sites/default/files/publications/OSHA3844.pdf",
        "license": "Public domain (U.S. Government work)",
    },
    {
        "id": "workplace_safety__cfr_29_1910",
        "use_case": "workplace_safety",
        "name": "cfr_29_1910",
        "title": "29 CFR Part 1910: Occupational Safety and Health Standards (General Industry)",
        "publisher": "U.S. Government Publishing Office (eCFR / GovInfo)",
        "url": "https://www.govinfo.gov/content/pkg/CFR-2024-title29-vol6/pdf/CFR-2024-title29-vol6.pdf",
        "license": "Public domain (U.S. Government work)",
    },
    {
        "id": "workplace_safety__cfr_29_1926",
        "use_case": "workplace_safety",
        "name": "cfr_29_1926",
        "title": "29 CFR Part 1926: Safety and Health Regulations for Construction",
        "publisher": "U.S. Government Publishing Office (eCFR / GovInfo)",
        "url": "https://www.govinfo.gov/content/pkg/CFR-2023-title29-vol8/pdf/CFR-2023-title29-vol8.pdf",
        "license": "Public domain (U.S. Government work)",
    },
    # 6. Construction and engineering specs
    {
        "id": "construction_engineering__ufgs_01_30_00",
        "use_case": "construction_engineering",
        "name": "ufgs_01_30_00",
        "title": "UFGS 01 30 00: Administrative Requirements",
        "publisher": "Whole Building Design Guide (Unified Facilities Guide Specifications)",
        "url": "https://www.wbdg.org/FFC/DOD/UFGS/UFGS%2001%2030%2000.pdf",
        "license": "Public domain (U.S. Government work)",
    },
    {
        "id": "construction_engineering__ufgs_33_11_00",
        "use_case": "construction_engineering",
        "name": "ufgs_33_11_00",
        "title": "UFGS 33 11 00: Water Utility Distribution Piping",
        "publisher": "Whole Building Design Guide (Unified Facilities Guide Specifications)",
        "url": "https://www.wbdg.org/FFC/DOD/UFGS/UFGS%2033%2011%2000.pdf",
        "license": "Public domain (U.S. Government work)",
    },
    {
        "id": "construction_engineering__caltrans_2026_specs",
        "use_case": "construction_engineering",
        "name": "caltrans_2026_specs",
        "title": "Caltrans Standard Specifications 2026",
        "publisher": "California Department of Transportation (Caltrans)",
        "url": "https://dot.ca.gov/-/media/dot-media/programs/design/documents/2026_stdspecs---dor.pdf",
        "license": "Public domain (State of California)",
    },
    # 7. Government benefits rules
    {
        "id": "government_benefits__fns_handbook_310",
        "use_case": "government_benefits",
        "name": "fns_handbook_310",
        "title": "FNS Handbook 310: SNAP Quality Control Review Handbook (FY25)",
        "publisher": "USDA Food and Nutrition Service",
        "url": "https://fns-prod.azureedge.us/sites/default/files/resource-files/snap-qc-handbook310-fy25-102924.pdf",
        "license": "Public domain (U.S. Government work)",
    },
    {
        "id": "government_benefits__cms_smm_transmittal_74",
        "use_case": "government_benefits",
        "name": "cms_smm_transmittal_74",
        "title": "State Medicaid Manual Transmittal 74, Part 4 - Services",
        "publisher": "Centers for Medicare & Medicaid Services",
        "url": "https://www.cms.gov/Regulations-and-Guidance/Guidance/Transmittals/Downloads/R74SMM.pdf",
        "license": "Public domain (U.S. Government work)",
        "swap_reason": "CMS State Medicaid Manual chapter downloads are .doc files inside ZIP archives, not PDF; swapped for an official State Medicaid Manual transmittal PDF in the same use case.",
        "swapped_from": "CMS State Medicaid Manual chapter",
    },
    {
        "id": "government_benefits__hhs_poverty_2025",
        "use_case": "government_benefits",
        "name": "hhs_poverty_2025",
        "title": "2025 Poverty Guidelines: 48 Contiguous States (Detailed Guidelines)",
        "publisher": "U.S. Department of Health and Human Services (ASPE)",
        "url": "https://aspe.hhs.gov/sites/default/files/documents/dd73d4f00d8a819d10b2fdb70d254f7b/detailed-guidelines-2025.pdf",
        "license": "Public domain (U.S. Government work)",
        "swap_reason": "SSA Blue Book (ssa.gov) returned HTTP 403 to automated fetch; swapped for an official HHS benefits eligibility guideline PDF in the same use case.",
        "swapped_from": "SSA Blue Book: Disability Evaluation Under Social Security",
    },
    # 8. Patents
    {
        "id": "patents__us8000000",
        "use_case": "patents",
        "name": "us8000000",
        "title": "US Patent 8,000,000 B2: Visual Prosthesis",
        "publisher": "United States Patent and Trademark Office",
        "url": "https://patentimages.storage.googleapis.com/4f/bd/25/0942b40e00c430/US8000000.pdf",
        "license": "Public domain (U.S. patent document)",
    },
    {
        "id": "patents__us10500000",
        "use_case": "patents",
        "name": "us10500000",
        "title": "US Patent 10,500,000 B2",
        "publisher": "United States Patent and Trademark Office",
        "url": "https://patentimages.storage.googleapis.com/6f/58/18/beb9775ad7bd16/US10500000.pdf",
        "license": "Public domain (U.S. patent document)",
        "swap_reason": "US Patent 9,000,000 PDF was image-only/scanned (8 of 12 pages with little text); replaced with another post-2000 US patent that has a real text PDF.",
        "swapped_from": "US Patent 9,000,000 B2",
    },
    {
        "id": "patents__us10000000",
        "use_case": "patents",
        "name": "us10000000",
        "title": "US Patent 10,000,000 B2",
        "publisher": "United States Patent and Trademark Office",
        "url": "https://patentimages.storage.googleapis.com/c0/d5/f7/86ad5b42759506/US10000000.pdf",
        "license": "Public domain (U.S. patent document)",
    },
    # 9. Technical manuals
    {
        "id": "technical_manuals__faa_phak",
        "use_case": "technical_manuals",
        "name": "faa_phak",
        "title": "FAA Handbook of Aeronautical Knowledge (FAA-H-8083-25C)",
        "publisher": "Federal Aviation Administration",
        "url": "https://www.faa.gov/regulations_policies/handbooks_manuals/aviation/faa-h-8083-25c.pdf",
        "license": "Public domain (U.S. Government work)",
    },
    {
        "id": "technical_manuals__faa_amt_general",
        "use_case": "technical_manuals",
        "name": "faa_amt_general",
        "title": "FAA Aviation Maintenance Technician Handbook - General",
        "publisher": "Federal Aviation Administration",
        "url": "https://www.faa.gov/regulations_policies/handbooks_manuals/aviation/amtg_handbook.pdf",
        "license": "Public domain (U.S. Government work)",
    },
    {
        "id": "technical_manuals__nist_tn1900",
        "use_case": "technical_manuals",
        "name": "nist_tn1900",
        "title": "NIST Technical Note 1900: Simple Guide for Evaluating and Expressing the Uncertainty of NIST Measurement Results",
        "publisher": "National Institute of Standards and Technology",
        "url": "https://nvlpubs.nist.gov/nistpubs/TechnicalNotes/NIST.TN.1900.pdf",
        "license": "Public domain (U.S. Government work)",
        "swap_reason": "NASA NTRS (ntrs.nasa.gov) timed out from this box; swapped for an official NIST technical report in the same technical-report slot.",
        "swapped_from": "NASA technical report (NTRS)",
    },
    # 10. Standards and RFCs
    {
        "id": "standards_rfcs__rfc9110",
        "use_case": "standards_rfcs",
        "name": "rfc9110",
        "title": "RFC 9110: HTTP Semantics",
        "publisher": "RFC Editor / IETF",
        "url": "https://www.rfc-editor.org/rfc/rfc9110.pdf",
        "license": "IETF Trust RFC document license (public standards document)",
    },
    {
        "id": "standards_rfcs__rfc9112",
        "use_case": "standards_rfcs",
        "name": "rfc9112",
        "title": "RFC 9112: HTTP/1.1",
        "publisher": "RFC Editor / IETF",
        "url": "https://www.rfc-editor.org/rfc/rfc9112.pdf",
        "license": "IETF Trust RFC document license (public standards document)",
    },
    {
        "id": "standards_rfcs__nist_sp80053r5",
        "use_case": "standards_rfcs",
        "name": "nist_sp80053r5",
        "title": "NIST SP 800-53 Rev. 5: Security and Privacy Controls for Information Systems and Organizations",
        "publisher": "National Institute of Standards and Technology",
        "url": "https://nvlpubs.nist.gov/nistpubs/SpecialPublications/NIST.SP.800-53r5.pdf",
        "license": "Public domain (U.S. Government work)",
    },
    # 11. Academic papers (Europe PMC open access; publisher PDF used because Europe PMC PDF endpoint returns 403 from this box)
    {
        "id": "academic_papers__epmc_medical_big_data",
        "use_case": "academic_papers",
        "name": "epmc_medical_big_data",
        "title": "A medical big data access control model based on smart contracts and risk assessment (Europe PMC PMC11007037)",
        "publisher": "Frontiers in Public Health (Europe PMC open access)",
        "url": "https://www.frontiersin.org/journals/public-health/articles/10.3389/fpubh.2024.1358184/pdf",
        "license": "CC BY 4.0 (Europe PMC open access article PMC11007037)",
        "swap_reason": "Europe PMC PDF render endpoint returned HTTP 403; used the open-access publisher PDF of the same Europe PMC-indexed article.",
        "swapped_from": "Europe PMC PDF endpoint (publisher PDF of same article used)",
    },
    {
        "id": "academic_papers__epmc_digital_health_literacy",
        "use_case": "academic_papers",
        "name": "epmc_digital_health_literacy",
        "title": "Factors influencing digital health literacy among older adults: a scoping review (Europe PMC PMC11566617)",
        "publisher": "Frontiers in Public Health (Europe PMC open access)",
        "url": "https://www.frontiersin.org/journals/public-health/articles/10.3389/fpubh.2024.1447747/pdf",
        "license": "CC BY 4.0 (Europe PMC open access article PMC11566617)",
        "swap_reason": "Europe PMC PDF render endpoint returned HTTP 403; used the open-access publisher PDF of the same Europe PMC-indexed article.",
        "swapped_from": "Europe PMC PDF endpoint (publisher PDF of same article used)",
    },
]

MAX_TOTAL_BYTES = 300 * 1024 * 1024
RETRIES = 3
RATE_LIMIT_SECONDS = 0.7


def sha256_file(path):
    digest = hashlib.sha256()
    with open(path, "rb") as handle:
        while True:
            block = handle.read(1024 * 1024)
            if not block:
                break
            digest.update(block)
    return digest.hexdigest()


def user_agent_for(url):
    if "sec.gov" in url:
        return SEC_UA
    return BROWSER_UA


def load_manifest():
    if not os.path.exists(MANIFEST_PATH):
        return {"documents": []}
    with open(MANIFEST_PATH, "r", encoding="utf-8") as handle:
        return json.load(handle)


def save_manifest(manifest):
    tmp = MANIFEST_PATH + ".tmp"
    with open(tmp, "w", encoding="utf-8") as handle:
        json.dump(manifest, handle, indent=2, sort_keys=True, ensure_ascii=False)
        handle.write("\n")
    os.replace(tmp, MANIFEST_PATH)


def lookup_entries(manifest):
    return {item["id"]: item for item in manifest.get("documents", [])}


def probe_pages(path):
    try:
        result = subprocess.run(["pdfinfo", path], capture_output=True, text=True, timeout=60)
        for line in result.stdout.splitlines():
            if line.startswith("Pages:"):
                return int(line.split(":", 1)[1].strip())
    except Exception:
        return None
    return None


def download(url, target):
    agent = user_agent_for(url)
    last_error = None
    for attempt in range(RETRIES):
        request = urllib.request.Request(
            url,
            headers={
                "User-Agent": agent,
                "Accept": "application/pdf,*/*",
            },
        )
        try:
            with urllib.request.urlopen(request, timeout=180) as response:
                data = response.read()
            if not data.startswith(b"%PDF"):
                raise RuntimeError("response is not a PDF (%d bytes)" % len(data))
            with open(target, "wb") as handle:
                handle.write(data)
            return len(data)
        except Exception as error:
            last_error = error
            time.sleep(1.5 * (attempt + 1))
    raise RuntimeError("download failed for %s: %s" % (url, last_error))


def main():
    adopt_existing = "--adopt-existing" in sys.argv
    manifest = load_manifest()
    existing = lookup_entries(manifest)
    entries = []
    total_bytes = 0
    downloaded = 0
    skipped = 0

    for doc in DOCUMENTS:
        folder = os.path.join(CORPUS_DIR, doc["use_case"])
        os.makedirs(folder, exist_ok=True)
        target = os.path.join(folder, doc["name"] + ".pdf")
        previous = existing.get(doc["id"])
        entry = dict(doc)
        entry["path"] = os.path.relpath(target, ROOT)

        if os.path.exists(target) and (not previous or not previous.get("sha256")) and adopt_existing:
            try:
                with open(target, "rb") as handle:
                    header = handle.read(4)
                if header.startswith(b"%PDF"):
                    current_sha = sha256_file(target)
                    entry.update({
                        "sha256": current_sha,
                        "bytes": os.path.getsize(target),
                        "pages": probe_pages(target),
                        "fetch_date": datetime.date.today().isoformat(),
                        "status": "adopted_existing",
                    })
                    entries.append(entry)
                    total_bytes += entry["bytes"]
                    skipped += 1
                    print("adopt existing: %s (%d pages, %d bytes)" % (entry["id"], entry["pages"] or -1, entry["bytes"]))
                    continue
            except Exception:
                pass
        if os.path.exists(target) and previous and previous.get("sha256"):
            current_sha = sha256_file(target)
            if current_sha == previous["sha256"]:
                entry.update({
                    "sha256": current_sha,
                    "bytes": os.path.getsize(target),
                    "pages": previous.get("pages") or probe_pages(target),
                    "fetch_date": previous.get("fetch_date") or datetime.date.today().isoformat(),
                    "status": "skipped_unchanged",
                })
                for key in ("extractor", "low_text_pages", "low_text_ratio", "scanned_suspect"):
                    if key in previous:
                        entry[key] = previous[key]
                entries.append(entry)
                total_bytes += entry["bytes"]
                skipped += 1
                print("skip (sha match): %s (%d pages, %d bytes)" % (entry["id"], entry["pages"] or -1, entry["bytes"]))
                continue

        print("fetch: %s <- %s" % (entry["id"], doc["url"]), flush=True)
        size = download(doc["url"], target)
        time.sleep(RATE_LIMIT_SECONDS)
        entry.update({
            "sha256": sha256_file(target),
            "bytes": size,
            "pages": probe_pages(target),
            "fetch_date": datetime.date.today().isoformat(),
            "status": "downloaded",
        })
        entries.append(entry)
        total_bytes += size
        downloaded += 1
        print("  ok: %d pages, %d bytes" % (entry["pages"] or -1, size))

    manifest = {
        "corpus": "tinyrag cross-domain PDF retrieval benchmark",
        "generated_date": datetime.date.today().isoformat(),
        "document_count": len(entries),
        "total_bytes": total_bytes,
        "max_total_bytes": MAX_TOTAL_BYTES,
        "documents": entries,
    }
    if total_bytes > MAX_TOTAL_BYTES:
        print("WARNING: corpus is %d bytes, over the 300 MB cap" % total_bytes, file=sys.stderr)
    save_manifest(manifest)
    print("manifest: %s" % os.path.relpath(MANIFEST_PATH, ROOT))
    print("documents: %d (downloaded %d, skipped %d), total %.1f MB" % (
        len(entries), downloaded, skipped, total_bytes / (1024.0 * 1024.0)
    ))
    return 0


if __name__ == "__main__":
    sys.exit(main())
