# shellcheck shell=bash disable=SC2034 # the scripts that read it use the variables
#
# env.sh — sourced by the other scripts. Every setting comes from the
# environment; nothing here names a machine or a home directory.
#
#   SERVERDIFF_REF      Engine-TS checkout at the pin under test, with
#                       node_modules installed and its content packed
#                       (data/pack, data/config/*.pem). REQUIRED.
#   SERVERDIFF_CONTENT  the content checkout the reference was packed from
#                       (default: $SERVERDIFF_REF/../content)
#   SERVERDIFF_WORK     private work directory: server run areas, the shared
#                       cache, binaries, transcripts (default: ./work here,
#                       which .gitignore keeps out of the tree)
#
# Ports (both servers listen on 127.0.0.1; change them if they are taken):
#   SERVERDIFF_GAME_PORT        game port of whichever server is running (43594)
#   SERVERDIFF_TS_CTRL_PORT     step/control port of ts/diffapp.ts       (43700)
#   SERVERDIFF_GO_CTRL_PORT     step/control port of cmd/gosrv           (43701)
#   SERVERDIFF_TS_LOGIN_PORT    Engine-TS login server                   (43500)
#   SERVERDIFF_TS_FRIEND_PORT   Engine-TS friend server                  (45099)
#   SERVERDIFF_TS_LOGGER_PORT   Engine-TS logger server                  (43501)
#   SERVERDIFF_TS_WEB_PORT      Engine-TS web port (unused, must be free) (8888)
#   SERVERDIFF_TS_WEBMGMT_PORT  Engine-TS management web port            (8898)
#   SERVERDIFF_GO_LOGIN_PORT    goscape login gRPC                       (2004)
#   SERVERDIFF_GO_FRIENDS_PORT  goscape friends gRPC                     (2005)
SD="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
ROOT="$(cd "$SD/../.." && pwd)"
: "${SERVERDIFF_REF:?set SERVERDIFF_REF to the Engine-TS checkout (see tools/serverdiff/README.md)}"
SERVERDIFF_REF="$(cd "$SERVERDIFF_REF" && pwd)"
SERVERDIFF_CONTENT="$(cd "${SERVERDIFF_CONTENT:-$SERVERDIFF_REF/../content}" && pwd)"
SERVERDIFF_WORK="${SERVERDIFF_WORK:-$SD/work}"
mkdir -p "$SERVERDIFF_WORK"
SERVERDIFF_WORK="$(cd "$SERVERDIFF_WORK" && pwd)"
: "${SERVERDIFF_GAME_PORT:=43594}"
: "${SERVERDIFF_TS_CTRL_PORT:=43700}"
: "${SERVERDIFF_GO_CTRL_PORT:=43701}"
: "${SERVERDIFF_TS_LOGIN_PORT:=43500}"
: "${SERVERDIFF_TS_FRIEND_PORT:=45099}"
: "${SERVERDIFF_TS_LOGGER_PORT:=43501}"
: "${SERVERDIFF_TS_WEB_PORT:=8888}"
: "${SERVERDIFF_TS_WEBMGMT_PORT:=8898}"
: "${SERVERDIFF_GO_LOGIN_PORT:=2004}"
: "${SERVERDIFF_GO_FRIENDS_PORT:=2005}"
WORK="$SERVERDIFF_WORK"
