"""Tests for check_pr_title."""

import os
import subprocess
import sys
import unittest
from pathlib import Path

import check_pr_title

SCRIPT = Path(__file__).with_name("check_pr_title.py")


class IsValidTest(unittest.TestCase):
    def test_accepts_conventional_titles(self):
        for title in (
            "feat: add new resource",
            "Feat: add new resource",
            "fix(database): correct query timeout",
            "feat!: drop old API",
            "feat(api)!: drop old API",
            "revert: feat: add new resource",
            "chore(deps): bump actions/checkout from 6 to 7",
            "chore(main): release 1.2.0",
        ):
            with self.subTest(title=title):
                self.assertTrue(check_pr_title.is_valid(title))

    def test_rejects_other_titles(self):
        for title in (
            "",
            "Update README.md",
            "feat add new resource",
            "feat:no space",
            "feat: ",
            "feat(): empty scope",
            "feature: unknown type",
            "feat: first line\nsecond line",
        ):
            with self.subTest(title=title):
                self.assertFalse(check_pr_title.is_valid(title))


class CommandTest(unittest.TestCase):
    def run_script(self, title):
        env = {**os.environ, "PR_TITLE": title}
        return subprocess.run(
            [sys.executable, str(SCRIPT)], env=env, capture_output=True, text=True, check=False
        )

    def test_exit_codes(self):
        self.assertEqual(self.run_script("fix: a bug").returncode, 0)
        self.assertEqual(self.run_script("a bug").returncode, 1)

    def test_title_is_data_not_code_or_workflow_commands(self):
        result = self.run_script('"; echo injected; $(echo injected)\n::error::injected')
        self.assertEqual(result.returncode, 1)
        self.assertFalse(
            [line for line in result.stdout.splitlines() if line.startswith(("injected", "::"))]
        )


if __name__ == "__main__":
    unittest.main()
