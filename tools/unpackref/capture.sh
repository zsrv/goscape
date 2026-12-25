#!/usr/bin/env bash
# Runs Engine-TS's own unpack tools (tools/unpack) over the cache Engine-TS
# packed, one tool at a time on a fresh copy of the content, and keeps what each
# of them wrote. pkg/unpack's reference tests hold goscape's tools to it.
#
#   GOSCAPE_REF289_DIR=<engine> tools/unpackref/capture.sh [family ...]
#
# <engine> is an Engine-TS checkout at the pin this branch ports, node_modules
# installed and its content packed (data/pack), with the content checkout it was
# packed from beside it as ../content. Neither checkout is written to. The result
# goes to <engine>/../unpack-ref, which must not exist yet for a family that is
# captured, and the manifests go to pkg/unpack/testdata/ref289.
set -euo pipefail

engine="$(realpath "${GOSCAPE_REF289_DIR:?set it to the engine directory of a reference build}")"
root="$(dirname "$engine")"
repo="$(git rev-parse --show-toplevel)"
out="$root/unpack-ref"
work="$out/work"

declare -A script=(
	[config]=config/Unpack
	[compare]=config/Compare
	[checksum]=checksum
	[interface]=interface/Unpack
	[map]=map/Unpack
	[midi]=midi/Unpack
	[sound]=sound/Unpack
	[sprite-media]=sprite/media
	[sprite-textures]=sprite/textures
	[sprite-title]=sprite/title
	[models]=graphics/UnpackModels
	[anims]=graphics/UnpackAnims
	[versionlist-anim]=versionlist/anim_index
	[versionlist-midi]=versionlist/midi_index
	[versionlist-model]=versionlist/model_index
	[worldmap]=worldmap/Unpack
)
families=("$@")
[ ${#families[@]} -gt 0 ] || families=("${!script[@]}")

# What the tools read: the client cache and the world map's archive.
if [ ! -d "$out/cache" ]; then
	mkdir -p "$out/cache"
	cp "$engine"/data/pack/main_file_cache.{dat,idx?} "$engine/data/pack/mapview/worldmap.jag" "$out/cache/"
fi

capture() {
	local f="$1" w="$work/$1"
	if [ -e "$out/$f.post" ]; then
		echo "$f: $out/$f.post is there already; remove it to capture the family again" >&2
		return 1
	fi
	rm -rf "$w"
	mkdir -p "$w/engine/data"
	cp -r "$root/content" "$w/content"
	rm -rf "$w/content/.git"
	cp -r "$out/cache" "$w/engine/data/unpack"
	local e
	for e in src tools node_modules package.json tsconfig.json; do
		ln -s "$engine/$e" "$w/engine/$e"
	done
	# With a packed game in data/pack, config/Unpack writes only what is not in
	# it, and here the two are the same cache: it runs without one.
	[ "$f" = config ] || ln -s "$engine/data/pack" "$w/engine/data/pack"

	sleep 0.05
	touch "$out/$f.marker"
	sleep 0.05
	local rc=0
	(cd "$w/engine" && node --import tsx "tools/unpack/${script[$f]}.ts" >"$out/$f.stdout" 2>"$out/$f.stderr") || rc=$?
	echo "$rc" >"$out/$f.exit"
	{
		(cd "$w/content" && find . -type f -newer "$out/$f.marker" -printf '%P\n')
		(cd "$w/engine/data/unpack" && find . -type f -newer "$out/$f.marker" -printf 'CACHE:%P\n')
	} | LC_ALL=C sort >"$out/$f.wrote"
	mv "$w/content" "$out/$f.post"
	mv "$w/engine/data/unpack" "$out/$f.cachepost"
	rm -rf "$w"
	echo "$f: exit $rc"
}

for f in "${families[@]}"; do
	[ -n "${script[$f]:-}" ] || { echo "no such family: $f" >&2; exit 2; }
done
fail=0
running=0
for f in "${families[@]}"; do
	capture "$f" &
	running=$((running + 1))
	if [ "$running" -ge 4 ]; then
		wait -n || fail=1
		running=$((running - 1))
	fi
done
while [ "$running" -gt 0 ]; do
	wait -n || fail=1
	running=$((running - 1))
done
[ "$fail" = 0 ] || exit 1
rmdir "$work" 2>/dev/null || true

cd "$repo"
go run ./tools/unpackref -ref "$root" -out pkg/unpack/testdata/ref289 "${families[@]}"
