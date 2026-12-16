#!/usr/bin/env bash
# build.sh — turn a work directory into one whose script pack has the probe
# scripts of this directory in it, compiled by the REFERENCE's own compiler,
# for the probe-* scenarios. Run setup.sh for a work directory of its own
# first:
#
#   export SERVERDIFF_WORK=<a work directory used for nothing else>
#   tools/serverdiff/setup.sh && tools/serverdiff/probe/build.sh
#   tools/serverdiff/both.sh probe-error
#
# REVISION-SPECIFIC: the compiler at this pin is RuneScriptCompiler.jar, which
# tools/pack/PackAll.ts:51 runs in the engine's directory with neptune.toml: it
# reads the script sources and data/symbols and writes script.dat / script.idx.
# The same jar is run here in a directory of its own, over a copy of the
# content's scripts plus probe/*.rs2 and a copy of the symbols in which the
# new scripts have ids after the last one. The compiler checks that a script
# has the pointers its commands need; the commands a probe uses without (the
# list RELAXED below) have no such requirement in that copy, and world_delay
# does not take protected access away. Every script of the content must come out byte for byte as in the
# reference's pack. Nothing is written under the reference trees. Needs java.
set -euo pipefail
. "$(dirname "$0")/../env.sh"
P="$WORK/probe"
rm -rf "$P"; mkdir -p "$P/engine/data/pack/server" "$P/content"
cp -rL "$SERVERDIFF_CONTENT/scripts" "$P/content/scripts"
cp -rL "$SERVERDIFF_REF/data/symbols" "$P/engine/data/symbols"
chmod -R u+w "$P"
cp "$SD"/probe/*.rs2 "$P/content/scripts/_test/scripts/"
cp "$SERVERDIFF_REF/neptune.toml" "$P/engine/neptune.toml"
python3 - "$P/engine/data/symbols/commands.sym" <<'PY'
import sys
# id, name, required pointers, set, corrupted ("a,b:for the dot form")
RELAXED = 'npc_name npc_coord npc_queue npc_walktrigger npc_changetype loc_coord obj_coord mes p_delay last_item db_findnext split_get'.split()
out = []
for line in open(sys.argv[1]).read().split('\n'):
    f = line.split('\t')
    if len(f) > 2 and f[1] in RELAXED:
        f[2] = 'none'
    if len(f) > 4 and f[1] in ('world_delay', 'p_delay'):
        f[4] = 'none'
    out.append('\t'.join(f))
open(sys.argv[1], 'w').write('\n'.join(out))
PY
python3 - "$P/engine/data/symbols/runescript.sym" "$SD"/probe/*.rs2 <<'PY'
import re, sys
sym, files = sys.argv[1], sys.argv[2:]
last = max(int(l.split('\t')[0]) for l in open(sym) if l.strip())
text = open(sym).read()
with open(sym, 'a') as out:
    if not text.endswith('\n'):
        out.write('\n')
    for f in files:
        for m in re.finditer(r'^(\[\.?\w+,[^\]]+\])', open(f).read(), re.M):
            last += 1
            out.write(f'{last}\t{m.group(1)}\n')
PY
(cd "$P/engine" && java -jar "$SERVERDIFF_REF/RuneScriptCompiler.jar" > "$P/compile.log" 2>&1) || { tail -20 "$P/compile.log"; exit 1; }
[ -s "$P/engine/data/pack/server/script.idx" ] || { tail -20 "$P/compile.log"; exit 1; }
python3 - "$SERVERDIFF_REF/data/pack/server" "$P/engine/data/pack/server" <<'PY'
import struct, sys
def load(d):
    # script.idx: the number of scripts, the compiler version, then one size
    # each; script.dat: the number, the version, the scripts end to end
    idx, dat = (open(f'{d}/script.{e}', 'rb').read() for e in ('idx', 'dat'))
    sizes = struct.unpack(f'>{(len(idx) - 4) // 4}I', idx[4:])
    n = struct.unpack('>I', idx[:4])[0]
    start = len(dat) - sum(sizes[:n])
    out = []
    for s in sizes[:n]:
        out.append(dat[start:start + s]); start += s
    return out
import re
base = lambda b: re.sub(rb'/[^\n]*?/content/scripts/|\.\./content/scripts/|[A-Za-z]:[^\n]*?scripts', b'', b)
ref, got = load(sys.argv[1]), load(sys.argv[2])
bad = [i for i in range(len(ref)) if base(ref[i]) != base(got[i])]
print(f'probe pack: {len(ref)} content scripts, {len(bad)} differ from the reference pack {bad[:5]}; {len(got) - len(ref)} probe scripts')
sys.exit(1 if bad else 0)
PY
# both servers run on this pack
for side in "$WORK/ts/data/pack/server" "$WORK/gocache/server"; do
    if [ -L "$side" ]; then
        rm "$side"; mkdir -p "$side"
        for f in "$SERVERDIFF_REF"/data/pack/server/*; do ln -sfn "$f" "$side/$(basename "$f")"; done
    fi
    for f in script.dat script.idx; do rm -f "$side/$f"; cp "$P/engine/data/pack/server/$f" "$side/$f"; done
done
