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
  `pkg/util/random.SetSource` in goscape. At this pin (e1dea19f, revision
  225) the RANDOM / RANDOMINC script commands scale `JavaRandom.nextDouble`,
  which `diffapp.ts` routes through the same stream. A run only stays in step
  if both servers make the same draws in the same order, so the per-tick draw
  count in a transcript is itself a check on the game logic;
- **fed the same key for the one choice that is not a draw of that stream**:
  the direction an entity standing ON its target steps off in. At this pin
  Engine-TS takes it from the `@2004scape/rsmod-pathfinder` WebAssembly
  module, which draws it with Rust's `thread_rng` — ChaCha12, keyed with 32
  bytes it asks `globalThis.crypto.getRandomValues` for. `diffapp.ts` answers
  that request with bytes of a second seeded stream, and `cmd/gosrv` gives
  goscape a replica of the generator (`pkg/util/random.ThreadRngCardinal`)
  keyed with the same bytes. The number of such steps per tick is in the
  transcript too.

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
SEED=777 tools/serverdiff/all.sh             # every scenario on it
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

The driver hangs up at LOGOUT, as the client does (`A> HANGUP`): nothing a
server writes to a connection after a LOGOUT is compared. Engine-TS does
write more after an automated ban — a second LOGOUT, from `removePlayer`,
within the second its closed socket stays open — and goscape writes nothing
to a connection it has closed (found by `social`; a recorded difference).

`CLOSED`, the end of any other connection, IS compared: at this pin
`TcpClientSocket.close()` ends the socket from a one-second timer
(`setTimeout(() => this.socket.end(), 1000)`), goscape keeps a connection it
has closed open for the same second (`outboundWriter.closeDelay`), and the
driver sees both end in the same place.

The order on the wire is the same; the driver cannot tell "end of tick N" from
"between N and N+1".

Transcript lines: `A> NAME hex` sent, `A< NAME hex` received,
`== tick N draws +K` a tick and the random numbers it consumed, with
` steps +M` when M entities stepped off their target's own tile in it. `[...]` after
NPC_INFO / PLAYER_INFO is the driver's reading of the bit section (npcs
entering and leaving view, own position). `#` lines are notes and are ignored
by the comparison.

Seed 12345 with `itest`, `trackskip` and `newpair` added (38 scenarios in
`-list`): 37 identical, 54 connections, 50,074 packets over 6,026 ticks;
`linger-overlap` differs as described next. No run needed a rerun.

One scenario is EXPECTED to differ on this branch:

- `linger-overlap` — DEVIATION C01-D2: Engine-TS stops serving a reconnected
  client once its superseded socket closes; goscape keeps serving it. At this
  pin the engine itself closes the superseded socket one second after the
  reconnect (the timer above), so the reconnected client is cut off whatever
  the old client does: from the second tick after the reconnect Engine-TS
  sends it nothing (693 packets against goscape's 850 in the recorded run).
  The bystander's stream differs too (the same 665 packets, 31 of them with
  other bytes: 25 PLAYER_INFO and 6 NPC_INFO), because the reconnected
  player's walks are not acted on — the player is somewhere else, and an npc
  walking past it steps differently. The random draws per tick stay equal.

`limits` is identical. What Engine-TS at e1dea19f does with each burst (ticks
counted from the tick that read the burst; `n@t` = n `::getcoord` answers on
that tick), and goscape with it:

| burst, sent in one tick | Engine-TS and goscape |
|---|---|
| 7 × `::getcoord` | 5@0, 2@1 — user events, 5 a tick |
| 6 × `::nosuchcheat`, 3 × `::getcoord` | 3@1 — an unknown cheat still counts as a user event |
| 6 × refused IF_BUTTON / OPNPC2 / OPPLAYER4 / OPOBJ3 / OPHELD5 / INV_BUTTON1 / OPLOC1 / RESUME_PAUSEBUTTON / IDK_SAVEDESIGN, 3 × `::getcoord` | 3@0 — refused packets are client events |
| 22 × refused IF_BUTTON, 2 × `::getcoord` | 2@1 — 20 client events end the tick's decoding |
| 24 × IDLE_TIMER, 2 × `::getcoord` | 2@1 — the one CLIENT_EVENT packet with a decoder |
| 5 × EVENT_TRACKING, 2 × `::getcoord` | 2@2 — RESTRICTED_EVENT, 2 a tick |
| 5 × REBUILD_GETMAPS, 2 × `::getcoord` | 2@2 — RESTRICTED_EVENT, 2 a tick |
| 24 × NO_TIMEOUT / EVENT_CAMERA_POSITION / ANTICHEAT_CYCLELOGIC5 / ANTICHEAT_CYCLELOGIC3, 2 × `::getcoord` | 2@0 — no decoder is bound, nothing is counted |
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

At e1dea19f, default seed: `login-new` (146 packets), `relog` (213) and `walk`
(210) are identical, STREAM and TICKS. (`relog` cannot log out there — the
logout button is a script — so it is a login, cheats and further logins that
are refused with reply 5.) They differed before "fix(world,rsbuf): a login
sets no APPEARANCE mask; a never-built appearance is still introduced whole
(DEVIATION RSBUF-D1)" (this branch): the first PLAYER_INFO is `e3664000` and
goscape's had an appearance block.

`newpair` is EXPECTED to differ there — DEVIATION RSBUF-D1. No [login] script
has built either player's appearance, the reference's rsbuf has no appearance
to put in the block that introduces one player to the other,
`wasm.playerInfo` traps and both players are logged out on the tick the second
arrives (135 and 57 packets). goscape introduces each to the other with a
well-formed block and keeps both (170 and 179).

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
| `setup.sh` | builds `$SERVERDIFF_WORK`: `ts/` (symlinks into the reference + copies of what it writes), `content/` (a private view of the content checkout: symlinks, `pack/` copied), `gocache/` (links to the reference's `data/pack/client` and `data/pack/server`, which goscape reads as they are at this pin), `go/goscape.yaml`, `prot.json`, `bin/` |
| `run.sh`, `both.sh`, `all.sh`, `build.sh` | see above |
| `ts/diffapp.ts` | Engine-TS entry point: seeds the random stream, routes JavaRandom through it, keys the path finder wasm's generator and counts its steps, fixes the map load order, starts the login/friend/logger servers as workers, boots the world unarmed, runs one cycle per `tick` command |
| `ts/mkdb.mjs` | builds the sqlite template from the reference's prisma migration SQL (the prisma CLI needs the network) |
| `ts/lift/` | pieces of reference logic lifted to run alone: `worldqueue.ts`, `modalopen.ts`, `npcregen.ts` (Npc.processRegen), `debugprocstat.ts` (a debugproc's STAT argument), `npcqueue.ts` (the queue ids of npc_queue and npc_walktrigger: `modules/world/testdata/ts225_npcqueue.txt`), `protect.ts` (the life of the protected-access pointers: `modules/world/testdata/ts225_protect.txt`), `scriptdecode.ts` + `scriptdecode_inputs.py` (ScriptFile.decode and ScriptProvider.parse on malformed bytes: the corpus of `pkg/script`'s differential tests) |
| `cmd/gosrv` | goscape: `cmd/goscape/app` with the step clock, the random stream and the wasm generator's replica installed |
| `cmd/driver` | the scripted client and the comparison |
| `cmd/driver/scenarios.go` | the scenarios |
| `cmd/driver/packets.go` | client packet layouts |
| `cmd/driver/npcinfo.go` | reader for the NPC_INFO / PLAYER_INFO bit sections |
| `cmd/driver/realclient.go` | the background traffic of a real client, its input report and its op counters |
| `cmd/driver/clicks.go` | clicks as the client makes them: the route, the ANTICHEAT_OPLOGIC packet when it is due, the op; the minimap click and its trailer |
| `cmd/driver/scenarios_client.go` | the scenarios for what a real client sends that the first seventeen did not |
| `cmd/driver/scenarios_more.go` | ten more of them: locs, items, tabs, social, bankx, magic, ranged, wild, tutorial, useon |
| `cmd/driver/scenarios_gap.go` | `itest`, `trackskip`, `newpair` |
| `scriptless.sh` | a second work area on a pack with one damaged script: both servers with no scripts at all |
| `errlog.py` | compares the script errors in the two servers' logs of a run |
| `probe/` | probe scripts and the build of a pack that has them |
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
| `combat` | a static rat is attacked with a client route (MOVE_OPCLICK + OPNPC2), killed with Witch's Potion started (`::setvar hetty 1`), the rat's tail it then drops taken — the scenario stops if the tail is not in the inventory; the rat respawns |
| `shop` | the Lumbridge general store: open, value, buy 1, buy 5, sell, close; stock regeneration |
| `client` | a session shaped like a real client: the map request, routed clicks, camera reports, the periodic ANTICHEAT_CYCLELOGIC packets, keep-alives |
| `limits` | bursts above the per-tick packet limits (table above) |
| `trade` | two players trade (offer, take back, accept, confirm); a second trade is declined |
| `follow` | one player follows another on a loop |
| `death` | a player dies next to another and respawns |
| `ontile` | `fight` without the step aside: six rats in turn are spawned on the player's tile and attacked from it — the step off the target's tile, by player and rat, is compared (it panics if no such step was taken) |
| `anticheat` | the nine ANTICHEAT_OPLOGIC packets, each in front of the click the client attaches it to, by a client that has just logged in and again with every counter at its threshold |
| `minimap` | MOVE_MINIMAPCLICK with the client's 14-byte trailer: through the castle gate, running, with the camera turned, to a tile that cannot be reached, with the bank open |
| `respawn` | an Ugthanki (respawnrate=700, the longest of any statically spawned npc) is killed and every tick is stepped until it is back |
| `tracking` | a whole input-tracking session: ENABLE_TRACKING, the client's EVENT_TRACKING reports, FINISH_TRACKING, the 16-tick close — next to a client that never reports |
| `routine` | the everyday packets: Eat, Wield, an item dragged, tinderbox on logs, a spell on an item, an npc and a player, an item used on an npc, a loc, a player and a ground obj, a tree chopped down and growing back, a door, a ladder up and down, chat settings, a friend and an ignore removed, a report, a side tab clicked on tutorial island |
| `debugproc` | debugprocs with typed parameters, given a stat name that is no stat; three script errors, one of them wrapped |
| `witch` | an npc's script that takes the player with `p_finduid` and suspends ON the player: the witch of Witch's House sees the player in her garden, `p_delay`s twice and teleports them out |
| `locs` | a door opened, the castle stairs up and down by every option, a tree chopped down and its regrowth |
| `items` | held items: eat, wield and take off, drag, empty, tinderbox on logs twice, a trade request; the fires burn out |
| `tabs` | the side tabs: run, auto-retaliate, emotes, attack styles, prayers without and with the level, options, the music player; chat modes, a tutorial tab click, the idle timer |
| `social` | friends and ignores added, removed and removed again, private chat set to friends and off, a private message to nobody, reports — one with a reason out of range, which is an automated ban |
| `bankx` | the bank's count dialog (deposit X, withdraw X, 0, a negative count, a count nobody asked for), notes, drags inside the bank |
| `magic` | low alchemy, telekinetic grab, an item used on an npc, wind strike at a rat until it dies, a teleport |
| `ranged` | a bow and arrows wielded, a rat shot dead, the arrows on the ground |
| `wild` | two players in the wilderness: one kills the other; the skull, the respawn, the drop, a logout refused |
| `tutorial` | a new account as a client plays it: the guide, the door, the survival expert, the flashing tab clicked, a tree |
| `useon` | an item used on a player, a spell cast on one, an item used on a door and on an obj on the ground |
| `itest` | the content's own interaction tests, `::~itele` and then `::~itest 1` to `36` ([debugproc,itest], `scripts/_test/scripts/cheats/cheat_interactions.rs2`), 24 ticks each: scenes of npcs, locs and objs the player is made to act on with p_opnpc / p_oploc / p_opobj, several continuing after a `world_delay` or changing the npc's mode or type under the player |
| `trackskip` | Attack clicked on every tick from 170 to 240 by a player already beside the npc — an op with no route, which ends the player's turn in `World.processClientsIn` before its input tracking (World.ts:630-633, :646): the tracking window due around tick 200 opens on the first tick without a click (ENABLE_TRACKING on tick 241 with the default seed) |
| `newpair` | two new accounts arrive on the same tile one after the other and stay in the tutorial; one walks round the other. Also the two-player scenario for a world without scripts (see "A world without scripts"), where it is expected to differ |
| `probe-protect` | not in `-list`: needs a script pack with probe scripts in it, see "Probing with scripts of your own" |
| `probe-errors` | not in `-list`: the same pack; one debugproc per class of script error |

Scenarios from `combat` down run their sessions as "real clients"
(`realclient.go`): a click in the world is preceded by the client's route, and
between clicks the session sends what the revision-225 client's game loop
sends by itself, including the REBUILD_GETMAPS of a client with an empty cache
after every REBUILD_NORMAL — so these scenarios also compare the DATA_LAND /
DATA_LOC streams the server answers with (70 packets after a login at
Lumbridge) — and the two scrambled ANTICHEAT_CYCLELOGIC2 / 6 blocks, which a
session only reaches after 47 and 60 ticks. This revision has no mouse or
focus packets.

Every scenario has been run with seeds 12345 and 777, and `combat`, `fight`,
`death`, `shop`, `walk` and the seven from `ontile` to `debugproc` with 4242
as well: 82 runs, identical but for `linger-overlap`. A scenario's clicks follow what
the server sent (which npc is nearest, where it died), so another seed is
another session, not the same one with other dice.

## Limits

- The driver is not the client. The route it sends comes from goscape's
  pathfinder package run over the packed collision map, not from the client's
  own breadth-first search; both servers get the same bytes either way. The
  client's own random numbers (the scrambled blocks) are a fixed sequence, and
  its input report is a mouse that moves one pixel every 60 ms.
- The ANTICHEAT_OPLOGIC counters are SET to their thresholds for the second
  half of `anticheat` rather than clicked up to them (55 to 130 clicks each).
- The driver's map needs the locs' collision laid on it (`route.go`
  `clientMap`): `GameMap.Init` only parses locs, the Server lays their
  collision when it starts. Without it every route is a straight line and a
  player sent after an npc behind a wall is walked into the wall by both
  servers ("I can't reach that!") — which is how `combat` first ran here.
- The step off a target's own tile is compared through the wasm's key (see
  the top of this file), which rests on three things: the wasm asks
  `getRandomValues` for its key (it does under bun 1.2.20 and node 24: its
  getrandom takes Web Crypto before node's `crypto` module, so replacing
  `crypto.randomFillSync` does nothing); `diffapp.ts` answers only requests
  whose stack passes through the wasm's glue file; and goscape's replica
  matches the wasm (20 000 choices across two changes of key,
  `TestThreadRngCardinalMatchesTheWasm`). A run with the two sides keyed
  differently parts on the first such step (`ontile`, tick 16).
- The order mapsquares are loaded in — and with it every static npc's id — is
  the order `fs.readdirSync` lists `data/pack/server/maps`, which under bun is
  the file system's. goscape loads them in name order; `diffapp.ts` sorts the
  listing so the reference does the same. Nothing is compared about the
  reference's own order.
- `-quiet` (12 ms of silence on every connection) is how the driver decides a
  tick's output is complete. Rerun before believing a TICKS-only difference.
- Random draws made off the tick would break the lockstep. At this pin there
  are three per login, all on the connection path while no tick runs: the two
  login-seed words, and the input-tracking jitter drawn when the login is
  answered (Player construction).
- An input reaches a server's buffers a few milliseconds after the driver
  writes it, and the tick that should read it is asked for 3 ms later. On a
  loaded machine — five comparisons running side by side — an input can miss
  its tick on one server: in 82 runs it happened three times (seed 777: the
  character design of `fight` and of `minimap`, and the logout button of
  `routine`, each read a tick late by one server), and all three were
  identical when run alone, twice each. A difference that begins at an INPUT
  being handled a tick late is that; rerun without company.
- Two servers at once in ONE network namespace collide on their ports: run
  parallel comparisons from separate work directories AND, where every shell
  command has its own namespace, from separate commands.
- Engine-TS answers logins from a worker thread. `-settle` is what guarantees
  the answer is queued before the tick that should admit the player; raise it
  on a slow machine.

## What is still not compared

- A world that is not a debug world: the idle logout (IDLE_TIMER), the kick
  of a client that sends no input report, cheats refused to players. The
  harness runs both servers with debug on, which every scenario's `::` cheats
  need.
- More than two players in view of each other (three in `routine`, one of
  them on tutorial island); the duel arena; a trade or a fight interrupted
  by a logout.
- Level-up interfaces, music and jingles by region, members' content, most
  quests' own interfaces.
- Client packets no scenario sends: OPLOCT, OPNPC4, OPOBJ1/2/4/5, OPHELD3,
  OPPLAYER1, and a real OPLOC4 / OPLOC5 / OPNPC5 (the content has them only
  at the duel arena and on pets; `anticheat` sends them to targets without
  the option, which both servers refuse).
- What a server writes after a LOGOUT (above).
- The wording of script errors that neither the content nor the probes raise:
  `pkg/script`'s handler vectors compare the text of every one a command can
  raise, one command at a time.
- Public chat that the word filter rewrites.
- What a script does with the `undefined` string a debugproc's unknown STAT
  leaves behind (`debugproc` has no string parameter after one).
- A content reload (`::reload`) under players, and a server started on a
  script pack that does not load (tested in `modules/world` against the
  reference's loader run on its own, not whole server to whole server).
- Anything past a few hundred ticks: the longest scenario is `respawn`, 840
  ticks. The wasm changes its key after 16 384 words, far beyond any scenario
  (the replica is tested across two changes).
- The reference's own map load order, saves written to disk byte for byte,
  the login and friend servers themselves, and the web and management ports.

## Probing with scripts of your own

A question about the script runtime that no script of the content asks can be
put to both servers with a script written for it: `probe/build.sh` turns a
work directory into one whose pack was built — by the REFERENCE's own packer
— from a private copy of the content with `probe/*.rs2` added, and points
goscape at the same pack. `probe-protect` plays `zz_probe.rs2` and
`zz_probe_npc.rs2`: debugprocs that take protected access and are then
resumed by the world queue (`world_delay`), an npc (`npc_delay`) or the
player (`p_delay`, with a secondary protected player), and go on to need it.
`probe-errors` plays `zz_probe_error.rs2`: one debugproc per class of script
error — `error(..)`, the validators, missing pointers, protected access, an
iterator of an earlier tick, the JavaScript engine's own TypeErrors, the
instruction limit, a full call stack, backtraces through procs and labels, the
edges of the npc queue ids, and an error in a script the npc started. The
transcripts compare what the player is sent; `errlog.py` compares what the
two servers logged.

```bash
export SERVERDIFF_WORK=<a work directory used for nothing else>
tools/serverdiff/setup.sh && tools/serverdiff/probe/build.sh
SERVERDIFF_CONTENT=$SERVERDIFF_WORK/probe-content tools/serverdiff/both.sh probe-protect
SERVERDIFF_CONTENT=$SERVERDIFF_WORK/probe-content tools/serverdiff/both.sh probe-errors
tools/serverdiff/errlog.py probe-errors
```

At e1dea19f, seed 12345: `probe-protect` identical; `probe-errors` identical
(1,074 packets), and the same 35 script errors in both logs.

The reference's compiler refuses protected access after `npc_delay`
("Attempt to access corrupted pointer [ 'p_active_player' ]") and a command
without its pointer, so `probe/probebuild.ts` packs with those entries of the
compiler's pointer table relaxed; everything else about the build is the
reference's.

## Carrying this to another revision

The Go side builds against the branch it lives on, so the seams must exist
there first: `pkg/util/random` (and every engine random draw going through it)
and `world.Config.TickClock`.

Revision-specific, in the order you will meet them:

1. **`setup.sh`, the blocks marked `REVISION-SPECIFIC`.** At e1dea19f
   Engine-TS reads a `.env` (`src/util/Environment.ts`); 254 and later read
   `data/config/world.json`. The settings: login and friend servers
   in-process (`EASY_STARTUP`) and used (`LOGIN_SERVER`, `FRIEND_SERVER`),
   auto-registration (`WEBSITE_REGISTRATION=false`), no build on startup
   (`BUILD_STARTUP`, `BUILD_STARTUP_UPDATE`), the content directory
   (`BUILD_SRC_DIR`), the game port (`NODE_PORT`). The content directory is a
   private view with its own `pack/`, because the engine's dev thread — which
   `diffapp.ts` does not start — writes `pack/*.pack` there. The reference
   keeps its packed cache as plain files (`data/pack/client`,
   `data/pack/server`, maps in `data/pack/server/maps/`), which is goscape's
   layout too, so `gocache/` is two links; later pins keep the maps in
   `data/pack/.cache/maps-server.zip`.
2. **`ts/diffapp.ts`.** It relies on: bun as the runtime; `World.start(skipMaps,
   startCycle)` and a `World.cycle()` that re-arms itself with one `setTimeout`
   (swallowed); `src/login.ts`, `src/friend.ts`, `src/logger.ts` as worker
   entry points (what `app.ts` starts under easy startup); `JavaRandom.nextDouble`
   being the generator behind the RANDOM script commands (routed through the
   stream); `fs.readdirSync` deciding the map load order (sorted here; later
   pins read a zip in pack order); `World.createDevThread` (stubbed);
   `ServerGameProt`, `ServerGameZoneProt`, `ClientGameProt` each exporting
   static members with `id` and `length`; `CrcTable` (the eight archive CRCs
   `makeCrcs()` computes; the login block carries nine, the first zero);
   `@2004scape/rsmod-pathfinder` being a wasm whose `findNaivePath` export the
   engine calls through the module namespace and whose generator is keyed
   through `globalThis.crypto.getRandomValues` (the pins up to 254 depend on
   the same package; at 274 the path finder is TypeScript, the step is a
   `Math.random()` call and none of this applies).
   Engine modules must be imported after `World`.
3. **`ts/mkdb.mjs`.** Applies `prisma/singleworld/migrations/*/migration.sql`.
   A pin with a different schema directory needs the path changed.
4. **`prot.json`** is regenerated by `setup.sh` from the running reference:
   nothing to edit, but the driver assumes opcode + `length` (-1 / -2 for
   byte / short length prefixes) framing and ISAAC-masked opcodes.
5. **`cmd/driver/session.go` `login` and `javaSignedRSA`.** The login block:
   the 8 seed bytes the server sends on connect (read before the login block;
   there is no separate handshake request at this revision), the revision
   byte, the number of archive CRCs (nine here), the reply (ONE byte here: 2,
   or 18 for a staff account; three bytes from 254 on). It uses the branch's own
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
   client game loop (the reference Java client's `updateGame`). Here:
   REBUILD_GETMAPS after a REBUILD_NORMAL, EVENT_CAMERA_POSITION while an
   arrow key is held (six bytes, no decoder on the server), the
   ANTICHEAT_CYCLELOGIC1..6 counters, IDLE_TIMER, NO_TIMEOUT, the input report
   (EVENT_TRACKING). Mouse tracking packets, `EVENT_APPLET_FOCUS`,
   `MAP_BUILD_COMPLETE` and `ANTICHEAT_CYCLELOGIC7` are new in 254.
   `cmd/driver/clicks.go`: the ANTICHEAT_OPLOGIC thresholds, payloads and the
   menu actions they hang on (the client's `useMenuOption`), and the minimap
   click's trailer (`handleMinimapInput`).
10. **`cmd/driver/scenarios.go`.** Content names (`logout:try_logout`,
    `inventory:inv`, `bank_side:inv`, `shop_template:inv`, `trademain:accept`,
    npc and obj names) are resolved from the content's `pack/*.pack`; the
    cheats and debugprocs used (`::setvar`, `::tele`, `::give`, `::setstat`,
    `::npcadd`, `::getcoord`, `~bank`, `~killme`) must exist at the pin.
    Coordinates are Lumbridge's.
11. **`cmd/driver/compare.go` `floating`**: the friend-server packets.
12. **`cmd/driver/route.go` `clientMap`** lays loc collision the way the
    Server does at startup; follow the Server if that moves.

Known differences that are deliberate are listed in `docs/PORTING.md`; a
scenario that exercises one is marked "expected to differ" above.
