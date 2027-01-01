#!/usr/bin/env bash
# breaking.sh openapi <base commit> <oasdiff command>
# breaking.sh proto <base commit> <buf command>
#
# Compares the OpenAPI documents (modules/*/openapi.yaml), or the protobuf
# files, with what they were at the base commit, and fails on a change that
# breaks software written for them: a field that is gone or renamed, a
# parameter that has become required, and the like.
#
# What an API may do instead: add, and leave what is there. Something that has
# to go is marked deprecated first and served until its announced day; oasdiff
# lets it go after that. A break that is meant all the same (nobody uses the
# API yet, say) is one that a commit since the base owns up to, in a paragraph
# of its message that begins with "BREAKING CHANGE:". The check then tells what
# breaks and passes.
set -euo pipefail
cd "$(dirname "$0")/../.."
kind=$1
base=$2
shift 2

# A new branch has no commit before its first push (GitHub gives zeros), and
# one whose history was rewritten has lost it.
if ! git cat-file -e "$base^{commit}" 2>/dev/null; then
	echo "There is no commit ${base:-(none given)} to compare with; nothing was compared."
	[ -z "${GITHUB_ACTIONS:-}" ] || echo "::warning::$kind was not checked for breaking changes: there is no earlier commit to compare with."
	exit 0
fi

rc=0
case $kind in
openapi)
	breaks=1
	"$@" breaking-files --base "$base" --fail-on ERR modules/*/openapi.yaml || rc=$?
	;;
proto)
	breaks=100
	before=$(mktemp -d)
	trap 'rm -rf "$before"' EXIT
	git archive "$base" buf.yaml proto | tar -C "$before" -x
	"$@" breaking --against "$before" || rc=$?
	;;
*)
	echo "usage: breaking.sh openapi|proto <base commit> <command>" >&2
	exit 2
	;;
esac
if [ "$rc" = 0 ]; then
	echo "Nothing breaks since $(git rev-parse --short "$base")."
	exit 0
fi
if [ "$rc" != "$breaks" ]; then
	echo "The comparison itself failed (exit $rc)." >&2
	exit "$rc"
fi
if git log --format=%B "$base..HEAD" | grep -E '^BREAKING[ -]CHANGE: '; then
	echo "The changes above break their users, and a commit says that they are meant to."
	exit 0
fi
echo "The changes above break their users. Add instead of changing; tools/apicheck/breaking.sh says what else there is." >&2
exit 1
