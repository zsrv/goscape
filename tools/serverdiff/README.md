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

Three packets are left out of the TICKS pass (they are in the STREAM pass):
`UPDATE_FRIENDLIST`, `UPDATE_IGNORELIST`, `MESSAGE_PRIVATE`. Engine-TS writes every packet to the socket the moment it
is generated, and these are generated between ticks, when its friend server
answers; goscape applies friend-server answers at the start of the next tick.
The order on the wire is the same; the driver cannot tell "end of tick N" from
"between N and N+1".

Transcript lines: `A> NAME hex` sent, `A< NAME hex` received,
`== tick N draws +K` a tick and the random numbers it consumed. `[...]` after
NPC_INFO / PLAYER_INFO is the driver's reading of the bit section (npcs
entering and leaving view, own position). `#` lines are notes and are ignored
by the comparison.

A scenario that could not go on (an npc it needs is not in view, an item is
not where it expects) panics in the driver, on both servers at the same
place: the transcripts are then identical and short. `all.sh` prints
`SCENARIO DID NOT FINISH` for such a run; with `both.sh`, look for `# PANIC`.

The last line of a goscape transcript, `# pointer guard refusals: N`, is the
number of scripts goscape's run-time pointer guard stopped during the scenario
(`pkg/script.GuardRefusals`, DEVIATION SYNC289-D5). Engine-TS has no such
guard — at this pin a command's pointer requirements are checked by the
compiler only — so every one of them is a script Engine-TS ran to its end.
It must be 0; `all.sh` prints it with each scenario's summary.

`logged script errors: Engine-TS N, goscape N, identical` compares what the two
servers LOGGED for scripts that failed (`errlog.py`): the report Engine-TS
prints with `console.error` against the "report" attribute of goscape's record.

At 8a984057, default seed (32 scenarios): 31 identical, 44 connections,
38,501 packets over 4,934 ticks, no pointer-guard refusal; `linger-overlap`
differs as described next.

One scenario is EXPECTED to differ on this branch:

- `linger-overlap` — DEVIATION C01-D2: Engine-TS stops serving a reconnected
  client once its superseded socket closes; goscape keeps serving it.

`limits` — bursts above the per-tick packet limits — is identical: a user
packet whose handler refuses it counts as a CLIENT event (limit 20 a tick), not
as a user event (limit 5), and a packet with no decoder counts as nothing.

What Engine-TS at 8a984057 does with each burst of `limits` (ticks counted
from the tick after the burst was sent; `n@t` = n `::getcoord` answers on that
tick):

| burst, sent in one tick | Engine-TS |
|---|---|
| 7 × `::getcoord` | 5@0, 2@1 — user events, 5 a tick |
| 6 × `::nosuchcheat`, 3 × `::getcoord` | 3@1 — an unknown cheat still counts as a user event |
| 6 × refused IF_BUTTON / OPNPC2 / OPPLAYER4 / OPOBJ3 / OPHELD5 / INV_BUTTON1 / OPLOC1 / RESUME_PAUSEBUTTON / IDK_SAVEDESIGN, 3 × `::getcoord` | 3@0 — refused packets are client events |
| 22 × refused IF_BUTTON, 2 × `::getcoord` | 2@1 — 20 client events end the tick's decoding |
| 24 × IDLE_TIMER, 2 × `::getcoord` | 2@1 — the one CLIENT_EVENT packet with a decoder |
| 5 × EVENT_TRACKING, 2 × `::getcoord` | 2@2 — RESTRICTED_EVENT, 2 a tick |
| 24 × NO_TIMEOUT / ANTICHEAT_CYCLELOGIC5 / ANTICHEAT_CYCLELOGIC3, 2 × `::getcoord` | 2@0 — no decoder is bound, nothing is counted |
| 4 × MOVE_GAMECLICK, 3 × `::getcoord` | 1@0, 2@1 |
| 8 × CLOSE_MODAL, 2 × `::getcoord` | 2@1 — CLOSE_MODAL is a user event |
| 19 IDLE_TIMER, 4 `::getcoord`, 3 IDLE_TIMER, 2 `::getcoord` | 4@0, 2@1 |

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

At 8a984057, default seed: `login-new` (150 packets), `relog` (217) and `walk`
(214) are identical, STREAM and TICKS. (`relog` cannot log out there — the
logout button is a script — so it is a login, cheats and further logins that
are refused with reply 5.) They differed before "fix(world,rsbuf): a login
sets no APPEARANCE mask; a never-built appearance is still introduced whole
(DEVIATION RSBUF-D1)" (this branch): the first PLAYER_INFO is `e3664000` and
goscape's had an appearance block.

`newpair` is EXPECTED to differ there — DEVIATION RSBUF-D1. No [login] script
has built either player's appearance, the reference's rsbuf has no appearance
to put in the block that introduces one player to the other,
`wasm.playerInfo` traps and both players are logged out on the tick the second
arrives (140 and 62 packets). goscape introduces each to the other with a
well-formed block and keeps both (174 and 183).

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
| `cmd/driver/scenarios.go`, `scenarios_gap.go`, `scenarios_error.go`, `scenarios_probe.go` | the scenarios |
| `cmd/driver/packets.go` | client packet layouts |
| `cmd/driver/npcinfo.go` | reader for the NPC_INFO / PLAYER_INFO bit sections |
| `scriptless.sh` | a second work area on a pack with one damaged script: both servers with no scripts at all |
| `cmd/driver/realclient.go` | the background traffic of a real client |
| `cmd/driver/route.go` | client-side route finding for MOVE_GAMECLICK / MOVE_OPCLICK / MOVE_MINIMAPCLICK, and the clicks that send them |
| `tracecmp.py` | compares two random-draw traces |
| `errlog.py` | compares the script errors the two servers logged |
| `probe/` | probe scripts and the build of a script pack that has them |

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
| `combat` | the nearest static rat the client's route reaches is attacked (MOVE_OPCLICK + OPNPC2) and killed; its drop — a rat's tail, the scenario starts Witch's Potion for it, a rat has no other — is taken; the respawn |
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
| `social` | CHAT_SETMODE in four combinations with private and public messages and a trade request under them, friend and ignore deletes, REPORT_ABUSE, the controls panel (run, auto-retaliate, an emote, a prayer), TUT_CLICKSIDE, the bank rearranged by dragging (insert and swap), and a REPORT_ABUSE with a reason out of range — an automated ban, which logs the reporter out |
| `debugproc` | debugprocs given a stat parameter that names no stat, one that does, and none: Engine-TS files the missing stat with the string arguments, so the script's other ints move down a place (`::~stat_drain bogus 2 10` drains stat 2 by 10) |
| `regen` | a level-1 player fights the Weaponsmaster across the npc's 101st and 201st turns, on which it regenerates: every hit's NPC_INFO carries its current hitpoints |
| `ontile` | `fight` without the step aside: six rats in turn are spawned on the player's tile and attacked from it. The player — and the rat, turning on a player that stands on it — steps off in a random cardinal direction |
| `trackskip` | Attack clicked on every tick from 170 to 240 by a player already beside the npc. The input tracking runs before the client's packets are read here (World.ts:624), so the ENABLE_TRACKING due around tick 200 goes out in the middle of the clicking (at the 225 and 244 pins the clicks hold it back) |
| `witch` | an NPC's script that takes a player with `p_finduid` and suspends on that player: the witch of Witch's House catches the player in her garden — "Stop! Thief!", `p_delay(1)`, the curse, `p_delay(3)`, and the player is thrown out |
| `itest` | the content's own interaction tests, `::~itest 1` to `36` (cheat_interactions.rs2), 24 ticks each: scenes of npcs, locs and objs the player is made to act on with p_opnpc / p_oploc / p_opobj, several continuing after a `world_delay` or changing the npc's mode or type under the player |
| `scripterr` | script errors from the content's own debugprocs, given arguments their commands refuse: eight of them, each told to the player in four or more MESSAGE_GAME (the error, the file, the backtrace, wrapped at the chat box's width) |
| `newpair` | two new accounts arrive on the same tile one after the other and stay in the tutorial; one walks round the other. Also the two-player scenario for a world without scripts (see "A world without scripts"), where it is expected to differ |
| `probe-error`, `probe-errors` | not in `-list`: need a script pack with the probe scripts in it, see "Probing with scripts of your own" |

Scenarios from `combat` down run their sessions as "real clients"
(`realclient.go`): a click in the world is preceded by the client's route and
by the ANTICHEAT_OPLOGIC packet the client attaches to it, and between clicks
the session sends what the revision-245.2 client's game loop sends by itself
(it has no mouse, camera or focus packets): the six ANTICHEAT_CYCLELOGIC
packets, IDLE_TIMER, NO_TIMEOUT and, while the server has input tracking
enabled, the EVENT_TRACKING reports.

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
compiler — from a private copy of the content with `probe/*.rs2` added, and
points goscape at the same pack.

```bash
export SERVERDIFF_WORK=<a work directory used for nothing else>
tools/serverdiff/setup.sh && tools/serverdiff/probe/build.sh
SERVERDIFF_CONTENT=$SERVERDIFF_WORK/probe-content tools/serverdiff/both.sh probe-errors
SERVERDIFF_CONTENT=$SERVERDIFF_WORK/probe-content tools/serverdiff/both.sh probe-error
```

`probe-errors` plays `zz_error.rs2`: 31 debugprocs, 30 of which fail, one for
each class of script error and each shape of its report — validators, null
pointers, protected access, inventory slots, TypeErrors of the JavaScript
engine, the instruction limit, the frame limit, a backtrace through jumps and
procs, a message longer than the chat box, scripts that fail in the world's
hands or from the player's queue — and compares the MESSAGE_GAME lines and the
log. `probe-error` plays `zz_probe_error.rs2`, 47 more cases and five of an
npc's own script. The compiler refuses a command with nothing bound, so
`probe/probepointers.ts` removes the pointer table's entries of the commands
the two files call that way before it runs; everything else is the
reference's. `probe/probebuild.ts` keeps the packer's process alive until it is
done (node 26 ends it early otherwise).

At 8a984057, default seed: both identical, STREAM and TICKS (955 and 988
packets), and the 30 and 47 logged reports.

## Carrying this to another revision

The Go side builds against the branch it lives on, so the seams must exist
there first: `pkg/util/random` (and every engine random draw going through it)
and `world.Config.TickClock`.

Revision-specific, in the order you will meet them:

1. **`setup.sh`, the block marked `REVISION-SPECIFIC: how the pin is
   configured`.** At 8a984057 Engine-TS reads `data/config/world.json`
   (`src/util/WorldConfig.ts`). Earlier pins read a `.env`
   (`src/util/Environment.ts`): write the same settings there — login and
   friend servers in-process (`EASY_STARTUP`), login/friend enabled with the
   ports from `env.sh`, auto-registration (no website registration), no live
   reload / build on startup, the absolute content directory, the game port.
   The second marked block checks the map streams: 8a984057 keeps them in the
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
   the revision byte, the number of
   archive CRCs (nine here), the reply (ONE byte here: 2, or 18 / 19 for a
   staff level of 1 / 2 and above; three bytes from 254 on). It uses the branch's own
   `pkg/io/protocol/login/req`.
6. **`cmd/driver/packets.go`.** One function per client packet, each citing
   the decoder it mirrors (`src/network/game/client/codec/*Decoder.ts`). Pins
   whose decoders use the alternate byte orders (`g2_alt1`, `ig2`, …) need the
   matching writers here. Check every decoder a scenario uses.
7. **`cmd/driver/npcinfo.go`.** Bit widths of the info packets: npc index 13
   bits, npc type 11 bits, player index 11 bits, 5-bit signed offsets, 7-bit
   local coordinates here (`src/network/rsbuf/info.ts`; at pins where rsbuf is
   an external package, read the client's `getNpcPos` / `getPlayer*`). The
   terminator is the all-ones index.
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
11. **`cmd/driver/compare.go` `floating`**: the friend-server packets.

Known differences that are deliberate are listed in `docs/PORTING.md`; a
scenario that exercises one is marked "expected to differ" above.
