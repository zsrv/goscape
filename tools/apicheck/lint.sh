#!/usr/bin/env bash
# lint.sh <vacuum command> — holds every API document (modules/*/openapi.yaml)
# to ruleset.yaml. First it lints a document that breaks each of our own rules
# (testdata/broken.yaml) and makes sure that each of them says so.
set -euo pipefail
cd "$(dirname "$0")/../.."
here=tools/apicheck

lint() {
	"$@" -r "$here/ruleset.yaml" -f "$here/functions" -n warn --no-banner --no-style --no-clip --no-update-check --remote=false
}

report=$(lint "$@" lint -d -a "$here/testdata/broken.yaml" 2>&1 || true)
missed=0
for rule in $(sed -n 's/^  \(api-[a-z-]*\):$/\1/p' "$here/ruleset.yaml") camel-case-properties; do
	if ! grep -q "^rule: $rule " <<<"$report"; then
		echo "the rule $rule does not notice what is wrong with $here/testdata/broken.yaml" >&2
		missed=1
	fi
done
if [ "$missed" = 1 ]; then
	echo "$report" >&2
	exit 1
fi

lint "$@" lint -d -a modules/*/openapi.yaml
