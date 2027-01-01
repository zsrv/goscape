#!/usr/bin/env bash
# fetch-lock.sh <lock file> <folder>: fetch the commit that content.lock or
# engine.lock names into a folder. One that is there already is left alone,
# and is an error unless it is at that commit: it may be somebody's own.
set -euo pipefail

lock=${1:?usage: fetch-lock.sh <lock file> <folder>}
dir=${2:?usage: fetch-lock.sh <lock file> <folder>}
value() { sed -n "s/^$1[[:space:]]*=[[:space:]]*//p" "$lock"; }
repo=$(value repo)
commit=$(value commit)

if [ -e "$dir" ]; then
	if [ -e "$dir/.git" ] && [ "$(git -C "$dir" rev-parse HEAD)" = "$commit" ]; then
		echo "$dir is at $commit already"
		exit
	fi
	echo "$dir is there already and is not what $lock names; move it away first" >&2
	exit 1
fi
rm -rf "$dir.part"
mkdir -p "$dir.part"
git -C "$dir.part" init -q
git -C "$dir.part" fetch -q --depth 1 "https://github.com/$repo.git" "$commit"
git -C "$dir.part" -c advice.detachedHead=false checkout -q FETCH_HEAD
mv "$dir.part" "$dir"
echo "$dir is at $commit"
