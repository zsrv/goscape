#!/usr/bin/env bash
# fuzz.sh <time>: run each fuzz target of the repository for that long (1m).
# An input that fails is written into the package's testdata/fuzz, where the
# ordinary tests then run it: commit it together with the fix.
set -euo pipefail
cd "$(dirname "$0")/.."

time=${1:-1m}
failed=0
while read -r file target; do
	package=./$(dirname "$file")
	echo "== $package $target"
	go test -run '^$' -fuzz "^$target\$" -fuzztime "$time" "$package" </dev/null || failed=1
done < <(git grep '^func Fuzz' -- '*_test.go' | sed 's/:func \(Fuzz[A-Za-z0-9_]*\)(.*/ \1/')
exit "$failed"
