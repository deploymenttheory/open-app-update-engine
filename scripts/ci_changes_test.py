"""Tests for ci_changes."""

import unittest

import ci_changes


class DecideTest(unittest.TestCase):
    def assert_jobs(self, files, *, go, python):
        self.assertEqual(ci_changes.decide(files), {"go": go, "python": python}, files)

    def test_runs_everything_without_a_base(self):
        self.assert_jobs(None, go=True, python=True)
        self.assertIsNone(ci_changes.changed_files(""))

    def test_runs_everything_when_the_base_is_unknown(self):
        self.assertIsNone(ci_changes.changed_files("0" * 40))

    def test_skips_code_jobs_for_docs_and_release_files(self):
        self.assert_jobs(["README.md", "docs/media/logo.png"], go=False, python=False)
        self.assert_jobs(["CHANGELOG.md", ".release-please-manifest.json"], go=False, python=False)

    def test_runs_go_for_go_and_unknown_files(self):
        for name in (
            "main.go",
            "go.sum",
            ".golangci.yml",
            "internal/schema.json",
            "a/testdata/b.md",
        ):
            with self.subTest(name=name):
                self.assert_jobs([name], go=True, python=False)

    def test_runs_python_for_python_files(self):
        self.assert_jobs(["scripts/bootstrap.py"], go=False, python=True)
        self.assert_jobs(["requirements-dev.txt"], go=False, python=True)

    def test_runs_everything_for_shared_files(self):
        self.assert_jobs([".github/workflows/ci.yml"], go=True, python=True)
        self.assert_jobs(["scripts/dev.py"], go=True, python=True)
        self.assert_jobs(["scripts/models.py"], go=True, python=True)

    def test_one_relevant_file_is_enough(self):
        self.assert_jobs(["README.md", "main.go"], go=True, python=False)


if __name__ == "__main__":
    unittest.main()
