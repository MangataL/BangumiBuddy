"""Exercise publishing against a bare Git repo and local OCI images. Requires regctl."""

import json
import os
import shutil
import subprocess
import tempfile
import unittest
from pathlib import Path
from unittest.mock import patch

import publish
from publish import run


RENDERER = Path(".agents/skills/release/scripts/release.py")
SOURCE = Path(__file__).resolve().parents[2] / RENDERER


class PublishTest(unittest.TestCase):
    def setUp(self):
        directory = tempfile.TemporaryDirectory()
        self.addCleanup(directory.cleanup)
        self.addCleanup(os.chdir, Path.cwd())
        os.chdir(directory.name)
        self.image = f"ocidir://{directory.name}/hub"
        self.store = f"ocidir://{directory.name}/candidate"
        self.baseline = "v1.2.5"
        self.version = "v1.9.0"
        self.latest = self.baseline
        self.releases = {}
        self.interrupt = None

        run("git", "init", "-q")
        run("git", "init", "--bare", "-q", "origin.git")
        run("git", "remote", "add", "origin", "origin.git")
        run("git", "config", "user.name", "test")
        run("git", "config", "user.email", "test@example.com")
        run("git", "-c", "commit.gpgsign=false", "commit", "--allow-empty", "-qm", "baseline")
        run("git", "push", "origin", f"HEAD:refs/tags/{self.baseline}")
        run("regctl", "image", "create", f"{self.image}:{self.baseline}", "--platform", "linux/amd64")
        run("regctl", "image", "copy", f"{self.image}:{self.baseline}", f"{self.image}:latest")

        RENDERER.parent.mkdir(parents=True)
        shutil.copyfile(SOURCE, RENDERER)
        publish.MANIFEST.parent.mkdir(parents=True)
        publish.MANIFEST.write_text(json.dumps([{"version": self.version, "fixes": ["修复字幕"]}]))
        run("git", "add", publish.MANIFEST)
        run("git", "-c", "commit.gpgsign=false", "commit", "-qm", self.version)
        self.revision = run("git", "rev-parse", "HEAD")
        for arch in ("amd64", "arm64"):
            src = f"ocidir://{directory.name}/built:{arch}"
            run("regctl", "image", "create", src, "--platform", f"linux/{arch}",
                "--label", f"org.opencontainers.image.revision={self.revision}",
                "--label", f"org.opencontainers.image.version={self.version}")
            folder = Path(f"image-{arch}")
            folder.mkdir()
            (folder / "payload").write_text(arch)
            run("regctl", "image", "mod", src, "--replace", "--layer-add", f"dir={folder}")
            run("regctl", "image", "export", src, folder / "image.tar", "--name", f"bangumi-buddy:ci-{arch}")

        gh = patch.object(publish, "run", self.command)
        gh.start()
        self.addCleanup(gh.stop)

    def command(self, *args, stdin=None):
        if self.interrupt and args[:len(self.interrupt)] == self.interrupt:
            raise subprocess.CalledProcessError(1, args)
        if args[0] != "gh":
            return run(*args, stdin=stdin)
        if args[1:3] == ("api", "graphql"):
            return json.dumps({"data": {"repository": {
                "latestRelease": {"tagName": self.latest}, "release": self.releases.get(self.version)
            }}})
        if args[1:3] == ("release", "create"):
            tag = args[3]
            self.assertNotIn(tag, self.releases)
            self.assertEqual(args[args.index("--target") + 1], self.revision)
            self.releases[tag] = {"isDraft": False, "isPrerelease": False, "description": stdin}
            if "--latest=true" in args:
                self.latest = tag
            return ""
        self.fail(f"unexpected GitHub write: {args}")

    def publish(self):
        publish.publish(self.version, self.revision, Path.cwd(), self.store, self.image)

    def test_retries_preserve_tested_images_and_notes(self):
        for failure in (("git", "push"), ("gh", "release", "create")):
            self.interrupt = failure
            with self.assertRaises(subprocess.CalledProcessError):
                self.publish()
            self.assertEqual(publish.digest(f"{self.image}:latest"), publish.digest(f"{self.image}:{self.baseline}"))
            self.assertEqual(self.latest, self.baseline)
        version_digest = publish.digest(f"{self.image}:{self.version}")
        self.interrupt = ("regctl", "image", "copy", f"{self.image}@{version_digest}", f"{self.image}:latest")
        with self.assertRaises(subprocess.CalledProcessError):
            self.publish()
        self.assertEqual(self.releases[self.version]["description"], "### 缺陷修复\n\n- 修复字幕\n")
        self.interrupt = None
        self.publish()
        self.publish()
        self.assertEqual(publish.digest(f"{self.image}:latest"), version_digest)
        self.assertEqual(self.latest, self.version)
        self.assertEqual(run("git", "ls-remote", "origin", f"refs/tags/{self.version}").split()[0], self.revision)
        for arch in ("amd64", "arm64"):
            ref = f"{self.image}:{self.version}"
            self.assertEqual(run("regctl", "image", "get-file", "--platform", f"linux/{arch}", ref, "payload"), arch)

    def test_older_release_cannot_move_either_latest(self):
        newer = "v1.10.0"
        self.latest = newer
        run("regctl", "image", "create", f"{self.image}:{newer}", "--platform", "linux/arm64")
        run("regctl", "image", "copy", f"{self.image}:{newer}", f"{self.image}:latest")
        self.publish()
        self.publish()
        self.assertIn(self.version, self.releases)
        self.assertEqual(self.latest, newer)
        self.assertEqual(publish.digest(f"{self.image}:latest"), publish.digest(f"{self.image}:{newer}"))

    def test_foreign_git_tag(self):
        run("git", "push", "origin", f"HEAD^:refs/tags/{self.version}")
        with self.assertRaisesRegex(ValueError, "Git tag"):
            self.publish()
        self.assertNotIn(self.version, run("regctl", "tag", "ls", self.image).splitlines())

    def test_foreign_image(self):
        run("regctl", "image", "copy", f"{self.image}:latest", f"{self.image}:{self.version}")
        with self.assertRaisesRegex(ValueError, "different image"):
            self.publish()
        self.assertEqual(run("git", "ls-remote", "origin", f"refs/tags/{self.version}"), "")
        self.assertEqual(publish.digest(f"{self.image}:{self.version}"), publish.digest(f"{self.image}:{self.baseline}"))

    def test_foreign_latest(self):
        run("regctl", "image", "create", f"{self.image}:latest", "--label", "foreign=yes")
        with self.assertRaisesRegex(ValueError, "released version"):
            self.publish()
        self.assertNotIn(self.version, run("regctl", "tag", "ls", self.image).splitlines())

    def test_wrong_artifact(self):
        shutil.copyfile("image-amd64/image.tar", "image-arm64/image.tar")
        with self.assertRaisesRegex(ValueError, "image-arm64"):
            self.publish()
        self.assertNotIn(self.version, run("regctl", "tag", "ls", self.image).splitlines())


if __name__ == "__main__":
    unittest.main()
