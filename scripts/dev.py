#!/usr/bin/env python3
"""Build, lint and test this repository.

Local runs, GitHub Actions and Azure Pipelines all use these commands, so a
check that passes here passes there. Needs only Go and the standard library;
"tools" installs the linters.
"""

import argparse
import json
import os
import shutil
import subprocess
import sys
from pathlib import Path

import models

ROOT = Path(__file__).resolve().parent.parent
COVER = ROOT / "cover"
GOVULNCHECK = "golang.org/x/vuln/cmd/govulncheck@v1.11.0"
LANGUAGES = ("go", "python")


class CheckError(Exception):
    """A check failed for a reason worth explaining."""


def run(*command: str, **kwargs) -> None:
    """Print a command and run it from the repository root."""
    print("+ " + " ".join(command), flush=True)
    subprocess.run(command, cwd=ROOT, check=True, **kwargs)


def output(*command: str) -> str:
    """Return what a command prints."""
    return subprocess.run(
        command, cwd=ROOT, check=True, stdout=subprocess.PIPE, text=True
    ).stdout.strip()


def golangci_lint() -> str:
    """Return the path of golangci-lint, which must be the pinned version."""
    expected = golangci_version()
    path = shutil.which("golangci-lint")
    found = output(path, "version", "--short").removeprefix("v") if path else "none"
    if path is None or found != expected:
        raise CheckError(
            f"golangci-lint {expected} is needed, found {found}; run: python scripts/dev.py tools"
        )
    return path


def golangci_version() -> str:
    """Return the pinned golangci-lint version, without a leading v."""
    return (ROOT / ".golangci-version").read_text(encoding="utf-8").strip().removeprefix("v")


def tools(args: argparse.Namespace) -> None:
    """Install the pinned linters."""
    if "go" in args.languages:
        module = "github.com/golangci/golangci-lint/v2/cmd/golangci-lint"
        run("go", "install", f"{module}@v{golangci_version()}")
    if "python" in args.languages:
        run(sys.executable, "-m", "pip", "install", "-r", "requirements-dev.txt")


def lint(args: argparse.Namespace) -> None:
    """Lint without changing any files."""
    if "go" in args.languages:
        linter = golangci_lint()
        COVER.mkdir(exist_ok=True)
        run(linter, "config", "verify")
        new = [f"--new-from-merge-base={args.new_from}"] if args.new_from else []
        run(linter, "run", *new, "./...")
    if "python" in args.languages:
        run(sys.executable, "-m", "ruff", "check", ".")
        run(sys.executable, "-m", "ruff", "format", "--check", ".")


def fmt(args: argparse.Namespace) -> None:
    """Format the source and apply safe lint fixes."""
    if "go" in args.languages:
        run(golangci_lint(), "fmt")
    if "python" in args.languages:
        run(sys.executable, "-m", "ruff", "format", ".")
        run(sys.executable, "-m", "ruff", "check", "--fix", ".")


def generate(_args: argparse.Namespace) -> None:
    """Regenerate registry Go models from pinned schema inputs."""
    models.generate()


def build(args: argparse.Namespace) -> None:
    """Check the module files, then compile and vet every Go package."""
    if "go" not in args.languages:
        return
    run("go", "mod", "verify")
    run("go", "mod", "tidy", "-diff")
    replaced = json.loads(output("go", "mod", "edit", "-json")).get("Replace") or []
    if replaced:
        names = ", ".join(item["Old"]["Path"] for item in replaced)
        raise CheckError(
            f"go.mod replaces {names}. Users of this module would not get the replacement; "
            "require a published version instead."
        )
    try:
        models.generate(check=True)
    except ValueError as exc:
        raise CheckError(str(exc)) from exc
    run("go", "build", "./...")
    run("go", "vet", "./...")


def test(args: argparse.Namespace) -> None:
    """Run the unit tests."""
    if "go" in args.languages:
        COVER.mkdir(exist_ok=True)
        profile = "cover/go.out"
        run(
            "go",
            "test",
            "-race",
            "-shuffle=on",
            "-count=1",
            "-covermode=atomic",
            f"-coverprofile={profile}",
            "./...",
        )
        report_coverage(output("go", "tool", "cover", f"-func={profile}"))
    if "python" in args.languages:
        run(sys.executable, "-B", "-m", "unittest", "discover", "-s", "scripts", "-p", "*_test.py")


def report_coverage(report: str) -> None:
    """Print total coverage, and add the full report to the GitHub job summary."""
    total = report.splitlines()[-1].split()[-1] if report else "no statements"
    print(f"Go coverage: {total}")
    summary = os.environ.get("GITHUB_STEP_SUMMARY")
    if summary:
        with Path(summary).open("a", encoding="utf-8") as file:
            file.write(f"### Go coverage: {total}\n\n```text\n{report}\n```\n")


def vuln(args: argparse.Namespace) -> None:
    """Look for known vulnerabilities that the Go code can reach."""
    if "go" in args.languages:
        run("go", "run", GOVULNCHECK, "./...")


def check(args: argparse.Namespace) -> None:
    """Run lint, build, test and vuln."""
    for step in (lint, build, test, vuln):
        step(args)


def parse_args(argv: list[str] | None = None) -> argparse.Namespace:
    """Parse the command line."""
    parser = argparse.ArgumentParser(
        description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter
    )
    commands = parser.add_subparsers(dest="command", required=True, metavar="command")
    for step in (tools, lint, fmt, generate, build, test, vuln, check):
        command = commands.add_parser(step.__name__, help=step.__doc__, description=step.__doc__)
        command.set_defaults(step=step)
        command.add_argument(
            "--only",
            dest="languages",
            type=lambda value: (value,),
            default=LANGUAGES,
            metavar="{go,python}",
            help="work on one language",
        )
        if step in (lint, check):
            command.add_argument(
                "--new-from",
                metavar="REF",
                help="report only Go issues added since the branch left REF",
            )
    args = parser.parse_args(argv)
    if not set(args.languages) <= set(LANGUAGES):
        parser.error(f"--only must be one of: {', '.join(LANGUAGES)}")
    return args


def main() -> int:
    """Run the chosen command."""
    args = parse_args()
    try:
        args.step(args)
    except CheckError as error:
        print(f"error: {error}", file=sys.stderr)
        return 1
    except FileNotFoundError as error:
        print(f"error: {error.filename} is not installed", file=sys.stderr)
        return 1
    except subprocess.CalledProcessError as error:
        command = " ".join(map(str, error.cmd))
        print(f"error: exit code {error.returncode} from: {command}", file=sys.stderr)
        return 1
    return 0


if __name__ == "__main__":
    sys.exit(main())
