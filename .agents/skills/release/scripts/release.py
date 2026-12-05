#!/usr/bin/env python3
"""Deterministic helper for preparing and submitting BangumiBuddy release PRs."""

from __future__ import annotations

import argparse
import json
import re
import shutil
import subprocess
import sys
import tempfile
from dataclasses import dataclass
from pathlib import Path
from typing import Any

MANIFEST_REL = Path("backend/internal/upgrade/releases.json")
ALLOWED_KEYS = frozenset({"version", "features", "fixes", "breakingChanges"})
CHANGE_GROUPS: tuple[tuple[str, str], ...] = (
    ("features", "新的功能"),
    ("fixes", "缺陷修复"),
    ("breakingChanges", "破坏性变更"),
)

SEMVER_RE = re.compile(
    r"^v(?P<major>0|[1-9][0-9]*)\.(?P<minor>0|[1-9][0-9]*)\.(?P<patch>0|[1-9][0-9]*)"
    r"(?:-(?P<pre>[0-9A-Za-z-]+(?:\.[0-9A-Za-z-]+)*))?"
    r"(?:\+(?P<build>[0-9A-Za-z-]+(?:\.[0-9A-Za-z-]+)*))?$"
)
MD_LINK_RE = re.compile(r"\[[^\]]+\]\([^)]+\)")


class ReleaseError(RuntimeError):
    """Expected validation or git precondition failure."""


@dataclass(frozen=True)
class SemVer:
    raw: str
    major: int
    minor: int
    patch: int
    pre: tuple[str, ...]
    build: str

    @classmethod
    def parse(cls, value: str) -> "SemVer":
        if not isinstance(value, str):
            raise ReleaseError(f"version must be a string, got {type(value).__name__}")
        match = SEMVER_RE.fullmatch(value)
        if not match:
            raise ReleaseError(
                f"invalid canonical semver {value!r}; expected format like 'v1.2.6' or 'v1.2.6-rc.1'"
            )
        pre_raw = match.group("pre")
        pre_parts: tuple[str, ...] = ()
        if pre_raw is not None:
            parts = tuple(pre_raw.split("."))
            for part in parts:
                if part.isdigit() and len(part) > 1 and part.startswith("0"):
                    raise ReleaseError(
                        f"invalid semver prerelease identifier with leading zero in {value!r}"
                    )
            pre_parts = parts
        return cls(
            raw=value,
            major=int(match.group("major")),
            minor=int(match.group("minor")),
            patch=int(match.group("patch")),
            pre=pre_parts,
            build=match.group("build") or "",
        )

    def compare(self, other: "SemVer") -> int:
        lhs_core = (self.major, self.minor, self.patch)
        rhs_core = (other.major, other.minor, other.patch)
        if lhs_core != rhs_core:
            return -1 if lhs_core < rhs_core else 1
        if not self.pre and not other.pre:
            return 0
        if not self.pre:
            return 1
        if not other.pre:
            return -1
        for left, right in zip(self.pre, other.pre):
            if left == right:
                continue
            left_num = left.isdigit()
            right_num = right.isdigit()
            if left_num and right_num:
                return -1 if int(left) < int(right) else 1
            if left_num != right_num:
                return -1 if left_num else 1
            return -1 if left < right else 1
        if len(self.pre) == len(other.pre):
            return 0
        return -1 if len(self.pre) < len(other.pre) else 1

    def __lt__(self, other: "SemVer") -> bool:
        return self.compare(other) < 0

    def next_versions(self) -> dict[str, str]:
        return {
            "patch": f"v{self.major}.{self.minor}.{self.patch + 1}",
            "minor": f"v{self.major}.{self.minor + 1}.0",
            "major": f"v{self.major + 1}.0.0",
        }


def run(
    cmd: list[str],
    *,
    cwd: Path,
    check: bool = True,
    input_text: str | None = None,
) -> subprocess.CompletedProcess[str]:
    proc = subprocess.run(
        cmd,
        cwd=str(cwd),
        text=True,
        input=input_text,
        capture_output=True,
    )
    if check and proc.returncode != 0:
        detail = (proc.stderr or proc.stdout).strip()
        raise ReleaseError(f"command failed ({' '.join(cmd)}): {detail}")
    return proc


def repo_root(start: Path | None = None) -> Path:
    cwd = start or Path.cwd()
    out = run(["git", "rev-parse", "--show-toplevel"], cwd=cwd).stdout.strip()
    return Path(out)


def parse_github_repo(remote_url: str) -> str | None:
    url = remote_url.strip()
    patterns = (
        r"^https?://github\.com/([^/]+/[^/]+?)(?:\.git)?/?$",
        r"^git@github\.com:([^/]+/[^/]+?)(?:\.git)?$",
        r"^ssh://git@github\.com/([^/]+/[^/]+?)(?:\.git)?$",
    )
    for pattern in patterns:
        match = re.match(pattern, url)
        if match:
            return match.group(1)
    return None


def github_repo(root: Path) -> str | None:
    proc = run(["git", "remote", "get-url", "origin"], cwd=root, check=False)
    if proc.returncode != 0:
        return None
    return parse_github_repo(proc.stdout)


def fetch_origin(root: Path, base_branch: str) -> None:
    run(
        [
            "git",
            "fetch",
            "origin",
            f"+refs/heads/{base_branch}:refs/remotes/origin/{base_branch}",
            "--tags",
            "--prune",
        ],
        cwd=root,
    )


def list_semver_tags(root: Path, *, use_remote: bool) -> list[SemVer]:
    tags: list[str] = []
    if use_remote:
        proc = run(
            ["git", "ls-remote", "--refs", "--tags", "origin", "refs/tags/v*"],
            cwd=root,
        )
        for line in proc.stdout.splitlines():
            parts = line.split("\t", 1)
            if len(parts) == 2 and parts[1].startswith("refs/tags/"):
                tags.append(parts[1][len("refs/tags/") :])
    else:
        proc = run(["git", "tag", "--list", "v*"], cwd=root)
        tags = [line.strip() for line in proc.stdout.splitlines() if line.strip()]

    parsed: list[SemVer] = []
    for tag in tags:
        try:
            parsed.append(SemVer.parse(tag))
        except ReleaseError:
            continue
    parsed.sort()
    return parsed


def remote_branch_exists(root: Path, branch: str, *, use_remote: bool) -> bool:
    if use_remote:
        proc = run(
            ["git", "ls-remote", "--heads", "origin", f"refs/heads/{branch}"],
            cwd=root,
        )
        return bool(proc.stdout.strip())
    proc = run(
        ["git", "rev-parse", "--verify", "--quiet", f"refs/remotes/origin/{branch}"],
        cwd=root,
        check=False,
    )
    return proc.returncode == 0


def normalize_entry(raw: Any) -> dict[str, Any]:
    if not isinstance(raw, dict):
        raise ReleaseError("release entry must be a JSON object")
    unknown = sorted(set(raw.keys()) - ALLOWED_KEYS)
    if unknown:
        raise ReleaseError(f"unknown release entry keys: {', '.join(unknown)}")
    version = raw.get("version")
    SemVer.parse(version)

    normalized: dict[str, Any] = {"version": version}
    total_items = 0
    for field, _ in CHANGE_GROUPS:
        if field not in raw or raw[field] is None:
            continue
        items = raw[field]
        if not isinstance(items, list):
            raise ReleaseError(f"{version}: field {field!r} must be a list of strings")
        cleaned: list[str] = []
        seen: set[str] = set()
        for item in items:
            if not isinstance(item, str):
                raise ReleaseError(f"{version}: {field} items must be strings")
            text = item.strip()
            if not text:
                raise ReleaseError(f"{version}: {field} contains an empty string")
            if "`" in text or "**" in text or MD_LINK_RE.search(text):
                raise ReleaseError(
                    f"{version}: {field} item contains Markdown syntax that renders literally in the WebUI: {text!r}"
                )
            if text.startswith(("- ", "* ")):
                raise ReleaseError(
                    f"{version}: {field} item must not start with a bullet prefix: {text!r}"
                )
            if text in seen:
                raise ReleaseError(
                    f"{version}: duplicate item in {field} (breaks React key in version-updates.tsx): {text!r}"
                )
            seen.add(text)
            cleaned.append(text)
        if cleaned:
            normalized[field] = cleaned
            total_items += len(cleaned)
    if total_items == 0:
        raise ReleaseError(
            f"{version}: release entry must contain at least one item across features, fixes, or breakingChanges"
        )
    return normalized


def validate_manifest_data(
    entries: Any,
    *,
    base_entries: list[dict[str, Any]] | None = None,
    existing_tags: set[str] | None = None,
    latest_tag: SemVer | None = None,
    allow_existing_tag: bool = False,
) -> list[dict[str, Any]]:
    if not isinstance(entries, list) or not entries:
        raise ReleaseError("release manifest must be a non-empty JSON array")
    normalized = [normalize_entry(item) for item in entries]
    versions = [SemVer.parse(item["version"]) for item in normalized]

    for idx in range(1, len(versions)):
        if versions[idx - 1].compare(versions[idx]) <= 0:
            raise ReleaseError(
                f"release versions must be strictly newest first: {versions[idx - 1].raw} before {versions[idx].raw}"
            )

    top = versions[0]
    if existing_tags is not None and not allow_existing_tag and top.raw in existing_tags:
        raise ReleaseError(f"version {top.raw} already exists as a git tag on origin")
    if latest_tag is not None and not allow_existing_tag and top.compare(latest_tag) <= 0:
        raise ReleaseError(
            f"new version {top.raw} must be strictly higher than latest tag {latest_tag.raw}"
        )

    if base_entries is not None:
        base_normalized = [normalize_entry(item) for item in base_entries]
        if len(normalized) != len(base_normalized) + 1 or normalized[1:] != base_normalized:
            raise ReleaseError(
                "release manifest must prepend exactly one new entry and keep all previous base entries untouched"
            )

    return normalized


def read_json_file(path: Path) -> Any:
    try:
        return json.loads(path.read_text(encoding="utf-8"))
    except FileNotFoundError as exc:
        raise ReleaseError(f"file not found: {path}") from exc
    except json.JSONDecodeError as exc:
        raise ReleaseError(f"invalid JSON in {path}: {exc}") from exc


def read_entry_input(spec: str) -> dict[str, Any]:
    if spec == "-":
        raw_text = sys.stdin.read()
        try:
            data = json.loads(raw_text)
        except json.JSONDecodeError as exc:
            raise ReleaseError(f"invalid JSON on stdin: {exc}") from exc
    else:
        data = read_json_file(Path(spec))
    return normalize_entry(data)


def read_manifest_from_git(root: Path, rev: str) -> list[dict[str, Any]]:
    proc = run(["git", "show", f"{rev}:{MANIFEST_REL.as_posix()}"], cwd=root)
    try:
        data = json.loads(proc.stdout)
    except json.JSONDecodeError as exc:
        raise ReleaseError(f"invalid JSON in {rev}:{MANIFEST_REL}: {exc}") from exc
    if not isinstance(data, list) or not data:
        raise ReleaseError(f"{rev}:{MANIFEST_REL} must be a non-empty JSON array")
    return [normalize_entry(item) for item in data]


def write_manifest(path: Path, entries: list[dict[str, Any]]) -> None:
    content = json.dumps(entries, ensure_ascii=False, indent=2) + "\n"
    path.write_text(content, encoding="utf-8")


def list_open_release_prs(root: Path) -> list[dict[str, Any]]:
    if shutil.which("gh") is None:
        return []
    proc = run(
        [
            "gh",
            "pr",
            "list",
            "--state",
            "open",
            "--json",
            "number,title,headRefName,url",
        ],
        cwd=root,
        check=False,
    )
    if proc.returncode != 0:
        return []
    try:
        prs = json.loads(proc.stdout)
    except json.JSONDecodeError:
        return []
    return [pr for pr in prs if str(pr.get("headRefName", "")).startswith("release/")]


def collect_commits(root: Path, base_ref: str, since_tag: str | None) -> list[dict[str, Any]]:
    rev_range = f"{since_tag}..{base_ref}" if since_tag else base_ref
    fmt = "%H%x1f%h%x1f%s%x1f%b%x1e"
    proc = run(["git", "log", "--no-merges", f"--format={fmt}", rev_range], cwd=root)
    commits: list[dict[str, Any]] = []
    for record in proc.stdout.split("\x1e"):
        record = record.strip("\n")
        if not record:
            continue
        parts = record.split("\x1f")
        if len(parts) < 4:
            continue
        full_hash, short_hash, subject, body = parts[:4]
        stat_proc = run(
            ["git", "show", "--stat", "--format=", full_hash],
            cwd=root,
            check=False,
        )
        stat_lines = [line.strip() for line in stat_proc.stdout.splitlines() if line.strip()]
        commits.append(
            {
                "hash": full_hash,
                "shortHash": short_hash,
                "subject": subject.strip(),
                "body": body.strip(),
                "statSummary": stat_lines[-1] if stat_lines else "",
            }
        )
    return commits


def render_release_notes(entry: dict[str, Any]) -> str:
    sections: list[str] = []
    for field, title in CHANGE_GROUPS:
        items = entry.get(field)
        if not items:
            continue
        lines = [f"### {title}", ""] + [f"- {item}" for item in items]
        sections.append("\n".join(lines))
    return "\n\n".join(sections)


def render_pr_body(
    entry: dict[str, Any],
    *,
    repo_slug: str | None,
    prev_tag: str | None,
    base_sha: str | None,
    base_ref: str,
    omitted_text: str | None,
) -> str:
    version = entry["version"]
    notes = render_release_notes(entry)
    scope_lines: list[str] = []
    if prev_tag and base_sha:
        short_sha = base_sha[:7]
        if repo_slug:
            compare_url = f"https://github.com/{repo_slug}/compare/{prev_tag}...{short_sha}"
            scope_lines.append(f"- 变更范围：[`{prev_tag}...{short_sha}`]({compare_url})")
        else:
            scope_lines.append(f"- 变更范围：`{prev_tag}...{short_sha}`")
    elif base_sha:
        scope_lines.append(f"- 目标提交：`{base_sha[:7]}`")
    scope_lines.append(f"- 仅更新 `{MANIFEST_REL.as_posix()}`，保留历史条目不变。")

    sections = [
        "## Why",
        "",
        f"准备 `{version}` 的应用内更新说明与发布清单。合并本 PR 后由发布流程基于该版本执行构建、打标签与发布。",
        "",
        f"## Release Notes ({version})",
        "",
        notes,
        "",
        "## Scope",
        "",
        "\n".join(scope_lines),
    ]

    if omitted_text and omitted_text.strip():
        sections.extend(
            [
                "",
                "### 未纳入用户更新说明的提交",
                "",
                omitted_text.strip(),
            ]
        )

    sections.extend(
        [
            "",
            "## Verification",
            "",
            f"- `python3 .agents/skills/release/scripts/release.py validate --base {base_ref}`",
            "- `cd backend && go test ./internal/upgrade`",
        ]
    )
    return "\n".join(sections) + "\n"


def base_branch_name(base_ref: str) -> str:
    if base_ref.startswith("origin/"):
        return base_ref[len("origin/") :]
    return base_ref


def cmd_inspect(args: argparse.Namespace) -> int:
    root = repo_root()
    base_branch = base_branch_name(args.base)
    if not args.no_fetch:
        fetch_origin(root, base_branch)

    tags = list_semver_tags(root, use_remote=not args.no_fetch)
    latest = tags[-1] if tags else None
    base_sha = run(["git", "rev-parse", args.base], cwd=root).stdout.strip()
    base_manifest = read_manifest_from_git(root, args.base)
    manifest_top = base_manifest[0]["version"]
    commits = collect_commits(root, args.base, latest.raw if latest else None)
    open_prs = [] if args.no_fetch else list_open_release_prs(root)

    payload: dict[str, Any] = {
        "repo": github_repo(root),
        "baseRef": args.base,
        "baseSha": base_sha,
        "latestTag": latest.raw if latest else None,
        "manifestTopVersion": manifest_top,
        "baselineMatchesLatestTag": latest is not None and manifest_top == latest.raw,
        "nextVersions": latest.next_versions() if latest else {"patch": "v0.1.0", "minor": "v0.1.0", "major": "v1.0.0"},
        "commitCount": len(commits),
        "commits": commits,
        "openReleasePRs": open_prs,
    }
    if not payload["baselineMatchesLatestTag"]:
        payload["warning"] = (
            f"{args.base}:{MANIFEST_REL.as_posix()} top version ({manifest_top}) "
            f"does not match latest tag ({latest.raw if latest else 'none'})."
        )

    if args.format == "json":
        print(json.dumps(payload, ensure_ascii=False, indent=2))
    else:
        print(f"# Release Inspect ({args.base} @ {base_sha[:7]})")
        print(f"- Latest tag: {payload['latestTag'] or 'none'}")
        print(f"- Manifest top: {manifest_top}")
        if "warning" in payload:
            print(f"- WARNING: {payload['warning']}")
        nxt = payload["nextVersions"]
        print(f"- Next versions: patch={nxt['patch']}, minor={nxt['minor']}, major={nxt['major']}")
        print(f"- Commits since latest tag: {payload['commitCount']}")
        if open_prs:
            print("- Open release PRs:")
            for pr in open_prs:
                print(f"  - #{pr['number']} {pr['title']} ({pr['headRefName']}) {pr['url']}")
        print("\n## Commits\n")
        for commit in commits:
            stat = f" [{commit['statSummary']}]" if commit["statSummary"] else ""
            print(f"- `{commit['shortHash']}` {commit['subject']}{stat}")
    return 0


def cmd_apply(args: argparse.Namespace) -> int:
    manifest_path = Path(args.manifest)
    existing = [normalize_entry(item) for item in read_json_file(manifest_path)]
    entry = read_entry_input(args.entry)
    new_ver = SemVer.parse(entry["version"])

    if args.replace_top:
        if existing and existing[0]["version"] == entry["version"]:
            updated = [entry, *existing[1:]]
        else:
            updated = [entry, *existing]
    else:
        updated = [entry, *existing]

    latest_tag = SemVer.parse(args.latest_tag) if args.latest_tag else None
    validated = validate_manifest_data(updated, latest_tag=latest_tag)
    write_manifest(manifest_path, validated)
    print(f"Updated {manifest_path} with {new_ver.raw}")
    return 0


def cmd_validate(args: argparse.Namespace) -> int:
    root = repo_root()
    manifest_path = Path(args.manifest)
    if not manifest_path.is_absolute():
        manifest_path = root / manifest_path

    base_entries = None
    existing_tags: set[str] | None = None
    latest_tag: SemVer | None = None

    if args.base:
        base_branch = base_branch_name(args.base)
        if not args.no_fetch:
            fetch_origin(root, base_branch)
        base_entries = read_manifest_from_git(root, args.base)
        tags = list_semver_tags(root, use_remote=not args.no_fetch)
        existing_tags = {tag.raw for tag in tags}
        latest_tag = tags[-1] if tags else None

    entries = read_json_file(manifest_path)
    validated = validate_manifest_data(
        entries,
        base_entries=base_entries,
        existing_tags=existing_tags,
        latest_tag=latest_tag,
        allow_existing_tag=args.allow_existing_tag,
    )
    print(f"OK: {validated[0]['version']} ({len(validated)} manifest entries valid)")
    return 0


def cmd_render(args: argparse.Namespace) -> int:
    root = repo_root()
    manifest_path = Path(args.manifest)
    if not manifest_path.is_absolute():
        manifest_path = root / manifest_path
    entries = validate_manifest_data(read_json_file(manifest_path))
    entry = entries[0]

    if args.format == "release-notes":
        print(render_release_notes(entry))
        return 0

    omitted_text = Path(args.omitted).read_text(encoding="utf-8") if args.omitted else None
    base_sha = args.base_sha
    if not base_sha and args.base:
        proc = run(["git", "rev-parse", args.base], cwd=root, check=False)
        if proc.returncode == 0:
            base_sha = proc.stdout.strip()
    print(
        render_pr_body(
            entry,
            repo_slug=github_repo(root),
            prev_tag=args.prev_tag,
            base_sha=base_sha,
            base_ref=args.base,
            omitted_text=omitted_text,
        ),
        end="",
    )
    return 0


def find_open_pr_for_branch(root: Path, branch: str) -> dict[str, Any] | None:
    proc = run(
        [
            "gh",
            "pr",
            "list",
            "--state",
            "open",
            "--head",
            branch,
            "--json",
            "number,url,title,headRefName",
        ],
        cwd=root,
    )
    prs = json.loads(proc.stdout)
    return prs[0] if prs else None


def cmd_submit(args: argparse.Namespace) -> int:
    root = repo_root()
    entry = read_entry_input(args.entry)
    version = entry["version"]
    target_version = SemVer.parse(version)
    if target_version.pre or target_version.build:
        raise ReleaseError("release PRs require a stable vX.Y.Z version")
    branch = f"release/{version}"
    base_branch = base_branch_name(args.base)

    if not args.dry_run and shutil.which("gh") is None:
        raise ReleaseError("gh CLI is required to open or update a release PR")

    if not args.no_fetch:
        fetch_origin(root, base_branch)

    tags = list_semver_tags(root, use_remote=not args.no_fetch)
    existing_tags = {tag.raw for tag in tags}
    latest_tag = tags[-1] if tags else None

    if version in existing_tags:
        raise ReleaseError(f"version {version} already exists as a git tag on origin")
    if latest_tag is not None and target_version.compare(latest_tag) <= 0:
        raise ReleaseError(
            f"version {version} must be strictly higher than latest tag {latest_tag.raw}"
        )

    base_entries = read_manifest_from_git(root, args.base)
    base_sha = run(["git", "rev-parse", args.base], cwd=root).stdout.strip()
    if latest_tag is not None and base_entries[0]["version"] != latest_tag.raw:
        raise ReleaseError(
            f"{args.base}:{MANIFEST_REL.as_posix()} top version is {base_entries[0]['version']}, "
            f"expected latest tag {latest_tag.raw}. Sync the release manifest baseline on {base_branch} first."
        )

    has_remote_branch = remote_branch_exists(root, branch, use_remote=not args.no_fetch)
    existing_pr = None
    start_ref = args.base
    if has_remote_branch:
        if not args.dry_run:
            existing_pr = find_open_pr_for_branch(root, branch)
            if existing_pr is None:
                raise ReleaseError(
                    f"remote branch origin/{branch} already exists without an open PR; "
                    f"inspect or delete the stale remote branch before submitting"
                )
        if not args.no_fetch:
            run(
                [
                    "git",
                    "fetch",
                    "origin",
                    f"+refs/heads/{branch}:refs/remotes/origin/{branch}",
                ],
                cwd=root,
            )
        start_ref = f"origin/{branch}"

    omitted_text = Path(args.omitted).read_text(encoding="utf-8") if args.omitted else None
    pr_title = f"release: {version}"
    pr_body = render_pr_body(
        entry,
        repo_slug=github_repo(root),
        prev_tag=latest_tag.raw if latest_tag else None,
        base_sha=base_sha,
        base_ref=args.base,
        omitted_text=omitted_text,
    )

    tmpdir = Path(tempfile.mkdtemp(prefix=f"bb-release-{version}-"))
    worktree_added = False
    try:
        run(["git", "worktree", "add", "--detach", str(tmpdir), start_ref], cwd=root)
        worktree_added = True

        manifest_path = tmpdir / MANIFEST_REL
        current_entries = [normalize_entry(item) for item in read_json_file(manifest_path)]
        if current_entries and current_entries[0]["version"] == version:
            updated_entries = [entry, *current_entries[1:]]
        else:
            updated_entries = [entry, *current_entries]

        validated = validate_manifest_data(
            updated_entries,
            base_entries=base_entries,
            existing_tags=existing_tags,
            latest_tag=latest_tag,
        )
        write_manifest(manifest_path, validated)

        if not args.skip_go_test:
            run(["go", "test", "./internal/upgrade"], cwd=tmpdir / "backend")

        diff_out = run(["git", "diff", "--", MANIFEST_REL.as_posix()], cwd=tmpdir).stdout

        if args.dry_run:
            result = {
                "action": "dry_run",
                "version": version,
                "branch": branch,
                "baseRef": args.base,
                "baseSha": base_sha,
                "title": pr_title,
                "diff": diff_out,
                "prBody": pr_body,
            }
            print(json.dumps(result, ensure_ascii=False, indent=2))
            return 0

        if diff_out.strip():
            run(["git", "add", "--", MANIFEST_REL.as_posix()], cwd=tmpdir)
            run(["git", "commit", "-m", pr_title], cwd=tmpdir)
            run(["git", "push", "origin", f"HEAD:refs/heads/{branch}"], cwd=tmpdir)

        commit_sha = run(["git", "rev-parse", "HEAD"], cwd=tmpdir).stdout.strip()
        body_file = tmpdir / ".release-pr-body.md"
        body_file.write_text(pr_body, encoding="utf-8")

        if existing_pr is not None:
            run(
                [
                    "gh",
                    "pr",
                    "edit",
                    str(existing_pr["number"]),
                    "--title",
                    pr_title,
                    "--body-file",
                    str(body_file),
                ],
                cwd=root,
            )
            action = "updated"
            pr_url = existing_pr["url"]
        else:
            proc = run(
                [
                    "gh",
                    "pr",
                    "create",
                    "--base",
                    base_branch,
                    "--head",
                    branch,
                    "--title",
                    pr_title,
                    "--body-file",
                    str(body_file),
                ],
                cwd=root,
            )
            action = "created"
            pr_url = proc.stdout.strip().splitlines()[-1]

        print(
            json.dumps(
                {
                    "action": action,
                    "version": version,
                    "branch": branch,
                    "commit": commit_sha,
                    "prUrl": pr_url,
                },
                ensure_ascii=False,
                indent=2,
            )
        )
        return 0
    finally:
        if worktree_added:
            run(["git", "worktree", "remove", "--force", str(tmpdir)], cwd=root, check=False)
        if tmpdir.exists():
            shutil.rmtree(tmpdir, ignore_errors=True)
        run(["git", "worktree", "prune"], cwd=root, check=False)


def build_parser() -> argparse.ArgumentParser:
    parser = argparse.ArgumentParser(description="Prepare and submit BangumiBuddy release PRs.")
    sub = parser.add_subparsers(dest="command", required=True)

    p_inspect = sub.add_parser("inspect", help="Collect commits and version state since latest tag.")
    p_inspect.add_argument("--base", default="origin/main", help="Base ref to release from.")
    p_inspect.add_argument("--no-fetch", action="store_true", help="Skip git fetch and gh queries.")
    p_inspect.add_argument("--format", choices=("json", "markdown"), default="markdown")
    p_inspect.set_defaults(func=cmd_inspect)

    p_apply = sub.add_parser("apply", help="Prepend or update a release entry in releases.json.")
    p_apply.add_argument("--entry", required=True, help="JSON file for the release entry, or '-' for stdin.")
    p_apply.add_argument("--manifest", default=MANIFEST_REL.as_posix())
    p_apply.add_argument("--replace-top", action="store_true", help="Replace top entry if version matches.")
    p_apply.add_argument("--latest-tag", help="Optional latest released tag for ordering check.")
    p_apply.set_defaults(func=cmd_apply)

    p_validate = sub.add_parser("validate", help="Validate releases.json schema, order, history, and tag uniqueness.")
    p_validate.add_argument("--manifest", default=MANIFEST_REL.as_posix())
    p_validate.add_argument("--base", help="Base git ref to compare history against (e.g. origin/main).")
    p_validate.add_argument("--no-fetch", action="store_true")
    p_validate.add_argument("--allow-existing-tag", action="store_true")
    p_validate.set_defaults(func=cmd_validate)

    p_render = sub.add_parser("render", help="Render release notes or PR body from top manifest entry.")
    p_render.add_argument("--manifest", default=MANIFEST_REL.as_posix())
    p_render.add_argument("--format", choices=("release-notes", "pr-body"), default="pr-body")
    p_render.add_argument("--base", default="origin/main")
    p_render.add_argument("--base-sha")
    p_render.add_argument("--prev-tag")
    p_render.add_argument("--omitted", help="Optional Markdown file listing omitted internal commits.")
    p_render.set_defaults(func=cmd_render)

    p_submit = sub.add_parser("submit", help="Create or update a release/vX.Y.Z PR from an isolated worktree.")
    p_submit.add_argument("--entry", required=True, help="JSON file for the release entry, or '-' for stdin.")
    p_submit.add_argument("--base", default="origin/main", help="Base ref to release from.")
    p_submit.add_argument("--omitted", help="Optional Markdown file listing omitted internal commits.")
    p_submit.add_argument("--dry-run", action="store_true", help="Validate, run tests, and print diff/PR body without pushing.")
    p_submit.add_argument("--no-fetch", action="store_true")
    p_submit.add_argument("--skip-go-test", action="store_true", help="Skip go test (for non-Go test fixtures).")
    p_submit.set_defaults(func=cmd_submit)

    return parser


def main(argv: list[str] | None = None) -> int:
    parser = build_parser()
    args = parser.parse_args(argv)
    try:
        return args.func(args)
    except ReleaseError as exc:
        print(f"error: {exc}", file=sys.stderr)
        return 1


if __name__ == "__main__":
    raise SystemExit(main())
