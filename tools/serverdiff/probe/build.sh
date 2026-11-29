#!/usr/bin/env bash
# build.sh — turn a work directory into one whose script pack has the probe
# scripts of this directory in it, built by the REFERENCE's own packer, for
# the probe-* scenarios. Run setup.sh for a work directory of its own first:
#
#   export SERVERDIFF_WORK=<a work directory used for nothing else>
#   tools/serverdiff/setup.sh && tools/serverdiff/probe/build.sh
#   SERVERDIFF_CONTENT=$SERVERDIFF_WORK/probe-content tools/serverdiff/both.sh probe-protect
#
# The reference's packer does not enter symlinked directories and its script
# compiler reads ../content/scripts next to the engine, so the work directory
# gets a real COPY of the content checkout ($SERVERDIFF_WORK/probe-content,
# ~100 MB, 14 000 files; PROBE_CONTENT=<dir> puts it elsewhere — a reflink
# copy on the content's own file system costs nothing) and private copies of
# data/pack; nothing is written under the reference trees.
set -euo pipefail
. "$(dirname "$0")/../env.sh"
T="$WORK/ts"
PC="${PROBE_CONTENT:-$WORK/probe-content}"
rm -rf "$PC"; mkdir -p "$PC"
(cd "$SERVERDIFF_CONTENT" && find . -path ./.git -prune -o -type d -print | while read -r d; do mkdir -p "$PC/$d"; done)
(cd "$SERVERDIFF_CONTENT" && find . -path ./.git -prune -o -type f -print0 | xargs -0 -n 500 sh -c 'for f; do cp --reflink=auto -p "$f" "'"$PC"'/$f"; done' _)
cp "$SD"/probe/*.rs2 "$PC/scripts/_test/scripts/"
rm -rf "$WORK/content"; ln -s "$PC" "$WORK/content"                # the compiler's ../content
sed -i "s|^BUILD_SRC_DIR=.*|BUILD_SRC_DIR=$PC|" "$T/.env"
for d in client server; do
    rm -rf "$T/data/pack/$d"; cp -r "$SERVERDIFF_REF/data/pack/$d" "$T/data/pack/$d"
done
cp "$SD/probe/probebuild.ts" "$T/"
(cd "$T" && bun run probebuild.ts)
rm -rf "$WORK/gocache"; mkdir -p "$WORK/gocache"
ln -sfn "$T/data/pack/client" "$WORK/gocache/client"
ln -sfn "$T/data/pack/server" "$WORK/gocache/server"
echo "probe pack built in $T/data/pack; names in $PC/pack"
