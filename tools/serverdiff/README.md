# serverdiff — goscape against Engine-TS, whole server to whole server

Runs the two complete servers on the same packed content, plays the same
scripted client input into both, and compares every packet each connection
receives, tick by tick.

Both servers are

- **stepped**: a tick runs only when the driver asks for one, so an input is
  handled on the same tick on both sides (`world.Config.TickClock` in goscape;
  `World.start(false, false)` and one `World.cycle()` per step in Engine-TS);
- **fed the same random numbers**: one seeded mulberry32 stream replaces
  `Math.random` in Engine-TS and is installed through
  `pkg/util/random.SetSource` in goscape. At this pin (9aadcec4) the RANDOM /
  RANDOMINC / STAT_RANDOM script commands draw from `JavaRandom.nextInt`, a
  `java.util.Random` port; both sides seed it from the stream's first number
  (`floor(d * 2^48)`, the constructor's expression). A run only stays in step
  if both servers make the same draws in the same order, so the per-tick draw
  count in a transcript is itself a check on the game logic.

Engine-TS runs unmodified from a private directory of symlinks; the seams are
applied at run time by `ts/diffapp.ts`. Nothing is written under the reference
checkout, and nothing in `go test ./...` needs it.

## Setup and running

You need: the Engine-TS checkout at the pin this branch ports, with
`node_modules` installed and its content packed (`data/pack`,
`data/config/*.pem`); the content checkout it was packed from; bun (the
engine's runtime at this pin) and node ≥ 24 (only for `ts/mkdb.mjs`, which
uses `node:sqlite`); python3; Go.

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

Left out of the TICKS pass (they are in the STREAM pass):

- `UPDATE_FRIENDLIST`, `UPDATE_IGNORELIST`, `MESSAGE_PRIVATE`. Engine-TS
  writes every packet to the socket the moment it is generated, and these are
  generated between ticks, when its friend server answers; goscape applies
  friend-server answers at the start of the next tick.

`CLOSED`, the end of the connection, IS in the TICKS pass. At this pin
`TcpClientSocket.close()` ends the socket from a one-second timer
(`setTimeout(() => this.socket.end(), 1000)`, TcpClientSocket.ts:19-23); goscape
waits the same second (`outboundWriter.closeDelay`), so with the driver
stepping a tick every 600 ms or faster the close lands on the same tick on
both. Before goscape had the delay, `CLOSED` came a tick early in every
scenario with a logout. Only a `close()` waits: a refused login's socket is
watched for that second (a byte from the peer, or the peer leaving, ends it
at once), and an opcode no login starts with is `client.terminate()`
(World.ts:2243-2245) — no second at all. `linger`'s refused plain login
passes through the first; the second is not in any scenario (it is pinned by
`modules/world/server_close_linger_test.go` against timings RUN on both
servers).

For the friend-server packets the order on the wire is the same; the driver cannot tell
 "end of tick N" from
"between N and N+1".

Transcript lines: `A> NAME hex` sent, `A< NAME hex` received,
`== tick N draws +K` a tick and the random numbers it consumed. `[...]` after
NPC_INFO / PLAYER_INFO is the driver's reading of the bit section (npcs
entering and leaving view, own position). `#` lines are notes and are ignored
by the comparison.

One scenario is EXPECTED to differ on this branch:

- `linger-overlap` — DEVIATION C01-D2: Engine-TS stops serving a reconnected
  client once its superseded socket closes; goscape keeps serving it. At this
  pin the engine itself closes the superseded socket one second after the
  reconnect (the one-second timer of `TcpClientSocket.close()`), so the reconnected client is cut off whatever
  the old client does; the bystander's stream differs too, because the
  reconnected player's walks are not acted on.

`limits` is identical. What Engine-TS at 9aadcec4 does with each burst (ticks
counted from the tick that read the burst; `n@t` = n `::getcoord` answers on
that tick), and goscape with it:

| burst, sent in one tick | Engine-TS and goscape |
|---|---|
| 7 × `::getcoord` | 5@0, 2@1 — user events, 5 a tick |
| 6 × `::nosuchcheat`, 3 × `::getcoord` | 3@1 — an unknown cheat still counts as a user event |
| 6 × refused IF_BUTTON / OPNPC2 / OPPLAYER4 / OPOBJ3 / OPHELD5 / INV_BUTTON1 / OPLOC1 / RESUME_PAUSEBUTTON / IF_PLAYERDESIGN, 3 × `::getcoord` | 3@0 — refused packets are client events |
| 22 × refused IF_BUTTON, 2 × `::getcoord` | 2@1 — 20 client events end the tick's decoding |
| 24 × IDLE_TIMER, 2 × `::getcoord` | 2@1 — the one CLIENT_EVENT packet with a decoder |
| 5 × EVENT_TRACKING, 2 × `::getcoord` | 2@2 — RESTRICTED_EVENT, 2 a tick |
| 24 × NO_TIMEOUT / ANTICHEAT_CYCLELOGIC5 / ANTICHEAT_CYCLELOGIC3, 2 × `::getcoord` | 2@0 — no decoder is bound, nothing is counted |
| 4 × MOVE_GAMECLICK, 3 × `::getcoord` | 1@0, 2@1 |
| 8 × CLOSE_MODAL, 2 × `::getcoord` | 2@1 — CLOSE_MODAL is a user event |
| 19 IDLE_TIMER, 4 `::getcoord`, 3 IDLE_TIMER, 2 `::getcoord` | 4@0, 2@1 |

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
| `ts/diffapp.ts` | Engine-TS entry point: seeds the random stream and JavaRandom, fixes the map load order, starts the login/friend/logger servers as workers, boots the world unarmed, runs one cycle per `tick` command |
| `ts/mkdb.mjs` | builds the sqlite template from the reference's prisma migration SQL (the prisma CLI needs the network) |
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
| `fight` | a rat is spawned on the player's tile; the player steps off it and fights it to its death |
| `chat` | public chat, walking around each other, friend adds, private messages, an ignore |
| `combat` | the nearest static rat the client's route reaches is attacked as the client attacks (MOVE_OPCLICK with the route, then OPNPC2), re-clicked every 12 ticks until it dies; its drop — a rat's tail, the scenario starts Witch's Potion for it, a rat has no other — is taken; then its respawn is awaited |
| `shop` | the Lumbridge general store: open, value, buy 1, buy 5, sell, close; stock regeneration |
| `client` | a session shaped like a real client: routed clicks, the periodic ANTICHEAT_CYCLELOGIC packets, keep-alives |
| `limits` | bursts above the per-tick packet limits (table above) |
| `trade` | two players trade (offer, take back, accept, confirm); a second trade is declined |
| `follow` | one player follows another on a loop |
| `death` | a player dies next to another and respawns |

Scenarios from `combat` down run their sessions as "real clients"
(`realclient.go`): a click in the world is preceded by the client's route, and
between clicks the session sends what the revision-244 client's game loop
sends by itself (it has no mouse, camera or focus packets).

## Limits

- The driver is not the client. The route it sends comes from goscape's
  pathfinder package run over the packed collision map, not from the client's
  own breadth-first search; both servers get the same bytes either way. The
  driver lays the static locs' collision on that map itself (`route.go`
  `clientMap`), as the Server does at startup — `GameMap.Init` only parses
  the locs, and without their walls every route is a straight line. Of
  the client's background packets only ANTICHEAT_CYCLELOGIC1/3/4/5,
  IDLE_TIMER and NO_TIMEOUT are modelled: not EVENT_TRACKING (the report the
  client sends while the server has tracking enabled), not
  ANTICHEAT_CYCLELOGIC2/6 nor the ANTICHEAT_OPLOGIC* attached to some clicks.
- One random choice cannot be shared at this pin: the direction a player or
  npc steps in when it stands ON its target. Engine-TS gets it from the
  `@2004scape/rsmod-pathfinder` WebAssembly module, whose generator is seeded
  from the operating system. A scenario must not attack from the target's own
  tile (`fight` steps off first; attacked from the same tile the two servers
  part on that step — Engine-TS north, goscape east in one run).
- The order mapsquares are loaded in — and with it every static npc's id — is
  the order `fs.readdirSync` lists `data/pack/server/maps`, which under bun is
  the file system's. goscape loads them in name order; `diffapp.ts` sorts the
  listing so the reference does the same. Nothing is compared about the
  reference's own order.
- `combat` sends what the revision-244 client sends for "Attack" (Client.java:
  `tryMove(1, …, 2, false, 0, npc.x, 0, npc.z, 1, …)` — MOVE_OPCLICK, opcode
  167, with the route to a tile beside the npc — then OPNPC2, opcode 84, with
  the npc index). At this pin the player reaches the rat, kills it, takes
  the rat's tail it drops and sees it respawn, identically on both servers
  (62 ticks in all with the default seed).
- `-quiet` (12 ms of silence on every connection) is how the driver decides a
  tick's output is complete. Rerun before believing a TICKS-only difference.
- Random draws made off the tick would break the lockstep. At this pin there
  are three per login, all on the connection path while no tick runs: the two
  login-seed words, and the input-tracking jitter drawn when the login is
  answered (Player construction).
- Engine-TS answers logins from a worker thread. `-settle` is what guarantees
  the answer is queued before the tick that should admit the player; raise it
  on a slow machine.

## Carrying this to another revision

The Go side builds against the branch it lives on, so the seams must exist
there first: `pkg/util/random` (and every engine random draw going through it)
and `world.Config.TickClock`.

Revision-specific, in the order you will meet them:

1. **`setup.sh`, the blocks marked `REVISION-SPECIFIC`.** At 9aadcec4
   Engine-TS reads a `.env` (`src/util/Environment.ts`); 254 and later read
   `data/config/world.json`. The settings: login and friend servers
   in-process (`EASY_STARTUP`) and used (`LOGIN_SERVER`, `FRIEND_SERVER`),
   auto-registration (`WEBSITE_REGISTRATION=false`), no build on startup, the
   content directory, the game port. At this pin the content directory must
   be writable — the engine saves `pack/*.pack` when its modules load — so it
   is a symlink tree with a private `pack/`. goscape is given
   `world.content_path` because MIDI names are resolved in `pack/midi.pack`
   here. The map-stream check handles both layouts (`data/pack/server/maps/`
   here, `data/pack/.cache/maps-server.zip` later).
2. **`ts/diffapp.ts`.** It relies on: bun as the runtime; `World.start(skipMaps,
   startCycle)` and a `World.cycle()` that re-arms itself with one `setTimeout`
   (swallowed); `src/login.ts`, `src/friend.ts`, `src/logger.ts` as worker
   entry points (what `app.ts` starts under easy startup); `JavaRandom` being
   the generator behind the RANDOM script commands, re-seeded from the stream
   (`nextInt` here; later pins scale `nextDouble`, which is then routed through
   the stream instead); `fs.readdirSync` deciding the map load order (sorted
   here; later pins read a zip in pack order); `World.createDevThread`
   (stubbed); `ServerGameProt`, `ServerGameZoneProt`, `ClientGameProt` each
   exporting static members with `id` and `length`; `CrcBuffer` (the nine
   archive CRCs). Engine modules must be imported after `World`.
3. **`ts/mkdb.mjs`.** Applies `prisma/singleworld/migrations/*/migration.sql`.
   A pin with a different schema directory needs the path changed.
4. **`prot.json`** is regenerated by `setup.sh` from the running reference:
   nothing to edit, but the driver assumes opcode + `length` (-1 / -2 for
   byte / short length prefixes) framing and ISAAC-masked opcodes.
5. **`cmd/driver/session.go` `login` and `javaSignedRSA`.** The login block:
   the revision byte, the number of archive CRCs (nine here), the reply (ONE
   byte here: 2, or 18 / 19 for a staff level of 1 / 2 and above; three bytes
   from 254 on). It uses the branch's own
   `pkg/io/protocol/login/req`.
6. **`cmd/driver/packets.go`.** One function per client packet, each citing
   the decoder it mirrors (`src/network/game/client/codec/*Decoder.ts`). Pins
   whose decoders use the alternate byte orders (`g2_alt1`, `ig2`, …) need the
   matching writers here. Check every decoder a scenario uses.
7. **`cmd/driver/npcinfo.go`.** Bit widths of the info packets: npc index 13
   bits, npc type 11 bits, 5-bit signed offsets and ONE trailing bit per added
   npc, 7-bit local coordinates here. rsbuf is an external package at this
   pin; the layout is the one goscape's `pkg/rsbuf` port is held to by its
   parity fixture. The terminator is the all-ones index (8191).
8. **`cmd/driver/describe.go`** inventory packets (`UpdateInvFullEncoder`),
   `UPDATE_PID`, `REBUILD_NORMAL` layouts.
9. **`cmd/driver/realclient.go`.** The cadence comes from that revision's
   client game loop (`Client.java` `updateGame`). Here: the
   ANTICHEAT_CYCLELOGIC1/3/4/5 counters, IDLE_TIMER, NO_TIMEOUT. Mouse
   tracking packets, `EVENT_CAMERA_POSITION`, `EVENT_APPLET_FOCUS`,
   `MAP_BUILD_COMPLETE` and `ANTICHEAT_CYCLELOGIC7` are new in 254.
10. **`cmd/driver/scenarios.go`.** Content names (`logout:try_logout`,
    `inventory:inv`, `bank_side:inv`, `shop_template:inv`, `trademain:accept`,
    npc and obj names) are resolved from the content's `pack/*.pack`; the
    cheats and debugprocs used (`::setvar`, `::tele`, `::give`, `::setstat`,
    `::npcadd`, `::getcoord`, `~bank`, `~killme`) must exist at the pin.
    Coordinates are Lumbridge's.
11. **`cmd/driver/compare.go` `floating`**: the friend-server packets. The
    close of the connection is compared on its tick: this pin ends a closed
    socket a second later and goscape does the same; a pin whose
    `TcpClientSocket.close()` has no timer needs goscape's delay at zero.

Known differences that are deliberate are listed in `docs/PORTING.md`; a
scenario that exercises one is marked "expected to differ" above.
