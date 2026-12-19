# Template

Describe this project in a sentence or two.

Go module at the repository root, with Python tooling in `scripts/`.

## Commands

- `make tools`: install the pinned linters
- `make fmt`: format Go and Python
- `make check`: lint, build, test and vulnerability scan; run this before finishing
- `python3 scripts/dev.py test --only go`: one step for one language

## Rules

- Scripts in `scripts/` use only the Python standard library, support Python 3.12, and have `unittest` tests in `*_test.py` beside them.
- CI and Azure Pipelines call `scripts/dev.py`. Change checks there, not in the pipeline files.
- Pin GitHub Actions to a full commit SHA with the version in a comment. Never use `${{ }}` with untrusted input inside `run:`.
- Branch protection depends on the job names `CI passed`, `✅ Validate PR Title` and `🔎 Dependency Review`. Renaming one means updating `scripts/bootstrap.py` and the repository ruleset.
- Pull request titles are Conventional Commits. release-please owns `CHANGELOG.md`, `.release-please-manifest.json` and tags.
