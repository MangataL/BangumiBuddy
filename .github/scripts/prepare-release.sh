#!/usr/bin/env bash
set -euo pipefail

manifest=backend/internal/upgrade/releases.json
helper=.agents/skills/release/scripts/release.py
python3 "$helper" validate
version=$(jq -er '.[0].version' "$manifest")
images=false
publish=false

if [[ $GITHUB_EVENT_NAME == pull_request ]]; then
  # Checkout is GitHub's test merge. Its first parent is the actual base tested.
  base=HEAD^1
  branch=$GITHUB_HEAD_REF
  if ! git diff --quiet "$base" HEAD -- Dockerfile .dockerignore .github .agents/skills/release; then
    images=true
  fi
else
  base=$BEFORE
  # A push provides both sides of the merge for squash, rebase and merge commits.
  # A direct push has no matching merged PR and cannot authorize a publication.
  branch=$(gh api --paginate "repos/$GITHUB_REPOSITORY/commits/$GITHUB_SHA/pulls" \
    --jq ".[] | select(.merged_at and .merge_commit_sha == \"$GITHUB_SHA\" and .base.ref == \"main\" and .head.repo.full_name == \"$GITHUB_REPOSITORY\") | .head.ref")
fi

if [[ $branch == release/* ]]; then
  [[ $version =~ ^v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$ && $branch == "release/$version" ]] || {
    echo 'Release branch must match the stable manifest version (release/vX.Y.Z).' >&2
    exit 1
  }
  [[ $(git diff --name-only "$base" HEAD) == "$manifest" ]] || {
    echo 'A release PR must change only the release manifest.' >&2
    exit 1
  }
  set -- --base "$base" --no-fetch
  if [[ $GITHUB_EVENT_NAME == push ]]; then
    # The tagging step may already have succeeded on a previous run.
    if git show-ref --verify --quiet "refs/tags/$version"; then
      [[ $(git rev-parse "refs/tags/$version^{commit}") == "$GITHUB_SHA" ]] || {
        echo "Tag $version belongs to a different commit." >&2
        exit 1
      }
      set -- "$@" --allow-existing-tag
    fi
    publish=true
  fi
  python3 "$helper" validate "$@"
  python3 "$helper" render --format release-notes >> "$GITHUB_STEP_SUMMARY"
  images=true
elif ! git diff --quiet "$base" HEAD -- "$manifest" && ! git show-ref --verify --quiet "refs/tags/$version"; then
  echo "A new version requires a merged release/$version PR for publication." >&2
  exit 1
fi

printf 'version=%s\nimages=%s\npublish=%s\n' "$version" "$images" "$publish" >> "$GITHUB_OUTPUT"
