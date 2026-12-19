"""Tests for dev."""

import contextlib
import io
import json
import os
import tempfile
import unittest
from pathlib import Path
from unittest import mock

import dev


class ArgumentsTest(unittest.TestCase):
    def test_covers_both_languages_by_default(self):
        self.assertEqual(dev.parse_args(["check"]).languages, ("go", "python"))

    def test_only_selects_one_language(self):
        self.assertEqual(dev.parse_args(["lint", "--only", "go"]).languages, ("go",))

    def test_rejects_an_unknown_language(self):
        with contextlib.redirect_stderr(io.StringIO()), self.assertRaises(SystemExit):
            dev.parse_args(["lint", "--only", "rust"])


class GoChecksTest(unittest.TestCase):
    def test_rejects_the_wrong_linter_version(self):
        with (
            mock.patch.object(dev.shutil, "which", return_value="golangci-lint"),
            mock.patch.object(dev, "output", return_value="0.0.1"),
            self.assertRaisesRegex(dev.CheckError, "found 0.0.1"),
        ):
            dev.golangci_lint()

    def test_rejects_replace_directives(self):
        module = json.dumps({"Replace": [{"Old": {"Path": "example.com/dep"}}]})
        with (
            mock.patch.object(dev, "run"),
            mock.patch.object(dev, "output", return_value=module),
            self.assertRaisesRegex(dev.CheckError, "example.com/dep"),
        ):
            dev.build(dev.parse_args(["build"]))


class CoverageTest(unittest.TestCase):
    def test_adds_the_report_to_the_job_summary(self):
        with tempfile.TemporaryDirectory() as folder:
            summary = Path(folder) / "summary.md"
            with (
                mock.patch.dict(os.environ, {"GITHUB_STEP_SUMMARY": str(summary)}),
                contextlib.redirect_stdout(io.StringIO()) as printed,
            ):
                dev.report_coverage("main.go:1:\trun\t50.0%\ntotal:\t(statements)\t75.0%")
            self.assertIn("75.0%", printed.getvalue())
            self.assertIn("### Go coverage: 75.0%", summary.read_text(encoding="utf-8"))


if __name__ == "__main__":
    unittest.main()
