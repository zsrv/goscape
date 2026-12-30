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

You need: the Engine-TS checkout at the pin this branch ports, with
`node_modules` installed and its content packed (`data/pack`,
`data/config/*.pem`); the content checkout it was packed from; node ≥ 24;
python3; Go.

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

The last line of a goscape transcript, `# pointer guard refusals: N`, is the
number of scripts goscape's run-time pointer guard stopped during the scenario
(`pkg/script.GuardRefusals`, DEVIATION SYNC289-D5). Engine-TS has no such
guard — at this pin a command's pointer requirements are checked by the
compiler only — so every one of them is a script Engine-TS ran to its end.
It must be 0; `all.sh` prints it with each scenario's summary.

`logged script errors: Engine-TS N, goscape N, identical` compares what the two
servers LOGGED for scripts that failed (`errlog.py`): the report Engine-TS
prints with `console.error` against the "report" attribute of goscape's record.

At 4da090de, default seed (38 scenarios): 37 are identical, with 52
connections and 53,802 packets over 5,582 ticks, no pointer-guard refusal;
`linger-overlap` differs as described next.

One scenario is EXPECTED to differ on this branch:

- `linger-overlap` — DEVIATION C01-D2: Engine-TS stops serving a reconnected
  client once its superseded socket closes; goscape keeps serving it.

`limits` — bursts above the per-tick packet limits — is identical now that the
per-tick packet accounting fix (audit finding U08) is on this branch: a user
packet whose handler refuses it counts as a CLIENT event (limit 20 a tick),
not as a user event (limit 5). The per-burst result is listed below.

What Engine-TS at 4da090de does with each burst of `limits` (ticks counted
from the tick after the burst was sent; `n@t` = n `::getcoord` answers on that
tick):

| burst, sent in one tick | Engine-TS |
|---|---|
| 7 × `::getcoord` | 5@0, 2@1 — user events, 5 a tick |
| 6 × `::nosuchcheat`, 3 × `::getcoord` | 3@1 — an unknown cheat still counts as a user event |
| 6 × refused IF_BUTTON / OPNPC2 / OPPLAYER4 / OPOBJ3 / OPHELD5 / INV_BUTTON1 / OPLOC1 / RESUME_PAUSEBUTTON / IDK_SAVEDESIGN, 3 × `::getcoord` | 3@0 — refused packets are client events |
| 22 × refused IF_BUTTON, 2 × `::getcoord` | 2@1 — 20 client events end the tick's decoding |
| 24 × EVENT_CAMERA_POSITION, 2 × `::getcoord` | 2@1 |
| 24 × NO_TIMEOUT / ANTICHEAT_CYCLELOGIC7 / MAP_BUILD_COMPLETE, 2 × `::getcoord` | 2@0 — no decoder is bound, nothing is counted |
| 4 × MOVE_GAMECLICK, 3 × `::getcoord` | 1@0, 2@1 |
| 8 × CLOSE_MODAL, 2 × `::getcoord` | 2@1 — CLOSE_MODAL is a user event |
| 19 camera, 4 `::getcoord`, 3 camera, 2 `::getcoord` | 4@0, 2@1 |

## A world without scripts

`ScriptProvider.parse` installs nothing if one script of the pack does not
decode, and the world then runs with no scripts at all: no [login] script, no
interface buttons, no ops. goscape does the same. `scriptless.sh` builds a
second work area whose pack has one damaged script; everything the engine
does by itself is compared there with nothing of the content's in the way:

```bash
tools/serverdiff/scriptless.sh            # after setup.sh: "$SERVERDIFF_WORK.scriptless"
SERVERDIFF_WORK=$SERVERDIFF_WORK.scriptless tools/serverdiff/both.sh login-new
```

At 4da090de, default seed: `login-new` (176 packets), `relog` (243) and `walk`
(240) are identical, STREAM and TICKS. (`relog` cannot log out there — the
logout button is a script — so it is a login, cheats and further logins that
are refused with reply 5.) They differed before "fix(world,rsbuf): a login
sets no APPEARANCE mask; a never-built appearance is still introduced whole
(DEVIATION RSBUF-D1)" (this branch): the first PLAYER_INFO is `e3664000` and
goscape's had an appearance block.

`newpair` is EXPECTED to differ there — DEVIATION RSBUF-D1. No [login] script
has built either player's appearance, the reference's rsbuf has no appearance
to put in the block that introduces one player to the other,
`PlayerRenderer.write` throws ("Tried to write a buf not cached!") and both
players are logged out on the tick the second arrives (166 and 87 packets). goscape introduces each to the other with a well-formed block and
keeps both (200 and 209).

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
   modules: `cd $SERVERDIFF_WORK/ts && node --import tsx lift/worldqueue.ts`
   is the world-queue loop on the reference's `LinkList`; its output is the
   expected values of `TestProcessWorldQueue_SelfRequeue`.

## What is where

| path | |
|---|---|
| `env.sh` | settings, all from the environment |
| `setup.sh` | builds `$SERVERDIFF_WORK`: `ts/` (symlinks into the reference + copies of what it writes), `gocache/` (the reference's packed files plus `server/maps/` in goscape's layout, checked byte for byte against the reference's map streams), `go/goscape.yaml`, `prot.json`, `bin/` |
| `run.sh`, `both.sh`, `all.sh`, `build.sh` | see above |
| `ts/diffapp.ts` | Engine-TS entry point: seeds the random stream, starts the login/friend/logger servers as workers, boots the world unarmed, runs one cycle per `tick` command |
| `ts/mkdb.mjs` | builds the sqlite template from the reference's prisma migration SQL (the prisma CLI needs the network) |
| `ts/lift/` | pieces of reference logic lifted to run alone (`debugprocstat.ts`: what a debugproc's arguments become) |
| `cmd/gosrv` | goscape: `cmd/goscape/app` with the step clock and the random stream installed |
| `cmd/driver` | the scripted client and the comparison |
| `cmd/driver/scenarios.go` | the scenarios |
| `cmd/driver/packets.go` | client packet layouts |
| `cmd/driver/npcinfo.go` | reader for the NPC_INFO / PLAYER_INFO bit sections |
| `cmd/driver/scenarios2.go` | the scenarios from `anticheat` down |
| `cmd/driver/scenarios_gap.go` | `itest`, `trackskip`, `newpair`, `effects` |
| `scriptless.sh` | a second work area on a pack with one damaged script: both servers with no scripts at all |
| `cmd/driver/realclient.go` | the background traffic of a real client |
| `cmd/driver/anticheat.go` | the client's ANTICHEAT_* packets: what each is, when it is sent |
| `cmd/driver/route.go` | client-side route finding for MOVE_GAMECLICK / MOVE_OPCLICK / MOVE_MINIMAPCLICK, and the clicks that send them |
| `tracecmp.py` | compares two random-draw traces |
| `errlog.py` | compares the script errors the two servers logged |
| `probe/` | probe scripts and locs, and the build of a pack that has them |
| `cmd/driver/scenarios_probe.go` | the scenarios that need that pack |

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
| `anticheat` | every ANTICHEAT_* packet the client has, where the client puts it: OPLOGIC1..9 with the clicks they ride on (before the route for locs, between MOVE_OPCLICK and the op packet for objs and players), CYCLELOGIC1..6; the two random-length ones several times, also in front of a route five user packets deep |
| `minimap` | MOVE_MINIMAPCLICK with its 14-byte trailer: out of the castle courtyard and back, walking and running, re-aimed mid-run, interrupted by a ground click, onto a tile inside a wall (the route ends next to it), onto the player's own tile |
| `respawn-long` | an ugthanki (respawnrate=700, the longest in the content) is killed in the desert; ~700 ticks later the same npc index is back — with the desert's thirst and its wolves meanwhile |
| `locs` | a door opened; the castle stairs up and down by OPLOC1, OPLOC2, OPLOC3 and through the "which way" dialogue (IF_BUTTON on a resume button); a tree chopped down |
| `items` | eat, wield, take off, drag (INV_BUTTOND), empty, tinderbox on logs both ways round (OPHELDU), a fire and its ashes |
| `tabs` | the side tabs' buttons — run, auto-retaliate, emotes, attack styles, prayers without and with the level, options, the music player — and CHAT_SETMODE, TUT_CLICKSIDE, IDLE_TIMER |
| `social` | the friend server's other requests: private chat set to friends and to off while a friend watches, a friend removed, ignores added and removed, names nobody has, REPORT_ABUSE twice |
| `bankx` | the count dialog (deposit X, withdraw X, 0, a negative count, a count nobody asked for, a dialog abandoned), notes, insert mode, drags in the bank |
| `magic` | low alchemy on a held item (OPHELDT), telekinetic grab (OPOBJT), an item used on an npc (OPNPCU), wind strike at a rat until it dies (OPNPCT, the projectile), a teleport |
| `ranged` | a bow and arrows wielded, a rat shot dead, an arrow picked up |
| `wild` | two players in level-27 wilderness; one kills the other (OPPLAYER2) as they run; the respawn, the loot, logging out too soon |
| `tutorial` | a new account's first minutes, played as the client plays them: the guide's question and pages, TUT_FLASH answered with TUT_CLICKSIDE, a door, the survival expert, a tree |
| `witch` | an NPC's script that takes a player (p_finduid), suspends ON the player and is resumed by the player: the witch of Witch's House throws a trespasser out |
| `slayer` | the skill that 291 brought: an assignment from the Slayer Master in Burthorpe and his shop; a rat killed for a task of one rat, for its experience and the end of the task; a fight with an abyssal demon, which teleports itself (`npc_telejump`) and the player when it is hit |
| `debugproc` | debugprocs with a STAT parameter given names that are no stat (`~minstat nosuchstat`, `~stat_drain nosuchstat 1 50`, ...): the parameter is no int argument and the later ints move down |
| `ontile` | six rats spawned on the player's tile and attacked from there: the step off the target's tile, in a random direction |
| `useon` | an item used on a player (OPPLAYERU), a spell cast on one outside the wilderness (OPPLAYERT), items used on a loc (OPLOCU) and on a ground obj (OPOBJU) |
| `itest` | the content's own interaction tests, `::~itele` and then `::~itest 1` to `36` ([debugproc,itest], `scripts/_test/scripts/cheats/cheat_interactions.rs2`), 24 ticks each: scenes of npcs, locs and objs the player is made to act on with p_opnpc / p_oploc / p_opobj, several continuing after a `world_delay` or changing the npc's mode or type under the player |
| `trackskip` | Attack clicked on every tick from 170 to 240 by a player already beside the npc. At the 225 and 244 pins such a click ends the player's turn in `World.processClientsIn` before its input tracking and holds an ENABLE_TRACKING back; at this pin the tracking runs before the client's packets are read (World.ts:615) and sends the client nothing (there is no ENABLE_TRACKING: `InputTracking` only buffers the client's EVENT_* packets for the logger), so what is compared here is 70 ticks of an op on an npc one tile away |
| `newpair` | two new accounts arrive on the same tile one after the other and stay in the tutorial; one walks round the other. Also the two-player scenario for a world without scripts (see "A world without scripts"), where it is expected to differ |
| `effects` | public chat with every effect and colour there is and the first that are none, heard by a second player |
| `probe-errors`, `probe-multiloc`, `probe-bigbank` | not in `-list`: needs a script pack with the probe scripts in it, see "Probing with scripts of your own" |

Scenarios from `combat` down (except `social`) run their sessions as "real
clients" (`realclient.go`): every click is preceded by the mouse packets a
click produces and, for a click in the world, by the client's route — a single
point, the player's own tile, when the player already stands where the click
needs them (the client always sends one); between clicks the session sends
what the client's game loop sends by itself, the periodic ANTICHEAT_CYCLELOGIC
packets and the four keep-alives of a scene rebuild included.

## Limits

- The driver is not the client. The route it sends comes from goscape's
  pathfinder package run over the packed collision map, not from the client's
  own breadth-first search; both servers get the same bytes either way. The
  driver lays the static locs' collision on that map itself (`route.go`
  `clientMap`), as the Server does at startup — `GameMap.Init` only parses
  the locs, and without their walls every route is a straight line. That map
  is the STATIC one: a door a scenario has opened is still shut for the
  driver's routes. The click counters behind the ANTICHEAT_OPLOGIC packets
  start just under their thresholds in `anticheat` (a real session reaches
  them after 50 to 1,100 clicks of one kind).
- Not played by any scenario: OPLOC4/5, OPNPC4/5, OPHELD3, OPLOCT,
  INV_BUTTON on an overlay interface; routes of more
  than 25 turning points; the duel arena, multi-way combat, stalls and
  pickpocketing, random events, shops other than Lumbridge's; an idle logout
  (IDLE_TIMER does nothing on a debug node, which both servers are here);
  world reboot timers; a free world; more than two players. The saved
  character file itself is never compared, only what a login after it shows.
- Under load (several scenarios at once on one machine) a client packet can
  reach goscape after the tick that should have read it has started; the
  transcript then shows a block of packets one tick late. Rerun the scenario
  alone before believing such a difference.
- `-quiet` (12 ms of silence on every connection) is how the driver decides a
  tick's output is complete. Rerun before believing a TICKS-only difference.
- Random draws made off the tick would break the lockstep; neither server
  makes any. (The two login-seed words come from the system's random source,
  so a transcript shows `+seed` for them; the driver puts them into its login
  block, where both servers check them.)
- Engine-TS answers logins from a worker thread. `-settle` is what guarantees
  the answer is queued before the tick that should admit the player; raise it
  on a slow machine.

## Probing with scripts of your own

A question about the script runtime that no script of the content asks can be
put to both servers with a script written for it: `probe/build.sh` turns a
work directory into one whose script pack was compiled — by the REFERENCE's own
compiler — from a private copy of the content with the files `probe/*.rs2`, `probe/*.loc`
and `probe/*.npc` added, and points goscape at the same pack.

```bash
export SERVERDIFF_WORK=<a work directory used for nothing else>
tools/serverdiff/setup.sh && tools/serverdiff/probe/build.sh
SERVERDIFF_CONTENT=$SERVERDIFF_WORK/probe-content tools/serverdiff/both.sh probe-errors
```

`probe-errors` plays `zz_error.rs2`: 32 debugprocs, 31 of which fail, one for
each class of script error and each shape of its report — validators, null
pointers, protected access, inventory slots, TypeErrors of the JavaScript
engine, the instruction limit, the frame limit, a backtrace through jumps and
procs, a message longer than the chat box, scripts that fail in the world's
hands or from the player's queue — and compares the MESSAGE_GAME lines and the
log. The compiler refuses a command with nothing bound, so
`probe/probepointers.ts` removes the pointer table's entries of `last_slot`,
`npc_say` and `mes` before it runs; everything else is the reference's.
`probe/probebuild.ts` keeps the packer's process alive until it is done (node 26
ends it early otherwise).

At 4da090de, default seed: identical, STREAM and TICKS (1130 packets), and the
31 logged reports.

Four more play `zz_rev291.rs2`, `.loc` and `.npc`: what revisions 289 and 291
brought and hardly any config of the content uses yet. All are identical.

- `probe-multiloc` (1138 packets) clicks every option of two locs that have
  another's options, one by the value of a varbit and one by that of a varp:
  values with a loc, without one and past the last, and an option that is
  hidden.
- `probe-multinpc` (1127) does the same with two npcs.
- `probe-telejump` (776 and 685): what two players see of an npc that
  `npc_tele` moves and of one that `npc_telejump` does.
- `probe-bigbank` (735) fills each of the bank's 288 slots, whose count takes
  two bytes, and changes slots on both sides of 128, where a slot's number
  starts to take two.

For the locs and npcs `probe/build.sh` gives both servers the client's config
file of the probe pack as well, where their options are; what a client is sent,
and its checksum, stay the reference's.

## Carrying this to another revision

The Go side builds against the branch it lives on, so the seams must exist
there first: `pkg/util/random` (and every engine random draw going through it)
and `world.Config.TickClock`.

Revision-specific, in the order you will meet them:

1. **`setup.sh`, the block marked `REVISION-SPECIFIC: how the pin is
   configured`.** At 4da090de Engine-TS reads `data/config/world.json`
   (`src/util/WorldConfig.ts`). Earlier pins read a `.env`
   (`src/util/Environment.ts`): write the same settings there — login and
   friend servers in-process (`EASY_STARTUP`), login/friend enabled with the
   ports from `env.sh`, auto-registration (no website registration), no live
   reload / build on startup, the absolute content directory, the game port.
   The second marked block checks the map streams: 4da090de keeps them in the
   store `data/pack/server/maps`, earlier pins in a directory of that name
   (handled; goscape then loads them in file-name order, and those pins load
   them in `readdir` order — static npc ids are only comparable if the two
   orders agree on your file system).
2. **`ts/diffapp.ts`.** It relies on: `World.start(skipMaps, startCycle)` and a
   `World.cycle()` that re-arms itself with one `setTimeout` (swallowed);
   `src/login.ts`, `src/friend.ts`, `src/logger.ts` as worker entry points (what
   `app.ts` starts under easy startup — copy whatever that pin's `app.ts`
   does); `JavaRandom` being the generator behind the RANDOM script commands;
   `ServerGameProt`, `ServerGameZoneProt`, `ClientGameProt` each exporting
   static members with `id` and `length`; `CrcTable`. Check each against the
   pin's `src/app.ts` and `src/engine/World.ts`. Engine modules must be
   imported after `World` (circular imports).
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
   local coordinates here (`src/network/rsbuf/info.ts`; at pins where rsbuf is
   an external package, read the client's `getNpcPos` / `getPlayer*`). The
   terminator is the all-ones index.
8. **`cmd/driver/describe.go`** inventory packets (`UpdateInvFullEncoder`),
   `UPDATE_PID`, `REBUILD_NORMAL` layouts.
9. **`cmd/driver/realclient.go`.** The cadence comes from that revision's
   client game loop (goscape-client `pkg/jagex2/client/client.go` `GameLoop`).
   Mouse tracking, `EVENT_CAMERA_POSITION`, `EVENT_APPLET_FOCUS` and
   `MAP_BUILD_COMPLETE` are new in 254; `ANTICHEAT_CYCLELOGIC7` likewise.
   Remove what the pin's `ClientGameProt` does not have.
10. **`cmd/driver/scenarios.go`.** Content names (`logout:try_logout`,
    `inventory:inv`, `bank_side:inv`, `shop_template:inv`, `trademain:accept`,
    npc and obj names) are resolved from the content's `pack/*.pack`; the
    cheats and debugprocs used (`::setvar`, `::tele`, `::give`, `::setstat`,
    `::npcadd`, `::getcoord`, `~bank`, `~killme`) must exist at the pin.
    Coordinates are Lumbridge's.
11. **`cmd/driver/compare.go` `floating`**: the friend-server packets.

Known differences that are deliberate are listed in `docs/PORTING.md`; a
scenario that exercises one is marked "expected to differ" above.
