"""Tests for bootstrap. They never contact GitHub."""

import contextlib
import io
import json
import shutil
import tempfile
import unittest
from pathlib import Path
from unittest import mock

import bootstrap

LIBRARY = ["--kind", "library", "--repo", "example/go-sdk-demo"]
CLI = ["--kind", "cli", "--repo", "example/demo-tool"]
IGNORED = shutil.ignore_patterns(".git", ".venv", "venv", "cover", "dist", ".ruff_cache")


def snapshot(root):
    return {
        path.relative_to(root).as_posix(): path.read_bytes()
        for path in root.rglob("*")
        if path.is_file()
    }


class BootstrapTest(unittest.TestCase):
    def setUp(self):
        folder = tempfile.TemporaryDirectory()
        self.addCleanup(folder.cleanup)
        self.root = Path(folder.name) / "repo"

    def run_main(self, *args):
        with (
            contextlib.redirect_stdout(io.StringIO()) as out,
            contextlib.redirect_stderr(io.StringIO()) as err,
        ):
            code = bootstrap.main(list(args), self.root)
        return code, out.getvalue() + err.getvalue()


@unittest.skipUnless(
    "<!-- template:start -->" in (bootstrap.ROOT / "README.md").read_text(encoding="utf-8"),
    "this repository is already bootstrapped",
)
class FilesTest(BootstrapTest):
    """Run against a copy of this repository, so the template cannot drift."""

    def setUp(self):
        super().setUp()
        shutil.copytree(bootstrap.ROOT, self.root, ignore=IGNORED)

    def read(self, name):
        return (self.root / name).read_text(encoding="utf-8")

    def test_preview_changes_nothing(self):
        before = snapshot(self.root)
        code, text = self.run_main(*LIBRARY, "--only", "files")
        self.assertEqual(code, 0, text)
        self.assertIn("would edit go.mod", text)
        self.assertEqual(snapshot(self.root), before)

    def test_library(self):
        code, text = self.run_main(
            *LIBRARY,
            "--only",
            "files",
            "--apply",
            "--codeowner",
            "octocat",
            "--description",
            "Demo.",
        )
        self.assertEqual(code, 0, text)
        self.assertIn("module github.com/example/go-sdk-demo\n", self.read("go.mod"))
        self.assertIn("\npackage demo\n", self.read("doc.go"))
        self.assertIn("Prefix(github.com/example)", self.read(".golangci.yml"))
        self.assertIn("* @octocat", self.read(".github/CODEOWNERS"))
        readme = self.read("README.md")
        self.assertTrue(readme.startswith("# go-sdk-demo\n\nDemo.\n"), readme[:80])
        self.assertNotIn("template:", readme)
        self.assertFalse((self.root / "cmd").exists())
        self.assertFalse((self.root / ".goreleaser.yaml").exists())

    def test_cli(self):
        code, text = self.run_main(*CLI, "--only", "files", "--apply")
        self.assertEqual(code, 0, text)
        self.assertFalse((self.root / "cmd" / "app").exists())
        self.assertIn('NewFlagSet("demo-tool"', self.read("cmd/demo-tool/main.go"))
        self.assertIn("main: ./cmd/demo-tool\n", self.read(".goreleaser.yaml"))

    def test_second_run_changes_nothing(self):
        for args in (LIBRARY, CLI):
            with self.subTest(args=args):
                shutil.rmtree(self.root)
                shutil.copytree(bootstrap.ROOT, self.root, ignore=IGNORED)
                self.run_main(*args, "--only", "files", "--apply")
                before = snapshot(self.root)
                _, text = self.run_main(*args, "--only", "files", "--apply")
                self.assertIn("nothing to do", text)
                self.assertEqual(snapshot(self.root), before)

    def test_leaves_no_placeholders(self):
        self.run_main(*LIBRARY, "--only", "files", "--apply")
        for name, content in snapshot(self.root).items():
            if name.startswith("scripts/bootstrap"):
                continue
            for placeholder in (bootstrap.TEMPLATE, "segraef", "your_username", "INSERT EMAIL"):
                with self.subTest(name=name, placeholder=placeholder):
                    self.assertNotIn(placeholder.encode(), content)


class SettingsTest(BootstrapTest):
    def setUp(self):
        super().setUp()
        self.private = False
        self.rulesets = []
        self.calls = []
        patcher = mock.patch.object(bootstrap, "gh", side_effect=self.fake_gh)
        patcher.start()
        self.addCleanup(patcher.stop)

    def fake_gh(self, *args, body=None):
        self.calls.append((args, body))
        if args == ("api", "repos/example/go-sdk-demo"):
            return json.dumps({"private": self.private})
        if args[-1].endswith("/rulesets?includes_parents=false"):
            return json.dumps(self.rulesets)
        if self.private and args[-1].endswith("/private-vulnerability-reporting"):
            raise bootstrap.BootstrapError("Not Found (HTTP 404)")
        return ""

    def ruleset_call(self):
        return next((args, body) for args, body in self.calls if body and "rules" in body)

    def checks(self):
        rules = {rule["type"]: rule for rule in self.ruleset_call()[1]["rules"]}
        required = rules["required_status_checks"]["parameters"]["required_status_checks"]
        return [check["context"] for check in required]

    def test_preview_only_reads(self):
        code, text = self.run_main(*LIBRARY, "--only", "settings")
        self.assertEqual(code, 0, text)
        self.assertEqual(self.calls, [(("api", "repos/example/go-sdk-demo"), None)])

    def test_creates_the_ruleset(self):
        code, text = self.run_main(*LIBRARY, "--only", "settings", "--apply")
        self.assertEqual(code, 0, text)
        self.assertIn("POST", self.ruleset_call()[0])
        self.assertIn("🔎 Dependency Review", self.checks())

    def test_updates_its_own_ruleset(self):
        self.rulesets = [{"id": 7, "name": bootstrap.RULESET}]
        self.run_main(*LIBRARY, "--only", "settings", "--apply")
        args, _ = self.ruleset_call()
        self.assertIn("PUT", args)
        self.assertEqual(args[-1], "repos/example/go-sdk-demo/rulesets/7")

    def test_private_repository_reports_unsupported_settings_and_carries_on(self):
        self.private = True
        code, text = self.run_main(*LIBRARY, "--only", "settings", "--apply")
        self.assertEqual(code, 1)
        self.assertIn("FAILED to turn on private vulnerability reporting", text)
        self.assertNotIn("🔎 Dependency Review", self.checks())

    def test_required_checks_match_the_workflow_job_names(self):
        names = "".join(
            path.read_text(encoding="utf-8")
            for path in (bootstrap.ROOT / ".github" / "workflows").glob("*.yml")
        )
        self.run_main(*LIBRARY, "--only", "settings", "--apply")
        for check in self.checks():
            self.assertRegex(names, rf"(?m)^    name: '?{check}'?$")


class ArgumentsTest(BootstrapTest):
    def test_refuses_to_run_on_the_template(self):
        code, text = self.run_main("--kind", "library", "--repo", bootstrap.TEMPLATE, "--apply")
        self.assertEqual(code, 1)
        self.assertIn("this is the template", text)

    def test_rejects_unsafe_names(self):
        for extra in (["--package", "Not-Go"], ["--command", "../escape"], ["--repo", "nope"]):
            with self.subTest(extra=extra), self.assertRaises(SystemExit):
                self.run_main(*LIBRARY, *extra)

    def test_suggests_package_names(self):
        for repo, package in {
            "go-sdk-jamfpro-v2": "jamfprov2",
            "go-apple-dm": "appledm",
            "mcp-server-core": "mcpservercore",
        }.items():
            self.assertEqual(bootstrap.default_package(repo), package)


if __name__ == "__main__":
    unittest.main()
