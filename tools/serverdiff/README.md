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
  `pkg/util/random.SetSource` in goscape. One choice is not a `Math.random`
  call at this pin — the direction an entity standing ON its target steps off
  in, drawn inside the `@2004scape/rsmod-pathfinder` wasm by Rust's
  `thread_rng`. The wasm takes that generator's key from
  `globalThis.crypto.getRandomValues`; `ts/diffapp.ts` answers it from a
  second mulberry32 stream (seed ^ 0x9e3779b9) and `cmd/gosrv` keys
  `random.ThreadRngCardinal`, a replica of the generator, with the same
  bytes. The number of such steps is in the tick header too (`steps +M`). At this pin (9aadcec4) the RANDOM /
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

## Scripts of your own

`probe/build.sh` turns a work directory into one whose script pack also has
the scripts of `probe/*.rs2`, compiled by the reference's own compiler
(`RuneScriptCompiler.jar`, so it needs java); it checks that every script of
the content comes out as in the reference's pack. Both servers then run on
that pack. Use a work directory for nothing else:

```bash
export SERVERDIFF_WORK=<another private scratch directory>
tools/serverdiff/setup.sh && tools/serverdiff/probe/build.sh
tools/serverdiff/both.sh probe-error
```

The compiler refuses a script that uses a pointer it does not have. For the
commands a probe has to call without one, `build.sh` drops the requirement
from its private copy of the command list (`RELAXED`); add to it as needed.

## Reading the result

```
connection A: STREAM identical (841 packets received)
connection A: TICKS identical
```

- **STREAM**: the packets the connection received, in order, ignoring tick
  boundaries. This is what a client observes; it decides same or different.
- **script errors logged** (`errlog.py`): what the two servers wrote to their
  logs for each script error — whose script it was, the error, the file, the
  backtrace — compared word for word and in order.
- **TICKS**: the same with the tick headers (and each tick's count of random
  draws) left in. A difference only here is a packet on a different tick, or
  the two servers drawing a different number of random numbers in a tick.

A scenario that could not go on (an npc it needs is not in view, an item is
not where it expects) panics in the driver, on both servers at the same
place: the transcripts are then identical and short. `all.sh` prints
`SCENARIO DID NOT FINISH` for such a run; with `both.sh`, look for `# PANIC`.

Left out of the TICKS pass (they are in the STREAM pass):

- `UPDATE_FRIENDLIST`, `UPDATE_IGNORELIST`, `MESSAGE_PRIVATE`. Engine-TS
  writes every packet to the socket the moment it is generated, and these are
  generated between ticks, when its friend server answers; goscape applies
  friend-server answers at the start of the next tick.

The driver hangs up at LOGOUT, as the client does (`A> HANGUP` in the
transcript): what a server writes to a connection after that packet reaches
nobody and is not compared. Engine-TS does write more — a banned or kicked
client's socket stays open for a second and `removePlayer` sends a second
LOGOUT into it; goscape writes nothing to a connection it has closed
(DEVIATION SEC1-D3, `logoutAndClose`).

`CLOSED`, the end of a connection the SERVER closes without a LOGOUT (a
refused login, a dropped session), IS in the TICKS pass. At this pin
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
`== tick N draws +K` a tick and the random numbers it consumed (`steps +M`
after it when entities stepped off their target's tile). `[...]` after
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
   `lift/npcregen.ts` runs the reference's own `Npc.processRegen` on a new
   npc (`TestNpcRegen_FirstTurnThenEveryRegenRate`).
   `lift/npcqueue.ts` is npc_queue and npc_walktrigger at both ends of their
   queue number (`TestNpcQueueNumber_Reference`).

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
| `cmd/driver/scenarios.go`, `scenarios_gap.go`, `scenarios_error.go` | the scenarios |
| `cmd/driver/packets.go` | client packet layouts |
| `cmd/driver/npcinfo.go` | reader for the NPC_INFO / PLAYER_INFO bit sections |
| `cmd/driver/realclient.go` | the background traffic of a real client |
| `cmd/driver/route.go` | client-side route finding for MOVE_GAMECLICK / MOVE_MINIMAPCLICK / MOVE_OPCLICK |
| `errlog.py` | compares the script errors in the two server logs |
| `probe/` | probe scripts and the build of a pack that has them |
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
| `anticheat` | the ANTICHEAT_OPLOGIC packets a client attaches to clicks: an "aged" client (every counter past its threshold) eats, rubs an amulet, attacks a player, uses the fourth and fifth options of a loc and an npc, deposits X and withdraws All at the bank, trades with a shopkeeper and buys 10, leans on the Duel Arena's wall; a fresh client next to it eats and leans (the two packets a fresh client sends at once) |
| `minimap` | MOVE_MINIMAPCLICK with the client's route and 14-byte trailer: through the castle gate, a second click mid-walk (running), with the bank open, onto a tile that cannot be reached (routed to the nearest), onto the player's own tile (nothing is sent), towards a closed room, and with the camera turned by each quarter |
| `respawn-long` | the Weaponsmaster (respawnrate 700) is killed and awaited; over the 860 ticks the server runs two input-tracking windows — one with the mouse moving (EVENT_TRACKING reports as the buffer fills, the last on FINISH_TRACKING), one with the user gone (no report; IDLE_TIMER every 500 cycles) |
| `items` | wield and remove, drag to another slot (INV_BUTTOND), eat, item on player / npc / item / ground obj (OPPLAYERU, OPNPCU, OPHELDU, OPOBJU — two fires lit), a spell on a player (OPPLAYERT), every ground-obj option |
| `locs` | bucket on the fountain (OPLOCU), a door opened and walked through, a ladder up and down (a change of level), a tree chopped |
| `magic` | alchemy on a held item (OPHELDT), telekinetic grab (OPOBJT), a combat spell on a rat until it dies (OPNPCT), the Varrock teleport (a scene rebuild) |
| `social` | CHAT_SETMODE in four combinations with private and public messages and a trade request under them, friend and ignore deletes, REPORT_ABUSE, the controls panel (run, auto-retaliate, an emote, a prayer), TUTORIAL_CLICKSIDE, the bank rearranged by dragging (insert and swap), and a REPORT_ABUSE with a reason out of range — an automated ban, which logs the reporter out |
| `debugproc` | debugprocs given a stat parameter that names no stat, one that does, and none: Engine-TS files the missing stat with the string arguments, so the script's other ints move down a place (`::~stat_drain bogus 2 10` drains stat 2 by 10) |
| `regen` | a level-1 player fights the Weaponsmaster across the npc's 101st and 201st turns, on which it regenerates: every hit's NPC_INFO carries its current hitpoints. With seed 31337 the player's input tracking falls due on the tick of a click sent with no route, and starts a tick late (World.processClientsIn's `continue`) |
| `ontile` | `fight` without the step aside: six rats in turn are spawned on the player's tile and attacked from it. The player — and the rat, turning on a player that stands on it — steps off in a random cardinal direction drawn inside the path finder wasm, whose generator the harness keys (13 such steps with the default seed) |
| `witch` | an NPC's script that takes a player with `p_finduid` and suspends on that player: the witch of Witch's House catches the player in her garden — "Stop! Thief!", `p_delay(1)`, the curse, `p_delay(3)`, and the player is thrown out |
| `itest` | the content's own interaction tests, `::~itest 1` to `36` (cheat_interactions.rs2), 24 ticks each: scenes of npcs, locs and objs the player is made to act on with p_opnpc / p_oploc / p_opobj, several continuing after a `world_delay` or changing the npc's mode or type under the player |

| `scripterr` | script errors from the content's own debugprocs, given arguments their commands refuse: eight of them, each told to the player in four or more MESSAGE_GAME (the error, the file, the backtrace, wrapped at the chat box's width) |
| `probe-error` | not in `-list`: needs a script pack with probe scripts in it, see "Scripts of your own". 48 scripts that fail, one for every class of error a compiled script can reach (an explicit error, validators, protected access, missing pointers, the npc queue's range, errors of the JavaScript engine, commands' own words, gosub and jump backtraces, the frame and instruction limits), four npc scripts that do, and two that do not |
| `trackskip` | Attack clicked on every tick from 170 to 240 by a player already beside the npc — an op with no route, which ends the player's turn in World.processClientsIn before its input tracking: the tracking window due around tick 200 opens when the clicking stops |
Scenarios from `combat` down run their sessions as "real clients"
(`realclient.go`): a click in the world is preceded by the client's route and
by the ANTICHEAT_OPLOGIC packet the client attaches to it, and between clicks
the session sends what the revision-244 client's game loop sends by itself
(it has no mouse, camera or focus packets): the six ANTICHEAT_CYCLELOGIC
packets, IDLE_TIMER, NO_TIMEOUT and, while the server has input tracking
enabled, the EVENT_TRACKING reports.

## Seeds

Every scenario is run with seeds 12345 (the default) and 777; `combat`,
`fight`, `death`, `shop`, `walk` and the scenarios from `anticheat` down also
with 31337, and `combat` with 4242. At this pin all of them are byte-identical
in STREAM and TICKS with every seed, except `linger-overlap` (DEVIATION
C01-D2), which differs with every seed in the same way.

On a busy machine a run can differ for a reason that is the harness's own.
Each server is given 3 ms to read what the driver has just sent before the
tick is run; a packet that one of them reads a tick late changes that run from
there on — the first difference is then a click's effect one tick apart,
usually with equal packet counts. With three suites running side by side at a
load average above 50 it happened in about one run in twenty-five, to a
different scenario each time. Run the scenario again, alone, before believing
a difference.

## Limits

- The driver is not the client. The route it sends comes from goscape's
  pathfinder package run over the packed collision map, not from the client's
  own breadth-first search; both servers get the same bytes either way. The
  driver lays the static locs' collision on that map itself (`route.go`
  `clientMap`), as the Server does at startup — `GameMap.Init` only parses
  the locs, and without their walls every route is a straight line. The
  driver's map is the static one: a loc the scenario has changed (an opened
  door) is still closed to its route finder, so `locs` walks through its door
  with a plain one-waypoint MOVE_GAMECLICK.
- The client's background packets are modelled from `Client.java`
  (`realclient.go` says where each is sent in the client's cycle). The bytes
  the client takes from `Math.random` (the scrambled blocks of
  ANTICHEAT_CYCLELOGIC2 and 6) come from a generator of the driver's own, and
  the input the EVENT_TRACKING reports describe is synthetic: a mouse event
  every third cycle while the scenario says the mouse is moving, a press and a
  release for every click. The reports have the client's framing and sizes
  (a report is cut where one more event would take it to 500 bytes), not a
  real user's contents — which neither server looks at unless a player is
  being profiled (`NODE_SUBMIT_INPUT`, off here).
- An "aged" client (`realClient.age`) starts with every ANTICHEAT_OPLOGIC
  counter at its threshold instead of clicking 55 to 130 times to get there.
  `anticheat` sends OPNPC5 and OPLOC4 to an npc and a loc that have no such
  option — the packets an aged client would frame, on targets a real menu
  would not offer: the content at this pin has no fifth npc option outside a
  quest pet and no fourth loc option within reach.
- A minimap click is sent as the client sends it with the camera at one of
  the four quarter turns and its anticheat rotation and zoom
  (`macroMinimapAngle`, `macroMinimapZoom`) at zero. The server reads none of
  those 14 bytes.
- Not played by any scenario, though a real client does them routinely:
  OPLOC2, OPHELD3, OPNPC4, OPOBJ1/2/4/5 with a script behind them; OPLOCT
  and OPPLAYER1 (no content for them outside minigames and the wilderness);
  two clients under input tracking at once; a level-up, a quest's dialogue tree beyond Hans, the shop's
  and bank's remaining buttons, music, a duel, the wilderness (pvp combat,
  skulls), a system-update countdown, a ranged attack, and a non-debug world
  — where an input-tracking window with no report logs the player out
  (InputTracking.ts:149-155); every scenario needs the debug world's cheats.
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
   ANTICHEAT_CYCLELOGIC1-6 counters, IDLE_TIMER, NO_TIMEOUT, the
   EVENT_TRACKING reports (`InputTracking.java`) and the nine
   ANTICHEAT_OPLOGIC counters with their thresholds, payloads and the click
   each precedes (`useMenuOption`; `packets.go` and `route.go` play them).
   Mouse tracking packets, `EVENT_CAMERA_POSITION`, `EVENT_APPLET_FOCUS`,
   `MAP_BUILD_COMPLETE` and `ANTICHEAT_CYCLELOGIC7` are new in 254.
10. **`cmd/driver/scenarios.go`, `scenarios_gap.go`.** Content names (`logout:try_logout`,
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
