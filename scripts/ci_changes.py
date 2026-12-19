#!/usr/bin/env python3
"""Decide which CI jobs a pull request needs.

Compares HEAD with the commit in BASE_SHA and writes "go" and "python" as true
or false to GITHUB_OUTPUT. Everything runs when there is nothing to compare
with, such as on a push to main.
"""

import os
import subprocess
import sys
from pathlib import Path, PurePosixPath

# Changes to these can affect any job.
SHARED = {".github/workflows/ci.yml", "scripts/dev.py", "scripts/models.py"}

# Go is skipped only for files known not to matter, because Go code can embed or
# test against files of any type.
NOT_GO_FOLDERS = (".azuredevops/", ".github/", ".pipelines/", "docs/")
NOT_GO_FILES = {
    ".gitattributes",
    ".gitignore",
    ".release-please-manifest.json",
    "LICENSE",
    "pyproject.toml",
    "release-please-config.json",
    "requirements-dev.txt",
}
PYTHON_FILES = {"pyproject.toml", "requirements-dev.txt"}


def affects_go(path: str) -> bool:
    """Report whether a changed file could affect the Go jobs."""
    if path in SHARED:
        return True
    parsed = PurePosixPath(path)
    if parsed.suffix == ".go" or "testdata" in parsed.parts:
        return True
    return not (
        path in NOT_GO_FILES or path.startswith(NOT_GO_FOLDERS) or parsed.suffix in {".md", ".py"}
    )


def affects_python(path: str) -> bool:
    """Report whether a changed file could affect the Python job."""
    return path in SHARED or path in PYTHON_FILES or path.endswith(".py")


def changed_files(base: str) -> list[str] | None:
    """List the files changed since base, or None if that cannot be worked out."""
    if not base:
        return None
    result = subprocess.run(
        ["git", "diff", "--name-only", "--no-renames", "-z", f"{base}...HEAD"],
        capture_output=True,
        text=True,
        check=False,
    )
    if result.returncode != 0:
        print(f"Cannot compare with {base}: {result.stderr.strip()}", file=sys.stderr)
        return None
    return [name for name in result.stdout.split("\0") if name]


def decide(files: list[str] | None) -> dict[str, bool]:
    """Choose the jobs to run for a list of changed files."""
    if files is None:
        return {"go": True, "python": True}
    return {
        "go": any(affects_go(name) for name in files),
        "python": any(affects_python(name) for name in files),
    }


def main() -> None:
    """Print the decision and pass it to later jobs."""
    lines = [
        f"{name}={str(needed).lower()}"
        for name, needed in decide(changed_files(os.environ.get("BASE_SHA", ""))).items()
    ]
    print("\n".join(lines))
    output = os.environ.get("GITHUB_OUTPUT")
    if output:
        with Path(output).open("a", encoding="utf-8") as file:
            file.write("\n".join(lines) + "\n")


if __name__ == "__main__":
    main()
