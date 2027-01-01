# Notes for agents

- This repo is PUBLIC. GitHub Actions is the CI; never enable Actions in a private repo.
- No Codex. Free resources only. No paid models or paid APIs.
- Python in `graphrag/`: absolute imports only, and NO type hints.
- Runtime is Go in `go/` (standard library only, zero third-party modules). Python is the v0.1 reference.
- Rust only if the 256 MB memory gate fails and numbers prove Rust wins.
- One concept per file, named after it; tests mirror the file names.
- Every extension point has a runnable example that a test runs (`go/examples/`, `examples/qa_folder.sh`, `examples/eval_retrieval.sh`).
- Docs are `README.md`, `docs/LIMITS.md`, and this file.
- Run `bash scripts/gate.sh` before every commit. Add changes under `## [Unreleased]` in `CHANGELOG.md`; never edit a released section.
- Do not create or edit `eval/pdf-domains/`; another chat owns it.

## Going-forward rules (public repos)

- Small commits over time; one concern per commit.
- Avoid same-day multi-repo bursts when possible.
- Every public number needs a reproducible command in the repo.
- No personal data in public repos; run the gate check before commit.
- README first screen has what it is, a quickstart, and the honest limits link.
