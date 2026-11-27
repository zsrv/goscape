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
for f in client server; do
    [ -e "$REF/data/pack/$f" ] && ln -sfn "$REF/data/pack/$f" "$T/data/pack/$f"
done
cp "$REF"/data/config/*.pem "$T/data/config/"
cp -r "$SD/ts/." "$T/"                                     # diffapp.ts, mkdb.mjs, lift/

# The content directory Engine-TS is given is a private VIEW of the content
# checkout: symlinks to everything except pack/, which is a copy. At this pin
# the engine's dev thread (World.createDevThread -> cache/DevThread.ts, started
# whenever NODE_PRODUCTION is off) loads tools/pack/PackFile.ts, whose
# validators SAVE the server-only pack indexes (<content>/pack/*.pack) as they
# load. Pointed at the checkout itself it would rewrite files there.
rm -rf "$WORK/content"
mkdir -p "$WORK/content"
for f in "$CONTENT"/* "$CONTENT"/.[!.]*; do
    b="$(basename "$f")"
    [ -e "$f" ] || continue
    [ "$b" = pack ] || [ "$b" = .git ] || ln -sfn "$f" "$WORK/content/$b"
done
cp -r "$CONTENT/pack" "$WORK/content/pack"

# REVISION-SPECIFIC: how the pin is configured. At e1dea19f (revision 225)
# Engine-TS reads a .env from its working directory (src/util/Environment.ts,
# `import 'dotenv/config'`; bun loads it too, also in the worker threads).
# The settings: login and friend servers run in-process (EASY_STARTUP),
# accounts are created on first login (no website registration), nothing is
# built on startup, and the content directory (the private view above) is
# given absolutely (GameMap.init reads the multiway/free2play CSVs from it).
cat > "$T/.env" <<ENV
EASY_STARTUP=true
WEBSITE_REGISTRATION=false
WEB_PORT=$SERVERDIFF_TS_WEB_PORT
WEB_MANAGEMENT_PORT=$SERVERDIFF_TS_WEBMGMT_PORT
NODE_PORT=$SERVERDIFF_GAME_PORT
NODE_PRODUCTION=false
NODE_DEBUG=true
DB_BACKEND=sqlite
LOGIN_SERVER=true
LOGIN_HOST=localhost
LOGIN_PORT=$SERVERDIFF_TS_LOGIN_PORT
FRIEND_SERVER=true
FRIEND_HOST=localhost
FRIEND_PORT=$SERVERDIFF_TS_FRIEND_PORT
LOGGER_SERVER=false
LOGGER_HOST=localhost
LOGGER_PORT=$SERVERDIFF_TS_LOGGER_PORT
BUILD_STARTUP=false
BUILD_STARTUP_UPDATE=false
BUILD_SRC_DIR=$WORK/content
ENV
(cd "$T" && node mkdb.mjs)                                 # db.template.sqlite from the prisma migration SQL

# ---- binaries ----------------------------------------------------------------
"$SD/build.sh"

# ---- the cache goscape runs on: the reference's packed files, verbatim -------
# REVISION-SPECIFIC: at this pin the reference keeps its packed cache as plain
# files under data/pack/{client,server} — the server map streams included
# (data/pack/server/maps/{m,l,n,o}X_Z) — which is the layout goscape reads, so
# goscape is pointed at symlinks to the reference's own files and nothing is
# repacked. Every .dat, script.dat included, is the reference's.
rm -rf "$WORK/gocache"
mkdir -p "$WORK/gocache"
ln -sfn "$REF/data/pack/client" "$WORK/gocache/client"
ln -sfn "$REF/data/pack/server" "$WORK/gocache/server"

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
YAML

# ---- protocol tables and archive CRCs, dumped from the RUNNING reference -----
rm -f "$WORK/prot.log" "$WORK/prot.json"   # a stale log would answer the "DIFF ready" wait below
(cd "$T" && rm -f db.sqlite && cp db.template.sqlite db.sqlite &&
    DIFF_PROT_OUT="$WORK/prot.json" DIFF_CTRL_PORT="$SERVERDIFF_TS_CTRL_PORT" bun run diffapp.ts > "$WORK/prot.log" 2>&1 &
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
