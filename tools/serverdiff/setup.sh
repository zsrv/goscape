#!/usr/bin/env bash
# setup.sh — build the private work areas the two servers run from.
# Idempotent. Nothing is written under the reference trees. See env.sh for the
# settings and README.md for what is revision-specific in here.
set -euo pipefail
. "$(dirname "$0")/env.sh"
REF="$SERVERDIFF_REF"; CONTENT="$SERVERDIFF_CONTENT"

# ---- Engine-TS: symlink what it only reads, copy what it opens for writing --
T="$WORK/ts"
mkdir -p "$T/data/config" "$T/data/players" "$T/data/pack"
for f in node_modules src tools prisma public view package.json tsconfig.json; do
    [ -e "$REF/$f" ] && ln -sfn "$REF/$f" "$T/$f"
done
for f in raw unpack; do [ -e "$REF/data/$f" ] && ln -sfn "$REF/data/$f" "$T/data/$f"; done
for f in client mapview server .cache .stamps; do
    [ -e "$REF/data/pack/$f" ] && ln -sfn "$REF/data/pack/$f" "$T/data/pack/$f"
done
cp "$REF"/data/pack/main_file_cache.* "$T/data/pack/"      # FileStream opens these read-write
cp "$REF"/data/config/*.pem "$T/data/config/"
cp -r "$SD/ts/." "$T/"                                     # diffapp.ts, mkdb.mjs, lift/

# REVISION-SPECIFIC: how the pin is configured. At fba2f4a3 that is
# data/config/world.json (src/util/WorldConfig.ts), which only has to name what
# differs from the defaults; earlier pins read a .env (src/util/Environment.ts)
# — write the same settings there instead.
# The settings: login and friend servers run in-process (easyStartup), accounts
# are created on first login, no content watcher, and the content directory is
# given absolutely (GameMap.init reads the multiway/free2play CSVs from it).
python3 - "$REF/data/config/world.json" "$T/data/config/world.json" "$CONTENT" \
    "$SERVERDIFF_GAME_PORT" "$SERVERDIFF_TS_LOGIN_PORT" "$SERVERDIFF_TS_FRIEND_PORT" \
    "$SERVERDIFF_TS_LOGGER_PORT" "$SERVERDIFF_TS_WEB_PORT" "$SERVERDIFF_TS_WEBMGMT_PORT" <<'PY'
import collections, json, os, sys
src, dst, content, game, login, friend, logger, web, mgmt = sys.argv[1:]
c = collections.defaultdict(dict, json.load(open(src)) if os.path.exists(src) else {})
c['easyStartup'] = True
c['website']['registration'] = False   # LoginServer.ts:203: auto-register when there is no website
c['web']['port'] = int(web); c['web']['managementPort'] = int(mgmt)
c['node']['port'] = int(game)
c['login'].update(enabled=True, host='localhost', port=int(login))
c['friend'].update(enabled=True, host='localhost', port=int(friend))
c['logger'].update(enabled=False, host='localhost', port=int(logger))
c['build']['liveReload'] = False
c['build']['startup'] = False
c['build']['srcDir'] = content
json.dump(c, open(dst, 'w'), indent=4)
PY
(cd "$T" && node mkdb.mjs)                                 # db.template.sqlite from the prisma migration SQL

# ---- binaries ----------------------------------------------------------------
"$SD/build.sh"

# ---- the cache goscape runs on: the reference's packed files, verbatim, plus
# the server map streams in goscape's one-file-per-stream layout ---------------
# goscape-cli pack rewrites <src>/pack/*.pack, so it is given a symlink tree of
# the content with a private copy of pack/. Only its server/maps output is
# used; every .dat — script.dat included — is the reference's own file.
rm -rf "$WORK/content" "$WORK/gopack" "$WORK/gocache"
mkdir -p "$WORK/content" "$WORK/gopack" "$WORK/gocache/server"
for f in "$CONTENT"/* "$CONTENT"/.[!.]*; do
    b="$(basename "$f")"; [ "$b" = pack ] || ln -sfn "$f" "$WORK/content/$b"
done
cp -r "$CONTENT/pack" "$WORK/content/pack"
(cd "$WORK" && bin/goscape-cli pack -src-dir "$WORK/content" -raw-dir "$REF/data/raw" -out-dir "$WORK/gopack" > "$WORK/gopack.log" 2>&1) ||
    { echo "goscape-cli pack failed, see $WORK/gopack.log"; exit 1; }
ln -sfn "$REF/data/pack/client" "$WORK/gocache/client"
ln -sfn "$REF/data/pack/mapview" "$WORK/gocache/mapview"
for f in "$REF"/data/pack/main_file_cache.*; do ln -sfn "$f" "$WORK/gocache/$(basename "$f")"; done
for f in "$REF"/data/pack/server/*; do
    [ "$(basename "$f")" = maps ] || ln -sfn "$f" "$WORK/gocache/server/$(basename "$f")"
done
mv "$WORK/gopack/server/maps" "$WORK/gocache/server/maps"
rm -rf "$WORK/gopack" "$WORK/symbols"
# The map streams must be the reference's, byte for byte. REVISION-SPECIFIC:
# at fba2f4a3 the reference keeps them in one file, data/pack/server/maps
# (src/io/BlobStore.ts); earlier pins keep them as files in a directory of that
# name.
python3 - "$REF/data/pack" "$WORK/gocache/server/maps" <<'PY'
import os, struct, sys
pack, mine = sys.argv[1:]
d = os.path.join(pack, 'server', 'maps')
if os.path.isfile(d):
    log, ref, at = open(d, 'rb').read(), {}, 0
    while at < len(log):                                   # kind, key length, value length, key, value
        kind, klen, vlen = struct.unpack_from('>BHI', log, at)
        key = log[at + 7:at + 7 + klen].decode(); at += 7 + klen
        if kind == 1:
            ref[key] = log[at:at + vlen]; at += vlen
        else:
            ref.pop(key, None)
    ref = {n: v for n, v in ref.items() if n[0] in 'mlno'}
else:
    ref = {n: open(os.path.join(d, n), 'rb').read() for n in os.listdir(d) if n[0] in 'mlno' and '.' not in n}
bad = [n for n, data in ref.items() if not os.path.exists(os.path.join(mine, n)) or open(os.path.join(mine, n), 'rb').read() != data]
print(f"maps: {len(ref)} reference streams, {len(bad)} differ from goscape's pack", bad[:5])
sys.exit(1 if bad else 0)
PY

# ---- goscape config ----------------------------------------------------------
mkdir -p "$WORK/go/data/players"
cat > "$WORK/go/goscape.yaml" <<YAML
target: world
log_level: info
database:
  backend: sqlite
  sqlite:
    dsn: data/goscape.db
login:
  enable: true
  grpc_listen_address: 127.0.0.1
  grpc_listen_port: $SERVERDIFF_GO_LOGIN_PORT
  save_path: data/players
  node_profile: main
  auto_register: true
  auto_subscribe_members: true
friends:
  enable: true
  grpc_listen_address: 127.0.0.1
  grpc_listen_port: $SERVERDIFF_GO_FRIENDS_PORT
world:
  enable: true
  node_debug: true
  tcp_listen_address: 127.0.0.1
  tcp_listen_port: $SERVERDIFF_GAME_PORT
  login_server_address: 127.0.0.1:$SERVERDIFF_GO_LOGIN_PORT
  friends_server_address: 127.0.0.1:$SERVERDIFF_GO_FRIENDS_PORT
  friends_server_enabled: true
  cache_path: $WORK/gocache
  wordenc_path: $REF/data/raw/wordenc
YAML

# ---- protocol tables and archive CRCs, dumped from the RUNNING reference -----
rm -f "$WORK/prot.log" # the loop below waits for a line in it
(cd "$T" && rm -f db.sqlite && cp db.template.sqlite db.sqlite &&
    DIFF_PROT_OUT="$WORK/prot.json" DIFF_CTRL_PORT="$SERVERDIFF_TS_CTRL_PORT" node --import tsx diffapp.ts > "$WORK/prot.log" 2>&1 &
    pid=$!
    for _ in $(seq 1 600); do
        grep -q "DIFF ready" "$WORK/prot.log" 2>/dev/null && break
        kill -0 $pid 2>/dev/null || { echo "Engine-TS did not start, see $WORK/prot.log"; exit 1; }
        sleep 0.1
    done
    "$WORK/bin/driver" -ctrl "127.0.0.1:$SERVERDIFF_TS_CTRL_PORT" -quit; wait $pid 2>/dev/null || true)
python3 -c "
import json, sys
d = json.load(open(sys.argv[1]))
print('prot.json:', len(d['server']), 'server prots,', len(d['zone']), 'zone prots,', len(d['client']), 'client prots,', len(d['crcs']), 'crcs, revision', d['revision'])" "$WORK/prot.json"
echo "setup done in $WORK"
