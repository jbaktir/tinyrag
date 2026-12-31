#!/usr/bin/env bash
# One command to rerun the whole cross-domain PDF benchmark end to end.
# Secrets (if any model key is needed) come from the environment only:
#   bws-box-env bash eval/pdf-domains/scripts/run_all.sh
set -euo pipefail
cd "$(dirname "$0")/.."

echo "== 1. fetch PDFs =="
python3 scripts/fetch_pdfs.py

echo
echo "== 2. extract page text =="
python3 scripts/extract_text.py

echo
echo "== 3. LLM chunking with ground truth =="
python3 scripts/chunk_llm.py --force

echo
echo "== 4. questions =="
python3 scripts/make_questions.py --force

echo
echo "== 5. exception/limitation questions (offline from full text) =="
python3 scripts/make_exception_questions.py

echo
echo "== 6. retrieval evaluation + RESULTS.md =="
python3 scripts/eval_retrieval.py

echo
echo "== 7. unit tests =="
python3 -m unittest discover -s tests -v

echo
echo "DONE: see eval/pdf-domains/RESULTS.md"
