#!/usr/bin/env bash
# release.sh <tag> <file>...: make the release of a tag on GitHub, with gh.
#
# GitHub knows one list of releases, and here seven revisions share it. So two
# things are worked out rather than left to GitHub: the notes begin at the last
# release of the same revision, and "Latest" stays with the newest revision,
# whichever was released last. With RELEASE_DRY_RUN=1 it only says what it
# would do.
set -euo pipefail

tag=${1:?usage: release.sh <tag> <file>...}
shift
revision=${tag%%-v*}
args=(--verify-tag --title "$tag" --generate-notes)

released=$(gh release list --limit 1000 --exclude-drafts --exclude-pre-releases --json tagName --jq '.[].tagName')
# sort -V: rev245.2 comes after rev244, and v1.10.0 after v1.9.0.
previous=$(grep "^$revision-v" <<<"$released" | grep -vx "$tag" | sort -V | tail -1 || true)
if [ -n "$previous" ]; then
	args+=(--notes-start-tag "$previous")
fi

newest=$(printf '%s\n' "$released" "$tag" | sed -n 's/^\(rev[0-9.]*\)-v.*/\1/p' | sort -V | tail -1)
if [[ "$tag" == *-v*-* ]]; then
	args+=(--prerelease --latest=false)
elif [ "$revision" = "$newest" ]; then
	args+=(--latest)
else
	args+=(--latest=false)
fi

if [ "${RELEASE_DRY_RUN:-}" = 1 ]; then
	echo gh release create "$tag" "${args[@]}" "$@"
	exit
fi
gh release create "$tag" "${args[@]}" "$@"
