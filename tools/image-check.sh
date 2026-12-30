#!/usr/bin/env bash
# image-check.sh <image>: start the server's image and see that it serves.
#
# What a build cannot tell: that the pack, the chat filter's words and the
# instruments are where the server looks for them, that it may read them as the
# user it runs as, and that the binaries know their version.
set -euo pipefail

image=${1:?usage: image-check.sh <image>}
tool=${OCI:-docker}
port=8080

cid=$("$tool" run -d \
	-v "$PWD/examples/bundled/goscape.yaml:/etc/goscape/goscape.yaml:ro" \
	--tmpfs /home/nonroot/run:mode=1777 \
	"$image" \
	--config.file=/etc/goscape/goscape.yaml \
	--ondemand.cache-path=/usr/share/goscape/pack \
	--world.cache-path=/usr/share/goscape/pack \
	--login.save-path=run/players \
	--database.sqlite-dsn=run/goscape.db)
trap '"$tool" rm -f "$cid" >/dev/null' EXIT

fail() {
	echo "image-check: $*" >&2
	"$tool" logs "$cid" 2>&1 | tail -40 >&2
	exit 1
}
# The number of bytes an address answers with. There is no curl in the image.
size() { "$tool" exec "$cid" /busybox/wget -qO- "http://127.0.0.1:$port$1" | wc -c; }

ready=
for _ in $(seq 60); do
	if "$tool" exec "$cid" /busybox/wget -qO /dev/null "http://127.0.0.1:$port/healthz" 2>/dev/null; then
		ready=yes
		break
	fi
	[ "$("$tool" inspect -f '{{.State.Running}}' "$cid")" = true ] || fail "the server stopped"
	sleep 1
done
[ -n "$ready" ] || fail "not ready after a minute"

n=$(size /crc) && [ "$n" -ge 36 ] || fail "no checksums of the client's archives at /crc"
want=$(wc -c <public/SCC1_Florestan.sf2)
n=$(size /SCC1_Florestan.sf2) && [ "$n" -eq "$want" ] || fail "the instruments are not served: $n bytes, not $want"

version=$("$tool" run --rm "$image" --version 2>&1)
if grep -qi 'unknown' <<<"$version"; then fail "the server does not know its version: $version"; fi
"$tool" run --rm --entrypoint /usr/bin/goscape-cli "$image" --help >/dev/null || fail "goscape-cli does not run"

echo "image-check: $image serves the game ($("$tool" image inspect -f '{{.Size}}' "$image" | awk '{printf "%.0f MB", $1/1e6}'))"
echo "$version" | head -3
