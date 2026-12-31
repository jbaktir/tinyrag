# Notes for agents working on this repo

- This repo is PUBLIC. GitHub Actions is allowed here and is the CI.
- Never add, enable or trigger GitHub Actions in a PRIVATE repo. Private repos use Joe's local gate on the box.
- No Codex. No paid models or paid APIs. Free resources only.
- Python: absolute imports only, and NO type hints.
- Standard library only unless optional. Every step stays one short readable file.
- Run `bash scripts/gate.sh` before every commit.
