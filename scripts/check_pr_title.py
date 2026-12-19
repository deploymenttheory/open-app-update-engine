#!/usr/bin/env python3
"""Check that a pull request title is a Conventional Commit.

Pull requests are squash-merged using their title, and release-please reads the
resulting commit to choose the next version. The title comes from the PR_TITLE
environment variable, or from the first argument when run by hand.
"""

import os
import re
import sys

TYPES = {
    "feat": "new features",
    "fix": "bug fixes",
    "docs": "documentation",
    "style": "formatting",
    "refactor": "code restructuring",
    "perf": "performance",
    "test": "tests",
    "build": "build system",
    "ci": "CI/CD",
    "chore": "maintenance",
    "revert": "reverting an earlier change",
}

# The first letter of the type may be upper case. A "!" marks a breaking change.
_TYPE = "|".join(f"[{t[0].upper()}{t[0]}]{t[1:]}" for t in TYPES)
PATTERN = re.compile(rf"(?:{_TYPE})(?:\([^()\r\n]+\))?!?: \S[^\r\n]*")


def is_valid(title: str) -> bool:
    """Report whether title is a valid Conventional Commit subject."""
    return PATTERN.fullmatch(title) is not None


def main() -> int:
    """Check the title and explain the format when it is wrong."""
    title = sys.argv[1] if len(sys.argv) > 1 else os.environ.get("PR_TITLE", "")
    if is_valid(title):
        print("PR title is valid.")
        return 0

    # repr() keeps control characters in an untrusted title out of the log.
    print(f"Invalid PR title: {title!r}\n")
    print("Expected: type(optional scope): description\n")
    print("Types:")
    for name, meaning in TYPES.items():
        print(f"  {name:<9} {meaning}")
    print("\nAdd ! before the colon for a breaking change.\n")
    print("Examples:")
    print("  feat: add new resource")
    print("  fix(database): correct query timeout")
    print("  feat(api)!: remove deprecated endpoint")
    return 1


if __name__ == "__main__":
    sys.exit(main())
