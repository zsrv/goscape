# serverdiff — goscape against Engine-TS, whole server to whole server

Runs the two complete servers on the same packed content, plays the same
scripted client input into both, and compares every packet each connection
receives, tick by tick.

Both servers are

- **stepped**: a tick runs only when the driver asks for one, so an input is
  handled on the same tick on both sides (`world.Config.TickClock` in goscape;
  `World.start(false, false)` and one `World.cycle()` per step in Engine-TS);
- **fed the same random numbers**: one seeded mulberry32 stream replaces
  `Math.random` and `JavaRandom.nextDouble` in Engine-TS and is installed
  through `pkg/util/random.SetSource` in goscape. A run only stays in step if
  both servers make the same draws in the same order, so the per-tick draw
  count in a transcript is itself a check on the game logic.

Engine-TS runs unmodified from a private directory of symlinks; the seams are
applied at run time by `ts/diffapp.ts`. Nothing is written under the reference
checkout, and nothing in `go test ./...` needs it.

## Setup and running

You need: the Engine-TS checkout at the pin this branch ports (2e3bcf43),
with `node_modules` installed and its content packed (`data/pack`,
`data/config/*.pem`); the content checkout it was packed from; bun (the
runtime this pin's `package.json` uses — the engine imports `bun:sqlite`);
node ≥ 24 (only for `ts/mkdb.mjs`, which uses `node:sqlite`); python3; Go.

```bash
export SERVERDIFF_REF=<path to the Engine-TS checkout>
export SERVERDIFF_CONTENT=<path to the content checkout>   # default: $SERVERDIFF_REF/../content
export SERVERDIFF_WORK=<a private scratch directory>       # default: tools/serverdiff/work (git-ignored)

tools/serverdiff/setup.sh     # once: work areas, shared cache, sqlite template, prot.json, binaries
tools/serverdiff/build.sh     # after changing goscape or the harness

tools/serverdiff/both.sh walk # one scenario on Engine-TS, then goscape, then the comparison
tools/serverdiff/all.sh       # every scenario; summary lines only
SCENARIOS="combat shop trade" tools/serverdiff/all.sh
SEED=777 tools/serverdiff/both.sh fight      # another random stream
MAXLINES=200 tools/serverdiff/both.sh linger # print more of a difference

tools/serverdiff/run.sh ts walk              # one side only
tools/serverdiff/run.sh go walk
$SERVERDIFF_WORK/bin/driver -list            # scenario names
$SERVERDIFF_WORK/bin/driver -compare $SERVERDIFF_WORK/out/walk.ts.txt $SERVERDIFF_WORK/out/walk.go.txt
```

Ports are taken from the environment too (`env.sh` lists them with their
defaults): `SERVERDIFF_GAME_PORT`, `SERVERDIFF_TS_CTRL_PORT`,
`SERVERDIFF_GO_CTRL_PORT`, `SERVERDIFF_TS_LOGIN_PORT`,
`SERVERDIFF_TS_FRIEND_PORT`, `SERVERDIFF_TS_LOGGER_PORT`,
`SERVERDIFF_TS_WEB_PORT`, `SERVERDIFF_TS_WEBMGMT_PORT`,
`SERVERDIFF_GO_LOGIN_PORT`, `SERVERDIFF_GO_FRIENDS_PORT`. Everything listens on
the loopback address. Change a port, rerun `setup.sh`.

`run.sh` starts a server, plays the scenario and stops the server in one
process tree, so it also works in sandboxes that give every shell command its
own network namespace.

Every run starts both servers from empty account databases and no saves
(`KEEP=1` keeps them). A scenario takes 30–150 s per side, most of it the
wall-clock waits for the login servers (bcrypt): `-settle`, 2.5 s by default.
Transcripts and server logs go to `$SERVERDIFF_WORK/out/`.

## Reading the result

```
connection A: STREAM identical (841 packets received)
connection A: TICKS identical
```

- **STREAM**: the packets the connection received, in order, ignoring tick
  boundaries. This is what a client observes; it decides same or different.
- **TICKS**: the same with the tick headers (and each tick's count of random
  draws) left in. A difference only here is a packet on a different tick, or
  the two servers drawing a different number of random numbers in a tick.

Four packets are left out of the TICKS pass (they are in the STREAM pass):
`FRIENDLIST_LOADED`, `UPDATE_FRIENDLIST`, `UPDATE_IGNORELIST`,
`MESSAGE_PRIVATE`. Engine-TS writes every packet to the socket the moment it
is generated, and these are generated between ticks, when its friend server
answers; goscape applies friend-server answers at the start of the next tick.
The order on the wire is the same; the driver cannot tell "end of tick N" from
"between N and N+1".

Transcript lines: `A> NAME hex` sent, `A< NAME hex` received,
`== tick N draws +K` a tick and the random numbers it consumed. `[...]` after
NPC_INFO / PLAYER_INFO is the driver's reading of the bit section (npcs
entering and leaving view, own position). `#` lines are notes and are ignored
by the comparison.

One scenario is EXPECTED to differ on this branch:

- `linger-overlap` — DEVIATION C01-D2: Engine-TS stops serving a reconnected
  client once its superseded socket closes; goscape keeps serving it. On the
  reconnected connection Engine-TS sends nothing after that point (733 packets
  against goscape's 895 with the default seed) and does not act on its walk
  request, so the bystander's PLAYER_INFO differs from the tick the walk would
  have started.

`limits` — bursts above the per-tick packet limits — is identical here: the
packet accounting it exercises (a user packet its handler refuses counts as a
client event, a packet with no decoder counts as nothing) is on this branch.

Result at 2e3bcf43 with the default seed: 16 of the 17 scenarios identical on
every connection, STREAM and TICKS, draw counts included.

Two things had to agree before that was so, both specific to this pin:

- **Mapsquare order.** `GameMap.init` lists `data/pack/server/maps` with
  `fs.readdirSync` and loads in that order, which numbers the static npcs.
  Under bun the order is the directory's own (map-pack order on the reference
  tree as packed), under node it is sorted by name; goscape loads sorted by
  name. `ts/diffapp.ts` sorts that one listing.
- **The socket close.** `TcpClientSocket.close()` ends the socket 1000 ms
  after it is called. goscape closed at once, which showed as `CLOSED` landing
  a tick early in every scenario with a logout; it now waits the same second
  (`outboundWriter.closeDelay`).

## When the servers disagree

1. `both.sh <scenario>` prints the first differing packets with their tick.
2. If the draw counts part before any packet does, find the call site:

   ```bash
   TRACE=$SERVERDIFF_WORK/trace-ts.txt tools/serverdiff/run.sh ts <scenario>
   TRACE=$SERVERDIFF_WORK/trace-go.txt tools/serverdiff/run.sh go <scenario>
   python3 tools/serverdiff/tracecmp.py $SERVERDIFF_WORK/trace-ts.txt $SERVERDIFF_WORK/trace-go.txt
   ```

   A trace line is `<draw index> <call site>`; the Engine-TS side appends the
   script being run (`{[ai_timer,iban]}`). `tracecmp.py` prints the first draw
   whose call-site class differs. Tracing is slow and stops after 200 000
   draws (`DIFF_TRACE_MAX`, `-trace-max`).
3. `h.dbg("<js expression>")` in a scenario evaluates JavaScript inside the
   Engine-TS process with `World` in scope and records the answer (goscape
   answers `n/a`).
4. Reference logic can be lifted and run on its own, next to the reference's
   modules: `cd $SERVERDIFF_WORK/ts && bun run lift/worldqueue.ts`
   is the world-queue loop on the reference's `LinkList`; its output is the
   expected values of `TestProcessWorldQueue_SelfRequeueFollowsLinkListCursor`.

## What is where

| path | |
|---|---|
| `env.sh` | settings, all from the environment |
| `setup.sh` | builds `$SERVERDIFF_WORK`: `ts/` (symlinks into the reference + copies of what it writes), `gocache/` (the reference's packed files plus `server/maps/` in goscape's layout, checked byte for byte against the reference's map streams), `go/goscape.yaml`, `prot.json`, `bin/` |
| `run.sh`, `both.sh`, `all.sh`, `build.sh` | see above |
| `ts/diffapp.ts` | Engine-TS entry point: seeds the random stream, starts the login/friend/logger servers as workers, boots the world unarmed, runs one cycle per `tick` command |
| `ts/mkdb.mjs` | builds the sqlite template from the reference's prisma migration SQL (the prisma CLI needs the network); run with node |
| `ts/lift/` | pieces of reference logic lifted to run alone |
| `cmd/gosrv` | goscape: `cmd/goscape/app` with the step clock and the random stream installed |
| `cmd/driver` | the scripted client and the comparison |
| `cmd/driver/scenarios.go` | the scenarios |
| `cmd/driver/packets.go` | client packet layouts |
| `cmd/driver/npcinfo.go` | reader for the NPC_INFO / PLAYER_INFO bit sections |
| `cmd/driver/realclient.go` | the background traffic of a real client |
| `cmd/driver/route.go` | client-side route finding for MOVE_GAMECLICK / MOVE_OPCLICK |
| `tracecmp.py` | compares two random-draw traces |

## Scenarios

| name | what it plays |
|---|---|
| `login-new` | a brand-new account logs in and stands still |
| `relog` | leave the tutorial, get items, log out, log in: the burst of an existing account |
| `walk` | walk and run across zone and mapsquare boundaries |
| `drop` | two players; A drops two items, takes one back; 100 ticks later B takes the other |
| `drop-relog` | a private drop across a relog |
| `linger` | socket closed mid-walk; plain login refused; reconnect; close again; reconnect 62 ticks later; close; the 100-tick forced logout; reconnect with the player gone; plain login |
| `linger-overlap` | reconnect while the old socket is still open (expected to differ) |
| `interface` | bank: open, deposits, a withdrawal, close; then a conversation with Hans |
| `fight` | a rat spawned on the player's tile is fought to its death |
| `chat` | public chat, walking around each other, friend adds, private messages, an ignore |
| `combat` | the nearest static rat the client's route reaches is attacked (MOVE_OPCLICK + OPNPC2) and killed; its drop — a rat's tail, the scenario starts Witch's Potion for it, a rat has no other — is taken; the respawn |
| `shop` | the Lumbridge general store: open, value, buy 1, buy 5, sell, close; stock regeneration |
| `client` | a session shaped like a real client: routed clicks, camera keys, mouse tracking, keep-alives |
| `limits` | bursts above the per-tick packet limits |
| `trade` | two players trade (offer, take back, accept, confirm); a second trade is declined |
| `follow` | one player follows another on a loop |
| `death` | a player dies next to another and respawns |

Scenarios from `combat` down run their sessions as "real clients"
(`realclient.go`): every click is preceded by the mouse packets a click
produces and, for a click in the world, by the client's route; between clicks
the session sends what the client's game loop sends by itself.

## Limits

- The driver is not the client. The route it sends comes from goscape's
  pathfinder package run over the packed collision map, not from the client's
  own breadth-first search; both servers get the same bytes either way. The
  driver lays the static locs' collision on that map itself (`route.go`
  `clientMap`), as the Server does at startup — `GameMap.Init` only parses
  the locs, and without their walls every route is a straight line. The
  random-length `ANTICHEAT_*` packets the client attaches to some clicks are
  not sent (only `ANTICHEAT_CYCLELOGIC7`, which is periodic).
- `-quiet` (12 ms of silence on every connection) is how the driver decides a
  tick's output is complete. Rerun before believing a TICKS-only difference.
- Random draws made off the tick would break the lockstep. The only ones in
  either server are the two login-seed words, drawn on the connection path
  while no tick runs.
- Engine-TS answers logins from a worker thread. `-settle` is what guarantees
  the answer is queued before the tick that should admit the player; raise it
  on a slow machine.

## Carrying this to another revision

The Go side builds against the branch it lives on, so the seams must exist
there first: `pkg/util/random` (and every engine random draw going through it)
and `world.Config.TickClock`.

Revision-specific, in the order you will meet them:

1. **`setup.sh`, the block marked `REVISION-SPECIFIC: how the pin is
   configured`.** At 2e3bcf43 Engine-TS reads a `.env` from its working
   directory (`src/util/Environment.ts`); the block writes it: login and
   friend servers in-process (`EASY_STARTUP`), login/friend enabled with the
   ports from `env.sh`, auto-registration (`WEBSITE_REGISTRATION=false`),
   nothing built on startup, the absolute content directory, the game port.
   Later pins read `data/config/world.json` instead. The second marked block
   checks the map streams: this pin keeps them as files in
   `data/pack/server/maps/`, later ones in `data/pack/.cache/maps-server.zip`.
2. **`ts/diffapp.ts`.** It is run with bun at this pin. It relies on:
   `World.start(skipMaps, startCycle)` and a `World.cycle()` that re-arms
   itself with one `setTimeout` (swallowed); `src/login.ts`, `src/friend.ts`,
   `src/logger.ts` as worker entry points (what `app.ts` starts under
   `EASY_STARTUP`); `JavaRandom` being the generator behind the RANDOM script
   commands; `ServerGameProt`, `ServerGameZoneProt`, `ClientGameProt` each
   exporting static members with `id` and `length`; the nine archive CRCs in
   `CrcBuffer` (`cache/CrcTable.ts`; an array `CrcTable` at later pins); the
   settings as `Environment.EASY_STARTUP` / `ENGINE_REVISION` / `NODE_PORT`;
   and the sorted listing of the maps directory described above. Engine
   modules must be imported after `World` (circular imports). One random
   source is NOT under the seed at this pin: the route finder is the
   `@2004scape/rsmod-pathfinder` WASM module, whose naive path picks a random
   side through node's `crypto`; no scenario here reaches it (it is drawn only
   when a naive-moving npc stands inside its target).
3. **`ts/mkdb.mjs`.** Applies `prisma/singleworld/migrations/*/migration.sql`.
   A pin with a different schema directory needs the path changed.
4. **`prot.json`** is regenerated by `setup.sh` from the running reference:
   nothing to edit, but the driver assumes opcode + `length` (-1 / -2 for
   byte / short length prefixes) framing and ISAAC-masked opcodes.
5. **`cmd/driver/session.go` `login` and `javaSignedRSA`.** The login block:
   the revision byte (escaped to `0xff` + short above 254), the number of
   archive CRCs (nine here), the reply bytes (`2, staff, mouse-tracking` here;
   two bytes at pins before mouse tracking). It uses the branch's own
   `pkg/io/protocol/login/req`.
6. **`cmd/driver/packets.go`.** One function per client packet, each citing
   the decoder it mirrors (`src/network/game/client/codec/*Decoder.ts`). Pins
   whose decoders use the alternate byte orders (`g2_alt1`, `ig2`, …) need the
   matching writers here. Check every decoder a scenario uses.
7. **`cmd/driver/npcinfo.go`.** Bit widths of the info packets: npc index 14
   bits, npc type 11 bits, player index 11 bits, 5-bit signed offsets, 7-bit
   local coordinates. At this pin rsbuf is the `@2004scape/rsbuf` WASM
   package; the layout was taken from this branch's port of it (`pkg/rsbuf`,
   which is checked against the module) — an npc add here is nid, type, dx,
   dz, has-masks, with no jump bit (274 adds one). The terminator is the
   all-ones index.
8. **`cmd/driver/describe.go`** inventory packets (`UpdateInvFullEncoder`),
   `UPDATE_PID`, `REBUILD_NORMAL` layouts.
9. **`cmd/driver/realclient.go`.** The cadence comes from the client's game
   loop. The constants were checked against the 254 client's `Client.java`
   (mouse flush at 40 samples or a click, camera at most every 20 cycles,
   IDLE_TIMER after 4500 idle cycles and then every 500, NO_TIMEOUT after 50
   silent cycles); the 254 `ClientGameProt` has every packet it sends. Mouse
   tracking, `EVENT_CAMERA_POSITION`, `EVENT_APPLET_FOCUS`,
   `MAP_BUILD_COMPLETE` and `ANTICHEAT_CYCLELOGIC7` are new in 254: remove
   them for an earlier pin.
10. **`cmd/driver/scenarios.go`.** Content names (`logout:try_logout`,
    `inventory:inv`, `bank_side:inv`, `shop_template:inv`, `trademain:accept`,
    npc and obj names) are resolved from the content's `pack/*.pack`; the
    cheats and debugprocs used (`::setvar`, `::tele`, `::give`, `::setstat`,
    `::npcadd`, `::getcoord`, `~bank`, `~killme`) must exist at the pin.
    Coordinates are Lumbridge's.
11. **`cmd/driver/compare.go` `floating`**: the friend-server packets.

Known differences that are deliberate are listed in `docs/PORTING.md`; a
scenario that exercises one is marked "expected to differ" above.
