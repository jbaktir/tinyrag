# Notes for agents working on this repo

- This repo is PUBLIC. GitHub Actions is allowed here and is the CI.
- Never add, enable or trigger GitHub Actions in a PRIVATE repo. Private repos use Joe's local gate on the box.
- No Codex. No paid models or paid APIs. Free resources only.
- Python: absolute imports only, and NO type hints.
- Runtime is Go in `go/` (stdlib only). Python in `graphrag/` is the readable v0.1 reference.
- Rust only if the 256 MB memory gate fails and numbers prove it wins.
- Standard library only unless optional. Every step stays one short readable file.
- Run `bash scripts/gate.sh` before every commit.
