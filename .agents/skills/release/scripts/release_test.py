#!/usr/bin/env python3
"""Unit and git integration tests for .agents/skills/release/scripts/release.py."""

from __future__ import annotations

import json
import os
import subprocess
import sys
import tempfile
import unittest
from pathlib import Path

SCRIPT_DIR = Path(__file__).resolve().parent
sys.path.insert(0, str(SCRIPT_DIR))

import release  # noqa: E402


def git(cwd: Path, *args: str) -> str:
    env = os.environ.copy()
    env.setdefault("GIT_AUTHOR_NAME", "Test User")
    env.setdefault("GIT_AUTHOR_EMAIL", "test@example.com")
    env.setdefault("GIT_COMMITTER_NAME", "Test User")
    env.setdefault("GIT_COMMITTER_EMAIL", "test@example.com")
    proc = subprocess.run(
        ["git", *args],
        cwd=str(cwd),
        env=env,
        text=True,
        capture_output=True,
        check=True,
    )
    return proc.stdout.strip()


class SemVerTests(unittest.TestCase):
    def test_parse_and_compare(self) -> None:
        versions = [
            "v1.2.5",
            "v1.2.10",
            "v1.10.0-alpha.1",
            "v1.10.0-alpha.2",
            "v1.10.0-beta.1",
            "v1.10.0",
        ]
        parsed = [release.SemVer.parse(v) for v in versions]
        self.assertEqual([v.raw for v in sorted(reversed(parsed))], versions)
        self.assertEqual(
            release.SemVer.parse("v1.2.5").next_versions(),
            {"patch": "v1.2.6", "minor": "v1.3.0", "major": "v2.0.0"},
        )

    def test_invalid_semver_rejected(self) -> None:
        for bad in ("1.2.6", "v1.2", "v01.2.6", "v1.2.6-01", "v1.2.6-", "v1.2.6\n", ""):
            with self.subTest(bad=bad):
                with self.assertRaises(release.ReleaseError):
                    release.SemVer.parse(bad)


class ManifestValidationTests(unittest.TestCase):
    def setUp(self) -> None:
        self.base = [
            {"version": "v1.2.5", "fixes": ["修复与新版 qBittorrent 的连接兼容问题。"]}
        ]

    def test_valid_prepend_and_markdown_rendering(self) -> None:
        entry = {
            "version": "v1.2.6",
            "features": ["新增 MCP 接入。"],
            "fixes": [],
            "breakingChanges": ["旧检查间隔已停用。"],
        }
        normalized = release.validate_manifest_data(
            [entry, *self.base],
            base_entries=self.base,
            existing_tags={"v1.2.5"},
            latest_tag=release.SemVer.parse("v1.2.5"),
        )
        self.assertNotIn("fixes", normalized[0])
        notes = release.render_release_notes(normalized[0])
        self.assertIn("### 新的功能\n\n- 新增 MCP 接入。", notes)
        self.assertIn("### 破坏性变更\n\n- 旧检查间隔已停用。", notes)
        self.assertNotIn("### 缺陷修复", notes)

    def test_rejects_markdown_syntax_and_duplicates(self) -> None:
        bad_cases = [
            {"version": "v1.2.6", "features": ["配置 `MCP_PUBLIC_URL` 后可用。"]},
            {"version": "v1.2.6", "features": ["**重要** 变更。"]},
            {"version": "v1.2.6", "features": ["- 不要自带短横线。"]},
            {"version": "v1.2.6", "features": ["查看 [文档](https://example.com)。"]},
            {"version": "v1.2.6", "fixes": ["重复项。", "重复项。"]},
            {"version": "v1.2.6", "features": [], "fixes": []},
            {"version": "v1.2.6", "features": ["正常项。"], "extra": ["不允许"]},
        ]
        for entry in bad_cases:
            with self.subTest(entry=entry):
                with self.assertRaises(release.ReleaseError):
                    release.normalize_entry(entry)

    def test_rejects_modified_history_or_existing_tag(self) -> None:
        entry = {"version": "v1.2.6", "features": ["新增功能。"]}
        tampered_base = [{"version": "v1.2.5", "fixes": ["改动了旧说明。"]}]
        with self.assertRaises(release.ReleaseError):
            release.validate_manifest_data([entry, *tampered_base], base_entries=self.base)

        with self.assertRaises(release.ReleaseError):
            release.validate_manifest_data(
                [entry, *self.base],
                base_entries=self.base,
                existing_tags={"v1.2.5", "v1.2.6"},
                latest_tag=release.SemVer.parse("v1.2.5"),
            )


class GitWorkflowIntegrationTests(unittest.TestCase):
    def setUp(self) -> None:
        self.tmp = Path(tempfile.mkdtemp(prefix="bb-release-test-"))
        self.remote = self.tmp / "remote.git"
        self.work = self.tmp / "work"
        git(self.tmp, "init", "--bare", str(self.remote))
        git(self.tmp, "clone", str(self.remote), str(self.work))
        git(self.work, "checkout", "-b", "main")

        manifest = self.work / release.MANIFEST_REL
        manifest.parent.mkdir(parents=True, exist_ok=True)
        release.write_manifest(
            manifest,
            [{"version": "v1.2.5", "fixes": ["修复与新版 qBittorrent 的连接兼容问题。"]}],
        )
        git(self.work, "add", ".")
        git(self.work, "commit", "-m", "chore: baseline v1.2.5")
        git(self.work, "tag", "v1.2.5")
        git(self.work, "push", "-u", "origin", "main", "--tags")

        (self.work / "README.md").write_text("feature work\n", encoding="utf-8")
        git(self.work, "add", "README.md")
        git(self.work, "commit", "-m", "feat: add shiny feature")
        git(self.work, "push", "origin", "main")

        # Leave an unrelated dirty file in the user's working tree to prove isolation.
        (self.work / "WIP.txt").write_text("do not touch\n", encoding="utf-8")

    def tearDown(self) -> None:
        import shutil

        shutil.rmtree(self.tmp, ignore_errors=True)

    def run_cli(self, *args: str) -> subprocess.CompletedProcess[str]:
        return subprocess.run(
            [sys.executable, str(SCRIPT_DIR / "release.py"), *args],
            cwd=str(self.work),
            text=True,
            capture_output=True,
        )

    def test_inspect_and_dry_run_submit_leave_worktree_untouched(self) -> None:
        insp = self.run_cli("inspect", "--format", "json")
        self.assertEqual(insp.returncode, 0, insp.stderr)
        data = json.loads(insp.stdout)
        self.assertEqual(data["latestTag"], "v1.2.5")
        self.assertTrue(data["baselineMatchesLatestTag"])
        self.assertEqual(data["nextVersions"]["patch"], "v1.2.6")
        self.assertEqual(data["commitCount"], 1)
        self.assertEqual(data["commits"][0]["subject"], "feat: add shiny feature")

        entry_file = self.tmp / "entry.json"
        entry_file.write_text(
            json.dumps(
                {"version": "v1.2.6", "features": ["新增一个用户可见功能。"]},
                ensure_ascii=False,
            ),
            encoding="utf-8",
        )
        omitted_file = self.tmp / "omitted.md"
        omitted_file.write_text("- 无\n", encoding="utf-8")

        sub = self.run_cli(
            "submit",
            "--entry",
            str(entry_file),
            "--omitted",
            str(omitted_file),
            "--dry-run",
            "--skip-go-test",
        )
        self.assertEqual(sub.returncode, 0, sub.stderr)
        out = json.loads(sub.stdout)
        self.assertEqual(out["action"], "dry_run")
        self.assertEqual(out["branch"], "release/v1.2.6")
        self.assertEqual(out["title"], "release: v1.2.6")
        self.assertIn('"version": "v1.2.6"', out["diff"])
        self.assertIn("### 新的功能", out["prBody"])

        # User's working tree and temp worktrees stay clean.
        self.assertEqual((self.work / "WIP.txt").read_text(encoding="utf-8"), "do not touch\n")
        manifest_after = release.read_json_file(self.work / release.MANIFEST_REL)
        self.assertEqual(manifest_after[0]["version"], "v1.2.5")
        worktrees = git(self.work, "worktree", "list", "--porcelain")
        self.assertEqual(worktrees.count("worktree "), 1)

    def test_submit_dry_run_replaces_top_on_existing_release_branch(self) -> None:
        # Simulate an already-opened release/v1.2.6 branch on origin.
        git(self.work, "checkout", "-b", "release/v1.2.6", "origin/main")
        release.write_manifest(
            self.work / release.MANIFEST_REL,
            [
                {"version": "v1.2.6", "features": ["旧草稿。"]},
                {"version": "v1.2.5", "fixes": ["修复与新版 qBittorrent 的连接兼容问题。"]},
            ],
        )
        git(self.work, "add", release.MANIFEST_REL.as_posix())
        git(self.work, "commit", "-m", "release: v1.2.6")
        git(self.work, "push", "-u", "origin", "release/v1.2.6")
        git(self.work, "checkout", "main")
        git(self.work, "branch", "-D", "release/v1.2.6")

        entry_file = self.tmp / "entry2.json"
        entry_file.write_text(
            json.dumps(
                {"version": "v1.2.6", "features": ["修订后的正式说明。"]},
                ensure_ascii=False,
            ),
            encoding="utf-8",
        )
        sub = self.run_cli(
            "submit",
            "--entry",
            str(entry_file),
            "--dry-run",
            "--skip-go-test",
        )
        self.assertEqual(sub.returncode, 0, sub.stderr)
        out = json.loads(sub.stdout)
        self.assertIn("修订后的正式说明。", out["diff"])
        self.assertIn("旧草稿。", out["diff"])

    def test_submit_rejects_mismatched_base_manifest(self) -> None:
        release.write_manifest(
            self.work / release.MANIFEST_REL,
            [{"version": "v1.2.6", "features": ["提前写入的草稿。"]}],
        )
        git(self.work, "add", release.MANIFEST_REL.as_posix())
        git(self.work, "commit", "-m", "chore: out-of-sync manifest")
        git(self.work, "push", "origin", "main")

        entry_file = self.tmp / "entry.json"
        entry_file.write_text(
            json.dumps({"version": "v1.2.7", "features": ["下一版。"]}, ensure_ascii=False),
            encoding="utf-8",
        )
        sub = self.run_cli("submit", "--entry", str(entry_file), "--dry-run", "--skip-go-test")
        self.assertNotEqual(sub.returncode, 0)
        self.assertIn("Sync the release manifest baseline", sub.stderr)


if __name__ == "__main__":
    unittest.main()
