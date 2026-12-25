#!/usr/bin/env bash
# scriptless.sh — a second work area, "$SERVERDIFF_WORK.scriptless": the one
# setup.sh built, on the same pack with ONE script made undecodable (the
# trailer length of the script in the middle of the pack set to 0xffff).
# ScriptProvider.parse then installs nothing, so both servers run with no
# scripts at all. Nothing is written under the reference trees or into
# $SERVERDIFF_WORK. Then:
#   SERVERDIFF_WORK=$SERVERDIFF_WORK.scriptless tools/serverdiff/both.sh login-new
set -euo pipefail
. "$(dirname "$0")/env.sh"
A="$WORK"; B="$WORK.scriptless"
[ -e "$A/prot.json" ] || { echo "run setup.sh first"; exit 1; }
rm -rf "$B"; mkdir -p "$B/gocache/server"
cp -a "$A/ts" "$B/ts"; cp -a "$A/go" "$B/go"
for f in bin prot.json; do ln -s "$A/$f" "$B/$f"; done
sed -i "s#^  cache_path: .*#  cache_path: $B/gocache#" "$B/go/goscape.yaml"

# goscape's cache: the same links, script.dat a damaged copy
for f in "$A"/gocache/*; do
    b="$(basename "$f")"; [ "$b" = server ] || ln -s "$(readlink -f "$f")" "$B/gocache/$b"
done
for f in "$A"/gocache/server/*; do
    b="$(basename "$f")"; [ "$b" = script.dat ] || ln -s "$(readlink -f "$f")" "$B/gocache/server/$b"
done
python3 - "$(readlink -f "$A/gocache/server/script.dat")" "$(readlink -f "$A/gocache/server/script.idx")" "$B/gocache/server/script.dat" <<'PY'
import struct, sys
dat = bytearray(open(sys.argv[1], 'rb').read()); idx = open(sys.argv[2], 'rb').read()
n = struct.unpack('>i', idx[:4])[0]
pos = 8
for i, size in enumerate(struct.unpack('>%di' % n, idx[4:4 + 4 * n])):
    if size and i >= n // 2:
        name = bytes(dat[pos:pos + size]).split(b'\0')[0].decode('latin1')
        dat[pos + size - 2:pos + size] = b'\xff\xff'
        print(f"script {i} of {n}, {name}: trailer length 0xffff")
        break
    pos += size
open(sys.argv[3], 'wb').write(dat)
PY

# REVISION-SPECIFIC: where Engine-TS reads the scripts from. At ba0a2ae0 it is
# data/pack/server/script.dat, and setup.sh links that directory whole: here
# it becomes a directory of links with the damaged copy in it.
ref="$(readlink -f "$B/ts/data/pack/server")"
rm "$B/ts/data/pack/server"; mkdir "$B/ts/data/pack/server"
for f in "$ref"/*; do
    b="$(basename "$f")"; [ "$b" = script.dat ] || ln -s "$f" "$B/ts/data/pack/server/$b"
done
cp "$B/gocache/server/script.dat" "$B/ts/data/pack/server/script.dat"
echo "scriptless work area: $B"
