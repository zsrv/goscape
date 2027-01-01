#!/usr/bin/env bash
# reference.sh: compare this branch with what it is a port of.
#
# Fetches Engine-TS at the commit of engine.lock and the content at that of
# content.lock, packs the game with Engine-TS, and runs the tests with
# GOSCAPE_REF_DIR set to it. Most of what holds goscape to the original, byte
# by byte, is skipped without that. A test that is skipped all the same has to
# be in reference-skips.txt: one that stops running says so here, where
# otherwise nothing would. When that is meant, "reference.sh --update" writes
# the list anew.
#
# It needs Node.js 24 or newer, jq, and some minutes. What it fetched and
# built stays in .cache/reference (REFERENCE_DIR) for the next time.
set -euo pipefail
cd "$(dirname "$0")/.."

dir=$(realpath -m "${REFERENCE_DIR:-.cache/reference}")
tools/fetch-lock.sh engine.lock "$dir/engine"
tools/fetch-lock.sh content.lock "$dir/content"
if [ ! -e "$dir/engine/node_modules" ]; then
	(cd "$dir/engine" && npm ci --ignore-scripts --no-audit --no-fund)
fi
if [ ! -e "$dir/packed" ]; then
	(cd "$dir/engine" && node --import tsx tools/pack/Build.ts)
	touch "$dir/packed"
fi
export GOSCAPE_REF_DIR=$dir/engine

# Some tests want the packed game where the server has it.
if [ ! -e data/pack ]; then
	ln -s "$dir/engine/data/pack" data/pack
	trap 'rm -f data/pack' EXIT
	trap 'exit 1' INT TERM
fi

# Engine-TS's unpack tools, on the branches that are held to them. The tests
# compare with the manifests in the repository, which have to be those that
# the tools write now.
if [ -x tools/unpackref/capture.sh ] && [ ! -e "$dir/unpack-ref" ]; then
	tools/unpackref/capture.sh
	git diff --exit-code --stat -- pkg/unpack/testdata
fi

result=$dir/tests.json
rc=0
go test -json -timeout 60m ./... >"$result" || rc=$?
jq -r 'select(.Action == "fail") | [.Package, .Test // ""] | join(" ")' "$result"
if [ "$rc" != 0 ]; then
	jq -j 'select(.Action == "output") | .Output' "$result" | grep -B20 -e '^ *--- FAIL' -e '^FAIL' | tail -200
	echo "reference.sh: tests fail" >&2
	exit 1
fi

module=$(go list -m)
skipped=$(jq -r --arg module "$module/" 'select(.Action == "skip" and .Test) | (.Package | ltrimstr($module)) + " " + .Test' "$result" | LC_ALL=C sort)
if [ "${1:-}" = --update ]; then
	{ sed -n '/^#/p' tools/reference-skips.txt; echo "$skipped"; } >"$dir/skips.txt"
	cp "$dir/skips.txt" tools/reference-skips.txt
fi
expected=$(sed -e '/^#/d' -e '/^$/d' tools/reference-skips.txt)
if ! diff <(echo "$expected") <(echo "$skipped"); then
	echo "reference.sh: other tests are skipped (>) than tools/reference-skips.txt says (<)" >&2
	exit 1
fi
echo "reference.sh: $(jq -s 'map(select(.Action == "pass" and .Test)) | length' "$result") tests pass, $(wc -l <<<"$skipped") are skipped as expected"
