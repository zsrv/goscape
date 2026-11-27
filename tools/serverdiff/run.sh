#!/usr/bin/env bash
# run.sh <ts|go> <scenario> [extra driver flags]
# Boots one stepped server from a clean state, plays the scenario, stops the
# server — all in one process tree, so it also works where every shell command
# gets its own network namespace.
#   transcript  $WORK/out/<scenario>.<side>.txt
#   server log  $WORK/out/<scenario>.<side>.log
# SEED=<n>   the random stream (default 12345)
# KEEP=1     keep the saves and databases of the previous run
# TRACE=<f>  log every random draw with its call site to <f> (slow)
set -u
. "$(dirname "$0")/env.sh"
side="$1"; scen="$2"; shift 2
mkdir -p "$WORK/out"
out="$WORK/out/$scen.$side.txt"; log="$WORK/out/$scen.$side.log"
SEED="${SEED:-12345}"
rm -f "$log"   # a stale "DIFF ready" would end the wait below at once
if [ "$side" = ts ]; then
    cd "$WORK/ts"
    [ "${KEEP:-0}" = 1 ] || { rm -rf data/players db.sqlite; cp db.template.sqlite db.sqlite; }
    mkdir -p data/players
    DIFF_SEED=$SEED DIFF_CTRL_PORT=$SERVERDIFF_TS_CTRL_PORT DIFF_TRACE="${TRACE:-}" bun run diffapp.ts > "$log" 2>&1 &
    pid=$!; ctrl=127.0.0.1:$SERVERDIFF_TS_CTRL_PORT
else
    cd "$WORK/go"
    [ "${KEEP:-0}" = 1 ] || rm -rf data/players data/goscape.db
    mkdir -p data/players
    "$WORK/bin/gosrv" -config goscape.yaml -ctrl 127.0.0.1:$SERVERDIFF_GO_CTRL_PORT -seed "$SEED" ${TRACE:+-trace "$TRACE"} > "$log" 2>&1 &
    pid=$!; ctrl=127.0.0.1:$SERVERDIFF_GO_CTRL_PORT
fi
for _ in $(seq 1 600); do
    grep -q "DIFF ready" "$log" 2>/dev/null && break
    kill -0 $pid 2>/dev/null || { echo "server died:"; tail -5 "$log"; exit 1; }
    sleep 0.1
done
# goscape prints "DIFF ready" before its listeners are up
[ "$side" = go ] && for _ in $(seq 1 100); do grep -q "goscape started" "$log" && break; sleep 0.1; done
# Engine-TS connects to its login and friend servers 2 s after World.start()
[ "$side" = ts ] && sleep 3
"$WORK/bin/driver" -game "127.0.0.1:$SERVERDIFF_GAME_PORT" -ctrl "$ctrl" -prot "$WORK/prot.json" \
    -content "$SERVERDIFF_CONTENT" -cache "$WORK/gocache" -scenario "$scen" -out "$out" "$@"
rc=$?
sleep 0.2
kill $pid 2>/dev/null
# bun does not always exit while its worker threads are alive
for _ in $(seq 1 30); do kill -0 $pid 2>/dev/null || break; sleep 0.1; done
kill -9 $pid 2>/dev/null
wait $pid 2>/dev/null
exit $rc
