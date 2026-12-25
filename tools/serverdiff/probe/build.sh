#!/usr/bin/env bash
# build.sh — turn a work directory into one whose script pack has the probe
# scripts of this directory in it, compiled by the REFERENCE's own compiler,
# for the probe-* scenarios (README, "Probing with scripts of your own"). Run
# setup.sh for a work directory of its own first:
#
#   export SERVERDIFF_WORK=<a work directory used for nothing else>
#   tools/serverdiff/setup.sh && tools/serverdiff/probe/build.sh
#   SERVERDIFF_CONTENT=$SERVERDIFF_WORK/probe-content tools/serverdiff/both.sh probe-errors
#
# The packer does not enter symlinked directories, so the work directory gets
# a real COPY of the content checkout ($SERVERDIFF_WORK/probe-content, ~100 MB)
# and a private copy of data/pack/server; nothing is written under the
# reference trees.
set -euo pipefail
. "$(dirname "$0")/../env.sh"
T="$WORK/ts"
PC="$WORK/probe-content"
rm -rf "${PC:?}"; mkdir -p "$PC"
(cd "$SERVERDIFF_CONTENT" && tar cf - --exclude=./.git .) | tar xf - -C "$PC"
cp "$SD"/probe/*.rs2 "$PC/scripts/_test/scripts/"
rm -rf "${WORK:?}/content"; ln -s "$PC" "$WORK/content"
# REVISION-SPECIFIC: where the pin is told its content directory
python3 - "$T/data/config/world.json" "$PC" <<'PY'
import json, sys
c = json.load(open(sys.argv[1])); c['build']['srcDir'] = sys.argv[2]
json.dump(c, open(sys.argv[1], 'w'), indent=4)
PY
rm -rf "${T:?}/data/pack/server"; cp -r "$SERVERDIFF_REF/data/pack/server" "$T/data/pack/server"
# The reference packs the whole tree; its scripts are taken. Nothing but scripts
# is added by the probes, so the rest is the reference's pack as it was.
cp "$SD/probe/probepointers.ts" "$SD/probe/probebuild.ts" "$T/"
rm -rf "${WORK:?}/probe-pack"
(cd "$T" && node --import tsx --import ./probepointers.ts probebuild.ts --out "$WORK/probe-pack")
cp "$WORK"/probe-pack/server/script.{dat,idx} "$T/data/pack/server/"
for f in script.dat script.idx; do ln -sfn "$T/data/pack/server/$f" "$WORK/gocache/server/$f"; done
cmp -s "$T/data/pack/server/script.dat" "$SERVERDIFF_REF/data/pack/server/script.dat" &&
    { echo "the script pack has not changed: the probes are not in it"; exit 1; }
echo "probe pack built in $T/data/pack/server"
