"""Exercise the release gate against actual Git history without contacting a registry."""

import json
import os
from pathlib import Path
import shutil
import subprocess
import tempfile
import unittest

ROOT = Path(__file__).resolve().parents[2]
MANIFEST = Path("backend/internal/upgrade/releases.json")
HELPER = Path(".agents/skills/release/scripts/release.py")


class ReleaseGateTest(unittest.TestCase):
    def setUp(self):
        directory = tempfile.TemporaryDirectory()
        self.addCleanup(directory.cleanup)
        self.root = Path(directory.name)
        self.git("init", "-q")
        self.git("config", "user.name", "Release Test")
        self.git("config", "user.email", "test@example.invalid")
        (self.root / HELPER).parent.mkdir(parents=True)
        shutil.copy(ROOT / HELPER, self.root / HELPER)
        self.manifest = self.root / MANIFEST
        self.manifest.parent.mkdir(parents=True)
        self.previous = {"version": "v1.2.5", "fixes": ["修复连接。"]}
        self.manifest.write_text(json.dumps([self.previous]))
        self.commit()
        self.base = self.git("rev-parse", "HEAD")
        self.git("tag", "v1.2.5")

    def git(self, *args):
        return subprocess.check_output(["git", *args], cwd=self.root, text=True).strip()

    def commit(self):
        self.git("add", "-A")
        self.git("commit", "-qm", "fixture")

    def release(self):
        self.manifest.write_text(json.dumps([{"version": "v1.2.6", "features": ["支持按集入库。"]}, self.previous]))
        self.commit()

    def gate(self, branch, event="pull_request", *, ok=True):
        with tempfile.TemporaryDirectory() as scratch:
            tools = Path(scratch)
            # GitHub supplies the merged PR's branch on the production path.
            gh = tools / "gh"
            gh.write_text('#!/bin/sh\nprintf "%s\\n" "$TEST_MERGED_BRANCH"\n')
            gh.chmod(0o755)
            output = tools / "outputs"
            env = dict(os.environ, GITHUB_EVENT_NAME=event, GITHUB_HEAD_REF=branch,
                       TEST_MERGED_BRANCH=branch, GITHUB_OUTPUT=str(output),
                       GITHUB_STEP_SUMMARY=str(tools / "summary"), BEFORE=self.base,
                       GITHUB_SHA=self.git("rev-parse", "HEAD"), GITHUB_REPOSITORY="owner/repo",
                       PATH=scratch + os.pathsep + os.environ["PATH"])
            run = subprocess.run(["bash", ROOT / ".github/scripts/prepare-release.sh"],
                                 cwd=self.root, env=env, capture_output=True, text=True)
            self.assertEqual(run.returncode == 0, ok, run.stdout + run.stderr)
            return output.read_text() if ok else run.stderr

    def test_ordinary_and_setup_prs(self):
        (self.root / "README").touch()
        self.commit()
        self.assertIn("images=false\npublish=false", self.gate("feature"))
        (self.root / "Dockerfile").touch()
        self.commit()
        self.assertIn("images=true\npublish=false", self.gate("setup"))

    def test_publish_only_the_merged_release(self):
        self.release()
        self.assertIn("images=true\npublish=false", self.gate("release/v1.2.6"))
        self.assertIn("publish=true", self.gate("release/v1.2.6", "push"))
        self.gate("", "push", ok=False)
        self.gate("release/v1.2.7", ok=False)
        self.git("tag", "v1.2.6")
        self.assertIn("publish=true", self.gate("release/v1.2.6", "push"))
        self.git("tag", "-f", "v1.2.6", self.base)
        self.assertIn("different commit", self.gate("release/v1.2.6", "push", ok=False))

    def test_refuses_release_with_an_unreviewed_file(self):
        (self.root / "extra").touch()
        self.release()
        self.assertIn("only the release manifest", self.gate("release/v1.2.6", ok=False))


if __name__ == "__main__":
    unittest.main()
