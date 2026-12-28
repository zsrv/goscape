#!/usr/bin/env bash
# breaking.sh <base commit> <oasdiff command> — compares every API document
# (modules/*/openapi.yaml) with what it was at the base commit, and fails on a
# change that breaks software written for it: a field that is gone or renamed,
# a parameter that has become required, and the like.
#
# What an API may do instead: add, and leave what is there. Something that has
# to go is marked deprecated first and served until its announced day; oasdiff
# lets it go after that. A break that is meant all the same (nobody uses the
# API yet, say) is one that a commit since the base owns up to, in a paragraph
# of its message that begins with "BREAKING CHANGE:". The check then tells what
# breaks and passes.
set -euo pipefail
cd "$(dirname "$0")/../.."
base=$1
shift

# A new branch has no commit before its first push (GitHub gives zeros), and
# one whose history was rewritten has lost it.
if ! git cat-file -e "$base^{commit}" 2>/dev/null; then
	echo "There is no commit ${base:-(none given)} to compare the API documents with; nothing was compared."
	[ -z "${GITHUB_ACTIONS:-}" ] || echo "::warning::The API documents were not checked for breaking changes: there is no earlier commit to compare with."
	exit 0
fi

rc=0
"$@" breaking-files --base "$base" --fail-on ERR modules/*/openapi.yaml || rc=$?
case $rc in
0)
	echo "Nothing breaks since $(git rev-parse --short "$base")."
	exit 0
	;;
1) ;;
*)
	echo "oasdiff could not compare the documents (exit $rc)." >&2
	exit "$rc"
	;;
esac
if git log --format=%B "$base..HEAD" | grep -E '^BREAKING[ -]CHANGE: '; then
	echo "The changes above break software written for the API, and a commit says that they are meant to."
	exit 0
fi
echo "The changes above break software written for the API. Add instead of changing; tools/apicheck/breaking.sh says what else there is." >&2
exit 1
