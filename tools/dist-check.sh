#!/usr/bin/env bash
# dist-check.sh <archive>: unpack a release for this system, do what README.md
# says under "From a release", and see that the server serves the game. The
# content comes from CACHE_SRC_DIR (data/src), where `make content` puts it.
set -euo pipefail
cd "$(dirname "$0")/.."

archive=${1:?usage: dist-check.sh <archive>}
content=$(realpath "${CACHE_SRC_DIR:-data/src}")
dir=$(mktemp -d)
server=
stop() {
	if [ -n "$server" ]; then
		kill "$server" 2>/dev/null || true
		wait "$server" || true
	fi
	rm -rf "$dir"
}
trap stop EXIT
fail() {
	echo "dist-check: $*" >&2
	tail -40 "$dir/log" >&2
	exit 1
}

tar -C "$dir" --strip-components=1 -xzf "$archive"
cd "$dir"
for f in LICENSE NOTICE THIRD_PARTY_NOTICES README.md sbom.spdx.json; do
	[ -s "$f" ] || fail "no $f in the archive"
done
grep -q '"name": *"modernc.org/sqlite"' sbom.spdx.json || fail "the SBOM does not know what is in the programs"

# Packing writes the ids of new configs into the content, so it gets a copy.
cp -R "$content" data/src
./goscape-cli pack >log 2>&1 || fail "goscape-cli pack"
run=(./goscape --config.file examples/bundled/goscape.yaml --admin.listen=127.0.0.1:19095)
"${run[@]}" >log 2>&1 &
server=$!
for _ in $(seq 60); do
	if "${run[@]}" --health >/dev/null 2>&1; then
		ready=yes
		break
	fi
	kill -0 "$server" 2>/dev/null || fail "the server stopped"
	sleep 1
done
[ -n "${ready:-}" ] || fail "not ready after a minute"
[ "$(curl -fsS http://127.0.0.1:8080/SCC1_Florestan.sf2 | wc -c)" = "$(wc -c <public/SCC1_Florestan.sf2)" ] || fail "the instruments are not served"
[ "$(curl -fsS http://127.0.0.1:8080/crc | wc -c)" -ge 36 ] || fail "no checksums of the client's archives at /crc"
echo "dist-check: $(basename "$archive") serves the game"
