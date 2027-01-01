#!/usr/bin/env bash
# version.sh: what a build of this checkout is called. That is the tag of the
# release it is (rev291-v1.0.0), or else its branch and commit, with "-WIP"
# when it has changes that are not committed.
set -euo pipefail

wip=$(git diff --quiet HEAD -- || echo -WIP)
tag=$(git tag --points-at HEAD --list 'rev*-v*' --sort=-v:refname | sed -n 1p)
if [ -n "$tag" ] && [ -z "$wip" ]; then
	echo "$tag"
	exit
fi
branch=$(git rev-parse --abbrev-ref HEAD)
echo "${branch//\//-}-$(git rev-parse --short=7 HEAD)$wip"
