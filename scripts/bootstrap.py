#!/usr/bin/env python3
"""Set up a repository that was created from this template.

Fills in the placeholders in the files, then applies the GitHub settings that
templates do not copy. Shows what it would do unless --apply is given, and can
be run again safely. Settings need the gh command, signed in as a repository
administrator.

Example:
  python3 scripts/bootstrap.py --kind library --package jamfpro
  python3 scripts/bootstrap.py --kind library --package jamfpro --apply
"""

import argparse
import json
import re
import shutil
import subprocess
import sys
from collections.abc import Callable
from dataclasses import dataclass
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
TEMPLATE = "deploymenttheory/Template"
TEMPLATE_SECTION = re.compile(r"<!-- template:start -->.*?<!-- template:end -->\n*", re.DOTALL)
RULESET = "Protect default branch"
GITHUB_ACTIONS_APP = 15368  # only checks reported by GitHub Actions count
LABELS = {
    "pinned": ("0e8a16", "Never marked as stale"),
    "security": ("d93f0b", "Security work, never marked as stale"),
    "stale": ("cfd3d7", "No recent activity"),
}


class BootstrapError(Exception):
    """Bootstrap cannot continue."""


@dataclass
class Action:
    """One change, and how to make it."""

    description: str
    apply: Callable[[], object]


def gh(*args: str, body: dict | None = None) -> str:
    """Run gh and return what it prints."""
    command = ["gh", *args]
    if body is not None:
        command += ["--input", "-"]
    result = subprocess.run(
        command,
        input=json.dumps(body) if body is not None else None,
        capture_output=True,
        text=True,
        check=False,
    )
    if result.returncode != 0:
        raise BootstrapError(result.stderr.strip() or f"gh exited with {result.returncode}")
    return result.stdout


def current_repo() -> str:
    """Return owner/name for the repository in the current checkout."""
    result = subprocess.run(
        ["gh", "repo", "view", "--json", "nameWithOwner", "--jq", ".nameWithOwner"],
        cwd=ROOT,
        capture_output=True,
        text=True,
        check=False,
    )
    if result.returncode != 0:
        raise BootstrapError("cannot tell which repository this is; pass --repo owner/name")
    return result.stdout.strip()


def default_package(name: str) -> str:
    """Suggest a Go package name for a repository name."""
    name = re.sub(r"^go-(sdk-|lib-|bindings-)?", "", name.lower())
    return re.sub(r"[^a-z0-9]", "", name).lstrip("0123456789")


def text_files(root: Path) -> list[Path]:
    """List the text files that may hold placeholders."""
    skipped = {".git", ".venv", "venv", "cover", "dist", "node_modules"}
    own = {"bootstrap.py", "bootstrap_test.py"}
    found = []
    for path in sorted(root.rglob("*")):
        relative = path.relative_to(root)
        if skipped & set(relative.parts) or path.name in own:
            continue
        if path.is_symlink() or not path.is_file() or path.suffix in {".png", ".pyc"}:
            continue
        found.append(path)
    return found


def edited(path: Path, root: Path, args: argparse.Namespace) -> str | None:
    """Return the new content of a file, or None if it is not text."""
    try:
        text = path.read_text(encoding="utf-8")
    except UnicodeDecodeError:
        return None
    owner, name = args.repo.split("/")
    relative = path.relative_to(root).as_posix()

    text = text.replace(TEMPLATE, args.repo)
    if relative == ".golangci.yml":
        text = text.replace("Prefix(github.com/deploymenttheory)", f"Prefix(github.com/{owner})")
    elif relative == "doc.go":
        text = text.replace("// Package template ", f"// Package {args.package} ")
        text = re.sub(r"^package template$", f"package {args.package}", text, flags=re.MULTILINE)
    elif relative in {"README.md", "CLAUDE.md"}:
        text = TEMPLATE_SECTION.sub("", text)
        text = re.sub(r"\A# Template$", f"# {name}", text, flags=re.MULTILINE)
        if args.description:
            text = text.replace("Describe this project in a sentence or two.", args.description)
    elif relative == ".github/CODEOWNERS" and args.codeowner:
        text = text.replace("@ShocOne", f"@{args.codeowner.removeprefix('@')}")
    return text


def file_actions(root: Path, args: argparse.Namespace) -> list[Action]:
    """Work out the file changes that are still needed."""
    actions = []
    for path in text_files(root):
        new = edited(path, root, args)
        if new is not None and new != path.read_text(encoding="utf-8"):
            actions.append(
                Action(
                    f"edit {path.relative_to(root).as_posix()}",
                    lambda path=path, new=new: path.write_text(new, encoding="utf-8", newline="\n"),
                )
            )

    # The placeholder command is the sign that this choice has not been made yet.
    app = root / "cmd" / "app"
    goreleaser = root / ".goreleaser.yaml"
    if not app.is_dir():
        return actions
    if args.kind == "library":
        actions.append(Action("delete cmd/app", lambda: remove_command(app)))
        if goreleaser.exists():
            actions.append(Action("delete .goreleaser.yaml", goreleaser.unlink))
    elif args.command != "app":
        actions.append(
            Action(
                f"rename cmd/app to cmd/{args.command}",
                lambda: rename_command(root, args.command),
            )
        )
    return actions


def remove_command(app: Path) -> None:
    """Delete the placeholder command, and cmd/ if that leaves it empty."""
    shutil.rmtree(app)
    if not any(app.parent.iterdir()):
        app.parent.rmdir()


def rename_command(root: Path, command: str) -> None:
    """Rename the placeholder command and the references to it."""
    target = root / "cmd" / command
    if target.exists():
        raise BootstrapError(f"cmd/{command} already exists")
    (root / "cmd" / "app").rename(target)
    for path in (target / "main.go", root / ".goreleaser.yaml"):
        if path.exists():
            text = re.sub(r"\bapp\b", command, path.read_text(encoding="utf-8"))
            path.write_text(text, encoding="utf-8", newline="\n")


def ruleset(private: bool) -> dict:
    """Return the rules for the default branch."""
    checks = ["CI passed", "✅ Validate PR Title"]
    if not private:
        checks.append("🔎 Dependency Review")
    return {
        "name": RULESET,
        "target": "branch",
        "enforcement": "active",
        "conditions": {"ref_name": {"include": ["~DEFAULT_BRANCH"], "exclude": []}},
        "rules": [
            {"type": "deletion"},
            {"type": "non_fast_forward"},
            {
                "type": "pull_request",
                "parameters": {
                    # No approvals, so that a sole maintainer can merge.
                    "required_approving_review_count": 0,
                    "dismiss_stale_reviews_on_push": False,
                    "require_code_owner_review": False,
                    "require_last_push_approval": False,
                    "required_review_thread_resolution": False,
                    "allowed_merge_methods": ["squash"],
                },
            },
            {
                "type": "required_status_checks",
                "parameters": {
                    "strict_required_status_checks_policy": False,
                    "required_status_checks": [
                        {"context": name, "integration_id": GITHUB_ACTIONS_APP} for name in checks
                    ],
                },
            },
        ],
    }


def apply_ruleset(repo: str, private: bool) -> None:
    """Create the ruleset, or update the one an earlier run created."""
    existing = json.loads(gh("api", f"repos/{repo}/rulesets?includes_parents=false"))
    match = next((item["id"] for item in existing if item["name"] == RULESET), None)
    method, path = ("PUT", f"/{match}") if match else ("POST", "")
    gh("api", "-X", method, f"repos/{repo}/rulesets{path}", body=ruleset(private))


def setting_actions(repo: str, private: bool) -> list[Action]:
    """List the GitHub settings to apply."""

    def api(description: str, method: str, path: str, body: dict | None = None) -> Action:
        endpoint = f"repos/{repo}{path}"
        return Action(description, lambda: gh("api", "-X", method, endpoint, body=body))

    actions = [
        api(
            "turn on issues, allow only squash merges titled after the PR, "
            "and delete merged branches",
            "PATCH",
            "",
            {
                "has_issues": True,
                "allow_squash_merge": True,
                "allow_merge_commit": False,
                "allow_rebase_merge": False,
                "squash_merge_commit_title": "PR_TITLE",
                # release-please also reads commit bodies, so leave them empty.
                "squash_merge_commit_message": "BLANK",
                "delete_branch_on_merge": True,
            },
        ),
        api(
            "make the default workflow token read-only",
            "PUT",
            "/actions/permissions/workflow",
            {"default_workflow_permissions": "read", "can_approve_pull_request_reviews": False},
        ),
        api("turn on the dependency graph and alerts", "PUT", "/vulnerability-alerts"),
        api("turn on Dependabot security updates", "PUT", "/automated-security-fixes"),
        api(
            "turn on secret scanning and push protection",
            "PATCH",
            "",
            {
                "security_and_analysis": {
                    "secret_scanning": {"status": "enabled"},
                    "secret_scanning_push_protection": {"status": "enabled"},
                }
            },
        ),
        api("turn on private vulnerability reporting", "PUT", "/private-vulnerability-reporting"),
    ]
    for name, (color, meaning) in LABELS.items():
        actions.append(
            Action(
                f"create the {name} label",
                lambda name=name, color=color, meaning=meaning: gh(
                    "label", "create", name, "--repo", repo, "--force",
                    "--color", color, "--description", meaning,
                ),
            )
        )  # fmt: skip
    actions.append(
        Action(
            "protect the default branch: require a PR and passing checks, block force pushes",
            lambda: apply_ruleset(repo, private),
        )
    )
    return actions


def perform(title: str, actions: list[Action], apply: bool) -> int:
    """Show the actions, or carry them out, and return how many failed."""
    print(f"\n{title}")
    if not actions:
        print("  nothing to do")
    failed = 0
    for action in actions:
        if not apply:
            print(f"  would {action.description}")
            continue
        try:
            action.apply()
        except (BootstrapError, OSError) as error:
            failed += 1
            print(f"  FAILED to {action.description}\n    {error}")
        else:
            print(f"  done: {action.description}")
    return failed


def parse_args(argv: list[str] | None = None) -> argparse.Namespace:
    """Parse and check the command line."""
    parser = argparse.ArgumentParser(
        description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter
    )
    parser.add_argument("--kind", choices=("library", "cli"), required=True)
    parser.add_argument("--repo", metavar="OWNER/NAME", help="default: this checkout")
    parser.add_argument("--package", help="root Go package name (default: from the repo name)")
    parser.add_argument(
        "--command", help="name of the program, for --kind cli (default: repo name)"
    )
    parser.add_argument("--description", help="first line of the README")
    parser.add_argument("--codeowner", help="GitHub user or org/team that owns the code")
    parser.add_argument("--only", choices=("files", "settings"), help="do half of the work")
    parser.add_argument("--apply", action="store_true", help="make the changes")
    args = parser.parse_args(argv)

    args.repo = args.repo or current_repo()
    if not re.fullmatch(r"[\w.-]+/[\w.-]+", args.repo, re.ASCII):
        parser.error("--repo must look like owner/name")
    name = args.repo.split("/")[1]
    args.package = args.package or default_package(name)
    if not re.fullmatch(r"[a-z][a-z0-9_]*", args.package):
        parser.error("--package must be a Go package name, in lower case")
    args.command = args.command or name
    if not re.fullmatch(r"[A-Za-z0-9][\w.-]*", args.command, re.ASCII):
        parser.error("--command must be a plain file name")
    return args


def main(argv: list[str] | None = None, root: Path = ROOT) -> int:
    """Set up the files and settings."""
    failed = 0
    try:
        args = parse_args(argv)
        if args.repo.lower() == TEMPLATE.lower():
            raise BootstrapError("this is the template; run bootstrap in a repository made from it")
        print(f"Repository: {args.repo}")

        if args.only != "settings":
            failed += perform("Files", file_actions(root, args), args.apply)
        if args.only != "files":
            info = json.loads(gh("api", f"repos/{args.repo}"))
            failed += perform("Settings", setting_actions(args.repo, info["private"]), args.apply)
    except BootstrapError as error:
        print(f"error: {error}", file=sys.stderr)
        return 1
    except FileNotFoundError as error:
        print(f"error: {error.filename} is not installed", file=sys.stderr)
        return 1

    if not args.apply:
        print("\nNothing was changed. Add --apply to make these changes.")
    elif failed:
        print(
            f"\n{failed} failed. Some settings need a public repository or a paid plan. "
            "It is safe to run this again."
        )
    return 1 if failed else 0


if __name__ == "__main__":
    sys.exit(main())
