"""Publish the tested archives from one merged release PR."""

import argparse
import json
import re
import subprocess
import sys
import tempfile
from pathlib import Path


IMAGE = "docker.io/mangatal/bangumi-buddy"
MANIFEST = Path("backend/internal/upgrade/releases.json")
STABLE = re.compile(r"v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)")
RELEASE_QUERY = """
query($owner: String!, $repo: String!, $tag: String!) {
  repository(owner: $owner, name: $repo) {
    release(tagName: $tag) { isDraft isPrerelease description }
    latestRelease { tagName }
  }
}
"""


def run(*args, stdin=None):
    result = subprocess.run(args, input=stdin, text=True, stdout=subprocess.PIPE, check=True)
    return result.stdout.strip()


def digest(ref):
    return run("regctl", "image", "digest", ref)


def assemble(artifacts, store, version, revision):
    members = []
    for arch in ("amd64", "arm64"):
        local = f"{store}:{arch}"
        run("regctl", "image", "import", local, artifacts / f"image-{arch}" / "image.tar")
        member = run("regctl", "image", "digest", "--platform", f"linux/{arch}", local)
        config = json.loads(run("regctl", "image", "inspect", "--format", "raw-body", f"{store}@{member}"))
        if (config["os"], config["architecture"]) != ("linux", arch):
            raise ValueError(f"image-{arch} does not contain a linux/{arch} image")
        labels = config["config"].get("Labels", {})
        for key, expected in (("version", version), ("revision", revision)):
            if labels.get(f"org.opencontainers.image.{key}") != expected:
                raise ValueError(f"image-{arch} does not have the expected {key} {expected}")
        members.extend(("--digest", member))
    index = f"{store}:release"
    run("regctl", "index", "create", index, *members)
    return digest(index)


def publish(version, revision, artifacts, store, image=IMAGE):
    if not STABLE.fullmatch(version) or not re.fullmatch(r"[0-9a-f]{40}", revision):
        raise ValueError("expected a stable vX.Y.Z and a full merge commit SHA")
    if run("git", "rev-parse", "HEAD") != revision:
        raise ValueError("checked-out revision does not match the merged commit")
    if json.loads(MANIFEST.read_text())[0]["version"] != version:
        raise ValueError("release manifest does not match the requested version")
    notes = run(sys.executable, ".agents/skills/release/scripts/release.py", "render", "--format", "release-notes")
    index = assemble(artifacts, store, version, revision)

    refs = run("git", "ls-remote", "--tags", "origin", "refs/tags/v*")
    tags = {ref.removeprefix("refs/tags/"): sha for sha, ref in (line.split() for line in refs.splitlines())}
    target = tags.get(f"{version}^{{}}", tags.get(version))
    if target is not None and target != revision:
        raise ValueError(f"Git tag {version} already points to {target}")

    image_tags = set(run("regctl", "tag", "ls", image).splitlines())
    version_image = f"{image}:{version}"
    if version in image_tags and digest(version_image) != index:
        raise ValueError(f"{version_image} already points to a different image")

    response = run(
        "gh", "api", "graphql", "-f", f"query={RELEASE_QUERY}",
        "-F", "owner={owner}", "-F", "repo={repo}", "-f", f"tag={version}",
    )
    state = json.loads(response)["data"]["repository"]
    release = state["release"]
    if release and (
        not target or release["isDraft"] or release["isPrerelease"]
        or release["description"].splitlines() != notes.splitlines()
    ):
        raise ValueError(f"GitHub Release {version} conflicts with this release")

    latest_release = (state["latestRelease"] or {}).get("tagName")
    if latest_release and not STABLE.fullmatch(latest_release):
        raise ValueError(f"cannot order latest GitHub Release {latest_release!r}")
    observed = {*tags, *image_tags, version, latest_release}
    versions = sorted(
        (v for v in observed if v and STABLE.fullmatch(v)),
        key=lambda v: tuple(map(int, v[1:].split("."))), reverse=True,
    )
    promote = version == versions[0]
    latest_image = f"{image}:latest"
    previous = None
    if promote and "latest" in image_tags:
        previous = digest(latest_image)
        if previous != index and not any(
            digest(f"{image}:{v}") == previous for v in versions if v in image_tags and v in tags
        ):
            raise ValueError(f"{latest_image} does not match a released version")

    if version not in image_tags:
        run("regctl", "image", "copy", f"{store}@{index}", version_image)
        if digest(version_image) != index:
            raise ValueError(f"{version_image} does not point to the uploaded index")
    if not target:
        run("git", "push", "origin", f"{revision}:refs/tags/{version}")
    if not release:
        run(
            "gh", "release", "create", version, "--verify-tag", "--target", revision, "--title", version,
            "--notes-file", "-", f"--latest={str(promote).lower()}", stdin=notes + "\n",
        )
    elif promote and latest_release != version:
        run("gh", "release", "edit", version, "--latest")
    if promote and previous != index:
        run("regctl", "image", "copy", f"{image}@{index}", latest_image)
    print(f"Published {version} at {revision} ({index})" + (" as latest" if promote else ""))


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("version")
    parser.add_argument("revision")
    parser.add_argument("archives", type=Path)
    parser.add_argument("--verify-only", action="store_true", help="Assemble the local index without publishing")
    args = parser.parse_args()
    with tempfile.TemporaryDirectory() as temp:
        store = f"ocidir://{temp}/images"
        if args.verify_only:
            print(assemble(args.archives, store, args.version, args.revision))
        else:
            publish(args.version, args.revision, args.archives, store)
