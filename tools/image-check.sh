#!/usr/bin/env bash
# image-check.sh <image>: start the server's image and see that it serves.
#
# What a build cannot tell: that the pack, the chat filter's words and the
# instruments are where the server looks for them, that it may read them as the
# user it runs as, and that the binaries know their version.
set -euo pipefail
cd "$(dirname "$0")/.."

image=${1:?usage: image-check.sh <image>}
oci=${OCI:-docker}

# There is no shell in the image, and nothing that could ask the server over
# HTTP but the server itself: --health, with the configuration it runs with.
config=(
	--config.file=/etc/goscape/goscape.yaml
	--admin.listen=127.0.0.1:9095
	--ondemand.http-listen-address=0.0.0.0
	--ondemand.cache-path=/usr/share/goscape/pack
	--world.cache-path=/usr/share/goscape/pack
	--login.save-path=run/players
	--database.sqlite-dsn=run/goscape.db
)
cid=$("$oci" run -d -p 127.0.0.1::8080 \
	-v "$PWD/examples/bundled/goscape.yaml:/etc/goscape/goscape.yaml:ro" \
	--tmpfs /home/nonroot/run:mode=1777 \
	"$image" "${config[@]}")
trap '"$oci" rm -f "$cid" >/dev/null' EXIT

fail() {
	echo "image-check: $*" >&2
	"$oci" logs "$cid" 2>&1 | tail -40 >&2
	exit 1
}

ready=
for _ in $(seq 60); do
	if "$oci" exec "$cid" /usr/bin/goscape "${config[@]}" --health >/dev/null 2>&1; then
		ready=yes
		break
	fi
	[ "$("$oci" inspect -f '{{.State.Running}}' "$cid")" = true ] || fail "the server stopped"
	sleep 1
done
[ -n "$ready" ] || fail "not ready after a minute"

address=$("$oci" port "$cid" 8080 | head -1)
# The number of bytes that a path answers with.
size() { curl -fsS "http://$address$1" | wc -c; }
n=$(size /crc) && [ "$n" -ge 36 ] || fail "no checksums of the client's archives at /crc"
want=$(wc -c <public/SCC1_Florestan.sf2)
n=$(size /SCC1_Florestan.sf2) && [ "$n" -eq "$want" ] || fail "the instruments are not served: $n bytes, not $want"

backup=$("$oci" exec "$cid" /usr/bin/goscape-cli backup \
	--database=run/goscape.db --saves-dir=run/players --out-dir=run/backup --keep=1 2>&1) ||
	fail "goscape-cli backup, beside the server: $backup"

for program in goscape goscape-cli; do
	version=$("$oci" run --rm --entrypoint "/usr/bin/$program" "$image" --version)
	case $version in
	"$program "*unknown* | "") fail "$program does not know its version: $version" ;;
	esac
	echo "$version"
done

licences=$(mktemp -d)
"$oci" cp "$cid:/usr/share/doc/goscape/." "$licences" >/dev/null
for f in LICENSE NOTICE THIRD_PARTY_NOTICES content/LICENSE; do
	[ -s "$licences/$f" ] || fail "no $f in /usr/share/doc/goscape"
done
rm -rf "$licences"

echo "image-check: $image serves the game ($("$oci" image inspect -f '{{.Size}}' "$image" | awk '{printf "%.0f MB", $1/1e6}'))"
