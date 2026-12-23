# PORTING.md

Active tracker of open deviations between goscape (Go) and the upstream
LostCityRS Engine-TS TypeScript reference (checked out alongside this repo
as `../Engine-TS`).

This is the **active backlog**. Closed/shipped rows + audit-history +
goscape-extensions inventory live in [`docs/PORTING-CLOSED.md`](docs/PORTING-CLOSED.md).

Post-Arc-22 (May 2026) the doc was split: ~25 closed rows + 8 PARITY
subsystem tables + extensions tables moved out, leaving only items that
need attention. **Update PORTING.md as a side effect of any work that
touches a tracked region; move rows to PORTING-CLOSED.md once shipped.**

## Legend

- 🚧 **DEVIATION** — known divergence; may or may not need a fix
- ❌ **GAP** — TS has the feature, Go doesn't (or stub-only)
- 🔒 **SECURITY** — exploit surface; fix priority
- ⚡ **PERF** — performance hotspot
- 📋 **BACKLOG** — open work with shippable spec
- ➕ **EXTENSION** — goscape adds capability beyond TS

Sev: 🔥 HIGH (real-world incident risk) / ⚠ MED (correctness or future-fragility) / ℹ LOW (docs / minor drift / deferred-by-design).

---

## 🚧 Open deviations

| Sev | Go file:line | TS source | Status | Size | Note |
|---|---|---|---|---|---|
| ℹ LOW | `pkg/gamedb/migrations/{sqlite,postgres}/000002_drop_chat.up.sql` + `modules/world/handlers_game.go` (`MESSAGE_PUBLIC` handler) + `modules/friends/handler.go` (`PrivateMessage` handler) | `FriendServer.ts:286-297` @e1dea19f (public chat persist) + `FriendServer.ts:266-284` @e1dea19f (PM persist) | ✅ EXCEPTION-DOCUMENTED | — | **Chat persistence (public_chat / private_chat) — DIVERGENCE.** TS persists public chat (`FriendServer.ts:286-297`) and PMs (`FriendServer.ts:266-284`) to central-DB tables. goscape retires both tables (migration `000002_drop_chat`) and emits `PublicChatEvent` (world module, `MESSAGE_PUBLIC` handler) / `PrivateChatEvent` (friends `PrivateMessage` handler) telemetry events instead — Kafka-only, fire-and-forget. The TS resolve-both-accounts silent-drop for PMs is preserved (`ResolvePrivateMessageEndpoints`). A deployment without a telemetry emitter records chat nowhere. Approved in `docs/superpowers/specs/2026-07-07-chat-kafka-only-design.md`. |
| ⚠ MED | `modules/world/tick.go` (`processLogins`, tag `DEVIATION C01-D1`) | `World.ts` processLogins reconnect branch; the commented-out rejection in `onLoginMessage` | ✅ EXCEPTION-DOCUMENTED | — | **Reconnect for a player who has just left.** A reconnect the login server accepted with `has_save` (the world still held the live player, so no save was returned) whose player has left the world before `processLogins` runs is rejected with reply 11. TS carries on into a normal login with the empty save — a blank character under the account's name, whose next save overwrites the real one. One-tick window; goscape keeps the save safe. 2026-11 audit. |
| ℹ LOW | `modules/world/player_script.go` (`HintCoord`) | `HintArrowEncoder.ts` (no branch for a type outside 1, 2..6, 10, -1) | ✅ EXCEPTION-DOCUMENTED | — | **HINT_ARROW with an offset outside 2..6 (U38-D1).** TS's encoder writes nothing, so the fixed 6-byte packet goes out as a bare opcode and corrupts the stream. goscape still writes the six bytes. No content passes such an offset. 2026-11 audit. |
| ℹ LOW | `pkg/rsbuf` (per-mask payload caches) | `@2004scape/rsbuf` 225 (`info.rs`; panics when a mask's payload was never cached) | ✅ EXCEPTION-DOCUMENTED | — | **Uncached mask payload.** Upstream throws, which ends the observer's session; goscape skips the write. Not reachable while masks and their data are set together. A nil say / chat with the mask set is treated as empty. 2026-11 audit. |
| ℹ LOW | `pkg/io/packet/packet.go` (`PJStr`) | `io/Packet.ts` `pjstr` | ✅ EXCEPTION-DOCUMENTED | — | **PJStr and bytes that happen to be valid UTF-8.** A string that is not valid UTF-8 is written back as its bytes. Bytes off the wire that form a valid multi-byte UTF-8 sequence are still written as the text they spell; TS writes them back unchanged. 2026-11 audit. |
| ℹ LOW | `pkg/zone/zone.go` (`AddStaticLoc`); `pkg/script/zone_cursor.go` | `Zone.ts` `addStaticLoc`; `ScriptIterators.ts` over `LinkList` nodes | ✅ EXCEPTION-DOCUMENTED | — | **Zone list corners.** Static locs are appended at boot without a duplicate search. A saved script iterator whose next entity moved to another zone returns it once and ends, where TS continues over the other zone's list and then throws. 2026-11 audit. |
| ℹ LOW | `modules/world/wealth_event.go`, `LoggerBridge.SubmitWealthEvents` | `World.addWealthEvent` and its flush | ✅ EXCEPTION-DOCUMENTED | — | **Wealth event sink.** Events are filtered, grouped and flushed each tick as in TS, into structured log records rather than the logger websocket. 2026-11 audit. |
| ℹ LOW | `modules/ondemand` (WebSocket bridge, client pages) | `web.ts`, `view/client.ejs`, `view/java.ejs` | ✅ EXCEPTION-DOCUMENTED | — | **Web surface.** `ondemand.websocket.allowed_origins` is a list (TS takes one origin); the rendered client pages differ from TS's in whitespace and comments only. 2026-11 audit. |
| ℹ LOW | `modules/world` (`::rebuild`, debug profile, login, config) | `World.ts`, `Player.onLogin` | ✅ EXCEPTION-DOCUMENTED | — | **Developer output, login and unread options.** `::rebuild` has no counterpart of TS's dev-thread exit broadcast; (the per-phase cycle stats, the debug profile's third line and the two byte counts were missing here until 2026-12-22 — they are now kept as TS keeps them, `modules/world/world_stats.go`; only `lastCycleStats`, which nothing reads at this pin, is not;) `isActive` is set when the player is given a slot, before the `[login]` script; `node_max_npcs` and `enable_tcp_server` are accepted but unread. 2026-11 audit. |
| ℹ LOW | `pkg/pack/compiler/runescript` (binary writer) | `@lostcityrs/runescript` 0.9.4 (`Unable to find id for 'true'.`) | ✅ EXCEPTION-DOCUMENTED | — | **Boolean `case` keys.** The pin's compiler throws in its writer and writes nothing; goscape fails the build with the same text, prefixed with the script and file. No content uses one. 2026-11 audit. |
| ℹ LOW | `pkg/util/jsnum`, `pkg/pack` (config line splitting, sprite `.opt`, `.inv` stock) | the pin's pack tools | ✅ EXCEPTION-DOCUMENTED | — | **Pack corner cases.** `parseInt` of more than 20 hex digits and U+2028 / U+2029 as line ends follow V8 / Node; the sprite `.opt` sidecar is parsed strictly; NaN or negative key indices and `.order` lines with no number are dropped; a duplicate `stock0` is not rejected (TS throws). No shipped content reaches any of them. 2026-11 audit. |
| ℹ LOW | `modules/world/player_loop.go` (`playerLoopKey`, the slice buckets) | `World.ts:902-932` (the key from the client address); `HashTable.ts:45-60` (`all()` stops at a key-0 node) | ✅ EXCEPTION-DOCUMENTED | — | **Player-loop keys TS mishandles.** (1) A player whose key is 0 (IPv6 with a third group that is a multiple of 256, `0.0.0.0`) is never yielded by TS's `HashTable.all()`, and neither is anyone behind them in bucket 0: they hold a slot and no pass visits them again. goscape processes them. (2) An IPv6 address whose third part is empty or not hex (e.g. `2001:db8::1`) makes TS throw `BigInt(NaN)` inside `World.cycle`, whose catch removes every player and exits; goscape uses key 0. (3) An address with neither `.` nor `:` is added to no bucket in TS; goscape uses the headless 127.0.0.1 key. Reproducing any of them would freeze players or stop the world. 2026-11 audit. |
| ℹ LOW | `pkg/pack` (`build_verify.go`, `packfile.go`), `cmd/goscape-cli` (`pack`), `modules/world/config.go` | `Environment.ts` (`BUILD_VERIFY*`), `tools/pack/**`, `PackFileBase.ts:32-48` | ✅ EXCEPTION-DOCUMENTED | — | **Build verification: where the switches live and when it runs.** The three settings are goscape flags / config keys rather than environment variables, and the error hint names them; the missing-id error is one line naming every config where TS prints several. The file-backed packs (model, anim, base, synth, texture, interface) are validated when first used, so with several violations at once the FIRST error reported can differ from TS's. A validator error always fails the pack (TS's dev worker only prints it; its main thread exits 1). goscape does not pack at boot, so TS's exit-1-at-boot is `goscape-cli pack` exiting 1. 2026-11 audit. |
| ℹ LOW | `modules/world/login_reconnect.go` (tag `DEVIATION C01-D2`) | `TcpServer.ts` close handler, `NetworkPlayer.ts` constructor, `World.ts` processLogins reconnect branch | ✅ EXCEPTION-DOCUMENTED | — | **Reconnect while the old socket is still open.** When the superseded socket closes, TS's close handler nulls the client of the in-world player that has just been given the new socket: the new connection is sent nothing more and the client hangs until it reconnects again. goscape keeps serving the new connection. It is the one scenario of `tools/serverdiff` that differs (`linger-overlap`). 2026-11 audit. |
| ℹ LOW | `modules/world/handlers_game.go` (`gameHandler`, tag `DEVIATION U08-D2`) | `NetworkPlayer.ts` `read()` and the decoders over the shared static `inBuf` | ✅ EXCEPTION-DOCUMENTED | — | **A variable-length packet shorter than its decoder reads.** TS decodes the missing bytes from whatever an earlier packet — possibly another player's — left in the shared buffer. goscape drops the packet and reports it unhandled. 2026-11 audit. |
| ℹ LOW | `modules/world/player.go` (`readPacket`, tag `DEVIATION U08-D3`) | `NetworkPlayer.ts` `read()` (length taken from the stale opcode byte) | ✅ EXCEPTION-DOCUMENTED | — | **A length prefix split from its opcode.** TS takes the length from the stale opcode byte (`NetworkPlayer.ts` `read()`), and the connection is never in step again. goscape waits for the length. 2026-11 audit. |
| ℹ LOW | `modules/world/npc_hunt.go` (tag `PORTING-EXCEPTION (hunt-inv-throw)`) | `World.ts` processWorld (player hunts, no try), `World.cycle` catch | ✅ EXCEPTION-DOCUMENTED | — | **A hunt whose `check_inv` names an inventory or param that does not exist.** TS throws out of the world cycle, whose catch removes every player and exits the process (confirmed by running `World.cycle`). goscape uses quantity 0. 2026-11 audit. |
| ℹ LOW | `pkg/gamemap` (mapsquare load order) | `GameMap.ts` (`fs.readdirSync` of the maps directory) | ✅ EXCEPTION-DOCUMENTED | — | **Mapsquare order, and with it the static npc ids.** TS loads mapsquares in the order `readdirSync` returns them, which depends on the runtime and the file system (name order under node; directory order — map-pack order on the reference tree — under bun). goscape loads them name-sorted. Only the nids of static npcs differ; `tools/serverdiff` sorts the listing on the TS side so that both servers number them alike. 2026-11 audit. |
| ℹ LOW | `pkg/pack/packfile.go` (`Load`), `modules/world/config.go` | `PackFileBase.ts`; `Environment.ts` (`NODE_MAX_NPCS`) | ✅ EXCEPTION-DOCUMENTED | — | **Small ones.** A pack line whose id does not fit an int is skipped (TS registers it and every loop over that pack would never end). `node_max_npcs` above 8191 is refused and 0 means the default. 2026-11 audit. |
| ℹ LOW | `pkg/script` (the `*_vectors_test.go` files name each by tag and row count) | `engine/script/handlers/*.ts`, `ScriptState.ts`, `ScriptValidators.ts` | ✅ EXCEPTION-DOCUMENTED | — | **Script command handlers: what is kept different.** `partial-before-throw`: `P_DELAY(-1)`, `P_PREVENTLOGOUT(.., -1)`, `NPC_DELAY(-1)` have already assigned one field in TS when the validator throws. `idk-past-array`: `SETIDKIT` of the other gender writes past the body array in TS; goscape drops the write. `latin1-string`: `APPEND_CHAR` above 255 keeps the low byte. `split-linesperpage`: a `SPLIT_INIT` with `linesPerPage <= 0` never ends in TS; goscape aborts the script (carried in the harness from rev-254, not re-examined at this pin, like `latin1-string`). (For the player commands the run-time protected-access test is TS's own at this pin, through `checkedHandler`; it is not a difference here.) 2026-11 audit. |
| ℹ LOW | `modules/world/config.go` (`TickClock`), `pkg/util/random` (`SetSource`, `SetCardinalSource`) | — | ➕ EXTENSION | — | **Seams for comparison runs.** A `TickClock` can pace the tick loop instead of the wall clock, one source can be installed for every engine random draw, and another for the path finder's step off a target's own tile (the reference's wasm has its own generator, which the harness keys). All are unset in production. 2026-11 audit. |
| ℹ LOW | `pkg/pack/compiler` (syntax errors, file order), `pkg/pack` (category index, script source paths) | the bundled `@lostcityrs/runescript` 0.9.4; `tools/pack` | ✅ EXCEPTION-DOCUMENTED | — | **Compiler and packer: what is not matched.** The wording of a syntax error and every syntax error after a file's first; files are read in name order (the reference follows the file system's directory order, for the category index too); a script's recorded source path is relative (absolute in the reference). The stack overflow of mutually calling procs is reproduced as the same throw by detecting the revisited call site. 2026-11 audit. |
| ℹ LOW | `pkg/script` (`Provider.Load` / `Parse`), `modules/world` (`NewServer`, reload) — tags `DEVIATION` at the three sites | `ScriptProvider.ts` (`process.exit(1)`, uncaught exceptions) | ✅ EXCEPTION-DOCUMENTED | — | **A script pack the reference dies on.** Where the reference exits on a reload or dies of an uncaught exception (a missing `script.dat`, a truncated header, an idx shorter than the entry count, a negative count), goscape returns an error and keeps the tables it has, or starts without scripts; a script size over 16 MiB fails the load where the reference would allocate and decode the padding. 2026-11 audit. |
| ℹ LOW | `modules/world/login_reconnect.go` (`logoutAndClose`, tag `DEVIATION SEC1-D3`) | `World.ts` (`removePlayer` after `client.close()`) | ✅ EXCEPTION-DOCUMENTED | — | **The second LOGOUT.** After an automated ban the reference writes LOGOUT, closes the socket a second later and, the player still counting as connected, writes LOGOUT again. goscape writes nothing to a connection it has closed; a real client closes on the first. The comparison's driver hangs up at LOGOUT. 2026-11 audit. |
| ℹ LOW | `modules/world/message_game.go` (tag `DEVIATION MSG-D1`) | `MessageGameEncoder.ts`, `Packet.pjstr` | ✅ EXCEPTION-DOCUMENTED | — | **MESSAGE_GAME text over 254 characters.** The packet has a one-byte length. The reference writes the length modulo 256 and then the whole text, so the client reads the rest as packets and loses the connection. goscape cuts the text at 254 characters; the log of a script error has it whole. Only a script error's text, or a script's own very long message, gets there. 2026-12 audit. |
| ℹ LOW | `pkg/script/handlers_inv.go` (tag `DEVIATION (save loss)`) | `InvOps.ts` | ✅ EXCEPTION-DOCUMENTED | — | **An obj the content no longer has stays in its slot.** INV_DROPSLOT, BOTH_DROPSLOT, INV_DROPALL, BOTH_MOVEINV and INV_MOVEFROMSLOT on such an obj (an old save can hold one) fail with the reference's TypeError on both sides. The reference has emptied the slot by then, so the player loses the obj; goscape keeps it. 2026-12 audit. |
| ℹ LOW | `pkg/script/runner.go` (tag `DEVIATION BACKTRACE-CAP`) | `ScriptRunner.ts` (the catch block) | ✅ EXCEPTION-DOCUMENTED | — | **A backtrace has at most the 1000 newest frames.** The text, frames and log of a script error are the reference's, one message a frame. A script that jumps with `@label` until the instruction limit leaves a frame a jump: the reference sends its starter some 500,000 messages (21 MB), which goscape's bounded send queue answers with a disconnect. Older frames are dropped while the script runs; a script that returns from gosubs just after such a drop can list up to about 50 frames fewer. 2026-12 audit. |
| ℹ LOW | `pkg/rsbuf/playerinfo.go` (tag `DEVIATION RSBUF-D1`) | the reference's player-info writer (traps, or throws "Tried to write a buf not cached!", on a player whose appearance was never built) | ✅ EXCEPTION-DOCUMENTED | — | **A player whose appearance was never built** (a world whose script pack did not load, so no login script ran) is still introduced to others with a well-formed appearance block. The reference fails there and logs both players out — and, with no logout script either, never removes them. 2026-11 audit. |

---

## ⚡ Open performance hotspots

| Sev | Location | Issue | Size | Note |
|---|---|---|---|---|
| _(none — all rows closed: PERF-1 tick player-snapshot scratch + PERF-2 hunt zone-iteration scratch/iterator (2026-06-03), PERF-3 ScriptState buffer pool (2026-07-09); benchmarks + closure rows in [`docs/PORTING-CLOSED.md`](docs/PORTING-CLOSED.md) §Performance hotspots)_ |

---

## 📋 Open backlog

| ID | Area | Size | Notes |
|---|---|---|---|
| _(none — ARCH-1 CLOSED 2026-06-13: tick error-recovery now TS-faithful (panic-only retry at NPC lifecycle + world-script queue), backported from rev-274. Verified vs rev-225 pin `e1dea19f`: `Npc.ts:122-150` + `World.ts` world-queue try/catch + `ScriptRunner.execute` internal catch all identical to rev-274's `dee467c8`. Origin commits `c43ab876` (A) + `dc9d16b6` (B); spec `docs/superpowers/specs/2026-06-13-rev274-arch1-tick-recovery-design.md`)_ |

NAI-201 closed as TS-parity exception at `cf95634a` (Arc 23). Closure rationale in
the new `NpcModeMap` doc block (`pkg/objtype/npcmode.go`). TS itself has QUEUE1..20
commented out — Go matches that posture; the constants + dispatch + pack-parser
exist for forward-compat. Do NOT re-investigate unless TS uncomments.

NAI-30 / NAI-31 closed as Case-B TS-parity exception (Arc 25). Closure rationale
in `pkg/rsbuf/doc.go`. TS PlayerInfo.ts + NpcInfo.ts + their encoders total 50 LOC
of stub containers; TS delegates the actual rendering to the external `@2004scape/rsbuf`
Rust crate. Go reimplements that crate's logic natively across `pkg/rsbuf/` (NAI-30
Bundles 1-4 + NAI-31 Bundles 1-3 + NAI-32 Tasks 1-3 + NAI-116) and integrates it
into the tick loop. Do NOT re-investigate as an outstanding port.

---

## 📋 2026-05-28 fresh-audit MEDIUM backlog

Full evidence (quotes + LOW/refuted/confirmed-exception + 136 deferred markers) in
[`docs/superpowers/audits/2026-05-28-ts-parity-audit-fresh.md`](docs/superpowers/audits/2026-05-28-ts-parity-audit-fresh.md)
and its coverage addendum [`…-coverage.md`](docs/superpowers/audits/2026-05-28-ts-parity-audit-coverage.md).
Reference pinned at Engine-TS `e1dea19f`. CRITICAL/HIGH are in the Open-deviations table above.
Dupes across ledgers merged (aliases noted). Severities post-adversarial-verdict.

| id | Go file:line | TS source | Note |
|---|---|---|---|
| _(none — table emptied by script-core-1 closure on 2026-05-31; the 2026-05-28 fresh-audit MED 4-pack-bundle arc is complete)_ |

---

## Tracking conventions

### Row lifecycle

- **Adding a finding**: file:line on Go side + TS source citation + status + size estimate.
- **Closing a row**: flip status to ✅ FIXED with commit SHA, **then move to `docs/PORTING-CLOSED.md`** at next opportunity (don't let closed rows pile up here).
- **Audit-arc references**: `[[arc-N-name]]` links session memos in `~/.claude/projects/.../memory/`.

### Closure shapes

A row can close as any of the following — pick the shape that matches reality:

- **✅ FIXED** — literal port of the cited TS behavior into the Go code. The most
  common shape; required when the divergence has any observable behavior delta.
  Commit pattern: `fix(<scope>): port <thing> [<row-id>]` + a docs commit that
  removes the open row from PORTING.md and adds a closure row to
  `docs/PORTING-CLOSED.md` citing the fix SHA.
- **✅ EXCEPTION-DOCUMENTED** — divergence promoted to a formal `PORTING-EXCEPTION
  (<row-id>)` marker in code, with no behavior change. Use ONLY when the
  divergence is structural-only AND either (a) explicitly chosen by a written
  spec (cite the spec file) or (b) a real-divergence-deferral where the fix
  scope is too large for a single commit (cite the concrete failure mode + full
  closure scope so a future arc can pick it up). The marker comment MUST name
  the row id + cite TS source + state the rationale. Examples:
  bundle-17 staff-only rebuild broadcast (spec-cited), bundle-18 flat playerLoop
  (architectural-promotion), bundle-19 login-server-7 per-profile logout_time
  (real-divergence-deferral).
- **✅ NO-DIVERGENCE** — closure for false-deviation rows where the original
  audit marker was wrong. The cited divergence does NOT exist when traced
  carefully against current TS + goscape code. Comment-only commit removes the
  misleading marker + the PORTING.md row; PORTING-CLOSED.md row documents the
  re-verification. Example: NAI-91 (the "mask-reset-1-tick-lag" was a false
  claim — TS resetPathingEntity actually fires at tick end, same as goscape).
- **✅ NOT-A-GAP** — closure for rows mis-classified as gaps when goscape
  already implements the equivalent behavior, just structurally differently.
  Example: `logMessage` is implemented inline in `handleMessagePublic`, not a
  deferred field+tick-consume.

### Before classifying a row as EXCEPTION-DOCUMENTED

The 2026-06-01 LOW-row sweep retrofit found that several markers framed as
"functionally equivalent" or "structural-only divergence" actually had hidden
behavior deltas inside the methods they cited. Before accepting an EXCEPTION
classification:

- **Trace every method body the row's scope covers against the cited TS source.**
  A struct-level "fields lifted onto Player" marker can mask method-level
  behavior divergences (NAI-30 Bundle 4: `rebuildScenery` cleared activeZones
  but TS `BuildArea.rebuildNormal` doesn't — the structural-only marker missed
  this).
- **Trace every read site for the equivalent gate** when the row covers a
  Player-level state. A derived gate (`activeScript.Pointers&PAP`) can match TS
  in 99% of code paths but diverge in the edge case where TS clears the gate
  while keeping the underlying signal (NAI-111-D1: TS `closeModal` clears
  `protect=false` even mid-flight; goscape's derivation couldn't model this
  without re-triggering NAI-53 T3).
- **Re-derive the divergence claim from first principles** instead of accepting
  the marker's framing. The audit author may have seen the structural shape but
  not traced the consequences. If the claim is "TS X = goscape Y, functionally
  equivalent", verify ALL the operations on X have matching operations on Y at
  the call-site level, not just the data layout.

### When an EXCEPTION marker cites a historical regression

The PORTING-EXCEPTION block at `player_script.go:1066` (DEVIATION-NAI-111-D1)
cited the NAI-53 T3 incident as a reason to keep goscape's `activeScript`-
derived protect gate: clearing PAP in `CloseModal` had broken in-flight resumed
scripts (`tut_close` inside `[label,tutorial_complete]` caused `P_TELEJUMP` to
abort). The straightforward read ("can't make this TS-faithful without re-
triggering the regression") would have closed the row as CONFIRMED-EXCEPTION.

The actual fix shape was visible only after asking *what NAI-53 T3 actually
broke*: the historical bug cleared PAP-on-state, which doubled as the handler
pointerCheck source AND the player-protect gate — conflating two concerns. The
TS architecture has them SEPARATE (Player.protect gate vs script-state PAP
pointer). A literal TS-faithful port introduces a separate `Player.protect`
bool while keeping PAP-on-state intact. The regression CANNOT re-trigger
because the new code path doesn't touch PAP-on-state at all.

**Rule:** when a PORTING-EXCEPTION marker cites a historical regression, ask
whether the regression was about the SHAPE of the gate or about the CONFLATION
of concerns. If conflation, the TS-faithful split may sidestep the regression
entirely — re-derive the fix from TS architecture before accepting the
EXCEPTION classification.

### Bundle template (the 4-pack arc)

The MED bundle arc shipped 19 four-pack bundles plus singletons / clusters /
merged-aliases / coupled IDs. The template that emerged:

- **4 picks per bundle** is the default cadence; 5-pick bundles work when one
  pick is a tiny merged-alias closure (2 IDs in a single commit row).
- **File-disjoint hunks** are the core constraint. Two picks may touch the
  same file at line-range-disjoint hunks (function-level disjointness OR
  hunk-level disjointness within the same function — both shipped cleanly).
  Same-file picks at overlapping hunks are NOT bundle-feasible.
- **Fix-vs-docs ratio variants** observed:
  - 4-fix (bundles 1–14)
  - 2-fix + 2-docs (bundles 15–17, 19) — most common late-arc shape
  - 2-fix + 1-PORTING-pin + 1-CONFIRMED-EXCEPTION (bundle-16)
  - 1-fix + 3-docs (bundle-18) — most architectural-deferrals shape
  Picked per the architectural-EXCEPTION density of the remaining backlog.
- **Dedicated commits** (single fix, no bundle slot) are correct when an audit
  row is flagged "Big scope. Architectural; dedicated commit. Not bundle-
  feasible" — see script-core-1 + script-core-5 (the LAST MEDIUM-table row).

### Subagent-driven cadence for dedicated-commit ports

The CategoryType subsystem port (`46d43c9d`, 2026-06-01) ran the full subagent-
driven loop for a dedicated-commit port: **per implementation task, 1 implementer
→ 1 spec reviewer → 1 quality reviewer.** All 6 tasks passed both reviews on
first dispatch (minor / below-threshold nits only). When to reach for this
cadence vs. controller-direct verification:

- **Subagent-driven** fits dedicated-commit architectural ports (a new loader
  subsystem, interface wiring, a multi-file compile cascade) where each task is
  independently reviewable and a written spec exists up front. Write the spec
  commit FIRST so both reviewers have a contract to check against.
- **Controller-direct** (implement inline, single holistic Opus review at arc
  end) fits tiny mechanical bundle picks where a per-task review is overkill.
- Per task the three roles are: implementer makes the change + RED→GREEN test;
  spec reviewer checks TS-parity against the cited source; quality reviewer
  checks Go idiom + test rigor. Keep tasks file-disjoint where possible so the
  three roles never race on shared state.

### #274 flip-prediction (the no-op flip prediction)

`examples/bundled/goscape.yaml` and `pkg/util/build/build.go` are operator-flip
files routinely modified in the primary worktree (uncommitted local edits).
Branch work that doesn't touch these files MUST leave them byte-identical post-
FF. Pre-FF protocol:

- `md5sum examples/bundled/goscape.yaml pkg/util/build/build.go` to snapshot the
  current operator-flip state.
- Verify the branch's `git diff --name-only $(git merge-base main HEAD) HEAD`
  does NOT list either file.
- After FF, re-`md5sum` and confirm empty delta. Both files should still report
  as `M`/` M` in primary worktree status (uncommitted operator flips intact).

If a parallel-main advance touches `goscape.yaml` LEGITIMATELY (e.g., a new
config stanza for a different module), the rebase passes through cleanly as
long as the merge-base diff confirms zero overlap with my branch's files —
the parallel-advance edits land in the FF without interfering with the
operator's uncommitted local changes.

### Working agreement

- **Top severity first, one item at a time**, shipped end-to-end before moving
  on. Per item: branch `git checkout -b fix/<id> main`, systematic-debugging
  (confirm root cause + cite TS) then TDD (RED→GREEN), commit fix, then docs
  commit.
- Closing a finding = THREE edits: (a) remove the row from PORTING.md "Open
  deviations"; (b) extend the existing `Arc 27` line in PORTING.md "Recent
  audit history" with the closure + update "Next:"; (c) add a closure row to
  `docs/PORTING-CLOSED.md` (Security-findings table for DoS/security; "Open
  deviations / divergences" table for correctness/behaviour).
- `--no-gpg-sign` on every commit; `go` prefixed `GOPATH=$TMPDIR/go
  GOCACHE=$TMPDIR/go-cache`.

### Env quirks

- `go test -race` UNAVAILABLE: no C compiler (`runtime/cgo: gcc not found`).
  Use plain `go test ./...`; note the race gap in commit messages.
- Cannot `git checkout main` in this ts-audit worktree (main checked out in the
  primary worktree) — branch via `git checkout -b fix/<id> main`.
- Vanilla `git rebase` ignores `--no-gpg-sign` and global `commit.gpgsign=true`
  makes it die. Workaround: `git -c commit.gpgsign=false rebase main`.
- `.git/config "Device or resource busy"` on `branch -f`/`-D`/`-m` is BENIGN
  (the ref op still succeeds; only the config-file rewrite fails).
- Sandbox blocks primary-worktree write ops (FF-merge, `checkout --`) with
  "Read-only file system". Retry with `dangerouslyDisableSandbox: true`. Read-
  only git ops (`rev-parse`, `status`, `log`) work in-sandbox.
- Stale-gopls regularly fires phantom "undefined symbol" errors at lines NOT
  touched by the current edit — `go build ./...` is the ground truth. Don't
  chase the phantoms; verify via build.

### Sed-batched multi-file field renames

The NAI-30 Bundle 4 unflatten and NAI-111-D1 protect-bool refactor both used
sed for mechanical field renames across many test files. Pattern:

```
sed -i -E 's/\b([a-zA-Z_][a-zA-Z0-9_]*)\.(<field>|<field>|...)\b/\1.<wrapper>.\2/g' <files>
```

The alpha-prefix capture group `\b([a-zA-Z_][a-zA-Z0-9_]*)\.` handles `p.X`,
`p0.X`, `p1.X`, `pa.X`, etc. receivers correctly — zero false positives
observed across ~80 sed-batched touches. Verify post-sed with a complementary
grep for the unmigrated pattern returning empty:

```
grep -nE "\.(<field>|<field>)\b" <files> | grep -v "<wrapper>\\."
```

### NEW-INTERFACE-METHOD-COMPILE-CASCADE

Adding a required method to a shared interface (`Configs`, etc.) breaks every
implementor in the same compile unit at once — all test mocks (`fakeConfigs`,
`fakeDbConfigs`, `mockConfigs`, …) AND the production `serverConfigsView` impl.
First seen in med-bundle h-core-3 / h-config-5 (`591039eb`, `Configs.VarsType`),
re-exercised by the CategoryType port (`46d43c9d`, Task 2 atomic 8-file commit).

- **Cost is bounded** when the new method is conceptually parallel to an existing
  one — clone the closest sibling's impl (`VarsType` paralleled `VarnType`,
  silent zero-value default for nil-configs / out-of-range). It gets more
  expensive only when the method introduces a genuinely new shape.
- **Batch the whole cascade into one atomic commit**: interface decl + every
  impl (mocks + production) + the new helper + the dispatch update. Never leave
  the tree building half-broken between commits.
- `go build ./...` is the authoritative gate. In-editor diagnostics fire on the
  half-edited tree mid-cascade; trust the build, not the squiggles (see Env
  quirks → stale-gopls).

---

## 2026-11 TS-parity audit (rev-225)

A fresh line-by-line audit of this branch against Engine-TS `e1dea19f`, run in
November 2026 with all earlier "fixed" / "by design" / "observably
equivalent" claims treated as unverified. Every finding was confirmed on
BOTH sides before a fix was written, and wherever the TS logic could be run
in isolation the expected values in the new tests come from running it
(bun / Node) rather than from reading it.

### What it found

- **Behaviour that differed and was claimed not to.** The largest group. The
  tick ran phase-major (all players' queues, then all players' timers, …)
  where TS runs each player's whole turn; loc and obj lifecycles acted one
  tick late under an "equivalent" absolute-tick model; a closed socket
  removed the player on the next tick, bypassing the logout rules; script
  player gates ignored the `.`-prefix operand; modal slots were nulled where
  TS leaves a stale id.
- **Tests that pinned the divergence.** Several tests asserted the non-TS
  behaviour and cited TS line numbers for it (the cross-player timer order,
  the late lifecycle tick, the nulled modal slot, the fallback appearance
  inventory). Each was rewritten to quote the TS it now pins.
- **Arithmetic and iteration semantics.** JS number semantics in the script
  number ops (int32 wrap, shift counts mod 32, float division then `| 0`);
  Map / LinkList / EntityList iteration under mutation (timers, queues, the
  lifecycle tracker, the npc list); `Math.round` on a uniform real (npc
  wander).
- **The info-packet encoder.** View-distance resize / rebuild / nearest-first
  fill, per-observer block assembly and the byte budget were not the TS
  ones; at this pin rsbuf is the external `@2004scape/rsbuf` crate, and
  `pkg/rsbuf` is now checked byte-for-byte against the published 225.1.7
  wasm build over the generated scenarios in `pkg/rsbuf/testdata/tsparity`.
  NPC ids are 13 bits wide here (terminator 8191) and there is no second
  damage slot.
- **The pack pipeline.** The TS number grammar, `'ascii'` reads,
  straight-alpha sprites, map spawn order, id-line validation for the
  transmitted packs, and transmitted-pack validation itself, which this
  branch lacked. This pin compiles with `@lostcityrs/runescript` 0.9.4; a
  pack of the pristine reference content is byte-identical before and
  after the audit (this branch has no full-tree parity gate).

### Second pass (2026-11-26)

The first pass ended with a list of open questions. The owner decided them
— match TS wherever it is TS's behaviour — and the later commits in the
table below carry those decisions out.

- **Build verification fails the pack, as in TS.** `BUILD_VERIFY`,
  `BUILD_VERIFY_FOLDER` and `BUILD_VERIFY_PACK` (all default true,
  `Environment.ts`) are ported with the checks and the error texts of this
  pin's `tools/pack`: a client config or the interface archive that does not
  match its pinned checksum (the sound check is commented out at this pin),
  a transmitted config without a pack id or a pack line without a config
  (`validateConfigPack`, `validateInterfacePack`), a script / config /
  interface outside its directory, a `texture.pack` name without a file.
  This reverses `pack-media-compiler-12`, which had kept the interface
  mismatch a warning. The switches are
  `goscape-cli pack --verify / --verify-folder / --verify-pack`,
  `world.build_verify`, `world.build_verify_folder` and
  `world.build_verify_pack` (for `::rebuild` and the content watch), and
  `PACK_FLAGS` in the Makefile and the image build. The pinned reference
  content passes under the defaults.
- **A private ground obj belongs to the account, not the session.** The
  receiver of a private obj and of a zone event is the player's `hash64`
  (the base-37 username), as in `Obj.ts` / `Zone.ts` / `World.addObj`; it
  was the session uid, which contains the slot, so a private drop stopped
  being its owner's after a relog into another slot and could become
  another account's. `NAI-153-D2` is withdrawn.
- **Zone packets.** Every watcher of a zone that has events is sent the
  `UPDATE_ZONE_PARTIAL_FOLLOWS` header, before the receiver filter
  (`Zone.writePartialFollows`); and a player's zones are delivered in the
  order TS's `Set` yields them rather than in Go map order.
- **Players are processed in TS's order.** `World.playerLoop` is the
  address-bucketed `HashTable(8)` it is in TS (`World.ts:146`,
  `HashTable.ts`): the bucket is the low three bits of the key derived from
  the client's address, a login is appended at its bucket's tail, and every
  pass TS runs over `playerLoop.all()` walks buckets 0..7. It was a flat
  login-ordered list (`gap-db-datastruct-4`, withdrawn) — visible since each
  player takes a whole turn before the next. Expected orders in the tests
  come from running this pin's `HashTable.ts` under bun.
- **Not back-ported:** rev-274's one-line sprite `.opt` sidecar.
  `Pix.unpackFull` at this pin still writes the long form, and this pin's
  packer reads it.
- **Removed:** the eager `rsbuf.Renderer`, which had no TS counterpart and
  which nothing on the wire read after the per-observer encoder landed
  (48 PLAYER_INFO / NPC_INFO payloads compared before and after).
- **Test health.** The whole suite runs clean under the race detector; the
  reference-gated suites (`GOSCAPE_REF225_DIR`) are green, including the
  rat-loot cascade test that had been red since the script logger was split
  out; two tests that failed about once in a thousand runs (pool reuse
  under `-race`) no longer do.

#### Possible upstream bugs, reproduced as they are

Found while running the TS for the private-obj work. goscape matches each;
they are listed so that a later reader does not "fix" one by accident.

1. `Obj.isValid` gates the receiver check on `reveal > -1` (`Obj.ts:53`).
   An untradeable private obj whose reveal countdown has run out keeps its
   receiver but passes `isValid` for anyone, so `OBJ_TAKEITEM` / `OBJ_COUNT`
   succeed for whoever holds it as `active_obj` (`getObj` still hides it).
2. `OBJ_FINDALLZONE` / `OBJ_FINDNEXT` and the npc hunt ignore receivers
   (`ScriptIterators.ts:123, 400`; `Npc.ts:979-981`), and `OBJ_DEL` checks
   nothing (`ObjOps.ts:112-119`), so a script can get hold of and delete
   someone else's private obj.
3. `hash64 &&` in `Obj.isValid` lets a player whose hash64 is `0n` through
   the private gate.
4. Dropping onto one's own private pile replaces the pile's despawn timer
   but not its reveal countdown (`World.ts:1453-1465`), so late additions go
   public early.
5. At this pin only: the zone replay skips an obj only when its lifecycle
   was set this tick (`Zone.ts:138`), so a player who is sent the zone on
   the tick a pile is revealed gets the pile from the replay and again from
   OBJ_REVEAL, unless they are its owner. Later TS has
   `Zone.updatedThisTick` for this; it does not exist at this pin.

### Third pass (2026-11-27)

The owner then asked for the checks the first two passes had not made: the
two WHOLE servers side by side, the candidates the audit had only noticed,
the one open deviation, and everything that had been verified by reading
only. The work was done on rev-274 and carried here commit by commit, each
judged against this pin's TS, with every fixture regenerated from it.

- **goscape against Engine-TS, whole server to whole server.**
  `tools/serverdiff/` runs both servers on the same packed content, steps
  them tick by tick, feeds both one seeded random stream, plays scripted
  client sessions into both and compares every packet each connection
  receives. At this pin Engine-TS runs under bun from a private content
  view, and the driver's background traffic is this revision's client game
  loop as read from the Java client, so the map-data streams are compared
  too. Sixteen of the seventeen scenarios — new login, relog, walking and
  running, a drop seen by a second client, a private drop across a relog,
  disconnect / reconnect / forced logout, bank and dialogue, a spawned
  fight, combat with a static npc to its kill, a taken drop and its
  respawn, a shop, real-client-shaped traffic, trade, follow, death, chat,
  bursts above the per-tick packet limits — are byte-identical on every
  connection and every tick, the tick a socket closes on included, with the
  same number of random draws on every tick; the seventeenth,
  `linger-overlap`, is `DEVIATION C01-D2`. The driver routes its clicks over
  a client map that carries the locs' collision, as a real client's does.
  This is the first whole-server check of this branch. Found by it and
  fixed: the input-tracking jitter is drawn when the login is answered, not
  inside the login pass; a socket the server closes stays open for 1000 ms,
  as `TcpClientSocket.close()` does at this pin — data or the peer's close
  in that second ends it, a refused login waits the same second, and an
  opcode no login starts with ends the socket at once
  (`client.terminate()`); the five timings were measured on both servers.
  Carried from rev-274 and confirmed here: the world queue has the LinkList
  cursor semantics; a player has no orientation until their first focus;
  the friend and ignore lists are re-sent after a reconnect; opening a
  modal over another writes `IF_CLOSE` at once per displaced slot; after a
  reconnect the player's socket closing again goes unnoticed, as in TS.
- **Per-tick packet limits (`U08-D1`, closed).** Every incoming-packet
  handler reports TS's boolean (all 36 handlers and 61 bound opcodes
  re-tabulated at this pin) and the three limits are charged as
  `NetworkPlayer.read()` charges them. With it: `::cheat` arguments split as
  TS splits them, `OPHELDU` with a slot outside the inventory, a protocol
  error ending the tick's reading only, a short `MOVE_MINIMAPCLICK`,
  debugproc `INT` / `COORD` / char parameters, `::setstat` /
  `::advancestat`, Latin-1 lowercasing of a cheat.
  `DEVIATION-NAI-189-D1-MIRROR-TS-COORD-FRAGILE` is retired, and the reason
  the ledger gave for `player-net-7` was wrong.
- **The candidates are closed.** `OBJ_TAKEITEM` calls the bare `invAdd`
  (all-or-nothing at this pin; `NAI-153-D3` is retired); the npc hunt's
  `check_inv` reads the inventory through `getInventory`; the var-name
  conflict check runs after the pack indexes are revalidated; a param with
  no type opcode is an int; the id=name pack readers split a line as TS
  does; `goscape-cli compile` runs the pack's compile with the pack's
  0.9.4 feature flags (on the reference content it used to exit 1); a throw
  inside the compiler or the rebuild pack is an error, not a panic; the
  compiler follows a symlinked scripts directory (the reference-gated pack
  test had been compiling no scripts at all; it now compiles 8,032, equal
  to the 0.9.4 compile). `node_max_npcs` now sizes the npc list and
  `enable_tcp_server`, which TS has no counterpart for, is removed.
- **Every RuneScript command handler, run against TS.** All 16 handler files
  of this pin's `engine/script/handlers/` (343 opcodes) were called on a
  real `ScriptState` over generated inputs (about 24,000 calls) and the
  results are replayed against the Go handlers
  (`pkg/script/testdata/ts225gen`, the `*_vectors_test.go` files). Reachable
  from compiled scripts and fixed: `INVPOW` rounding, the `SPLIT_*` commands
  with a missing page or font, the `DB_*` commands with a column, tuple or
  list index the table lacks (Go panics before), queue and timer commands
  naming a script that does not exist, `STAT_ADVANCE` with negative xp,
  `SETIDKIT` of the other gender (a Go panic before), `NPC_STATHEAL` below
  zero (TS reads the level back out of its unsigned array), the unsigned
  wrap of player and npc levels, an npc named with the empty string, script
  arrays (unimplemented in TS; goscape ran them). At this pin most player /
  npc / loc commands are wrapped in `checkedHandler`, which tests the
  pointer before the pops, so this branch's entry-time order was right and
  rev-274's reordering was NOT carried over — eight inventory commands in
  fact needed the entry-time player test added; the handlers TS does not
  wrap read their pointer where TS reads it, and the var opcodes validate
  their var id.
- **The script compiler, run against the bundled 0.9.4.** Both compilers
  were run first over 153 small sources (29 differed) and then over 6,541
  generated ones (374 more differed), compared by verdict, by every
  diagnostic's position and text, by the text of a throw and by the decoded
  scripts. An integer literal outside the int range wraps to 32 bits
  (goscape reported a syntax error); an int or boolean literal, or a config
  name, is not converted to what the hint wants; `0b101` is not a literal
  and may be a name; a name shared by several symbol types resolves in the
  order the types were added; a `case` key outside the int range fails the
  build; a symbol is found only under its name as written (goscape folded
  case and spaces — `NAI-205-D-NORMALIZE-UNICODE-SUBSET` is retired); the
  type names are the ones 0.9.4 registers (no `any`, `type`, `param`,
  `intparam`; `ai_walktrigger` is one) and any of them may type a
  parameter; a type's character code is written as the character's number
  (goscape wrote the first UTF-8 byte: 195 for `long`, `dbrow`, `dbtable`,
  `mesanim`); the "null" pushed for a null string has no source line; a
  param command whose param does not resolve reports the second diagnostic;
  the writer's throws carry the reference's text; a string is written one
  byte per UTF-16 unit; an unterminated string is reported where ANTLR
  reports it. A last set of 184 probes (65 differed) settled the header
  parenthesis rule, character columns and char literals, the three string
  escapes, the star command's second argument list, the unhinted key of an
  enum whose input type names no type, `type<any>`, the order in which a
  `switch_<name>` over no type is reported, and that 0.9.4 has no "Value is
  discarded." warning. They also found a hang: a backslash before a line
  end, or at the end of the file, inside a string made the lexer produce
  empty tokens until the process was out of memory. The reference content
  compiles to the same scripts as before.
- **Verified by running what had only been read:** zone delivery when a
  zone's only event is a loc change or someone else's private drop, and the
  order of a player's active zones.

Not carried from rev-274, because this pin differs: the runescript 0.9.7
integer-literal typing (this pin bundles 0.9.4) and the map-pack mapsquare
order (see the deviation row on mapsquare order).

### Fourth pass (2026-11-28)

The owner then asked for everything the first three passes had left as
"noticed, not verified", "not compared" or "read, not run" to be closed.

- **The whole-server comparison, widened.** `tools/serverdiff` now plays
  38 scenarios (it had 17), 35 of them with two seeds and twelve with a
  third:
  the anticheat packets a client attaches to clicks (nine counters, read
  from the Java client), minimap clicks with their trailer, the longest
  respawn in the content, a whole input-tracking session, the everyday
  packets (`routine`, `locs`, `items`, `tabs`, `social`, `bankx`, `magic`,
  `ranged`, `wild`, `tutorial`, `useon`), debugprocs, the Witch's House,
  a probe pack with scripts of its own, and the content's own 36
  interaction tests (`itest`). Every run is byte-identical with equal
  draws on every tick except `linger-overlap` (`DEVIATION C01-D2`). Found by it and fixed:
  - a new npc regenerates on its first turn and then every `regenrate`
    turns (goscape was one turn early for every npc);
  - a script an NPC starts that takes a player with `p_finduid` and then
    suspends on that player resumes with protected access (the witch,
    Kolodion's four forms, the Legends' Quest heroes and Iban aborted with
    "script not protected");
  - a suspended script holds no protected access, and the resume grants
    it or does not, as `Player.runScript` has it (39 hand-assembled cases
    run on the reference's own engine): a protected write after
    `world_delay` or `npc_delay` is refused, the secondary pointer does not
    survive `p_delay`;
  - a script error goes to whoever STARTED the script, not to whoever was
    running it when it failed;
  - a login sets no APPEARANCE mask (goscape set it at every login; it
    showed on a world whose script pack had not loaded, which is what the
    reference becomes when one script is damaged);
  - a script backtrace prints "undefined" for a line the table does not
    have, and the line table is signed, as `ScriptFile.lineNumber` has it;
  - a tick whose op came with no route, or found the player delayed, does
    not advance input tracking (`World.processClientsIn` continues before
    it; goscape enabled tracking early);
  - a debugproc's `STAT` parameter that names no stat is no int argument
    at all (later ints move down one).
- **The path finder's on-tile step is compared.** The wasm takes its key
  from `globalThis.crypto.getRandomValues`; the harness answers that from
  a second seeded stream and goscape replicates the generator
  (`random.Cardinal`, `SetCardinalSource`, `ThreadRngCardinal`, tested
  against 20,000 choices of the real wasm). Production stays on
  `math/rand/v2`.
- **The script loader is the reference's.** `pkg/script.Decode` gives
  `ScriptFile.decode`'s result on 2,284 malformed, truncated and random
  blobs (before: a Go panic on 463, an allocation by the trailer's count on
  393, another decode on 378), and the pack load is all-or-nothing as
  `ScriptProvider.parse` is: one script that does not decode costs the
  whole pack and the last good load keeps running. The server refuses to
  start on an empty script pack or one from another compiler version, as
  the reference does.
- **The script compiler, against a generator that walks the grammar.**
  `tools/compilerdiff` is in the repository (reference tree from
  `GOSCAPE_REF225_DIR`). The three flags that selected the 0.9.4 behaviour
  are folded in and `compiler.ServerFeatures()` is gone: this branch's
  compiler has one behaviour. Twenty more classes were found and fixed,
  among them a Go panic on a block followed by an empty block, the pointer
  checker's texts, order and stack overflow, the trigger table
  (`ai_walktrigger`; no `if_button1..5`), an array index read without a
  hint, `nothing` and `unit` as one type each (a jump passes for any value
  at this pin), instructions that carry no source line, and the parser's
  lookahead (assignments, keywords as names, `name*(…)`, the order of
  lexer and parser errors). The fixture has 7,405 sources; the last three
  fresh batches of 10,000 show no difference, nor do all 92,000 generated
  sources rerun on the final build. `runescript.Compile` is safe to run
  concurrently, and the lexer no longer rescans the file for every token.
- **Two pack notes settled by running:** the packed `script.dat` differs
  from the reference pack's only in each script's recorded source path
  (relative here, absolute there — 67 bytes per script); and the category
  index follows the file system's directory order in TS, name order here.

### Fifth pass (2026-12-16)

- **Script errors carry the reference's text**, word for word: the message,
  the opcode prefix, the backtrace (with the scripts a `@label` jump has
  left) and the lines of the log. Every `throw` a script can reach is held
  by a vector RUN on the reference (`TestThrowSites_Coverage` has the reason
  for each of the others), and `tools/serverdiff` plays script errors on
  both servers. Three deviations are in the table above: MSG-D1, the save
  loss, BACKTRACE-CAP.
- **`npc_queue` and `npc_walktrigger` take queues 0..19** (`M14`), as
  `QueueValid` does: 0 is accepted and runs nothing, 20 is an error. Flagged
  for review.
- **A command has a dot form only where `engine.rs2` declares one.** goscape
  gave one to every command with pointers, which is runescript 0.9.7's rule
  (rev-274's pin); some undeclared forms compiled.
- **The first syntax error of a script file** is worked out from the
  reference's grammar, so the order of a lexer error and a parser error is
  the reference's.
- Fresh random batches of 10,000 compiler sources: 0 differ; the reference
  content compiles to the same bytes as before.
- **Tests**: the friends end-to-end tests wait for the streams they depend
  on, and the tick-rate test runs on a fake clock; both failed now and then
  on a loaded machine.
- An ordinary logout or an idle connection is logged at debug level, not as
  an error.
- **`stat_random` of an id that is no stat** pushes 0, as in the reference,
  where the missing level makes the threshold NaN; goscape could push 1. The
  random number is drawn on both sides.
- Read, not changed: OBJ_ADD of a non-stackable obj adds one obj an item on
  both sides, so a huge count is slow on both.

### Sixth pass (2026-12-17)

The four differences in game behaviour that the earlier passes had left as
found:

- **An npc that is removed leaves the world's npc list at once**, as
  `World.removeNpc` does (`EntityList.remove`). It used to stay in the list
  until the end of the tick with nid -1, and an npc added later in the same
  tick to a lower slot could then be inserted out of order; nothing sorted
  the list again, so from that tick on the world's npcs took their turns,
  and drew their random numbers, in another order than TS's. The order of
  the npc pass under removals (an npc removes itself, a higher or a lower
  one, with and without the slot being taken again in the same turn) is
  held by orders RUN on this pin's `EntityList.ts`.
- **A player becomes active at the end of `onLogin`**, after the `[login]`
  script, not when it is given its slot: the script runs with a player that
  is not valid yet. The uid and username lookups do not look at the flag,
  as in TS, so the script still finds its own player.
- **A script error on a production world writes LOGOUT at once** and marks
  the player as leaving. It is not a logout request: a player inside a
  `p_preventlogout` window is not sent that window's message. The packet is
  written again when the player is removed, as in TS. The side-by-side run
  does not reach this (both servers run as debug nodes there).
- **A reconnect sends all 14 tabs**, a tab that holds component 0 included.
- **Tests**: the script error vectors of `modules/world` read the
  connection once the script is over; the three that run into the
  instruction limit failed under the race detector on a busy machine.

### Commits (oldest first)

| Commit | Subject |
|---|---|
| `d93c610b` | fix(script): STRING_INDEXOF_STRING searches the top-of-stack string |
| `f6506895` | fix(script): number ops follow JS integer semantics |
| `affd1b96` | fix(script): P_OPPLAYERT sets an APPLAYERT interaction with the spell as component |
| `88bb24b3` | fix(world): Npc.resetDefaults re-seeds hunt and timer state like TS |
| `264039c2` | fix(entity): an obj removed from its zone is not valid |
| `bca64c17` | fix(world): NPC respawn and type revert follow TS |
| `4885c4f7` | fix(world): NPC keeps its target with no mode script and through a target's delay |
| `dd315f6b` | fix(world): remove the ungated ::say cheat |
| `1e92a8a2` | test(world): TestRespawnAfterKill pins the type to nomove |
| `5918ecf5` | fix(world): telejump goes through teleport; exact-move clears waypoints |
| `b4651327` | fix(gamemap): canTravel refuses steps onto members tiles on an F2P world |
| `9353ac8e` | fix(objtype): F2P obj fix-ups follow the world's node_members setting |
| `a73b8b15` | fix(world): F2P worlds turn away or relocate saves in a members area |
| `0f3be230` | fix(world): apply the mute deadline from the login response |
| `2e0f1a34` | fix(world): ban and mute take effect on the online target |
| `6967480e` | fix(world): click handlers test the delayed flag, not the delay deadline |
| `d5c3ae50` | fix(world): queues are walked with the TS LinkList cursor semantics |
| `bbafe114` | fix(script): npc_find, npc_findcat and npc_findexact use the zone iterator |
| `7b0ecdf4` | fix(world): obj_findallzone yields valid objs in reverse order |
| `10a179b8` | fix(world): NPC ids follow the TS allocator and never reach the terminator |
| `08cc1051` | fix(rsbuf): EXACT_MOVE coordinates are relative to the observer's origin |
| `a64c504a` | fix(script): player gates check the slot the instruction addresses |
| `e87add62` | fix(entity): a removed loc is not a valid interaction target |
| `cfaaf109` | fix(world): target-less players still get their walktrigger and map-flag clear |
| `9880a287` | fix(world): a suspended script is parked on the player or npc it addressed |
| `2db5a060` | fix(script,world): npc and stat-op details that differed from Engine-TS |
| `e144228d` | fix(world): a dropped connection no longer removes the player; reconnects take over the session |
| `ce2bb2b0` | fix(world): kick, ban and shutdown disconnect the client at once |
| `bb90bdbd` | fix(world): six player-side details that differed from Engine-TS |
| `67a51f25` | fix(world): run the tick in Engine-TS order, one whole player turn at a time |
| `1ad6cd5b` | fix(world): iterate npcs in ascending nid order, live |
| `06461f1a` | fix(world): loc and obj lifecycles count down as in Engine-TS and act a tick earlier |
| `fb367318` | fix(world,script): loc collision uses the loc type's footprint, the footprint check the loc's own |
| `04c9ad72` | fix(world): npc wander offsets and loc line-of-sight source size match Engine-TS |
| `fd63a1b3` | fix(world): modal slots start at -1 and are displaced the way Engine-TS displaces them |
| `e3c21532` | fix(world): three wire and login details that differed from Engine-TS |
| `7ce42c2a` | fix(world,login): unbound appearance inventory, new-player reply and keep-alive counting |
| `036a9024` | fix(rsbuf): view distance resizes, rebuilds on a jump, and fills nearest-first |
| `f22085dd` | fix(rsbuf): info blocks are assembled per observer and budgeted as in upstream rsbuf |
| `411c43e8` | fix(world): zone replay frames objs and locs the way Engine-TS does |
| `738b237b` | fix(zone): changed and removed locs move to the end of the zone's list |
| `03ccb40f` | fix(packet): PJStr writes a string of raw bytes back as those bytes |
| `937bb6fe` | fix(collision): removing a flag from an unallocated zone leaves the tile open |
| `3e466f71` | fix(objtype): obj cost is decoded as a signed int |
| `804aa406` | fix(friends): the login friend list puts visible online friends first |
| `c0fd4d9d` | fix(world): the info packets' byte budget starts at the last packet's size, as in Engine-TS |
| `9dbc76a2` | fix(compiler): `case null` compiles as in RuneScriptTS |
| `58c9f638` | fix(compiler): a malformed script is a syntax error, not a panic or a hang |
| `4b59bdca` | fix(pack): source files without an id line fail the pack, as in PackFile.ts |
| `f525d135` | fix(pack): regenerating category.pack drops entries no config references |
| `8e64f9b2` | fix(pack): integer config values follow the TS number grammar |
| `61497011` | fix(pack): unvalidated numeric config text is parsed as JavaScript parses it |
| `b4ed7ae6` | fix(pack): config values keep trailing whitespace |
| `faf41cb0` | fix(pack): text sources are decoded and split into lines as the TS readers do |
| `b17087cc` | fix(pixpack): sprite colours are read with straight alpha, as Jimp reads them |
| `377e8b31` | fix(compiler): a config whose type has no compiler type name stops the build |
| `20944af7` | fix(pack): dbrow and dbtable edge cases follow the TS loops |
| `d7b55281` | fix(world): P_EXACTMOVE puts the player on the end tile |
| `c7fe7dbd` | fix(script): OBJ_TAKEITEM does not re-drop an obj that did not fit |
| `6bb74860` | fix(world): the npc wander home-teleport fires on the turn TS fires it |
| `d3650ace` | fix(inventory): GetItemCount is capped at the stack limit |
| `837ca4a0` | test(world): the rat-loot cascade test runs the pass in which ai_queue3 fires |
| `4753e6e3` | fix(world): player slots stop at 2046, so slot 2047 is never allocated |
| `2707f6c4` | fix(world): only the third option of a player is a follow in the post-decode pass |
| `b2da69bf` | fix(world): a move click on the player's own tile clears the path |
| `5605e8ea` | fix(world): a dead npc waiting to respawn is removed from clients |
| `49072aa1` | fix(script): RANDOM and RANDOMINC truncate a negative bound, as nextDouble does |
| `d2891ec5` | fix(pack): transmitted config packs are validated against their sources |
| `06bc71f5` | test(pack): stock0 and a non-numeric stockN are dropped, not a panic |
| `1d90af29` | fix(world): INV_BUTTON accepts a blank option |
| `fc3657b0` | fix(world): the login response's members flag reaches the Player |
| `3a1f9eaa` | fix(compiler): script constants are read through the comment-stripping loader |
| `ed53b47e` | fix(maps): NPC and OBJ spawns are packed in source order |
| `04e40ba0` | docs(world,script): three comments carry this pin's line numbers |
| `dc1181d2` | fix(script): slot-addressed inventory ops abort on an out-of-range slot |
| `b1f2c0a7` | fix(script): INV_ITEMSPACE2 clamps only the final result, as Player.invItemSpace does |
| `109cf34b` | fix(script): INV_TOTALPARAM and INV_TOTALPARAM_STACK fail where Player._invTotalParam fails |
| `a7992f2e` | fix(script): LOWERCASE maps Latin-1 bytes, not UTF-8 runes |
| `6c656dd2` | fix(script,world): script iterators walk the zone live and go stale only when an element is left |
| `104ee4b1` | fix(script): STRUCT_PARAM and NC_OP validate their operands in the TS order |
| `760daf21` | fix(script,world): hero points are keyed by the account hash; stat ops check operands in TS order |
| `fbe413c0` | fix(world): a save that does not decode is refused with reply 13, not replaced by an empty character |
| `d9828726` | fix(world): the login burst is Engine-TS's Player.onLogin, packet for packet |
| `fb87d9cb` | fix(world): script errors reach the player word-wrapped, as in Engine-TS |
| `a12184cf` | fix(world): ::rebuild says what Engine-TS says, to whom it says it |
| `e60a1198` | fix(world): wealth events are filtered, grouped and posted every tick, as in Engine-TS |
| `1a9a0510` | fix(world): npc movement honours moveSpeed, as Engine-TS's updateMovement / processMovement do |
| `c3b92a98` | fix(ondemand): the WebSocket bridge takes Engine-TS's options at this pin |
| `46656a32` | test(ondemand): pin the client pages and the root 404 to Engine-TS at this pin |
| `a1ccff0f` | fix(world): debug worlds name the missing trigger for six more inputs |
| `3f15fb44` | chore(world): remove three config options nothing read; wire node_debug_profile |
| `f1b47e8f` | fix(script): npc_walktrigger(0) clears; trade and death wealth events are complete and ordered |
| `389e18fa` | fix(script): stake, trade and pvp wealth events name the recipient's session |
| `2a58bcb0` | fix(compiler): a boolean switch case key is a compile error, not a writer panic |
| `00530fab` | fix(world): node_debug_socket lifts the two logout timeouts, as in Engine-TS |
| `6cdd1f43` | test(world): the rat-loot cascade test credits hero points by account hash |
| `bff30ff8` | docs(ondemand): the WebSocket client address also feeds the login rate limits |
| `42eceaa0` | fix(world): process players in Engine-TS's order, the address-bucketed player loop |
| `cdc7fc8c` | test(script): the pool-reuse tests allow for the race detector dropping pooled items |
| `35a1d067` | fix(world): every watcher of a zone with events gets UPDATE_ZONE_PARTIAL_FOLLOWS |
| `a4de9219` | fix(world,script,zone): a private ground obj belongs to the account, not the session |
| `667461fa` | chore(rsbuf,world): remove the eager Renderer nothing on the wire read |
| `a4420264` | test(world): the rat-loot cascade test sees the script logger |
| `7405c5b9` | test(world): the reload temp-inv test puts its player in the player loop |
| `bf3fa56d` | fix(world): a player's zones are delivered in TS Set order |
| `996cfd7e` | fix(pack): build verification fails the pack by default, as in Engine-TS |
| `bba535ed` | test(world): the build_verify options reach the in-process pack |
| `a321f7da` | chore(comments): TS references name this pin, or say that they do not |
| `d385332c` | fix(script): OBJ_TAKEITEM calls the bare invAdd, without INV_ADD's gates |
| `816e0893` | fix(world): the npc hunt's check_inv reads the inventory as getInventory does |
| `7cd77e45` | refactor(world): remove Player.InvTotalParamStack, which nothing calls |
| `7290da38` | fix(pack): the var-name conflict check runs after the pack indexes are revalidated |
| `5178df0c` | fix(compiler): a throw inside the compile comes back as an error, not a panic |
| `639072e4` | fix(objtype): a param with no type opcode is an int, as in TS |
| `d66f35df` | test(world): zone delivery pinned against a run of the TS at the pin |
| `c639b29d` | fix(world): a panic inside the rebuild pack is reported, not fatal |
| `d40c32e1` | fix(pack): the id=name readers split a pack line the way TS does |
| `6e27cac7` | fix(script): obj and inv commands read the player where TS reads it |
| `3201fea9` | fix(cli): compile writes the script.dat the pack writes for the same tree |
| `7345a4f9` | fix(world): packet handlers report Engine-TS's boolean; the per-tick limits are charged as read() charges them |
| `1516cadb` | fix(world): OPHELDU with a slot outside the inventory no longer cancels the pending action |
| `e79b1a9f` | fix(world): ::cheat arguments are split as Engine-TS splits them, so each command is refused where TS refuses it |
| `e90994f5` | fix(world): a protocol error ends the tick's reading, not the tick's input processing |
| `1b7ae5f8` | docs(world): say in readPacket why a split length prefix is waited for |
| `429ca8f7` | fix(world): a MOVE_MINIMAPCLICK shorter than its trailer is a click on its start tile, not a dropped packet |
| `bb70ca7f` | docs(world): tag the short variable-length packet difference DEVIATION U08-D2; MESSAGE_PRIVATE gets the guard the others have |
| `e295d40a` | docs(world): tag the split-length-prefix difference DEVIATION U08-D3 |
| `53a7a0e6` | fix(world): a debugproc INT parameter is parseInt(v, 10) / 0, as in Engine-TS |
| `f1c38b63` | fix(world): a debugproc COORD parameter is packed with JavaScript's numbers — an unreadable level is level 0, not 3 |
| `e94913d6` | fix(world): ::setstat and ::advancestat do what Engine-TS does with a level it cannot read, and with 100 and above |
| `77b29061` | fix(world): a cheat is a debugproc when its first character IS node_debugproc_char, not when it starts with it |
| `f0db7c88` | fix(world): a cheat is lowercased as the Latin-1 string it is in Engine-TS |
| `b78bf90e` | feat(random): draw every engine random number through one seam |
| `78fba97a` | feat(world): a TickClock can pace the tick loop instead of the wall clock |
| `9f665e88` | fix(world): the world queue is walked with LinkList cursor semantics |
| `7ae90a5d` | fix(world): a player has no orientation until their first focus() |
| `e9c645d4` | fix(world): a reconnected player's socket closing goes unnoticed, as in Engine-TS |
| `7eacd4d7` | fix(world): a reconnect is sent the friend list and ignore list again |
| `d4da5f98` | fix(protocol): world.rsa_private_key_path loads Engine-TS's own key file |
| `c5a81485` | docs(world): note the reconnect case goscape deliberately does not copy |
| `b343cddd` | docs(world): tag the reconnect-with-open-socket difference DEVIATION C01-D2 |
| `09179850` | fix(pack): the script compiler enters a symlinked source root, as the TS compiler does |
| `a02324ee` | fix(world): opening a modal over another writes IF_CLOSE at once, once per displaced slot |
| `ea60f8ff` | fix(pack): a single script file is still a valid compiler source path |
| `7df2a49d` | fix(world): node_max_npcs sizes the npc list, as NODE_MAX_NPCS does; enable_tcp_server is removed |
| `e7fc3868` | fix(world): the input-tracking jitter is drawn when the login is accepted, as in Engine-TS |
| `aa4d865d` | fix(world): a connection the server closes stays open for a second, as in Engine-TS at this pin |
| `73f881ad` | test(serverdiff): the whole-server comparison harness, brought to this pin |
| `7976e580` | docs(serverdiff): the bystander's difference in linger-overlap, as counted |
| `e8fe3fe4` | fix(script): the pure, config, db, core and server commands replayed against a run of the TS at this pin |
| `696b831f` | fix(script): the player, npc and loc commands replayed against a run of the TS at this pin |
| `21d9b07c` | fix(world): only a refused login's socket is kept open for its second; an unknown login opcode ends the socket at once |
| `4c310b09` | test(serverdiff): `combat` takes a real drop |
| `d3415a78` | fix(compiler): literals are typed, and integer literals read, as in the runescript 0.9.4 this pin bundles |
| `7619f927` | fix(compiler): the "null" pushed for a null string carries no source line, as in the runescript 0.9.4 this pin bundles |
| `80963147` | fix(compiler): a symbol is found only under the name as written; the runescript 0.9.4 this pin bundles folds no case |
| `e64ded80` | fix(compiler): the type names are the ones runescript 0.9.4 registers — no `any`, `type`, `param`, `intparam`; `ai_walktrigger` is one |
| `0d6640f1` | fix(compiler): the any-param prints as `param<any>`, as in the runescript 0.9.4 this pin bundles |
| `a41ce705` | fix(compiler): a param command whose param does not resolve also reports "Param return type was not able to be found." |
| `3fd870ea` | fix(compiler): any type name may type a parameter; "not allowed to be used as a parameter" is not in the runescript 0.9.4 this pin bundles |
| `9186c0aa` | fix(compiler): a type's character code is read as runescript 0.9.4 reads it — the character's number, and a throw where there is none |
| `de2cd0ec` | fix(compiler): the writer's throws carry the reference's text — long, a character switch key, a key from 1e21 up |
| `329e1ac0` | fix(compiler): the tokens and names of the 0.9.4 grammar — `0b…` is an identifier, a number is no variable name, `…array` beats `def_…` |
| `fa2c91ba` | fix(compiler): a string is written one byte per UTF-16 unit, as runescript 0.9.4 writes it |
| `b81913b3` | fix(compiler): the first syntax error of a string left open is where the reference's is |
| `41b62d23` | test(compiler): 6,541 sources — literals, names, types, tokens — with what runescript 0.9.4 makes of each |
| `914ee895` | fix(compiler): the key of an enum whose input type names no type is checked without a hint |
| `628b1753` | fix(compiler): the type of any prints as `type<any>`, as in the runescript 0.9.4 this pin bundles |
| `3f190d4c` | fix(compiler): a `(` after a script's header is a statement unless it opens a parameter or type list |
| `fdb59702` | fix(compiler): a discarded value draws no warning; "Value is discarded." is not in the runescript 0.9.4 this pin bundles |
| `4fa526ba` | fix(compiler): a column counts characters, and a char literal holds one character, of however many bytes |
| `9974228f` | fix(compiler): a backslash that begins no string escape is the lexer's error, at the backslash; `\'` is none |
| `e409c901` | fix(compiler): `name*(…)` is a star command only with its second argument list |
| `eb85771d` | fix(compiler): a switch's type is resolved, and reported, before type checking; over no type it is `error` |
| `33ddd176` | test(compiler): 6,725 sources — the 184 probes of headers, strings, columns, enum keys, star calls, switch types — with what runescript 0.9.4 makes of each |
| `aed15302` | perf(compiler): a token's end position is found from where the last one was, not from the start of the file |
| `e5c5ad76` | refactor(compiler): the runescript 0.9.4 behaviour is the only behaviour; the three flags that selected it are gone |
| `dedb8252` | feat(tools): compilerdiff — the reference compiler and goscape's over the same sources, with a generator that walks the grammar |
| `4cb04c11` | chore(tools): compilerdiff's `content` command lives in content.go |
| `68c3781a` | fix(compiler): the pointer checker is runescript 0.9.4's — its texts, its order of evaluation, its stack overflow |
| `ac890bab` | fix(compiler): the triggers are runescript 0.9.4's — ai_walktrigger is one, if_button1..5 and if_buttond are none |
| `fcc49ec0` | fix(compiler): an array's index is read without a type hint |
| `d9c2e16e` | fix(compiler): a condition compared with something is "Not implemented: J1", as the bundled compiler throws it |
| `6cf2f2ad` | fix(compiler): control flow that runs into an empty block ends there, as in the reference; goscape panicked |
| `7a15279c` | fix(compiler): `nothing` and `unit` are one type each when types are matched — a jump passes for any value |
| `84cc0bbf` | fix(compiler): what the db commands, dump and the writer do with a type they were not written for — the reference's throws and texts |
| `e2ba37bc` | fix(compiler): an instruction a command handler emits has no source, and starts no line-table entry |
| `213874e1` | fix(compiler): a script's name is one identifier |
| `8891140c` | fix(compiler): the parser reads ahead the way the reference's does — assignments, names that are also keywords, `name*(…)`, and the lexer's errors in step |
| `4c890eaa` | feat(tools): compilerdiff's generator writes sources that more often compile |
| `83b84ef4` | fix(compiler): two compiles can run at once — `long` carries its option from the start instead of Setup writing it |
| `76a4a488` | test(compiler): the packed script.dat differs from the reference pack's in the source paths and in nothing else |
| `254b2a50` | test(pack): the category index is in name order whatever the directory order; the reference's follows the file system |
| `8633e54c` | fix(compiler): a block comment that is never closed is a `/` and a `*`, not a comment and not an error |
| `4ba38eab` | fix(compiler): an error inside a part the parser is still deciding on is where the last alternative ends |
| `aa90e612` | docs(tools): compilerdiff's README says what was run of `ref -isolate` |
| `fa185b95` | fix(compiler): the instruction that discards a statement's value has no source |
| `e8fe9536` | fix(compiler): `case default` followed by neither a colon nor the rest of a key is no viable alternative |
| `e3da7407` | feat(random): the step off a target's own tile has its own source, and a replica of the path finder wasm's generator |
| `f98aadea` | fix(world): a new npc regenerates on its first turn, then every regenrate turns — one turn later than before |
| `071826dc` | fix(script): Decode is ScriptFile.decode on malformed bytes too — the same script or an error, never a panic, never an allocation by the trailer's count |
| `4c86aeab` | fix(script): one script that does not decode costs the whole pack, as in ScriptProvider.parse; the last good load keeps running |
| `4129ef8d` | fix(world): a debugproc's STAT parameter that names no stat is no int argument at all |
| `18f77c2a` | test(serverdiff): the step off a target's tile, the client's anticheat packets, the minimap click, a long respawn, input tracking, the everyday packets — seven scenarios, three seeds |
| `b0747b1f` | fix(world): a script suspended on a player resumes with protected access, whoever started it — and no script carries it out of a player's run |
| `fa57bf0b` | fix(world): a script error goes to whoever STARTED the script, and a missing protected pointer is reported in the reference's words |
| `2bed5601` | test(world): the 39 cases of the protected-access life cycle, RUN on the reference at this pin |
| `25ad3b0f` | test(serverdiff): witch, ten more scenarios, a probe with scripts of its own, a client that hangs up at LOGOUT |
| `4da1de1a` | docs(world): DEVIATION SEC1-D3 at logoutAndClose — nothing is written to a connection after its close; the reference writes for a second more |
| `f25c74a4` | docs(serverdiff): three of the 82 runs needed a rerun, not two |
| `5ae0d47a` | fix(world,rsbuf): a login sets no APPEARANCE mask; a never-built appearance is still introduced whole (DEVIATION RSBUF-D1) |
| `0cc6a5e2` | fix(world): a tick whose op came with no route, or found the player delayed, does not advance input tracking |
| `19da8095` | fix(script): a backtrace prints "undefined" for a line the table does not have, and the line table is signed |
| `65b21053` | test(world): a script deleted from the pack is gone after a ::reload — by name and by trigger, as RUN on both servers |
| `b06e9d29` | test(serverdiff): `itest`, `trackskip`, `newpair`, and a work area without scripts — scriptless.sh |
| `edccd9e4` | docs(serverdiff): `newpair` points at the section "A world without scripts", which is above the table |
| `078cbd46` | fix(world): a MESSAGE_GAME text that does not fit the packet's length byte is cut (DEVIATION MSG-D1) |
| `480870b8` | fix(script,world): every script error has the reference's text, opcode prefix and backtrace |
| `98835a12` | fix(script): npc_queue and npc_walktrigger take the queue ids TS takes, 0..19 (M14, flagged for review) |
| `d7cc90ef` | refactor(script): the validators and pointer checks no longer take the opcode's name |
| `0d0444f8` | fix(script): an inv command that meets an obj the pack does not have, or a param it does not have, fails as TS's does |
| `29866840` | test(serverdiff): `probe-errors`, a script error of every class on both servers; errlog.py compares their logs; `debugproc` raises three |
| `3396d3fc` | test(world): the friends end-to-end tests wait for the streams they depend on |
| `202ef2fe` | fix(script): an obj the content no longer has stays in its slot when the inv command that met it fails (DEVIATION, save loss) |
| `96f5f20c` | test(world): the tick-rate test runs on a fake clock |
| `afd05692` | fix(world): an ordinary logout or an idle connection is not logged as an error |
| `33b6d4ee` | fix(script): STAT_RANDOM of an id that is no stat pushes 0 |
| `a6db0fe5` | fix(script): a script-error backtrace lists at most 1000 frames |
| `37a4282a` | fix(compiler): the first syntax error of a script file is worked out from the reference's grammar |
| `cc0060ea` | fix(compiler): a command has a dot form only where engine.rs2 declares one |
| `f77be756` | fix(world): an npc that is removed leaves the world's npc list at once |
| `e6fd577b` | fix(world): a reconnect sends every tab, one that holds component 0 too |
| `a7ca6205` | fix(world): a script error in production writes LOGOUT at once and requests nothing |
| `4d2e2fd7` | fix(world): a player becomes active at the end of onLogin, not with its slot |
| `cbf0c6f6` | test(world): the script error vectors read the connection once the script is over |

Each commit message states the TS file:line, what goscape did, what
changed, which tests were rewritten because they pinned the old behaviour,
and which branches it applies to.

### Ledger rows this audit supersedes

The rows below in `docs/PORTING-CLOSED.md` recorded a fix or an accepted
exception whose stated TS behaviour turned out to be wrong, or whose
"equivalent" re-modelling was observable. Each now carries a
`⟲ SUPERSEDED 2026-11` note naming the commit that replaced it:
`world-tick-3` (shutdown reject placement), `player-script-3` (NORMAL timers
across all players before SOFT — TS has no such passes), `h-player-1 /
script-core-7` (operand-independent player gate), `entity-base-5` /
`entity-base-1` (lifecycle one tick late), `h-inv-3` (inventory access by
operand — INV_DROPALL and OBJ_ADD were missed), `player-net-7` (TS does count
packets whose handler fails), `NAI-111-D1` (closeModal clears protect
before its early return and only when not delayed).

Markers retired with them, wherever earlier sections of this file still
mention them: `DEVIATION-NAI-186-D1` (::kick deferred to processLogouts),
`DEVIATION-NAI-86-D-N86-4` (absolute lifecycle tick), the
`PORTING-EXCEPTION (entity-base-5)` test notes, the pre-step/post-step
split note (Arc 29 / NAI-217), the delayed-obj queue position note (L1),
`NAI-PLAYERLOADING-D-DECODE-ERR-FALLS-BACK-TO-BOOTSTRAP` (a save that does
not decode is refused with reply 13), `DEVIATION-NAI-182-D4` (IF_CLOSE in
the login burst), `PORTING-EXCEPTION (rev244-b4-bwout-reset)`,
`GAP-WORLD-RELOAD-EVENTS-2-AND-3` (::rebuild messages),
`NAI-162-D-WEALTHEVENT-IN-MEMORY-ONLY`, `pathing-10` (npc move speed),
`rev244-b3-ws-origin` and `rev244-b3-ws-ondemand-gate`. `PORTING-EXCEPTION
M14` (AI queue ids were [1, 20]) is closed: NPC_QUEUE and NPC_WALKTRIGGER
take 0..19, as TS's `QueueValid` does (fifth pass).

Four world config keys that nothing read were removed
(`node_auto_subscribe_members`, `tcp_server_idle_timeout`,
`tcp_server_read_header_timeout`, `enable_tcp_server`); `node_max_npcs` is
now wired (it sizes the npc list). Config
decoding is strict, so a file that still sets one of them fails to boot.

### Behaviour that now matches TS and may surprise an operator

- `world.node_production: false` gives EVERY login staff level 4
  (`LoginThread.ts`: "dev (destructive commands)"). Set it to `true` on any
  world other people can reach.
- A brand-new account's first session on a world is a non-member one (the
  TS new-player reply has no `members` field).
- Worn equipment is not drawn until the `[login]` script calls
  `buildappearance`.
- A player whose connection drops stays in the world — attackable — until
  the normal logout rules release them (50 ticks without a connection, then
  the combat timer and queues), or their client reconnects and takes the
  session over.
- Trees, rocks, ground items and temporary loc changes change state one
  tick earlier than before.
- A save file that does not decode is refused at login (reply 13) instead
  of being replaced by a new character.
- `::rebuild` reports to everyone, in TS's words; the goscape-only
  "Rebuilt: <duration>" line is gone.
- Packing any content tree other than the pinned reference one now FAILS
  until verification is switched off: `goscape-cli pack --verify=false`
  (or `make pack PACK_FLAGS=--verify=false`, or `--build-arg
  PACK_FLAGS=--verify=false` for the image), plus `world.build_verify:
  false` for `::rebuild` / the content watch; add `--verify-folder=false`
  / `build_verify_folder: false` for a tree that does not use the
  `scripts` / `configs` / `interfaces` layout. With verification off, new
  transmitted configs are given pack ids automatically, as in TS.

### Not changed

New deliberate differences are in the Open deviations table above
(`C01-D1`, `C01-D2`, `U38-D1`, `U08-D2`, `U08-D3`, `hunt-inv-throw`, and
the rows added with the same audit).
TS at this pin is closer to the 254 pin than to 244 in several places, and
each fix was taken in the form that matches THIS pin. Fixes found on other
revisions that TS at this pin does not have were NOT applied: the NPC
lifecycle clamp, the hunt inventory-category check, the UPDATE_INV_FULL
trim, the loc model shape sort, the later compilers' pointer and `null`
typing rules, the empty model / anim / midi entry, the obj-reveal event
receiver, the seq-frame delay fallback, the MESSAGE_PRIVATE crown clamp
(this pin adds 1), the wide-NPC blocked-step change, the `ToBase37` strip
removal (this pin strips), the cycle-stat widening (this pin's
`cycleStats` is a `Uint16Array`, and so is this branch's since 2026-12-22),
and the client page size (789x532 here). The BANDWIDTH_OUT reset at the head
of client-out IS at this pin (World.ts:1088) and came with the cycle stats. Fixed here only: a dead respawning NPC is now removed from clients,
`RANDOM` / `RANDOMINC` with a negative bound follow this pin's arithmetic,
transmitted packs are validated, a `stock0` key no longer panics the
packer, INV_BUTTON accepts a blank option, the login `members` flag reaches
the Player, STAKE / TRADE / PVP wealth events carry the recipient's session,
and player slot 2047 is never handed out. The four differences in game behaviour
that stood here as left as found are closed (sixth pass).

Decided by the owner and kept: the strictness of the script loader (an
empty pack or one of another version is refused, and one script that
cannot be decoded rejects the pack), as in TS; the single LOGOUT after an
automated ban (`DEVIATION SEC1-D3`); a world with no scripts
(`DEVIATION RSBUF-D1`); a string with a character outside the BMP
that compiles, as in the reference, to a script that cannot be read back.

Flagged for a later review: the npc queue range (`REVIEW (M14,
queue-range)` in `pkg/script/handlers_npc.go`). It matches TS now, where
`[ai_queue20]` is out of reach of `npc_queue` and `npc_walktrigger`; only a
hunt with `find_newmode=queue20` runs it.

Not matched, by choice: the wording of a syntax error and every syntax
error after a file's first. What the side-by-side run still does not cover: a non-debug
world (the idle logout, the kick of a client that sends no input report,
cheats refused to players); more than two players in view of each other,
the duel arena, a trade or fight interrupted by a logout; prayers, emotes,
level-up interfaces, music by region, members' content; `OPLOCT`,
`OPOBJT`, `OPNPC4`, `OPOBJ1/2/4/5`, `OPHELD3`, `OPPLAYER1`; public chat the
word filter rewrites; `::reload` under players; anything after a `LOGOUT`
or past about 870 ticks; the saved character file; the login and friend
servers; and the driver is not the client (its routes come from goscape's
path finder, its input report is synthetic). In the script compiler:
sources of more than one file (their order is the file system's in the
reference), and whatever a further random batch would find — twice, two
clean batches of 10,000 were followed by one with a new class.

---

## Recent audit history (full log in `docs/PORTING-CLOSED.md`)

- Arc 21 — Phase 2 closure (NAI-162 13th-flag CLOSED).
- Arc 22 — ERR-1 + COV-1 N=2 parallel ship; R5 catalogued.
- Arc 23 — R5 mutex fix (`e804649e`), PORTING.md OPEN/CLOSED split (`d8e784e7`), pkg/pack ERR-1 sentinels (`9214f970`), emission stubs cleanup (`ee349b9b`).
- Arc 24 — NAI-201 closed as Case-B TS-parity exception (`cf95634a`); QoL sweep added 6 `PORTING-EXCEPTION` grep-markers (`8dd5f2ef` + `a63661fd`).
- Arc 25 — NAI-30 / NAI-31 closed as Case-B TS-parity exception. Scoping pass confirmed TS PlayerInfo.ts + NpcInfo.ts + encoders are 50 LOC of stub containers delegating to external `@2004scape/rsbuf` Rust crate; Go reimplements that crate's logic natively in `pkg/rsbuf/` (shipped across NAI-30 Bundles 1-4 + NAI-31 Bundles 1-3 + NAI-32 + NAI-116). Backlog row was stale. Closure rationale in `pkg/rsbuf/doc.go`.
- Arc 26 — **Fresh whole-codebase TS-parity audit (2026-05-28, report-only)**. ~67 units (57 main + 10 coverage) walked line-by-line vs Engine-TS `e1dea19f` with adversarial verification; distrusted all prior "fixed"/"by design" claims and re-verified. Ledgers: `docs/superpowers/audits/2026-05-28-ts-parity-audit-fresh.md` (+`-coverage.md`). Surfaced **2 CRITICAL + 5 HIGH + ~58 MEDIUM** (now in the tables above), ~150 LOW, 4 refuted, ~116 confirmed-exceptions, 136 deferred markers adjudicated. **The Arc-30 "100/100 fixed, byte-clean" posture was incomplete** — the worst finding (`gap-login-wire-1`, unauth login-RSA panic → whole-server crash) and `npc-ai-1` (AI trigger keyed by target not the acting NPC) both live in areas Arc-30 punted (rsbuf/pathfinder/AI-trigger). `npc-ai-1`, `pathing-1`, `gap-login-wire-1` independently re-verified against both codebases. No fixes applied. Session memo: `[[ts_parity_fresh_audit_2026_05_28]]`.
- Arc 27 — **Fresh-audit fix arc** (working CRIT→HIGH→… one at a time off `main`). `gap-login-wire-1` (CRIT, unauth login-RSA panic → whole-server crash) **FIXED** `6ac72985` on branch `fix/gap-login-wire-1`: per-connection `recover()` in new `Server.serveConn` (TS `TcpServer.ts:29-41` parity) + root-cause/fix-contract tests (RED→GREEN, `-race` clean). `npc-ai-1` (CRIT, NPC AI `ai_op*`/`ai_ap*` triggers keyed by the TARGET's identity instead of the acting NPC's `this.type`+`type.category`) **FIXED** `9677cc71` on branch `fix/npc-ai-1`: all 8 `fireAi*` op/ap helpers now key `GetByTrigger` on the acting npc's `typeId` + new `aiTriggerCategory()` helper for every target kind (TS `Npc.ts:992`); player branch's hardcoded `(0,0)` fixed, dead `objCategory`/`locCategory` removed; new `npc_ai_trigger_subject_test.go` pins the contract + npc-ai-2 wrong-subject tests updated (`-race` unavailable here, no C compiler — plain `go test ./...` green). Both rows moved to `docs/PORTING-CLOSED.md`; both branches merged to `main` (`7175ec5e`). `pathing-1` (HIGH, runtime `MoveRestrict` enum dropped `BLOCKED_NORMAL` so every npc with `moverestrict ≥ 2` was misread via the raw-byte cast in `npc.go:187`) **FIXED** on branch `fix/pathing-1`: inserted `MoveRestrictBlockedNormal` into `movement_consts.go` to restore the canonical 0..6 numbering (matches `MoveRestrict.ts` + `pkg/objtype/npctype.go`) + added the `BLOCKED_NORMAL` case (→`CollisionFlag.NPC` / `CollisionType.LINE_OF_SIGHT`) to the 3 consumer switches (`Npc.blockWalkFlag`, `{Npc,Player}.getCollisionStrategy`); the existing named cases were already TS-correct, only mis-fed. New `npc_moverestrict_test.go` pins enum↔canonical alignment + per-raw-value `blockWalkFlag`/`getCollisionStrategy` (RED→GREEN; `-race` unavailable, no C compiler — `go test ./modules/world/` green). Row moved to `docs/PORTING-CLOSED.md`. `interaction-1` (HIGH, player `processInteraction` ported only validateTarget's level gate — the changetype and `isValid(hash64)` gates were missing, so a player kept interacting with a changed-type/removed/private-now-invalid target) **FIXED** on branch `fix/interaction-1` (`b337b6a0`): added `(*Player).validateTarget` (level / changetype for Npc+Loc / polymorphic `isValid(hash64)` — Npc `!dead && !delayed`, Obj `IsValidFor(UID)` reveal+count, else `Entity.IsValid`) wired into the pre-step interact arm inside the CanAccess gate (TS `Player.ts:1186-1198,1209-1224`), removing the standalone level check. Closes its root cause **interaction-2** (`SetInteraction` now snapshots `targetSubject.typ` for Npc/Loc/Obj else -1, mirroring `(*Npc).SetInteraction` + TS `PathingEntity.ts:521-526`) and consequentially **interaction-3** (the unified validateTarget-fail path uses bundled `unsetMapFlag()` not wire-only `sendUnsetMapFlag`). New `interaction_validate_target_test.go` pins each gate + the changetype clear through `processInteraction` (RED→GREEN); 4 followOp fixtures gained `active=true` on the follow target (gate 3 requires a valid in-world player). `go test ./modules/world/` green (`-race` unavailable). Rows moved to `docs/PORTING-CLOSED.md`. `login-server-1` (HIGH, a login for an account already logged in on the **same** node with `Reconnecting=false` fell through the already-logged-in gate into the full-login tx → OK/NEW_PLAYER, admitting a second concurrent session where TS rejects) **FIXED** on branch `fix/login-server-1` (`ad501486`): restructured `PlayerLogin` step 7 to mirror TS `LoginServer.ts:271,318`'s if/else-if — within the logged-in gate, `same-node && Reconnecting` → reconnect, **else** → ALREADY_LOGGED_IN (different-node behaviour unchanged). `handler_test.go` pins the previously-admitted same-node non-reconnect case (RED→GREEN); `go test ./modules/login/` green (`-race` unavailable). Row moved to `docs/PORTING-CLOSED.md`. `rsbuf-player-1` (HIGH, `writePlayers` set `extend=1` for every tracked other with a non-empty high-def block with no byte-budget check, so a crowded view could overflow the 4997-byte PlayerInfo packet the Java client decodes) **FIXED** on branch `fix/rsbuf-player-1` (`1913914b`): ported Rust `write_players`'s per-other budget gate (rsbuf `info.rs:118-127`) — the movement leaf is always emitted but the high-def block is appended only when `hdLen>0 && fits(...)`, falling to `idle()` once the budget is exhausted, using goscape's existing live-measurement `fits()` (the same convention `writeNewPlayers` already uses); reintroduced the `BITS_RUN/WALK/EXTEND` leaf-size constants retired at NAI-30 B4 T4.6. New `TestPlayerInfo_TrackedOthers_RespectByteBudget` crowds the view with 40 tracked others × 250-byte high-def (~2× over budget) and pins the packet stays ≤ `maxPlayerInfoBytes` while still packing as many blocks as fit (RED: 10000 bytes → GREEN: ≤ 4997). `go test ./pkg/rsbuf/` green (`-race` unavailable). Row moved to `docs/PORTING-CLOSED.md`. `gap-world-reload-events-1` (HIGH, the last open HIGH — `RelayReload()` called `dispatchRebuildRequest()`, triggering a full content PackAll + a `reloadFn(true)` that clobbered every player/shared inventory on each relay; TS `World.ts:2036` handles RELAY_RELOAD as a plain `reload(false)`: config-only reload of the already-packed types, no repack, clearInvs=false) **FIXED** on branch `fix/gap-world-reload-events-1` (`6a7f95b2`): `RelayReload()` now enqueues `s.reloadFn(false)` on the tick goroutine (where Reload runs safely against tick-owned state) and logs any reload error at Error — no repack (the `::rebuild`/fsnotify pipeline owns packing; per-world repacking was both wasteful and incorrect), no inventory clobber. `reload.go`'s own doc comment already anticipated this wiring. Tests: `TestWorldStateOps_Reload_CallsReloadConfigOnly` pins `reload(false)` with no `rebuildReq` post (RED→GREEN); the friends smoke test's RelayReload arm + the prior `rebuildReq`-pinning test re-pointed to the config-only contract. `go test ./modules/world/` green (`-race` unavailable). Row moved to `docs/PORTING-CLOSED.md`. `rsbuf-npc-1` (MED, the NpcInfo sibling of `rsbuf-player-1` — `writeNpcs` set `extend=1` for every tracked NPC with a non-empty high-def block with no byte-budget check, so a crowded NPC view could overflow the 4997-byte NpcInfo packet) **FIXED** on branch `fix/rsbuf-npc-1` (`86840f96`): mirrored the landed `writePlayers` gate — reintroduced the `npcBitsRun/Walk/Extend` leaf-size constants and gated each `writeNpcs` movement arm on `hdLen>0 && fits(...)`, falling to idle once the budget is exhausted (Rust `write_npcs` info.rs:483-491); the movement leaf is always emitted, only the high-def block conditional. New `TestNpcInfo_TrackedNpcs_RespectByteBudget` crowds the view with 40 tracked NPCs × 250-byte high-def (RED: 10000 bytes → GREEN: ≤ 4997). `go test ./pkg/rsbuf/` green (`-race` unavailable). Row moved to `docs/PORTING-CLOSED.md`. `interaction-4` (MED, ClearInteraction omitted the targetSubject identity reset that TS PathingEntity.clearInteraction:550-555 performs, so a stale subject snapshot — typ + goscape's x/z/level loc/obj extension + com — survived an interaction clear) **FIXED** on branch `fix/interaction-4` (`e3146713`): ClearInteraction now resets all five targetSubject fields to -1 (mirrors TS {type:-1,com:-1} plus goscape's x/z/level extension written by handler_oploc/handler_opobj for locStillValid/objStillValid). The non-TS interacted/repathed resets were deliberately retained — removing `interacted` is coupled to interaction-6 (it is reset only on Set/ClearInteraction, never per-tick as TS does in resetPathingEntity:88, so dropping the reset here would let it stay stuck-true), and that cleanup was folded into the interaction-6 row. `TestClearInteraction_ResetsTargetSubject` pins the cleared snapshot (RED {typ:7 x:51 z:50 level:0 com:42} → GREEN all -1); `go test ./modules/world/` green (148s, `-race` unavailable, no C compiler). Row moved to `docs/PORTING-CLOSED.md`. `world-tick-1` (MED, downgraded from HIGH — `processShutdown`'s 1024-tick deadline set a per-player `forceRemove` flag that `processLogouts` honored, but `processLogouts`' inner `if !p.CanAccess() || len(p.engineQueue) > 0 || !queueDiscardable { continue }` gate runs *before* the force branch, so a stuck player — delayed / open-modal / active-protected-script, pending engineQueue, or non-discardable queue — was skipped forever, hanging shutdown past the very deadline meant to evict it) **FIXED** on branch `fix/world-tick-1` (`9b28c5bd`): `processShutdown` now snapshots `playerLoop` and calls `removePlayerOnTick` directly on every remaining player once `duration >= 1024`, bypassing the logout drain (mirrors TS `World.ts:1207-1213`'s inline `removePlayer` loop); the now-unused `forceRemove` field (`player.go`) and its `processLogouts` branch (`tick.go`) were removed. `TestProcessShutdown_ForceRemovesStuckPlayerAfter1024` pins the stuck-player (delayed / !CanAccess) eviction and the two existing 1024/1023 boundary tests were re-pointed from the flag to the direct-removal contract (RED→GREEN; full `go test ./modules/world/` green, 148s, `-race` unavailable). Row moved to `docs/PORTING-CLOSED.md`. `interaction-6` (MED, the per-tick reset half of the interaction-4 coupling — `apRangeCalled` was reset only on Set/ClearInteraction and at the start of an AP-script exec, never per-tick like TS `resetPathingEntity` does at PathingEntity.ts:588, so a stale-true value carried from a prior tick's `p_aprange` suppressed the auto-clear (`else if interacted && !p.apRangeCalled`) on the next tick that fired via the OP path — which, unlike the AP path, never resets `apRangeCalled` — leaving the player stuck on the target an extra tick; `interacted` is a TS-parity cosmetic reset with no goscape control-flow reader) **FIXED** on branch `fix/interaction-6` (`4535a846`): `Player.ResetMasks` now resets both fields each tick, mirroring TS `PathingEntity.ts:587-588` and the NPC sibling at `npc_masks.go:277`; the non-TS `interacted`/`repathed` resets are dropped from `SetInteraction` (TS PathingEntity.ts:517-518 resets only apRange+apRangeCalled) and `ClearInteraction` (TS PathingEntity.ts:554-555 same), closing the deferred half of `interaction-4`. `repathed` is vestigial — NAI-98 retired its reader and no production code ever writes it true. The two SKIP-PINNED NAI-108-D tests (`TestPlayerInteractedDoesNotLeakAcrossIdleTick` / `TestPlayerApRangeCalledDoesNotLeakAcrossIdleTick`) are unskipped (RED→GREEN; toggle-off proof confirms the fix is load-bearing); `TestClearInteractionResetsAll` drops its now-orphaned post-Clear `interacted`/`repathed` assertions. `go test ./modules/world/` green (148.7s, `-race` unavailable, no C compiler). Row moved to `docs/PORTING-CLOSED.md`. `interaction-7` (MED, a goscape-only `delayed && currentTick<delayedUntil` short-circuit at the top of `processInteractionPreMove` pre-empted the post-step HEAD (TS `Player.ts:1227-1239`) for a delayed player, skipping `pathToPathingTarget`'s followOp chase recompute (TS L1039-1042) and the L1237 exhaustion clear — so a delayed follower stopped re-pathing to the leader's `followX/Z` and stalled at their previous tile) **FIXED** on branch `fix/interaction-7` (`bfb7a852`): dropped the short-circuit; TS only gates the *interact* arms on `canAccess` (L1210, L1244) and the post-step HEAD runs unconditionally on `!interacted`. The existing `CanAccess()` call-site gates on the pre-step arm (`interaction.go:355`) and post-step arm (`interaction.go:417`) already handle the actually-delayed case TS-faithfully. New `TestProcessInteraction_CanAccessGate_Delayed_FollowOp_PathRecomputed` pins a delayed follower re-queueing a chase waypoint to the leader's `followX/Z` via TS L1039-1042 (RED `waypointIndex=-1` → GREEN `waypointIndex=0, wp=(3219, 3220)`); the pre-existing delayed-preservation test was renamed (`...EarlyReturnsBeforePathing`→`...PreservesInteraction`) and its comments updated (its load-bearing assertion — target preserved — still holds). `go test ./modules/world/` green (150s, `-race` unavailable, no C compiler). Row moved to `docs/PORTING-CLOSED.md`. `player-script-1` (MED, downgraded from HIGH — `StopAction` (`player_script.go:1261`) called `ClearInteraction()` + `ClearPendingAction()` but omitted the `unsetMapFlag()` call entirely; TS `Player.stopAction` (Player.ts:944-947) is `clearPendingAction() + unsetMapFlag()`, and TS `unsetMapFlag` (Player.ts:2169-2172) is `clearWaypoints() + write(UnsetMapFlag)` — goscape therefore preserved the walk queue AND never sent `OpUnsetMapFlag`, so a content script's `p_stopaction` left the player walking past the stop point and the client's map-click indicator stayed lit; the StopAction doc comment ("Walk queue is preserved") was the symptom-as-spec lie called out by the audit row) **FIXED** on branch `fix/player-script-1` (`4484fbe0`): appended the existing `(*Player).unsetMapFlag()` helper (`interaction.go:61` — the TS-bundled `waypointIndex=-1 + sendUnsetMapFlag` bundle) to `StopAction` and rewrote the doc comment; the leading `ClearInteraction` call stays — it carries the targetSubject reset that goscape's partial `ClearPendingAction` (`player-script-7`, still open) does not. Coupled fixture wiring: TS-faithful `StopAction` now emits a wire packet, so `newApTriggerNpcFixture` (which exercises `script.handleP_OpNpc → StopAction` via `fireOpTriggerNpc`) wires an ISAAC encryptor; tests that assert specific encrypted bytes overwrite with their own key, tests that don't read bytes are unaffected — the other op-fire fixtures (Obj/Player) did not surface failures under the suite. New `TestStopAction_ClearsWaypointAndEmitsUnsetMapFlag` (sibling-shaped to `TestPlayer_UnsetMapFlag_ClearsWaypointAndEmitsPacket`) pins both arms — `waypointIndex=5 → -1` AND the encrypted `OpUnsetMapFlag` byte on the wire (RED before fix, GREEN after); `go test ./modules/world/` green (150.5s, `-race` unavailable — no C compiler). Row moved to `docs/PORTING-CLOSED.md`. `npc-hunt-1/2/3` (MED cluster — TS `Zone.getAll{Npcs,Objs,Locs}Safe` (Zone.ts:399-405, 411-417, 459-465) yields only entities passing `isValid()`; goscape's hunt entry points were missing the corresponding gates: huntNpcs didn't exclude delayed candidate NPCs (TS `Npc.isValid` override at Npc.ts:370-375 never propagated through goscape's `pkg/zone.NpcsSafe` because `(*Npc).IsValid` returned only `!n.dead`), huntObjs omitted the `count≥1 && isActive` gate (TS `Obj.isValid` at Obj.ts:52-62), huntLocs omitted the `isActive` gate (TS `Entity.isValid` base at Entity.ts:32-34)) **FIXED** on branch `fix/npc-hunt-cluster` (`e3a48a7e`): npc-hunt-1 — `(*Npc).IsValid` now returns `!n.dead && !n.delayed`, mirroring TS `Npc.isValid` exactly; the delayed gate now propagates through `NpcsSafe` to huntNpcs and `NpcIterator` transparently. Compensating change at `processNpcHuntPlayers` (`npc_hunt.go:82`) which TS `World.ts:579-580` explicitly allows delayed NPCs ("Hunts will process even if the npc is delayed during this portion") — that site now gates on the base `n.dead` directly rather than the now-stricter IsValid. The previous "DEVIATION: pkg/entity knows nothing about scheduling state" doc comment was a documented mistake: `(*Npc).IsValid` is on `modules/world.Npc`, which already owns the `delayed` field, so the layering excuse never applied. Two stale "Npc.IsValid is only !dead" doc-comments (gate 3 of `(*Player).validateTarget` at `interaction.go:208-214`, gate 4 of `(*Npc).validateTarget` at `npc_interaction.go:644-647`) updated to reflect the new contract; the spelled-out `!t.dead && !t.delayed` bodies kept as redundant-but-safe defense in depth. npc-hunt-2 — added inline `IsActive && Count>=1` filter at huntObjs (`npc_hunt_entities.go:108-110`), mirroring TS `Obj.isValid` (Obj.ts:52-62 → Entity.ts:32-34); the reveal/hash64 arm not exercised — huntObjs passes no hash64; goscape's `Zone.Objs` is a raw slice (no `ObjsSafe` iterator helper), so the gate is inline. npc-hunt-3 — added inline `IsActive` filter at huntLocs (`npc_hunt_entities.go:182-185`), mirroring TS `Entity.isValid` base predicate. Tests: three RED→GREEN pinning tests added — `TestHuntNpcsExcludesDelayedNpc`, `TestHuntObjsExcludesInactiveOrDepletedObj` (inactive + `count=0` both excluded; healthy seed returned), `TestHuntLocsExcludesInactiveLoc`. Four raw-append test helpers (`addObjToZone`/`addObjToZoneAt`/`addLocToZoneAt` + one inline raw-seed in `TestHuntObjsMissingTypeConfigSkipsOnCategoryFilter`) updated to set `IsActive=true` post-append, mirroring `pkg/zone.AddStaticObj`/`AddStaticLoc` — without this, pre-existing huntObjs/huntLocs LoS-pass tests would have spuriously asserted zero results under the new gate. `go test ./modules/world/` green (149.6s, `-race` unavailable — no C compiler). Three rows moved to `docs/PORTING-CLOSED.md`. `pathing-2` (MED — `(*Player).resolveMovement` (`movement.go:41-118`) lacked the TS `PathingEntity.processMovement` (`PathingEntity.ts:134-137`) early-return on `moveSpeed===INSTANT/STATIONARY`; the existing bridge above (NAI-135) preserves Instant when set by `P_TELEJUMP` (`player_script.go:600`) / `RebuildNormal` (`login_resync.go:98`), but the next line just fell through to `validateAndAdvanceStep`, so any queued waypoint from a prior `pathToMoveClick` got stepped on the teleport tick — producing an animated walk-step inside the same tick as the jump) **FIXED** on branch `fix/pathing-2` (`455e008a`): added the early-return (`walkDir=-1`, `runDir=-1`, `tempRun=0`, return) after the lastTickX/Z/Level capture and before the no-waypoints check, mirroring TS `PathingEntity.ts:134-137`. Gate placement is deliberate — capturing lastTickX/Z FIRST (= post-teleport position) makes the next tick's `validateDistanceWalked` baseline correct; if the gate ran before the capture, the pre-teleport coords from the prior tick would carry forward and re-flag `jump=true` on the following tick. The `tempRun=0` reset mirrors TS `Player.updateMovement`'s `!super.processMovement() → tempRun=0` branch (`Player.ts:670-673`). STATIONARY is structurally-parity only for Player (the existing bridge overwrites it to WALK/RUN unless `moveSpeed` entered as INSTANT) but kept to match TS L135 verbatim. Tests: new `TestResolveMovement_InstantMoveSpeed_SuppressesStep` (sibling-shaped to `TestResolveMovementNoPathClearsDirections`) pins `waypointIndex`/position unchanged + `walkDir`/`runDir`/`tempRun`/`stepsTaken` reset (RED→GREEN); `TestResolveMovement_TempRunPreservedDuringSteps` re-pointed to set `moveSpeed=Walk` explicitly so the bridge fires (it relied on the bug — `newTestPlayer`'s default `moveSpeed=Instant` from `player.go:558` previously survived the bridge skip AND step). `go test ./modules/world/` green (150s, `-race` unavailable — no C compiler). Row moved to `docs/PORTING-CLOSED.md`. `player-net-2` (MED — `onReconnect` (`login_resync.go:57-60`) called `CloseModal(false)`, so any pre-disconnect `QueueWeak` entries survived the resync; TS `Player.onReconnect` (Player.ts:543) calls `this.closeModal()` with no args and the default `clearWeakQueue=true` (Player.ts:741) drops the weak queue. The existing doc-comment ("preserves main modal, drops chat/side") was a comment-lie — `false`/`true` only gates the weakQueue arm; per-slot IF_CLOSE dispatch fires identically in both arms once `modalState != None`) **FIXED** on branch `fix/player-net-2` (`40cf18d7`): flipped the call to `p.CloseModal(true)` and rewrote the doc-comment to cite TS Player.ts:543/741. New `TestOnReconnect_ClearsWeakQueue` seeds one `QueueStrong` + one `QueueWeak` entry, runs `onReconnect`, asserts queue len 1 with the strong entry preserved (RED `got 2, want 1` → GREEN). Existing `TestOnReconnect_EmitsResyncSequence` byte-stream unchanged — `newTestPlayer` has `modalState=None`, so `CloseModal(true)` clears the (empty) weak queue then early-returns at the `modalStateNone` check without dispatching any wire packet (the test's `(d) closeModal` comment updated for accuracy). Toggle-off proof confirms the fix is load-bearing. `go test ./modules/world/` green (150s, `-race` unavailable — no C compiler). Row moved to `docs/PORTING-CLOSED.md`. `player-net-3` (MED — `onReconnect` (`login_resync.go:92-94`, block (k)) ORed only `p.entitymask` into `p.masks`, omitting the second OR that TS Player.onReconnect performs at Player.ts:555 (`this.masks |= PlayerInfoProt.APPEARANCE; // resync appearance`); without the appearance dirty bit set, the next mask-block emit after resync skipped the appearance payload, so any appearance change that occurred just before disconnect or between login and reconnect did not propagate to newly-visible observers — the face_entity half (Player.ts:554) was already wired correctly via `p.masks |= p.entitymask`, the appearance half was the gap) **FIXED** on branch `fix/player-net-3` (`9baa0f47`): appended `p.masks |= rsbuf.MaskAppearance` immediately after the existing entitymask OR in block (k), mirroring TS L555 verbatim; `rsbuf.MaskAppearance` is 0x1 (`pkg/rsbuf/visibility.go:16`), independent of `entitymask`'s default `MaskFaceEntity=0x4` (`player.go:614`); doc-comment for block (k) rewritten to cite Player.ts:554-555 (both halves) and document why the appearance OR is load-bearing. New `TestOnReconnect_OrsAppearanceMaskIntoMasks` (sibling to `TestOnReconnect_OrsEntityMaskIntoMasks`) presets `p.entitymask = rsbuf.MaskFaceEntity` so the assertion on `p.masks & rsbuf.MaskAppearance != 0` cannot be coincidentally satisfied by the entitymask OR (RED `MaskAppearance bit (0x1) not set after onReconnect; got 0x4` → GREEN). `go test ./modules/world/` green (149.8s, `-race` unavailable — no C compiler). Row moved to `docs/PORTING-CLOSED.md`. `player-net-1` (MED — `processIn` reset `opcalled` AFTER the `c.state != ClientStateGame` early-return and never reset `userPath`; TS `NetworkPlayer.decodeIn` (NetworkPlayer.ts:55-57) clears both at the very top of the method BEFORE the `isClientConnected` early-return, so a stale path from a prior tick's MoveClick handler cannot leak into the next tick's `processPostDecode` (which gates `moveClickRequest=true` on `len(userPath)>0 || opcalled` at TS Player.ts:613 / `player_post_decode.go:23`)) **FIXED** on branch `fix/med-bundle-1` (`d5cdffb0`): added `p.userPath = nil` + moved `p.opcalled = false` to before the `c.state` check; `decodedThisTick` (NAI-146 T1) stays where it is — it semantically pairs with the readAny loop below, not with TS L55-57. `TestProcessIn_ClearsUserPathAtDecodeStart` pins the steady-state reset (RED `userPath: got [57005 48879]` → GREEN empty) and `TestProcessIn_ClearsUserPathBeforeDisconnectCheck` pins the placement (RED `got [42]` on a disconnected-state player → GREEN) so a future fix that puts the reset inside the connected branch reproduces RED. `go test ./modules/world/` green (149.9s, `-race` unavailable — no C compiler). Row moved to `docs/PORTING-CLOSED.md`. `npc-ai-3` (MED — TS `Npc.ts:69` declares `nextPatrolTick: number = -1` as the field default; the patrol-tele gate at TS `Npc.ts:728` / `npc_interaction.go:123` is structured as `(x != dest.X || z != dest.Z) && nextPatrolTick > -1 && currentTick >= nextPatrolTick`, so a fresh patrol NPC's first tick has the gate dormant and the NPC walks to its first waypoint organically; goscape's `NewNpc` omitted the field from the struct literal, leaving Go's zero value (0), and at `currentTick=0` both halves of the gate trivially held, force-teleporting any patrol NPC to its first waypoint on the first tick after spawn) **FIXED** on branch `fix/med-bundle-1` (`38ff8de0`): added `nextPatrolTick: -1` to the `NewNpc` struct literal. `TestNewNpc_InitsNextPatrolTickToMinusOne` pins the contract on the constructor (RED `got 0, want -1` → GREEN) and `TestPatrolMode_FreshNpcDoesNotForceTeleportOnFirstTick` pins the behavioural consequence (RED NPC at (3210, 3310) → GREEN at start (3200, 3300)). The existing `TestPatrolMode_PreservesDestLevel` explicitly sets `nextPatrolTick=0` to force the patrol-tele branch and is unaffected by the default change. `go test ./modules/world/` green (149.8s, `-race` unavailable — no C compiler). Row moved to `docs/PORTING-CLOSED.md`. `player-core-2` (MED — TS `Player.updateEnergy` (Player.ts:690-693) keeps `weightKg` as float (`this.runweight / 1000`), clamps the float to [0, 64], then truncates only the final `loss` expression via `| 0`; goscape's `weightKg := p.runweight / 1000` int-divided BEFORE the `67*weightKg/64` math, dropping the kg fraction and systematically under-draining for any partial-kg encumbrance — e.g. runweight=32500 (32.5 kg) gave loss=100 vs TS's 101) **FIXED** on branch `fix/med-bundle-1` (`98fec06c`): ported the drain expression to `float64(p.runweight) / 1000` with the final `int(67 + 67*clampWeight/64)` truncate, matching TS L693 placement. `TestUpdateEnergy_DrainFractionalKgUsesFloatMath` pins runweight=32500 → 9899 (RED 9900 → GREEN 9899); the five existing drain tests use integer-kg values (0, 64000, 200000, -1000) where the bug silently agreed with TS, so they remain green under the float port (negative clamps to 0 float, ≥64kg clamps to 64.0 float — both yield identical loss). Companion gofmt-realignment of the `npc.go` struct literal (carried in the same commit). `go test ./modules/world/` green (150.3s, `-race` unavailable — no C compiler). Row moved to `docs/PORTING-CLOSED.md`. `npc-ai-5 / pathing-5 / interaction-5` cluster (MED — TS `PathingEntity.inApproachDistance` at PathingEntity.ts:392-406 gates the footprint-overlap bail on `target instanceof PathingEntity`, so the "you are not within ap distance ... if you are underneath it" bail fires ONLY for Player/Npc targets; Loc and Obj targets skip it. A player standing on a 3x3 Loc footprint (banker counter, shop stall) or sharing a tile with an Obj is still in approach distance to fire its AP script. goscape applied the bail unconditionally at TWO call sites: `(*Npc).inApproachDistance` at `npc_interaction.go:900` — every NPC AP trigger → npc-ai-5 — and the free `inApproachDistance` used by the player's `tryInteract` pre-check at `interaction.go:869` → pathing-5 + interaction-5, suppressing valid AP fires whenever the source overlapped a non-pathing target's footprint) **FIXED** on branch `fix/npc-ai-5-cluster` (`db990a22`): `(*Npc).inApproachDistance` wraps the `coordgrid.Intersects` bail in a `switch target.(type) { case *Player, *Npc: ... }` (Loc/Obj fall through to the distance + LoS gates unchanged); free `inApproachDistance` gains an `isPathingTarget bool` last arg and gates the bail on it; `(*Player).tryInteract` (`interaction.go:540-558`) hoists the existing `isPathing` switch ABOVE the `inApproachDistance` call (was below) and threads the bool through. The bail still fires for Player/Npc targets, so existing pin tests (`TestInApproachDistanceSameTile`, `TestInApproachDistance_EdgeAware_MultiTileTarget` case 4 "source under 3x3 footprint", `TestNpcInApproachDistanceSizeAwareDistance` "player under size-3 footprint", `TestNpcInApproachDistance` "same tile — false") all stay green. New tests: `TestInApproachDistance_NonPathingTarget_SkipsFootprintBail` (Loc-overlap + same-tile Obj + out-of-range Loc control for the free function) and `TestNpcInApproachDistance_NonPathingTarget_SkipsFootprintBail` (size-3 NPC vs overlapping 3x3 Loc + 1x1 Obj cases + out-of-range Loc control on the Npc method) — both RED before fix with `got false, want true` for the overlap cases, GREEN after; toggle-off proof on both halves. All 14 existing free-function test callers updated to pass `true` as the new last arg. `go test ./modules/world/` green (149.6s, `-race` unavailable — no C compiler). Row moved to `docs/PORTING-CLOSED.md`. `h-loc` cluster (MED — TS `Zone.getLoc` → `getLocsSafe` (Zone.ts:259-266, 471-477) and `getAllLocsSafe(reverse)` (Zone.ts:459-465) yield only `loc.isValid()`-passing locs; `Entity.isValid()` === `isActive` (Entity.ts:32-34), and `Loc` does not override that predicate. goscape ported these surfaces without the `isActive` gate at three places, so stale/removed locs (still linked in `zn.Locs` when lifecycle==RESPAWN) re-fired `OpLoc`/`OpLocT`/`OpLocU` clicks (3 callers of `Server.GetLoc` in `handler_oploc.go`), leaked through `LOC_FIND` (via `serverLocOps.GetLoc`), and appeared in `LocIterator`/`LOC_FINDALLZONE` (also yielded forward instead of TS's reversed order from `getAllLocsSafe(true)`)) **FIXED** on branch `fix/h-loc-cluster` (`cd0c6468`): `Server.GetLoc` (`loc_lookup.go`) now gates on `l.IsActive` — closes `entity-base-3` / `h-loc-1` / `zone-sub-5` (LOC_FIND inherits the filter via `serverLocOps.GetLoc`) and makes the existing `serverLocOps.GetLoc`/`LocOps.GetLoc` doc-comments truthful (closes `h-loc-2`). New `LocOps.AllLocsSafe(level, x, z, reverse bool)` method on the `pkg/script` interface, implemented in `serverLocOps` (mirrors TS `getAllLocsSafe(reverse)` — filters `IsActive`, reverses if requested); `LocIterator` (`pkg/script/loc_iterator.go`) routes through it with `reverse=true` per TS `ScriptIterators.ts:378` — closes `h-loc-4`. `AllLocsInZone` stays unfiltered (TS `MAP_LOCADDUNSAFE` at `ServerOps.ts:212-252` uses `getAllLocsUnsafe()` and does its own per-loc `{isActive, type.active, WALL-only-isActive}` checks; filtering `AllLocsInZone` would break the WALL-only branch). Test pin: `TestServerGetLocReturnsLocWhenPresent` / `*FiltersByTypeID` had silently relied on the bug (raw-append leaves `IsActive=false`, GetLoc with no filter still returned them), so the existing seeds now set `IsActive=true` post-append to preserve named intent; new `TestServerGetLoc_FiltersInactiveLoc` pins the negative side — closes `h-loc-6`. Tests: `TestServerGetLoc_FiltersInactiveLoc` + `TestServerLocOps_AllLocsSafe_FiltersInactiveAndReverses` (two subtests: reverse=true and reverse=false, each pins filter + order) + `TestLocIteratorRoutesThroughAllLocsSafeWithReverseTrue` (precise routing-contract pin — fixture populates BOTH mock methods so a regression to `AllLocsInZone` surfaces as "AllLocsSafe call count: got 0, want 1" rather than an upstream empty-iterator path). Three toggle-off proofs verified independently (revert the `IsActive` filter, the `AllLocsSafe` filter, or the LocIterator routing — each goes RED only on its matching test). Coupled test-helper edits: 7 raw `zn.Locs = append` seed sites set `IsActive=true` post-append so component-gate, OpLoc-success-path, viewport-boundary, missing-LocType (3 OpLoc variants), and loctype_nil debug-gate scenarios continue to reach their intended gates instead of bailing at the new `getloc_nil` short-circuit — `seedLocAt` (handler_component_gate_test.go), 5 sites in handler_oploc_test.go, 1 in interaction_debug_test.go. Also added a no-op `AllLocsSafe` to two existing fakes (`fakeLocOps` in `pkg/script/loc_ops_test.go`, `mapLocAddUnsafeOps` in `pkg/script/handlers_map_test.go`) so they still satisfy the (now-larger) `LocOps` interface. `h-loc-3` (LOC_ADD `CoordValid` range check) is a different root cause and remains open; the audit-noted `entity.Loc.IsValid()` always-true behaviour is a deliberate, documented layering divergence (pkg/entity cannot depend on modules/world; the in-world-right-now check lives on `IsActive`, gated by world-module helpers) and not in any cluster row. `go test ./modules/world/` green (150.1s) + `./pkg/script/` green (0.07s) (`-race` unavailable — no C compiler). Six rows moved to `docs/PORTING-CLOSED.md`. `med-bundle-2` (4 MED picks across disjoint files, single ff-merge per the med-bundle-1 template) **FIXED** on branch `fix/med-bundle-2`: `player-net-5` (`503e093f`) — TS `NetworkPlayer.updateStats` (NetworkPlayer.ts:330) gates the per-tick run-energy emit on `Math.floor(re)/100 !== Math.floor(lre)/100`; for integer re/lre that's `re !== lre`, so TS emits on ANY internal change. goscape's int-division gate `re/100 != lre/100` suppressed same-wire-byte changes (e.g. 10000→10050: both bytes 100 → no packet). Fix: gate on `p.runenergy != p.lastRunEnergy` (the wire encoder is unchanged; only emission frequency now matches TS). The pre-existing `TestUpdateStatsRunEnergyCoarseGrain` silently pinned the bug behavior; replaced with `TestUpdateStats_RunEnergy_EmitsOnAnyChange` covering all 4 cases (first-tick / same-byte-bump / cross-byte-bump / no-change). `npc-core-1` (`5df2d406`) — TS `Npc.resetEntity(true)` at Npc.ts:307 calls `resetDefaults()` (Npc.ts:411-425) which clears target/targetOp/apRange/apRangeCalled/targetSubject/faceEntity/timerInterval and sets `masks |= entitymask`. goscape's `resetEntityForRespawn` omitted that call entirely; a respawned NPC kept stale interaction state from its previous life. Fix: invoke `n.resetDefaults()` after the varsString fill, then re-apply the apRange/apRangeCalled/targetSubject/timerInterval resets inline — goscape's `resetDefaults()` is the NAI-11-stripped subset (target/targetOp/faceEntity/masks only), so the stripped fields are handled at the respawn site. `TestResetEntityForRespawn_AppliesResetDefaultsTSFidelity` pins all 8 reset axes. `npc-ai-4` (`b9a31844`) — TS `wanderMode` (Npc.ts:697-715) gates ONLY on `moverestrict !== NOMOVE && Math.random() < 0.125`, then calls `randomWalk(wanderrange)` UNCONDITIONALLY. goscape's pre-fix predicate added `&& n.typ.WanderRange > 0`, suppressing the wander roll entirely for 0-range NPCs (a drifted 0-range NPC could only return home via the 500-tick teleport). Fix: delete the `&& WanderRange > 0` clause; the inner block is already TS-faithful when WanderRange=0 (rand.IntN(1)=0 → dx=dz=0 → queues (startX, startZ) only when off-spawn, matching TS randomWalk(0)). `TestWanderMode_ZeroRange_DisplacedNpc_QueuesSpawnReturn` pins the 1/8 cadence empirically (~100/800 hits post-fix, 0/800 pre-fix). `h-loc-3` (`8dcb08ce`) — TS `LOC_ADD` (LocOps.ts:23) calls `check(coord, CoordValid)` FIRST, before the type/angle/shape/duration validators; CoordValid (ScriptValidators.ts:109) rejects packed coords outside [0, 2^31-1]. goscape's pre-fix `handleLocAdd` skipped CoordValid; with a negative coord, `UnpackCoord` returned garbage and the handler fell through to `LocOps.AddLoc` on a bogus position. Fix: invoke `checkCoord` (handlers_npc.go:55 — the existing TS CoordValid port, reused by every other COORD-typed handler) as the FIRST validator; reuse its (level, x, z) return for the downstream LocsAtCoord/AddLoc calls. `TestLocAddRejectsBadCoord` pins coord=-1 returning `LOC_ADD: coord out of range (-1)` and short-circuiting before any LocOps call. All 4 with toggle-off proofs; `go test ./modules/world/` + `./pkg/script/` green; build/vet/gofmt clean. Four rows moved to `docs/PORTING-CLOSED.md`. `med-bundle-3` (4 MED picks across 2 fresh files: `pkg/script/handlers_player.go` + `pkg/script/handlers_inv.go`; single ff-merge per the med-bundle-1/-2 template) **FIXED** on branch `fix/med-bundle-3`: `h-player-2` (`dbad8450`) — TS `PlayerOps.ts:769,771` wraps DAMAGE amount and uid in `check(state.popInt(), NumberNotNull)`; goscape's `handleDamage` validated only hitType, so `amount=-1` (script null sentinel) reached `player.ApplyDamage(-1, ...)` where TS would have aborted at the popInt site, and `uid=-1` produced a silent lookup miss. Fix: insert `checkNotNull` on amount (after the first PopInt) and on uid (after the third PopInt) in the same order TS pops + validates them; doc-comment updated to enumerate the three validators per slot. `TestDamage_NullAmountRejected` and `TestDamage_NullUIDRejected` pin both abort paths (RED→GREEN); `ApplyDamage` verified not to fire on either reject. `h-player-3` (`f916e5de`) — TS `PlayerOps.ts:240` (FACESQUARE), 440 (P_TELEJUMP), 448 (P_TELEPORT) all wrap `state.popInt()` in `check(..., CoordValid)`; `CoordValid` (ScriptValidators.ts:109) rejects packed coords outside [0, 2147483647] including `-1` (the universal null sentinel for COORD-typed script ints). goscape's three handlers skipped the check and called `unpackCoord` directly on the raw popped int, so a negative packed value was silently bit-masked into a garbage tile and forwarded to `FaceSquare`/`Teleport`/`TeleJump`; sibling `P_WALK` already calls `checkCoord` (internal inconsistency, now closed). Fix: route each handler's popped coord through `checkCoord` (the same helper LOC_ADD now uses post `h-loc-3`) and short-circuit on error; for P_TELEPORT the existing argCoord+(level,x,z) names are preserved so the NodeDebug log block downstream is untouched. Three RED→GREEN tests: `TestPTeleportRejectsBadCoord`, `TestPTeleJumpRejectsBadCoord`, `TestFaceSquareRejectsBadCoord` each push coord=-1, assert the `"<OP>: coord out of range"` error substring, and verify the corresponding `mockPlayer` call counter stays at 0. `h-inv-1` (`a4180f1d`) — TS `InvOps.ts:592-596` calls `player.invAdd(toInvType.id, ..., completed)` with NO 4th arg, so `assureFullInsertion` defaults to true (Player.ts:1496) — destination Add is all-or-nothing. goscape's `handleInvMoveItemUncert` passed `AddOpts{Stackable: ...}` without setting `AssureFullInsertion`, leaving the zero-value false, which produced a silent partial-fill divergence: when `toInv` has insufficient room (`count > free` for non-stackables, or stack overflow for stackables), TS rolls back the Add entirely while goscape added as much as fit and dropped the overflow. Because the source items are already Removed by the time the Add runs, the divergence is observable as: post-fix the destination is unchanged on overflow (TS-faithful); pre-fix it was partial-filled and the overflow disappeared. Fix: set `AssureFullInsertion: true` on the destination `AddOpts` to match the TS default. `TestInvMoveItemUncert_NearFullDest_AssuresFullInsertion` is a RED→GREEN regression pin (destination main inv cap=28 pre-filled with 26 non-stackable swords → free=2; moving 5 swords from bank with count(5)>free(2); post-fix asserts main retains 26 swords; pre-fix observed 28 from partial-fill). The cert-direction sibling `INV_MOVEITEM_CERT` is out-of-scope (separate handler, separate audit pass). `h-inv-2` (`0c780135`) — TS `InvOps.ts:634-640` chains `check(inv, InvTypeValid)` THEN `check(category, CategoryTypeValid)`. goscape's `handleInvTotalCat` ran only the inv check and walked the slot loop with `category=-1` treated as a literal Category value — no obj matched, so the handler silently pushed `total=0` where TS would have aborted at the popInt site. Fix: call `checkCategoryType` (`handlers_npc.go:159` — the existing partial-validator port, S7f-D3, which rejects `-1` only; the count-bound check is gated on the missing CategoryType config loader) after `checkInvType`, mirroring TS's two-stage validator chain. `TestInvTotalCat_RejectsNullCategory` is a RED→GREEN regression pin (`category=-1` must produce `"INV_TOTALCAT: category null(-1)"` error instead of silent `total=0`); existing `TestInvTotalCat` happy-path remains green. All 4 with toggle-off proofs; `go test ./modules/world/` + `./pkg/script/` green (150.1s + 0.07s, `-race` unavailable — no C compiler); build/vet/gofmt clean. Four rows moved to `docs/PORTING-CLOSED.md`. `med-bundle-4` (4 MED picks across disjoint files — `pkg/script/handlers_config.go` (paramLookup), `pkg/script/handlers_inv.go` + `pkg/script/handlers_obj.go` (performInvAdd signature thread + OBJ_TAKEITEM caller + NAI-153-D3 doc rewrite), `modules/world/player_script.go` (AddXP), `pkg/zone/zone.go` (AddLoc reorder + Revert); single ff-merge per the med-bundle-1/-2/-3 template) **FIXED** on branch `fix/med-bundle-4`: `h-config-4 / h-obj-3` (`08fa3fd6`) — TS `ParamHelper.getStringParam` (ParamHelper.ts:10-16) returns `defaultValue ?? 'null'`; when a ParamType's `defaultString` is unset (TS field default `null`, ParamType.ts:63), every TS caller (OC_PARAM, OBJ_PARAM, LC_PARAM, NC_PARAM, NPC_PARAM, STRUCT_PARAM) sees the literal string "null". goscape stores DefaultString as a Go `string` (zero-value ""), so an unset defaultString surfaced as "" — the string-fallthrough in paramLookup unconditionally pushed pt.DefaultString → a script reading a missing-string param off such a ParamType saw "" where TS would have shown "null". Fix: in paramLookup's string-default branch, push "null" when pt.DefaultString == "" and the configured value otherwise; the goscape loader only writes DefaultString when opcode 5 fires, so "" reliably means "unset" in practice. `TestOcParamMissingKeyStringFallback_NullLiteral` pins OC_PARAM(995, 2): Obj 995 (Coins) has no param 2; ParamType 2 has DefaultString="" (RED `got "", want "null"` → GREEN); sibling `TestOcParamMissingKeyStringFallback` (ParamType 3 with DefaultString="fallback") still passes — non-empty defaults are preserved verbatim. `h-obj-2` (`4b45a416`) — TS OBJ_TAKEITEM (ObjOps.ts:147) calls `Player.invAdd(invType.id, obj.type, obj.count)` WITHOUT the 4th arg, so the bare entity method's `assureFullInsertion` default of `true` (Player.ts:1496) governs — the destination Add is all-or-nothing. TS INV_ADD (InvOps.ts:73) is the foil, passing `false` explicitly. goscape's shared performInvAdd hard-coded AssureFullInsertion=false for both opcodes, producing a partial-fill divergence on tight OBJ_TAKEITEM destinations. The original NAI-153-D3 doc-block acknowledged the gate divergence (no-op for realistic call shapes) but understated the assureFullInsertion divergence — the "comment-lie" called out by the fresh audit. Fix: thread `assureFull bool` through performInvAdd; OBJ_TAKEITEM passes `true`, INV_ADD passes `false`; shared helper's Inventory.Add now carries the caller's bit. Rewrote the NAI-153-D3 doc-block to spell out the actual divergence shape; updated performInvAdd's docstring to match. `TestHandleObjTakeItem_NearFullInv_AssuresFullInsertion`: inv 93 cap 28, slots 0..25 pre-filled with 26 non-stackable swords (free=2), active obj is 5 swords. count(5) > free(2) triggers the gate. Post-fix inv slots 26+27 stay nil (RED→GREEN; pre-fix slot 26 held {Id:558 Count:1}); RemoveObj from world still fires once. Existing TAKEITEM happy-path / lifecycle / invalid-obj / depleted-obj / bad-invType tests stay green. `TestPerformInvAdd_DirectCall` re-pointed to pass `false` explicitly (moral INV_ADD shape, preserves its named intent). `player-core-3` (`28e9dd90`) — TS Player.addXp (Player.ts:1742-1744) opens with `if (xp < 0) throw new Error(...)` — a hard pre-mutation throw that aborts the calling script via the runner-level catch. goscape's (*Player).AddXP omitted the guard and fell through to the `next := min(stats+xp, MaxXP)` math, which silently REDUCED stored XP (then clamped to ≥0) on any negative input. Fix: early-return on `xp < 0` after the existing statBounds(id) gate and before the multi/min/clamp math. The entity-layer guard plugs the silent-reduction surface; the full TS-faithful "script error on negative" path lives at handleStatAdvance (pkg/script/handlers_player.go:582) where TS does NumberNotNull + throws via addXp — that script-error surface is a deferred deviation called out in the new doc-comment (NumberNotNull already rejects -1; the remaining gap is xp ∈ {-2, -3, ...} reaching AddXP and silently no-op'ing instead of script-erroring). `TestAddXP_NegativeInputIsNoop` (renamed from `TestAddXPNegativeClampsAtZero` which pinned the BUG asserting stats=0): seed stats=50/baseLevels=1/levels=1, AddXP(stat, -100, false). Pre-fix RED: stats=0 (silent reduce). Post-fix GREEN: all three fields untouched. Existing `TestAddXPOOBIsNoop` / level-up / changestat / advancestat / allowMulti / NodeXPRate tests stay green — non-negative-input shapes are unaffected. `zone-sub-1` (`a5b46400`) — TS Zone.addLoc (Zone.ts:219-228) sequences: pack coord → (Despawn-only) addTail+locsCount++ → loc.revert() → loc.isActive=true → queueEvent. TS Loc.revert (Loc.ts:50-52) restores `currentInfo = baseInfo`, so the LocAddChange built into the queued event reads the BASE type/shape/angle (the Loc.ts getters surface currentInfo). goscape's Zone.AddLoc skipped Revert() entirely AND captured the LocAddChange bytes BEFORE any state mutation — a Loc whose CurrentInfo had been rewritten by a prior Change() retained that state through AddLoc and emitted the CHANGED shape/angle/type, and ended AddLoc still IsChanged(). Fix: reorder to mirror TS — Despawn-append → loc.Revert() → IsActive=true → encode LocAddChange (now reading the reverted CurrentInfo) → queueEvent. (*entity.Loc).Revert() already exists at pkg/entity/loc.go:72 with the TS-equivalent body; this fix just calls it. `TestAddLocRevertsCurrentInfoBeforeEmittingEvent`: NewLoc with BaseInfo (type=100, shape=5, angle=2), Change(101, 6, 1) to mutate CurrentInfo, AddLoc. Pre-fix RED on all four assertions — (1) CurrentInfo stayed 0x298065 (changed) want 0x314064 (base); (2) IsChanged()=true want false; (3) emitted shapeAngle byte=0x19 ((6<<2)|1) want 0x16 ((5<<2)|2); (4) emitted locID=101 want 100. All four GREEN post-fix. Sibling AddLoc/ChangeLoc/RemoveLoc tests stay green — they use unmutated CurrentInfo == BaseInfo locs, so explicit Revert() is a no-op for them. All 4 with clean RED→GREEN proofs; `go test ./pkg/script/ ./pkg/zone/ ./modules/world/` green (0.06s + 0.005s + 150.1s, `-race` unavailable — no C compiler); build/vet/gofmt clean. Four rows moved to `docs/PORTING-CLOSED.md`. `med-bundle-5` (4 MED picks across 3 disjoint code files — `modules/world/obj_lookup.go` (zone-sub-4 — audit-row path `obj_lookup.go:46-54` is at `modules/world/`, not `pkg/zone/`), `pkg/objtype/objtype.go` (cfg-onl-2), `modules/world/player_script.go` (player-core-1/pathing-4 + player-script-7 at far-apart hunks L654 vs L1274 + StopAction at L1294); single ff-merge per the med-bundle-1/-2/-3/-4 template) **FIXED** on branch `fix/med-bundle-5`: `zone-sub-4` (`d7f1a28b`) — TS `Zone.getObjOfReceiver` (Zone.ts:362-369) iterates `getObjsSafe` (Zone.ts:423-429) which gates each yielded obj on `obj.isValid()` — the hash-less form reduces to `count >= 1 && Entity.isActive` (Obj.ts:52-62). goscape's pre-fix `(*Server).getObjOfReceiver` loop matched on (x,z,type,receiver) alone, so a depleted (count<1) or removed-but-still-linked (!isActive) obj with a matching ReceiverID was returned to `World.AddObj`'s merge-decision path (world_zone.go:146), silently merging a fresh drop into a stale pile. Sibling `(*Server).GetObj` (obj_lookup.go:18) already carries the same isValid filter from the h-loc cluster work; this commit closes the gap on the exact-receiver variant. New `TestGetObjOfReceiver_SkipsInvalidObjs` pins both halves (depleted + inactive) with explicit assertion messages and a healthy-private-merge-target control to prove the filter is not over-broad (RED→GREEN; toggle-off reproduces RED on both sub-assertions). `cfg-onl-2` (`0e8d5426`) — TS `ObjType.ts:69-73` (F2P param-autodisable fixup) uses `ParamType.get(key)?.autodisable` — the optional-chain silently no-ops when the ParamType lookup misses, leaving the param in place. goscape's pre-fix `applyPostDecodeFixups` (objtype.go:112) did a raw `ptc.Configs[k]` slice index. Two panic surfaces: (a) out-of-range key — when a config carries a `Params` key `>= len(ptc.Configs)` the slice index panics ("index out of range"); (b) nil slot — a sparse cache leaves `ptc.Configs[k] = nil` and the chained `.AutoDisable` read nil-derefs. TS path is benign on both because optional-chain short-circuits to undefined (falsy). Fix mirrors the chain: bounds-check the index, nil-check the slot, then read AutoDisable. Three new tests: `TestApplyPostDecodeFixupsF2P_OutOfRangeParam_NoPanic` (pre-fix RED panic `"index out of range [99] with length 2"`, post-fix completes and leaves param in place); `TestApplyPostDecodeFixupsF2P_NilParamTypeSlot_NoPanic` (in-range nil slot); `TestApplyPostDecodeFixupsF2P_AutoDisableTrue_DeletesParam` control test proving the AutoDisable=true delete path still fires so the new guards are not over-broad. `player-core-1 / pathing-4` (`77e22412`) — TS `Player.faceSquare` (Player.ts:1898-1900) calls `focus(CoordGrid.fine(x,1), CoordGrid.fine(z,1), true)`. `PathingEntity.focus` (PathingEntity.ts:321-333) unconditionally writes `faceAngleX/Z` BEFORE the client gate (L325-326), then writes `faceSquareX/Z` inside it (L329-330). goscape's pre-fix `(*Player).FaceSquare` only wrote `faceSquareX/Z` plus the mask. The missed `faceAngleX/Z` writes matter because faceAngle is the persistent resting orientation that survives the per-tick faceSquare reset (`effectiveFaceCoord` at player_script.go:645 falls back to it when faceSquare resets to -1 each tick — see `TestResetMasksResetsFaceSquare`); a P_FACESQUARE issued without a follow-up walk step left faceAngle stuck at its prior value (typically south from `unfocus()`), so the next tick's forced FACE_COORD low-def emit silently re-oriented the entity to that stale direction. New `TestFaceSquare_WritesFaceAngle` pins both halves at the focus fine coord (Fine(x,1) = x*2+1) with explicit pre-call capture of the southern faceAngle to prove the write actually changes it (RED `got (6401,6399), want (6421,6421)` → GREEN). `TestResetMasksResetsFaceSquare`'s narrative comment realigned (the "(south)" annotation was the pre-fix accident — TS-faithful faceAngle is now the focus coord). `player-script-7` (`0c41ac98`) — TS `Player.clearPendingAction` (Player.ts:950-953) is just `clearInteraction() + closeModal()`. `clearInteraction` (PathingEntity.ts:550-555) resets target/targetOp/targetSubject/apRange/apRangeCalled. goscape's pre-fix `(*Player).ClearPendingAction` did a partial inline reset (target + targetOp only), leaving apRange / apRangeCalled / targetSubject stuck at their last interaction's values. Many handlers funnel through `ClearPendingAction` (handler_opheld.go, handler_op_player.go, minimap-walk modal-close — 8 callsites), so any of them could carry a stale apRange / apRangeCalled / targetSubject into the next SetInteraction. Post-interaction-6 `(*Player).ClearInteraction` is itself TS-faithful, so delegating gives the full TS-shape with no duplicated knowledge; interactionKind is goscape-specific (outside TS's clearInteraction) — preserved as a defensive reset to InteractionEngine. Coupled cleanup: player-script-1's LANDED `StopAction` added an explicit leading `ClearInteraction` call as a defensive cover for player-script-7's gap; with the gap closed, the explicit leading call is now redundant and dropped to match TS `Player.stopAction` (Player.ts:944-947) = `clearPendingAction() + unsetMapFlag()` exactly (existing `TestStopAction_ClearsWaypointAndEmitsUnsetMapFlag` stays green). New `TestClearPendingAction_FullyClearsInteractionState` pins all three post-fix invariants (apRange=10, apRangeCalled=false, targetSubject fully -1) with explicit pre-call setup at the bug-leaking values (RED on all three sub-assertions → GREEN). All 4 with clean RED→GREEN proofs + toggle-off proofs; `go test ./modules/world/ ./pkg/objtype/` green (150.7s + 0.01s, `-race` unavailable — no C compiler); build/vet/gofmt clean. Four rows moved to `docs/PORTING-CLOSED.md`. `med-bundle-6` (4 MED picks across 4 disjoint code files — `modules/world/player_script.go` + new helper in `modules/world/reboot.go` (world-tick-2 — `CanAccess` shutdown short-circuit and a new `(*Server).shutdown()` getter), `modules/world/npc_interaction.go` (npc-core-2 — wanderMode + updateMovement live `n.typ.MoveRestrict` reads), `pkg/script/handlers_server.go` (h-server-1 — `MOVECOORD` routes through `coordgrid.PackCoord`), `pkg/zone/list.go` + doc-comment update on `modules/world/loc_tracker.go` (datastruct-db-1 — `DoublyLinkList.All` captures next/prev before yield); single ff-merge per the med-bundle-1/-2/-3/-4/-5 template) **FIXED** on branch `fix/med-bundle-6`: `world-tick-2` (`792cd247`) — TS `Player.canAccess` (Player.ts:805-812) short-circuits to `true` whenever `World.shutdown` is true (World.ts:197-199 — `shutdownTick != -1 && currentTick >= shutdownTick`), with the TS comment spelling it out: "once the world has gone past shutting down, no protection rules apply". This relaxation is what lets the shutdown drain complete — handler resolutions, teleport-to-spawn, and other forced operations must not be blocked by a stuck modal, a delayed flag, or a stored protected script. goscape's `(*Player).CanAccess` (modules/world/player_script.go:400-411) omitted that gate entirely; the doc-comment said "goscape has no global shutdown flag to consult" — outdated since NAI-182 wired up `s.shutdownTick` and the just-landed `world-tick-1` fix added direct force-removal at the 1024-tick exhaustion. Fix: added a `(*Server).shutdown()` helper (reboot.go) matching TS `World.shutdown` getter, and inserted a nil-safe early-return at the top of CanAccess: when `p.client.server.shutdown()` is true, return true unconditionally. The two nil guards on `p.client` and `p.client.server` tolerate the bare-Player test fixtures (`newPlayer` / `newTestClient`) that intentionally don't wire a server — those preserve the existing `TestPlayerCanAccess` four-case truth table by falling through to the default path with `shutdown()=false` (zero-value `shutdownTick=-1`). Doc-comment rewritten to cite TS L806-808 with the verbatim "no protection rules apply" rationale. New `TestCanAccess_ShutdownRelaxation` stacks every block predicate (delayed + modalMain + activeScript with PtrProtectedActivePlayer) on a player wired to a server, then walks four shutdown states: shutdownTick=-1 (precondition: blocks fire); pending (currentTick<shutdownTick: blocks fire); past-deadline (currentTick>shutdownTick: relaxation lifts blocks); at-deadline (currentTick==shutdownTick: TS uses >= so also lifts). Toggle-off proof: removing the early-return reproduces RED on both past-deadline and at-deadline. New `TestCanAccess_NilServerSafe`: bare Player from `newPlayer/newTestClient` (no server wired) must reach the default true branch via the nil guard, not nil-deref. `npc-core-2` (`1fa39bf0`) — TS `Npc.updateMovement` (Npc.ts:337-341) and `Npc.wanderMode` (Npc.ts:697-703) both open with `const type = NpcType.get(this.type)` and read `type.moverestrict` on every tick, so a `ChangeType` swap to a NoMove (or out-of-NoMove) type takes effect immediately on the next movement/wander tick. goscape's `n.moveRestrict` is a frozen snapshot captured at NewNpc (npc.go:187 — `moveRestrict: MoveRestrict(typ.MoveRestrict)`); `changeTypeImpl` (npc_masks.go:87) refreshes `n.typ` to point at the new NpcType, but never refreshes `n.moveRestrict` — so an NPC ChangeType'd into a NoMove type kept walking, and one ChangeType'd out of NoMove stayed frozen. The bug is symmetric. Fix: both sites now read `MoveRestrict(n.typ.MoveRestrict)` — the live value from the typ pointer that ChangeType already keeps fresh. `wanderMode` already had `if n.typ == nil { return }` at the top, so the live read is unconditionally safe; `updateMovement` has no such pre-flight, so the new code falls back to the frozen `n.moveRestrict` only when `n.typ == nil` (preserves the existing nil-typ test path at npc_interaction_test.go:653 which asserts that step still proceeds; production NPCs always have typ wired). New `TestUpdateMovement_LiveMoveRestrict`: NPC constructed with MoveRestrict=Normal (frozen `n.moveRestrict=Normal`), then `n.typ.MoveRestrict` mutated to NoMove simulating a ChangeType refresh — updateMovement must return false + reset directions (live NoMove short-circuit). New `TestWanderMode_LiveMoveRestrict`: same setup; over 400 wander ticks ZERO waypoints must be queued (pre-fix queues ~50). Toggle-off proofs on both halves confirmed. Existing wander frequency / 0-range / nil-typ tests stay green. `h-server-1` (`5f3fe9b5`) — TS `ServerOps.ts:106` packs the result via `CoordGrid.packCoord` (CoordGrid.ts:136-138): `(z & 0x3fff) | ((x & 0x3fff) << 14) | ((level & 0x3) << 28)`. goscape pre-fix packed raw at `handlers_server.go:96`: `(level << 28) | (cx << 14) | cz` — any cx (or cz) delta that pushed the post-offset value above 0x3fff (16383) bled into the level field, and any level above 3 bled past bit 31 into the sign bit. Concretely: start cx=0x3fff with delta +1 → cx=0x4000; pre-fix OR-shift lands the 0x4000 bit at bit 28 (lowest level bit) → unpacked level reads as 1 instead of 0. Fix: route the push through `pkg/coordgrid.PackCoord` (coordgrid.go:167 — already the byte-equivalent port of TS CoordGrid.packCoord, used across pack/* + rsbuf for the same wire shape). New `TestMoveCoord_AppliesPackingMasks` starts at (level=0, cx=0x3fff, cz=0) with x=+1 delta and asserts unpacked level=0, cx=0x0000, cz=0x0000 (TS-faithful mask). Pre-fix RED: `level bits: got 1, want 0`. Toggle-off proof: reverting the masked `PackCoord` call to the raw OR-shift reproduces RED with the exact "cx=0x4000 overflow must NOT bleed into level" message. Existing `TestMoveCoord` (small in-bounds values) stays green — masks have no observable effect when cx/cz/level are within their respective ranges. `datastruct-db-1` (`327ca754`) — TS `DoublyLinkList.all` (datastruct/DoublyLinkList.ts:73-87) captures `this.cursor` (which is the NEXT pointer) BEFORE each yield and restores it after, exactly so a yield body that Unlinks the just-yielded node — Unlink clears the node's `next2/prev2` pointers — does not strand the iterator. goscape pre-fix at `pkg/zone/list.go:68-84` advanced via `n = n.next` (or `n = n.prev`) AFTER yield, so if yield called `Unlink` on n the loop terminated at n (n.next was cleared to nil by Unlink). The `loc_tracker.go` doc-comment had a workaround sentence telling callers to snapshot before iterating. Fix: capture next (or prev) BEFORE yield, mirroring TS L77-80 1:1 (goscape doesn't need a cursor field — the local `save` is the same idea). Removing OTHER nodes during a yield body (specifically the saved next pointer) is still unsafe — TS shares the same limitation; snapshot-first remains the right pattern for callers that touch more than the current node, and `loc_tracker.go`'s doc-comment is updated to spell that out. New `TestDoublyLinkList_AllForward_SurvivesMidIterationUnlink`: list `[1,2,3,4,5]`; yield body Unlinks the element with Value=2; full iteration must yield `[1,2,3,4,5]` (pre-fix stops at 2 because Unlink clears `n.next`; post-fix continues). New `TestDoublyLinkList_AllReverse_SurvivesMidIterationUnlink` mirrors the above for reverse=true. Toggle-off proofs verified on both directions. All 4 with clean RED→GREEN proofs + toggle-off proofs; `go test ./modules/world/ ./pkg/zone/ ./pkg/script/` green (`-race` unavailable — no C compiler); build/vet/gofmt clean. Four rows moved to `docs/PORTING-CLOSED.md`. `med-bundle-7` (4 MED picks across 4 fully-disjoint fresh-file packages — `pkg/objtype/seqtype.go` (cfg-media-1 — SeqType opcode-1 bounds-guard removal), `pkg/io/packet/packet.go` (io-packet-4 — GJStr drops final byte on no-terminator), `pkg/pack/compiler/symbols.go` (pack-media-compiler-1 — 7 missing ScriptVarType cases), `modules/world/config.go` (logger-transport-3 — `world.tcp-read-timeout` default 5s→30s); single ff-merge per the med-bundle-1..-6 template) **FIXED** on branch `fix/med-bundle-7`: `cfg-media-1` (`5208b685`) — TS `SeqType.decode` opcode-1 at `SeqType.ts:95-102` unconditionally derefs `SeqFrame.instances[this.frames[i]].delay` when per-frame delay reads 0; if `frames[i]` is OOR, TS throws TypeError and aborts the parse. goscape pre-fix wrapped the deref in `idx >= 0 && idx < len(Instances)`, silently falling through to the L101 default of `d = 1` and masking the bad-data condition. Fix: drop the bounds-check conditions; nil-frames guard preserved as CONFIRMED-EXCEPTION (additive robustness; production callers wire frames before Decode). `TestSeqTypeDecode_DelayZeroOutOfRangeFramesIndex_Panics` pins the new behaviour with deferred recover; existing in-range + nil-frames tests stay green. Coupled `pkg/pack/seq_roundtrip_test.go` fixture re-point: `TestPackSeqRoundTrip` used `&SeqFrameConfigs{}` with empty Instances and packed a frame at index 0; pre-fix the bounds guard caught the OOR and emitted `delay=1`, post-fix it would nil-deref. Added explicit `delay1=1` to the test script to sidestep the L97 fallback entirely (test scope is Loops/Priority/Frames round-trip, not delay-fallback). `io-packet-4` (`17094fdb`) — TS `Packet.gjstr` at `Packet.ts:267-276` reads each byte BEFORE the `(b !== terminator && pos < length)` check; on a buffer with no terminator the final iteration reads the last byte (pos advances past it) and the AND short-circuit exits without appending — so TS drops the final byte from the returned string while still consuming it. goscape pre-fix's no-terminator branch sliced `Data[start : start+length]` with `length = Pos-start`, keeping the final byte TS would have dropped (trailing-garbage character on any unterminated JagString read). Fix: `length := p.Pos - start - 1` in the no-terminator branch only; terminator-found branch unchanged. New `TestPacket_GJStr_NoTerminator_DropsFinalByte` pins both shape ("hello" → "hell") and consumption (Pos advances to len); existing terminator-bearing tests stay green. `pack-media-compiler-1` (`7ee78c9b`) — TS `ScriptVarType.getType` at `ScriptVarType.ts:28-83` has 25 case arms; goscape's `scriptVarTypeName` (pkg/pack/compiler/symbols.go:175-216) covered 18 and fell through to "unknown" for the remaining 7 (`AutoInt` 255, `Varp` 86, `PlayerUid` 112, `NpcUid` 78, `NpcStat` 254, `Idkit` 75, `Dbrow` 208). All seven constants exist in `pkg/objtype/scriptvartype.go:11-35`; only the name-rendering switch was incomplete, so every compiler symbol whose declared type was one of those 7 had its type name rendered as the literal string "unknown" in symbol-table output. Fix: insert the 7 case arms in objtype declaration order, immediately before the default arm. `TestScriptVarTypeName_KnownCodes` table extended with 7 new entries; pre-fix all 7 fail in one run with `scriptVarTypeName(N) = "unknown", want "X"`. `logger-transport-3` (`e6a7f4f9`) — TS `TcpServer.ts:19` sets per-connection idle-socket timeout to 30000 ms via `s.setTimeout(30000)`. goscape's `TCPServerReadTimeout` flag (modules/world/config.go:77) drove the equivalent behaviour via `SetReadDeadline` but defaulted to 5s — six times faster than TS, so idle keep-alive clients could be disconnected aggressively where TS would have waited. Fix: default `5*time.Second` → `30*time.Second`; debug-socket mode (NodeDebugSocket=true at server.go:830) already bypasses the deadline and is untouched. New `TestConfigTCPServerReadTimeoutDefault` pins the new default; no operator config in `deploy/` overrides this flag so production deployments inherit it. All 4 with clean RED→GREEN proofs + toggle-off proofs; `go test ./pkg/objtype/ ./pkg/io/packet/ ./pkg/pack/... ./modules/world/` green (~150s incl. modules/world; `-race` unavailable — no C compiler); build/vet/gofmt clean. Four rows moved to `docs/PORTING-CLOSED.md`. Next: all CRIT+HIGH closed plus sixty MED (`rsbuf-npc-1`, `interaction-4`, `world-tick-1`, `interaction-6`, `interaction-7`, `player-script-1`, `npc-hunt-1`, `npc-hunt-2`, `npc-hunt-3`, `pathing-2`, `player-net-2`, `player-net-3`, `player-net-1`, `npc-ai-3`, `player-core-2`, `npc-ai-5`, `pathing-5`, `interaction-5`, `entity-base-3`, `h-loc-1`, `zone-sub-5`, `h-loc-2`, `h-loc-4`, `h-loc-6`, `player-net-5`, `npc-core-1`, `npc-ai-4`, `h-loc-3`, `h-player-2`, `h-player-3`, `h-inv-1`, `h-inv-2`, `h-config-4 / h-obj-3`, `h-obj-2`, `player-core-3`, `zone-sub-1`, `zone-sub-4`, `cfg-onl-2`, `player-core-1 / pathing-4`, `player-script-7`, `world-tick-2`, `npc-core-2`, `h-server-1`, `datastruct-db-1`, `cfg-media-1`, `io-packet-4`, `pack-media-compiler-1`, `logger-transport-3`, `world-tick-5`, `login-server-4`, `pathfinder-3`, `util-1`, `friend-server-1`, `pathfinder-1`, `inventory-2 / gap-server-codec-models-1`, `world-ops-3`, `world-ops-2`, `world-tick-4`, `h-config-3`, `net-client-h-social-5`); med-bundle-8 also closes the COMMENT-LIE row `npc-ai-8` (the tick.go:912-916 despawn comment's "tick_recovery covers the panic case" claim becomes truthful once recoverNpc is wired) and the explicit dup row `player-core-9` (same lines as util-1) — both ledger-only (never listed in PORTING.md Open). med-bundle-9 closes 4 small MED picks across 4 fully-disjoint packages (`modules/friends/repository.go` for `friend-server-1` — FIRST touch of modules/friends/ by any bundle; `pkg/pathfinder/routefinder/routefinder.go` for `pathfinder-1` — FIRST touch of pkg/pathfinder/routefinder/ in this arc; `modules/world/inv_update.go` for `inventory-2 / gap-server-codec-models-1` — merged-alias finding at the encoder boundary, counted as one slot; `modules/world/npc_registry.go` for `world-ops-3` — at line-range disjoint from med-bundle-2's `npcResetTypeSubsystemTeleportOnRespawn`). All 4 with clean RED→GREEN proofs + toggle-revert proofs; `go test ./modules/friends/ ./pkg/pathfinder/... ./modules/world/` green (~149s + 11s + 1s incl. modules/world; `-race` unavailable — no C compiler); build/vet/gofmt clean on touched files. Four rows moved to `docs/PORTING-CLOSED.md`. med-bundle-10 closes 4 more small MED picks across 4 disjoint files (`modules/world/server.go` for `world-ops-2` — clear NPC-collision footprint on removePlayer matching `World.ts:1601`; `modules/world/reboot.go` for `world-tick-4` — `tickRate=0` acceleration after `duration>2` matching `World.ts:1222-1225`, line-range disjoint from world-tick-1/2's processShutdown hunks; `pkg/script/handlers_config.go` for `h-config-3` — paramLookup falls through to default on type mismatch matching `ParamHelper.ts:10-24`, hunks disjoint from med-bundle-4's h-config-4 default-branch fix at the same function; `modules/world/handler_interface.go` for `net-client-h-social-5` — IdkSaveDesign validates even when `s.idkTypes` is nil matching `IdkSaveDesignHandler.ts:18-35`, with a coupled re-point of `TestHandleIdkSaveDesignColorOutOfBounds` per the cfg-media-1 precedent so the color guard remains the test's discriminator now that the idk gate rejects nil-registry input). One pick-swap mid-bundle: `friend-server-5` was scoped out after the schema-decoupling note in `modules/friends/db.go` clarified the federated-DB design ("no account FK; orphan rows accepted as federation trade-off") — closing it cleanly would require either a cross-RPC existence check into the login store or formalising the federation trade-off as a CONFIRMED-EXCEPTION, neither a bundle-slot decision. `net-client-h-social-5` replaced it. All 4 with clean RED→GREEN proofs + toggle-revert proofs; `go test ./pkg/script/ ./modules/world/` green (~150s incl. modules/world; `-race` unavailable — no C compiler); build/vet clean. Four rows moved to `docs/PORTING-CLOSED.md`. med-bundle-11 closes 4 more small MED picks across 4 disjoint packages (`modules/asset/rs2cgi.go` for `entry-1` — `tryParseIntDefault` ports JS `parseInt(value)` leading-digit semantics matching TS `TryParse.ts:11-26` (whitespace skip, optional sign, `0x`/`0X` hex prefix, then leading decimal digits — `1x`→1 / `10abc`→10 / `3.5`→3 / `0x10`→16 / `  42`→42 vs strict `Atoi` returning 0); `pkg/pathfinder/routefinder/stepvalidator.go` for `pathfinder-2` — `isBlockedSouthEast` default arm gains the leading `(x+size, z-1, FlagBlockSouthEast)` corner check matching rsmod canonical `step_validator.rs`, mirroring the three sibling diagonals' existing leading-corner gates and closing the SE-only omission for size≥3 actors; `pkg/rsbuf/renderer.go` for `rsbuf-player-2` — both low-def builds (`lowDefFull` + `lowDefNoApp`) pass `suppressChat=false` matching Rust `lowdefinition` (`info.rs:296-346`, which never strips CHAT — only the self-echo `highdefinition` arm does at `info.rs:282-293`), preserving CHAT in the add block so a player chatting the same tick they become visible is heard by new observers; `pkg/script/handlers_core.go` + `pkg/script/handlers.go` for `script-core-2` (dup `h-core-5` closes same commit) — both GOSUB handlers gate `FrameSP >= FrameCapacity` at the TOP and return an error matching TS `CoreOps.ts:194-214` throw→Aborted, so a pathological/miscompiled script that nests GOSUB past 50 frames aborts gracefully where the pre-fix `GosubCall` panic crashed the host goroutine). All 4 picks across 4 fully-disjoint pristine-in-this-arc packages (modules/asset and pkg/rsbuf had no prior fix-arc touches; pkg/pathfinder/routefinder had med-bundle-9's pathfinder-1 at a fully different function; pkg/script had several prior touches but handlers_core.go's handleGosub + handlers.go's handleGosubWithParams were both un-touched in this arc) — confirms the "pristine packages still available" thesis from med-bundle-10's NEXT note. A small `style:` followup commit re-aligns the entry-1 table-comments per gofmt (the rs2cgi_test.go controller-side fixup pattern from med-bundle-5). All 4 with clean RED→GREEN proofs + toggle-revert proofs (entry-1: 6 sub-RED cases for the audit-cited divergences; pathfinder-2: cited assertion message reproduces; rsbuf-player-2: both lowDefFull + lowDefNoApp header bits go RED simultaneously; script-core-2: both handlers panic with the GosubCall message pre-fix, gracefully return error post-fix). `go test -count=1 ./modules/asset/ ./pkg/pathfinder/... ./pkg/rsbuf/ ./pkg/script/` green (~15s total; `-race` unavailable — no C compiler); build/vet clean apart from the documented 5 pre-existing `pkg/util/build/build.go` self-assignment warnings (the #274 operator-flip lines). Four IDs closed across 4 fixes (entry-1 / pathfinder-2 / rsbuf-player-2 / script-core-2 + h-core-5 dup); entry-1 was not in PORTING.md's open-table (audit-ledger-only row), so the PORTING.md row removal is 3 lines for the other 3 picks. med-bundle-12 closes 4 more small MED picks across 4 fully-disjoint packages (`modules/login/db.go` + `handler.go` for `login-server-3` — drop `AND node_id = ?` from the setLoggedOut UPDATE and the nodeID param from the signature so a force-logout from a sibling world can still clear a stale `account_login` row, matching TS LoginServer.ts:438-439,484-485; `pkg/io/packet/packet.go` for `net-server-enc-3` — reimplement PJStr to emit `(rune & 0xff)` per UTF-16 code unit (with surrogate-pair handling via `unicode/utf16.EncodeRune` for supplementary planes), matching TS Packet.ts:330-337 `pjstr` and fixing wire-byte divergence on any non-ASCII player chat / username / debug string; `pkg/script/handlers_player.go` for `h-player-4` — extract a pure `statRandomThreshold` helper using `math.Floor` on float64 to match TS Math.floor-toward-`-∞` for the boosted-stat regime where `(99-level)` flips sign, and remove the `checkStatID` abort that TS PlayerOps.ts:578-586 lacks (relies on `(*Player).Stat` returning 0 for OOB ids); `modules/world/player.go` for `player-net-7` (also gap-client-models-1 / gap-configs-snapshot-netbase-1 coupled per the audit row's merged-alias triple) — add a fourth `handled bool` return to `(*Player).readPacket` and gate the per-tick userLimit/clientLimit/restrictedLimit switch on `handled==true`, matching TS NetworkPlayer.ts:143-152's `handler.handle()===true` gate so unhandled opcodes (e.g. EVENT_CAMERA_POSITION at 189 which has no Go handler) no longer burn per-tick budget slots). All 4 picks across 4 fully-disjoint packages (modules/login burned by med-bundle-8's login-server-4 at handler.go:100/117 but db.go was pristine in this arc and login-server-3 is the first touch of setLoggedOut; pkg/io/packet burned by med-bundle-7's io-packet-4 at packet.go:236-252 but the PJStr write path at L407-412 is line-disjoint; pkg/script/handlers_player.go touched by several prior fixes but the STAT_RANDOM handler at L609-628 was un-touched in this arc; modules/world/player.go burned by player-net-1 + player-net-5 at L1163-1169 and L994 but the L1187-1202 hunk plus the readPacket signature change at L1235-1309 are all disjoint). All 4 with clean RED→GREEN proofs + toggle-revert RED proofs (login-server-3: cited assertion message reproduces; net-server-enc-3: 3 non-ASCII subtests go RED while the ASCII regression-guard subtest stays GREEN, confirming the toggle isolated the bug; h-player-4: both the formula-on-boosted-stats and the OOB-abort gates toggled together, the no-divergence formula subtests stay GREEN; player-net-7: clientLimit=5-vs-0 RED on EVENT_CAMERA_POSITION). gofmt -l clean on all 9 touched code files; no style-fixup commit needed. `go test -count=1 ./modules/login/ ./pkg/io/packet/ ./pkg/script/ ./modules/world/` green (login 0.23s, packet 0.004s incl. TestPJStrNoAlloc, script 0.07s, world 149.9s; `-race` unavailable — no C compiler); build/vet clean apart from the documented 5 pre-existing `pkg/util/build/build.go` self-assignment warnings (#274 operator-flip lines). Four IDs closed across 4 fixes (login-server-3 / net-server-enc-3 / h-player-4 / player-net-7), plus 2 coupled aliases via player-net-7 (gap-client-models-1 / gap-configs-snapshot-netbase-1) — PORTING.md row removal count = 4. The MED queue remains — the other MED/LOW rows in the fresh-audit ledger. **2026-06-01 LOW sweep — NAI-91 closed as NO-DIVERGENCE** `8e5441e3` (`fix/nai-91`): the lone `🚧 TIMING` row in Open deviations was a false-deviation. Comments in `modules/world/player_masks.go:99-107` + `modules/world/npc_masks.go:212-218` claimed "TS resetPathingEntity fires at tick start, goscape fires at tick end → 1-tick lag" — but TS actually calls `resetEntity` → `resetPathingEntity` from `World.processCleanup` (W.ts:1138) which runs at tick end AFTER processClientsOut (CLIENT_OUT at W.ts:1122), identical to goscape's tick.go:166-169 cycle order. Both engines arm the entitymask in tick N's cleanup; both consume it in tick N+1's info-pass — byte-equivalent timing. Comment-only fix; removed `PORTING-EXCEPTION (NAI-91, mask-reset-1-tick-lag)` marker from `(*Player).ResetMasks`. Existing trailing-clear tests at `player_masks_test.go:244+` + `npc_masks_test.go:230+` already pin the contract. PORTING.md "Open deviations" lost its only `🚧 TIMING` row; the 2 remaining `🚧 DOC` rows (NAI-30 BuildArea, NAI-111-D1 protect-bool) stay open pending dedicated investigation of their TS-faithful ports. **2026-06-01 LOW sweep continuation — NAI-30 Bundle 4 closed as FIXED** `5eb1856b` (`fix/nai-30`): the `🚧 DOC` row for BuildArea-flattened was a REAL structural-only divergence (TS Player.ts:320 holds a per-player `BuildArea` struct; goscape had flattened the 4 fields + 3 methods onto Player directly). Per the user direction "be true to TS" (option B refused in favor of option A literal port), unflattened into new `modules/world/build_area.go` with `type buildArea struct { player *Player; loadedZones map[int]bool; activeZones map[int]bool; mapsquares map[uint16]bool; lastBuild int }` mirroring TS one-to-one + 5 methods on `*buildArea` (clear, rebuildZones, shouldRebuild, rebuildScenery, rebuildNormal). Player gains `buildArea *buildArea` constructed via `newBuildArea(p)` after the struct literal so the backref mirrors TS `new BuildArea(this)`. Goscape-only `rebuiltOnce bool` stays on Player as the lone NAI-93-divergence-bookkeeping field (forced because tick.go's processLogins sets originX to a real coord BEFORE rebuildNormal runs in processInfo, so TS's originX=-1 first-build sentinel pattern cannot work). TS-fidelity behavior change inside rebuildScenery: stopped clearing activeZones — TS BuildArea.rebuildNormal at BuildArea.ts:71,90 only clears mapsquares + loadedZones, never activeZones (the activeZones clear happens at the top of rebuildZones at BuildArea.ts:33). 28 production + 56 test refs migrated via sed-batched `p.X` → `p.buildArea.X` across 7 files. Existing R-D2 test `TestRebuildScenery_DoesNotPrePopulateActiveZones` → renamed `TestRebuildScenery_DoesNotTouchActiveZones` with strengthened assertion (pre-set sentinel must survive rebuildScenery and be cleared by the subsequent rebuildZones call). Full `go test -count=1 ./modules/world/` green (149.191s); `go test -count=1 ./...` green except the pre-existing `pkg/pack` `TestBuildVerify_BUILD_VERIFY_NotPresent` failure. Sole remaining LOW deviation row: NAI-111-D1 protect-bool. **2026-06-01 LOW sweep continuation — NAI-111-D1 closed as FIXED** `83f1cc7c` (`fix/nai-111-d1`): TS Player.protect (Player.ts:359) is a Player-level "is a protected script executing or suspended" gate, distinct from the script-state PtrProtectedActivePlayer pointer (handler pointerCheck source). Goscape's `protectedScriptActive()` derived the gate from `activeScript.Pointers&PAP`, conflating the two. The conflation blocked TS-faithful CloseModal semantics: TS at Player.ts:746 clears `this.protect=false` unconditionally even mid-flight, but goscape applying that clear by stripping PAP-on-state would re-trigger the NAI-53 T3 regression (tut_close inside [label,tutorial_complete] aborted P_TELEJUMP because the handler pointerCheck failed). Per the user direction "be true to TS", split the concerns: new `protect bool` field on Player mirrors TS Player.ts:359 exactly; protectedScriptActive() rewritten as 1-line wrapper `return p.protect`; set/clear lifecycle now mirrors TS one-to-one — runScript entry sets true (TS L2103), resumeOrFinish unconditionally clears post-Execute (TS L2110), Suspended/PauseButton/CountDialog dispatch arm re-sets true if state.Pointers&PAP still set (TS L2141 preserve-when-delayed — derivation matches because Init at runner.go:38 sets PAP iff protect=true), CloseModal clears unconditionally (TS L746 — does NOT touch activeScript.Pointers, preserving NAI-53 T3 regression-guard), ResetMasks defensive tick-end clear (TS L460). 6 fixture sites updated (5 mechanical adjacency-line `p.protect = true` additions alongside existing `activeScript = {Pointers: PAP}` plants; player_test.go truth-table replaced with p.protect-direct table; modal_close_test.go's TestCloseModal_NotDelayed_ProtectedScriptActiveStaysTrue flipped + renamed `...ProtectClearedTSFaithful` with inverted assertion). Sibling test TestCloseModalPreservesInFlightProtectOnResumedScript stays green unchanged (still pins activeScript.Pointers preservation, the NAI-53 T3 regression-guard at the script-state layer). Third LOW-row sweep closure — completes the 3-of-3 LOW deviation row clearance. Full `go test -count=1 ./modules/world/` green (149.517s); `go test -count=1 ./...` green except the pre-existing pkg/pack failure. **PORTING.md "Open deviations" table now has only the indefinitely-deferred MED ARCH-1 tick_recovery / npc_ai try/catch row remaining; all 3 LOW deviation rows closed.** **2026-06-01 ARC RETROSPECTIVE — Arc 27 fix-arc COMPLETE.** After 106 audit IDs closed across the arc (2 CRIT + 5 HIGH from the 2026-05-28 fresh-audit + ~58 MED via 19 four-pack bundles + 3 MED clusters + 7 MED singletons + the script-core-1/-5 coupled-alias dedicated commit + 3 LOW post-bundle-arc sweep closures), the only OPEN row in PORTING.md is the indefinitely-deferred MED ARCH-1 (tick_recovery / npc_ai try/catch), plus 2 LOW perf hotspots that are not TS-divergences and stay on the watchlist. The "Tracking conventions" section above is expanded with the arc's bundle template + file-disjointness rule + #274 flip-prediction protocol + four-way closure-shape taxonomy (✅ FIXED / ✅ EXCEPTION-DOCUMENTED / ✅ NO-DIVERGENCE / ✅ NOT-A-GAP) + EXCEPTION-pre-classification triage rules + historical-regression-vs-conflation rule + env quirks + sed-batched-rename pattern. Future fix-arcs against this codebase should consult that section before treating any row as "structural-only" or "functionally equivalent" — the 2026-06-01 LOW sweep retrofit found that the NAI-91 / NAI-30 / NAI-111-D1 markers each had hidden behavior deltas inside ostensibly equivalent shapes. **STALE-DEFER comment-cleanup sweep** (`293232bf`, comment-only): purged 7 vestigial "stub" / "skeleton" / "deferred" framings whose underlying behavior had long since shipped — `pkg/script/handlers.go` Camera / SPLIT_* / PushVarn/PopVarn / P_WALK headers + `pkg/rsbuf/npcinfo.go` Encode T3.2-SKELETON narrative + `modules/world/npc_player_modes.go` SMART-deferred claim + `modules/world/npc_masks.go` moveSpeed-deferred reframed to CONFIRMED-EXCEPTION net-equivalent (pathing-10 verdict NONE). Re-verified each site against current TS + Go code per the "Tracking conventions" trace-method-bodies rule before purging. The audit ledger at `2026-05-28-ts-parity-audit-fresh.md:974` explicitly tagged these as "STALE-DEFER markers needing comment cleanup". Most other audit-line-974 targets (heropoints.go Stub headers, loc_iterator.go "equivalent" framing) were already addressed by their underlying closures (util-1/-2 in med-bundle-8, h-loc-4/-5 in the h-loc cluster) — only the 7 entries in this sweep remained.
- Arc 28 (2026-06-01): CategoryType subsystem ported — closes gap-world-reload-events-8 / cfg-var-9 / h-npc-3 cluster (3 audit IDs, 6 commits across TDD per-task). Full TS-faithful CategoryTypeValid bound check at checkCategoryType replaces the partial -1-only stub. See docs/PORTING-CLOSED.md.
- Arc 29 (2026-06-01): login-server-9 / gap-db-datastruct-9 (hiscore write-path port) — FIXED fix/hiscore-port; promoted from EXCEPTION-DOCUMENTED (med-bundle-19). Migration 000004 adds hiscore + hiscore_large tables; PlayerLogout now calls updateHiscores (LoginServer.ts:450). Write-path parity only (TS has no serving endpoint). See docs/PORTING-CLOSED.md.
- Strange Plant (triffid) `opnpc`/`apnpc` `npc_delay` continuation fix (2026-06-14): the player-side `resumeOrFinish` switch was missing a `case script.NpcSuspended` arm, so a player-anchored script that suspends via `npc_delay`/`npc_arrivedelay` (every `opnpc`/`apnpc` carries an ActiveNpc) had its continuation DROPPED at the `default` "unsupported execution state" arm. `macro_event_triffid.rs2`'s `[opnpc1]` pick handler ends `npc_delay(22); npc_del;` — the dropped `npc_del` left the picked plant alive, so its hostile `ai_timer` resumed and attacked the player after they had picked the fruit. Fix stores the continuation on the active NPC (`state.ActiveNpc.StoreActiveScript`), mirroring TS `Player.executeScript` (`script.activeNpc.activeScript = script`); pin test `TestOpNpcScriptNpcDelayStoresContinuationOnNpc`. Verified faithful vs rev-225 pin `e1dea19f` (`Player.ts:2137-2138`; NPC_SUSPENDED arm unchanged since `9d771f26`), so this restores fidelity rather than forward-porting. Backported from rev-274 `59d007f1`; local commit `adf4b8bf`.
- NPC-dispatcher player-suspend continuation fix (2026-06-14): sibling of the Strange Plant fix on the NPC side, found by auditing all three post-`Execute` dispatch sites for this bug class. An NPC-anchored script that carries an active player (`buildNpcScriptState` binds an ActivePlayer target → `state.Self`, e.g. `ai_opplayer`/`ai_applayer`) and suspends ON THAT PLAYER had its continuation DROPPED in `resumeOrFinishNpc`'s `default` arm (clear+warn). TS `Npc.executeScript` stores it on the active player (`Npc.ts:223-224 @e1dea19f`: `} else { script.activePlayer.activeScript = script; }`); fix mirrors that (store on `state.Self`, else clear defensively). LATENT — unreachable in pinned content (the player-suspend opcodes require ProtectedActivePlayer, which NPC-anchored scripts don't grant; combat `ai_opplayer` uses `npc_delay`→NpcSuspended), mirrored for fidelity. Pin test `TestResumeOrFinishNpcStoresPlayerSuspendOnActivePlayer`. Origin rev-274 `5d3dcf4d`; local commit `7bd3f61e`.
- arch-28 fidelity backport (2026-07-02): five goscape-vs-TS fidelity fixes ported from rev-274's post-arch-28 head (`25f554eb`), restoring behavior TS had that goscape's dskit/gRPC split had lost. **28.1 sqlite** — `db.SetMaxOpenConns(1)` + per-connection `busy_timeout(5000)`/`foreign_keys(1)` pragmas riding the DSN in both `modules/login/db.go` and `modules/friends/db.go`, matching TS better-sqlite3's single-connection posture (origin `2320a18c`; local `ffd164d5`). **28.2 exit code** — `cmd/goscape/app/app.go` restores the post-stop `ServicesByState[Failed]` check so a crashed module exits non-zero instead of 0 (origin `73ba3977`; local `8e2df23b`; file was byte-identical to the rev-274 base, copied verbatim). **28.3 WS-bridge recover** — `HandleConn` now runs an admission gate (named `admissionGateMu` directly, skipping the intermediate `wsGateMu` name rev-274 later renamed) and calls `serveConn` instead of bypassing its panic recover, so a malformed WS-framed login can no longer crash the process (origin `ec60a488`; local `ccfbbabb`). **28.4 teardown cluster**, four commits: (a) guaranteed non-lossy `removalQueue`/`enqueueRemoval`/`drainRemovals` for disconnect removals, drained before the lossy relay queue (origin `78d9b0d9`; local `57d1a254`); (b) `client.teardownRefs` refcounts pooled conn/tick buffer ownership so `dropConnRef`/`dropTickRef` release only once both sides are done (origin `2ea5e1de`, folds the `9f644730` ref-before-publish minor; local `a68f18a4`); (c) `liveConns` registry + `admissionGateMu`-gated admission at both `serveTCP`'s accept loop and `HandleConn`, `closeLiveConns` forcing every tracked conn closed on `Shutdown`, and `worldServiceFns` extracted so `Run` is spawned from `startingFn` instead of `runFn` (origin `e4141eb7`, folds the `8733646d`/`668e273a` fix-wave and the `9f644730` refusal-log minor; local `108f74e3`); (d) TCP write-timeout default dropped 30s→2s and `flushWriteOrClose` closes the conn on a failed tick-side flush (origin `418bdc8a`; local `b4ba662b`). **28.5 logout retry** — `Server.sendPlayerLogoutWithRetry` gives a graceful logout up to 3 `PlayerLogout` attempts (2s apart, aborting early on `bridgesCtx` cancellation) instead of one, closing the restart-blip data-loss window; built from this branch's own `PlayerLogoutRequest` field set, unchanged from the pre-existing call (origin `c2836731`, folds the `9f644730` singular-"attempt"-key minor; local `8e3cc76a`). Did not port arc-28.6 (CI workflow) or the gofmt-stable doc-comment sweep (`25f554eb`) — repo tooling / rev-274-specific file states, not fidelity (arc-28.6 landed separately as a same-day follow-up: rev-274's final `go.yml` build/test/format-vet/race workflow, preceded by a 5-file gofmt sweep of pre-existing whitespace/alignment drift so the format gate passes clean). Residual: rev-225 has no OnDemand pump goroutine wired into `Run`/`Shutdown`, so the `odWg` wait step and the `teardownRefs` "third writer" (OnDemand pump) residual note from `8733646d` do not apply to this branch. All fixes gated: `go build ./...`, `go test -run '^$' ./...`, per-fix targeted tests, `-race` on `modules/login`, `modules/friends`, and the world subset, and the full `modules/world` suite (`go test -count=1 ./modules/world/`, 35s, no hang).
- NPC-dispatcher protect-cleanup tail (2026-06-14): completes the `resumeOrFinishNpc` TS-fidelity port (follow-on to the player-suspend fix above). Ported the tail of TS `Npc.executeScript` (`Npc.ts:230-237 @e1dea19f`) that releases protected access held on the active player(s) — `script._activePlayer[2].protect = false` + `pointerRemove(ProtectedActivePlayer[2])` — so a stale protect flag (protectedScriptActive) can't block the player's later interactions. The player dispatcher needs no equivalent (it clears the protagonist's own protect, which IS the active player there; TS `Player.executeScript` has no such tail — verified, no parallel gap). LATENT — `buildNpcScriptState` never sets the ProtectedActivePlayer pointer in npc context; mirrored for fidelity. Pin test `TestResumeOrFinishNpcReleasesProtectedActivePlayer`. Origin rev-274 `54ecab8a`; local commit `0197edea`.
- arch-29 fidelity backport (2026-07-02): five more goscape-vs-TS fidelity fixes ported from rev-274's post-arch-29 head, sibling to the arch-28 backport above. **29.1 OnDemand pump transient ref** — N/A on this branch. `client.tryRef()`/`clientODAdapter.send` closes a use-after-pool-return race between the OnDemand pump and `client.teardownRefs`; rev-225 has no OnDemand pump writing `c.bufw` at all — the arch-28 backport already recorded this (no `clientODAdapter`/`odClient`/`odWg`, no `ClientStateOndemand`). Verified by grep: no `clientODAdapter`/`odClient`/`odWg`/`OnDemandThread` anywhere in `modules/world`, and the only `c.bufw` writers are `client.go`'s login-response bytes and `player.go`'s per-tick output — both already modeled by the existing two-owner (conn + tick) `teardownRefs` refcount from arch-28.4b. No code change; no commit. **29.2 gRPC keepalives** (origin `9a4a55cf`; local `874b982f`) — `modules/world/grpc_keepalive.go` (new) gives both bridge clients `keepalive.ClientParameters{Time: 30s, Timeout: 10s, PermitWithoutStream: true}`; `modules/login/server.go` and `modules/friends/server.go` add a mirrored `KeepaliveEnforcementPolicy{MinTime: 15s, PermitWithoutStream: true}` so the servers don't GOAWAY the probes. `login_client.go`/`friends_client.go`/`grpc_keepalive.go`/`grpc_keepalive_test.go` were byte-identical to the arc-base and copied verbatim; `friends/server.go` was hand-adapted for this branch's `repo *Repository` field (vs. `repos *repositories`). **29.3 WorldStartup/WorldConnect retry + login gate** (origin `b7ff6a5f` + `750ded55`, folded into one commit; local `50e157d3`) — `LoginClient.WorldStartup`/`FriendsClient.WorldConnect` now return `error`; `Server.retryBridgeRegistration(name, call)` retries an idempotent registration call every `bridgeRetryDelay` (5s) in a `bridgeWg`-tracked goroutine parented to `bridgesCtx` until it succeeds, so one failed attempt at boot no longer strands crashed-out players at ALREADY_LOGGED_IN; `NewWorldService`'s `startingBody` fires both via `retryBridgeRegistration` instead of blocking inline. Folds the reviewer-caught login-integrity fix wave: `Server.worldStartupDone` (atomic.Bool) gates `callPlayerLoginRPC` until `worldStartupCall` opens it strictly after `WorldStartup`'s blanket `logged_in=0` wipe succeeds — a login admitted before that would otherwise be truncated by the eventually-successful retry, falsifying the duplicate-login guard (TS's login queue never has this race). While gated, logins get this branch's own `loginresp.OpLoginServerOffline` reject byte, reused byte-identically from `callPlayerLoginRPC`'s existing RPC-error path. `initLoginGate` opens the gate immediately for standalone (nil-login-client) worlds. `Shutdown` joins `bridgeWg` right after `bridgesCancel`. `login_client.go`/`friends_client.go`/their fake-test doubles/`logout_save_retry_test.go` were byte-identical to the arc-base (modulo the already-landed 29.2 keepalive line) and copied verbatim; `server.go`/`world.go`/`server_test.go`/`login_client_test.go` were hand-adapted onto this branch's `defaultFriendsBridge`/`defaultLoginBridgeMod` bridge abstraction and `admissionGateMu`-gated `Shutdown`; `world_startup_retry_test.go` is a new file assembling both origin commits' test additions. **29.4 friends shutdown** (origin `f1955711` + `d061d9b9`, folded into one commit; local `3a201dd3`) — `(*subscriptions).closeAll`/`(*worldSubscriptions).closeAll` close every registered subscriber's `done` channel and delete its entry under one lock acquisition (the iterate-delete pattern ports unchanged despite this branch's single-profile `by` maps being keyed on bare `username37`/`worldId` rather than the origin's `subKey{profile, username37}`); `Friends.running`'s `ctx.Done` path calls both before `f.srv.shutdown()` so `SubscribeUpdates`/`SubscribeWorldEvents` streams end immediately instead of holding `GracefulStop` open forever for a `--target friends` node with an attached world; `grpcServer.shutdown` races `GracefulStop` against an injectable `grace` window (`defaultGracefulStopBound = 5s` in production) and forces `Stop()` past it as a backstop for stragglers `closeAll` cannot reach. Took the final (tightened) 2s E2E bound from `d061d9b9` directly rather than landing the loosened-then-tightened intermediate. Did NOT wire `Config.GracefulShutdownTimeout` into this path (arc-29.5, not fidelity-tagged) — the field stays exactly as pre-existing on this branch: declared, flag-registered, unused. `friendspb` request/subscriber constructors on this branch carry no `Profile` field, so those were dropped from the copied test bodies; `server_test.go`/`friends_shutdown_test.go` are new files assembled from `f1955711`'s additions with that adaptation. Operator note (29.3): a persistently-failing `WorldStartup` registration now blocks ALL logins by design (the offline reject), rather than silently letting the world run ungated as before — this is the intended fix for the login-integrity race, not a regression, but it means a genuinely unreachable login server now visibly blocks new logins from boot instead of only failing once a stale-session wipe would have mattered. All fixes gated: `go build ./...`, `go test -run '^$' ./...`, per-fix targeted tests (`TestRetryBridge*`/`TestLoginGate*`/`TestClientKeepalive*`/`TestSubscriptions_CloseAll`/`TestWorldSubscriptions_CloseAll`/`TestGRPCServer_Shutdown_*`/`TestFriends_Running_*`), `-race` on the world subset and the full `modules/friends` suite, the full `modules/world` suite (`go test -count=1 ./modules/world/`, ~37s, no hang), and `gofmt -l .` clean. **29.13 friends FIFO dispatcher** (2026-07-02 five-agent architecture review's MED finding "friends RPC fan-out loses TS FIFO ordering"; origin `adc2fecf`; local `b5830246`) — goscape fired one goroutine per friends-server mutation RPC (`grpcFriendsBridge`'s Add/RemoveFriend, Add/RemoveIgnore, `SetChatMode`, Private/PublicMessage; the inline `PlayerLogin` call in `tick.go`'s `processLogins`; the inline `PlayerLogout` call in `server.go`'s `removePlayerOnTick`), so gRPC gave no cross-RPC ordering guarantee unlike TS's single `World.friendThread.postMessage` channel — a login/logout pair could apply as logout-then-login (stranding the player "online" against the friends server's world cap) and an add-then-delete pair could apply as delete-then-add. New `modules/world/friends_dispatcher.go`'s `friendsMutationDispatcher` is a single global unbounded FIFO queue served by exactly one worker goroutine, ported byte-for-byte from origin (no branch-specific content — no `profile` field, no cyclic-import concerns) since this branch's `Server.friendsDispatcher` field already names the pre-existing opposite-direction friends-server→world push sink, the same collision origin hit; kept origin's `friendsMutationDispatcher` naming resolution. All 7 `grpcFriendsBridge` mutation methods that exist on this branch (this branch has the full set, same as origin) plus the two inline `tick.go`/`server.go` call sites now enqueue a closure instead of firing a goroutine; the login-side `PlayerLogout` save/retry path and the admin `Relay*` bridge were left untouched per the origin design. Adapted `defaultFriendsBridge`/`grpcFriendsBridge` to drop the `profile` parameter present on later branches (rev-225's `friendspb` request types carry no `Profile` field — single-profile registries); the worker is started via `serv.bridgeWg.Go` in `NewWorldService`'s `startingBody`, reusing the `bridgeWg`/`startingBody` shapes this branch already has from the arch-29 backport above (not the `startWorldEventsSubscriber`-extraction convention itself, which this branch never carried — the subscriber spawn stays inline in `NewServer` here, unaffected by this fix). RED proof: temporarily patched `enqueue` to the old per-call goroutine fan-out and confirmed `TestFriendsDispatchPreservesLoginLogoutOrder`/`TestFriendsDispatchAddThenDeleteOrder` fail deterministically (3 repeated runs, `got [logout login]`/`got [del add]`, `want` the opposite) before reverting to the real single-worker implementation for GREEN. Gated: `go build ./...`, `go test -run '^$' ./...` (compile-all, whole repo), targeted friends-bridge/dispatcher suites, `-race` on the targeted world subset (3x) and the full `modules/friends` suite, the full `modules/world` suite plain and under `-race` (`go test -count=1 ./modules/world/...`, ~37-40s, no hang), full `go test ./...` (whole repo green), and `gofmt -l .` clean outside `.claude/`.
- USER-DIRECTED follow-up forward-port (2026-07-03): four rev-274-only operational/lifecycle/config/doc improvements ported onto rev-225 at the user's explicit request ("port it too"), replicating the rev-254 pilot. **This is a deliberate DEPARTURE from goscape's normal no-forward-port policy** — unlike the arch-28/arch-29 backport entries above, NONE of these restore TS fidelity; they replicate later-rev engine behavior onto the oldest branch on request. As the oldest branch, rev-225 needed the most adaptation. (FFP-5) `docs(world)`: the `grpcLoginClient.PlayerForceLogout` wrapper + its `LoginClient` interface entry are documented as retained-but-uncalled (the disconnect-without-save caller was removed for TS parity; the stale "used on disconnect" comment is corrected to say it is kept to mirror the login RPC surface); comment-only, origin `707f5b12`, local `79f67e14`. (FFP-2) `fix(ondemand)`: `initOnDemand` binds the HTTP listener via `server.New` then constructs the OnDemand module; when `ondemand.New` errored the bound socket leaked until process exit (no service ever runs to `Shutdown` it). Added `server.Server.Close()` (releases the bound listener for the construct-then-abort path) and call it on the `ondemand.New` error branch; red-green pinned by `TestServerClose_ReleasesListener`. rev-225 has the ondemand module (server.New/ondemand.New/initOnDemand) but no OnDemand WS-conn integration — FFP-2 applies unchanged since it depends only on the bind-then-construct shape. Origin `086df9c2`, local `7c7d2fef`. (FFP-3) `feat(friends)`: `friends.graceful_shutdown_timeout` was declared but UNWIRED — `newGRPCServer` hardcoded `defaultGracefulStopBound` (5s) and the flag defaulted to 30s (the arch-29.4 backport above explicitly left arc-29.5 grace-wiring undone as "not fidelity-tagged"). Wired `newGRPCServer` to consume `Config.GracefulShutdownTimeout` (coercing a non-positive value to `defaultGracefulStopBound`), changed the flag default to `defaultGracefulStopBound` so an unset key stays 5s (**behavior-preserving: effective default shutdown timing is unchanged**), and added a `Validate` rule rejecting a non-positive `graceful_shutdown_timeout`; the one enabled-config test that built a zero-grace `Config` (`TestFriends_Running_StopsWithOpenSubscriberStream`) now sets it explicitly to `defaultGracefulStopBound`. New `config_test.go` red-green pins the rule (adapted to rev-225's `NodeProfile` field vs rev-254's `Profile`). rev-225's `newGRPCServer` already took `cfg Config`, so no signature/call-site threading was needed. Origin `fc19df09` (grace-wiring slice) + `c0b80a98` (Validate rule), local `8ad11c6c`. (FFP-1) `feat(observability)`: the full arch-29.6 `/healthz` (tick-liveness) + `/debug/status` feature with the boot deadline. `world.Server` gains three atomics (`lastTickNano`/`currentTickAtomic`/`lastCycleMillis`) stamped once per tick by `stampTick()` right after `s.currentTick++`, plus `HealthSnapshot()`; `modules/ondemand/health.go` defines a mirrored `ondemand.HealthSnapshot` + `RegisterHealthRoutes(mux, snap)` (import-free of `modules/world`), with the app wiring a field-by-field adapter in `initOnDemand` (coexisting with the FFP-2 `serv.Close()` change in the same function). The boot deadline treats a non-positive `LastTick` as "starting" within `healthzBootGrace` (30s), only flipping to 503 once a real timestamp goes stale (>10s) or the grace elapses with no first tick. Helm `_helpers.tpl` swaps the readiness probe from `tcpSocket` to `httpGet /healthz` on `ondemand-http` for SingleBinary/World; Management keeps `tcpSocket` on `login-grpc` (no HTTP port) — verified by `helm template` for all three modes (`helm lint` clean; World mode requires the pre-existing `goscape.loginServerAddress`/`goscape.friendsServerAddress` values to render). **rev-225 adaptations (oldest branch, most structural divergence from rev-254):** (a) `s.players` is a bare `[2048]*Player` array, not a `playerList` with an atomic `count` — added a `playerCount atomic.Int32` maintained at the two guarded write sites (`addPlayer` increments on a successful slot claim; `removePlayerInternal` decrements only past its slot-identity guard, staying idempotent under double-removal), mirroring rev-254's `playerList.count` semantics exactly. (b) rev-225 has no `world_stats.go`/`cycleStats`/`lastCycleStats`/`statCycle`/`snapshotCycleStats` machinery, so `HealthSnapshot` + `stampTick` live in a new `modules/world/health_snapshot.go`, and `stampTick` takes the cycle duration as a parameter — the tick loop passes `time.Since(start).Milliseconds()`, the exact equivalent of rev-274's `cycleStats[statCycle]` measured at the same point (just after `currentTick++`). (c) `modules/ondemand/health.go` + `health_test.go` are verbatim from rev-274 `c8fcba5b`; `modules/world/health_snapshot_test.go` is adapted to the parameterized `stampTick` and the `playerCount` atomic. Origin `8fe1a457` + `eb43c055` (boot deadline) + `384701c2` (review fixup), local `f0d2c5dc`. Gates: `go build ./...`, compile-all (`go test -run '^$' ./...`), `go test ./modules/{ondemand,world,friends}/ ./pkg/dskit/server/ ./cmd/goscape/app/` (full `modules/world` ~36s, no hang), `-race` on the touched non-world packages (`modules/ondemand`, `modules/friends`, `pkg/dskit/server`), and `gofmt -l .` (outside `.claude/`) empty — all green. **FFP-1 follow-on (2026-07-03):** `getTotalPlayers()` scanned the `s.players` slot table lock-free and is called off-tick from the connection-admission guard (`getTotalPlayers() > NodeMaxConnected`, on a connection goroutine), so it raced the tick goroutine's slot writes — a pre-existing race FFP-1 left in place (it added `playerCount` but kept `getTotalPlayers` iterating). Switched to `int(s.playerCount.Load())`: closes the race, O(1), and matches TS `World.getTotalPlayers` (`World.ts:1730-1732: return this.players.count`) — the same atomic read the other rev branches use (rev-244 was promoted to atomic to match). Two test fixtures seeding `s.players` directly (`setPlayerCountForTest`, `TestProcessShutdown_AcceleratesTickRateAfterDuration2`) now also `Store` the count. Full `modules/world` suite + `-race` (health/admission/reboot/tick) green.
- Tech-debt cleanup batch (2026-07-03), ported from rev-274's three-agent debt audit (oldest branch, most structural divergence from the rev-254 pilot). **Behavior-preserving** — no wire/gameplay/cache-output change; A7 (the `fire{Op,Ap}Trigger{Npc,Loc,Obj}` consolidation) was reviewed and **deliberately skipped** at the rev-274 go/no-go. Items A2, A3, A6, A8-A10 landed per the rev-274 template. **rev-225 divergences**: A1 touches fewer sites (no `modules/world/ondemand.go` at this rev). **A4 is a PARTIAL port** — rev-225 predates `validatePackNamesAgainstCfgs`/BuildVerify entirely, so there is no shared read/validate head to dedupe; only the `saveTransmittedConfig` tail was extracted. **A5** additionally relocates 5 package-level decls (`errWorldFull`, `logoutSaveAttempts`, `playerSaveFlushTimeout`, `PlayerSaveRate`, `expectedRevision`) to their primary-usage split file and adds a 2-line `expectedRevision` doc comment — a behavior-identical deviation from the strict pure-move the other branches took (reviewer-approved). Merge tip `d5cb03c5`. NOT pushed. Cross-ref rev-274 `1953b743` for the full 5-branch record.
- ✅ **DB-2 federation RETIRED (2026-07-06)** — login+friends now share one central database (`pkg/gamedb`, spec `2026-07-05-central-db-consolidation-postgres`), ported to rev-225 per the phase audit (`.superpowers/sdd/audit-port225.md`, `e1dea19f` pin — rev-225's OWN pin, the oldest among the 5 rev branches). **Audit finding:** rev-225's own TS pin (`e1dea19f`) is behaviorally near-identical to rev-254's pin (`2e3bcf43`) across the entire friend-persistence surface — `FriendServer.ts` and both `schema.prisma` files are byte-identical to 2e3bcf43; the one delta is `FriendServerRepository.ts:231`, where e1dea19f's `addFriend` cap is a flat `const limit = 100` (not the members-aware `account.members ? 200 : 100` split rev-254/274's own pins already have), even though the owner-resolution SELECT already fetches `id, members` — dead code at this pin, never wired up. Unlike rev-254's port, this port does **NOT** add a members-aware 200/100 split — e1dea19f doesn't have it, and adding it would be a forward-port past this branch's own TS pin. `pkg/gamedb` (both sqlite and postgres backends, pgx/v5) copied from rev-254's reviewed port (source tip `327fb091`; landed here as `91e3e816`); friends `repository.go` re-keyed from username37-keyed federated tables to account-id-keyed `friendlist`/`ignorelist`/`private_chat`/`public_chat` against the shared `account` table (FK + ON DELETE CASCADE, a goscape-only extension — the e1dea19f prisma schemas declare zero `@relation` fields). Restored TS behavior previously excepted: the PM account-existence check (`FriendServer.ts:270-271` @e1dea19f — the `NAI-S4A-D-FED-NO-ACCOUNT-EXISTENCE-CHECK` exception block in `handler.go`/`repository.go` is retired; `LogPrivateMessage` now returns `errAccountMissing` and `PrivateMessage` maps it to a silent success, matching TS's throw-inside-catch drop). Preserved unchanged, already TS-faithful pre-migration per the audit: the 4-column `public_chat` `{session_uuid, timestamp, coord, message}` shape (no account_id/profile/world — the one friends table TS itself omits profile-scoping on), the single-fixed `this.profile`/`this.repository` architecture (not the per-profile `repositories[profile]` dict rev-244/245.2 carry), the flat 100/100 friend+ignore cap, and the `staffLvl > 1` staff-gate threshold. Deliberate non-FKs (matching TS): `ignorelist.value` (TS never resolves/validates the ignore target against `account`) and `public_chat.session_uuid` (headless uuids have no session row). Deletes the federation-era `modules/friends/migrations/`, `db.go`, `db_test.go`; `friends.go`/`config.go` retire `SQLiteDSN` in favor of `gamedb.Config` (independent-clients model, same posture as login); `cmd/goscape/app/modules.go`'s `initFriends` now passes `g.cfg.Database`. **Pre-B5 login surface, unaffected by this migration:** rev-225's own schema is PRE-B5 — `account.logout_time` stays on the `account` table itself (not per-profile on `account_login`), per the pre-existing `PORTING-EXCEPTION (login-server-7)` at `modules/login/db.go` (untouched by this port), and `account_login` carries no `logged_out`/`logout_time` columns at all. The unified schema therefore drops the six B5-only tables rev-254's own schema carries (`login`, `message_thread`, `message`, `message_status`, `account_session`, `wealth_event`) — none apply to a pre-B5 login surface; rev-225 keeps only `account`, `account_login`, `session`, `ipban`, `hiscore`, `hiscore_large` plus the four friends tables. Supersedes the closed "DB-2" row and the "friend-server-5" / `NAI-S4A-D-FED-NO-ACCOUNT-EXISTENCE-CHECK` row in `docs/PORTING-CLOSED.md` — both describe pre-migration (federated-DB) mechanisms (`atomicUpsertList`, the FED-NO-ACCOUNT-EXISTENCE-CHECK exception) that no longer exist in the current code; retired, with this entry as the pointer. Full audit/citation/test record: `.superpowers/sdd/port225-t2-report.md`..`t6-report.md`. Phase commits `91e3e816`..`534386f0` (direct on rev-225, no merge; the tail commit is the Helm postgres-backend surface, ported from rev-254's reviewed chart with the same sqlite-default/`sslmode=prefer`/expand-env/secretKeyRef posture). NOT pushed.
- Reboot process-exit parity fix (2026-07-06, ORIGIN): a production `::reboot`/`::slowreboot` that finishes draining players must stop the WHOLE process — TS `World.ts` `processShutdown` calls `process.exit(0)` once the last player drains (`src/engine/World.ts:1219` @e1dea19f), so an external supervisor restarts a fully-dead node. goscape's world runFn returned `nil` on the graceful-exit branch, so the world service Terminated cleanly and left its sibling modules (ondemand/login/friends) running half-alive under `target: all`. Fixed by returning `modules.ErrStopProcess` from the graceful branch (`modules/world/world.go`) — the service manager's Failure listener turns that sentinel into `sm.StopAsync()`, tearing down every module, while `app.go`'s `failedServicesError` still classifies it as a requested shutdown (process exits 0, logged info not error). `TestWorldServiceFnsRunFnOutcomes` updated from the old nil contract to pin the `ErrStopProcess` return (RED→GREEN). Landed on rev-225 in this commit; ported to all five rev branches.
- ➕ **Hiscores read API (2026-08-19/20, EXTENSION — no Engine-TS counterpart)**: `modules/hiscore` serves public JSON player-card and leaderboard reads over the `hiscore`/`hiscore_large` central-database tables that `modules/login`'s `updateHiscores` already populates on logout (write path ported at `login-server-9` / `gap-db-datastruct-9`, `fix/hiscore-port`, see `docs/superpowers/specs/2026-06-01-hiscore-port-design.md`). Engine-TS has no hiscore serving endpoint at any pinned revision — `hiscore` appears there only in `db/types.ts`, the Prisma migrations, and the write path in `LoginServer.ts`. This subsystem therefore sits **outside the TS fidelity ledger**; a future parity audit must not report it as an unclosed divergence. The only central-database change is additive indexes — migration `000004_hiscore_indexes` (both `sqlite` and `postgres` variants under `pkg/gamedb/migrations/`), which adds `idx_hiscore_rank`/`idx_hiscore_account`/`idx_hiscore_large_rank`/`idx_hiscore_large_account` and changes no existing table shape. `modules/login`'s write path is untouched. Ported from rev-274 (merge `a4283a78`); the module package (`modules/hiscore`) copied verbatim — every dependency (`pkg/objtype/playerstat.go`, `pkg/util/jstring`, `pkg/dskit/middleware/source_ips.go`, `pkg/dskit/services`, `pkg/gamedb/gamedbtest`) is byte-identical on this branch, and the `store.go` queries read only `id`/`username`/`staff_mod_level`/`banned_until` off `account`, all identical here despite rev-225's schema carrying an extra `logout_time` column (pre-B5 login surface, per the DB-2 entry above). App wiring (`cmd/goscape/app/{config,modules,app,modules_test}.go`) and Helm (`production/helm/goscape/templates/{hiscore-kong,_helpers,service,networkpolicy}.tpl`/`.yaml`, `values.yaml`) hand-adapted to rev-225's own idioms — this branch predates the arch-29.8 disabled-module (`nil, nil`) convention other branches carry, so `initHiscore`'s disabled branch returns `services.NewIdleService(nil, nil)` and its logger-failure branch calls `os.Exit(1)`, matching `initOnDemand`/`initAccount` on this branch rather than rev-274's newer idiom.
- 🔒 **SEC1 — Security hardening batch 1 (2026-08-22, back-ported from `rev-274` @ `33f61845`)**: five independent hardening fixes, user-directed onto this branch (spec `docs/superpowers/specs/2026-08-22-sec1-hardening-design.md`, which carries a rev-225 back-port note). M-7: `GameLogin.LogValue` redacts the password, ISAAC seed and CRC table from the login debug log (`6208ff06`). M-2: outbound socket writes move off the tick goroutine onto a per-client `outboundWriter` (`modules/world/outbound.go`) behind a bounded async queue, with `client.closeConn()` draining-then-closing at every `*client` teardown site; caps are 512 frames / 1 MiB, and a zero/negative `tcp_server_write_timeout` stamps a 250 ms `fallbackDrainTimeout` on the socket instead of leaving per-write deadlines off indefinitely (`2f7291f1`, DEVIATION SEC1-D3). **rev-225 adaptation — the OnDemand producer-side yield is N/A on this branch**: rev-225's world has no in-process OnDemand TCP path at all (no `ClientStateOndemand`, no `odClient`/`clientODAdapter`, no `modules/world/ondemand.go`) — cache downloads are served by the separate `modules/ondemand` HTTP server, which never touches this writer. So rev-274's `serveClient` slice-end, `roundRobin`/`pump` per-pass bound, `backloggedRetryInterval` and per-client resumable cursor, the adapter's `backlogged()`/`close()` conversions and `TestOnDemandPumpYieldsWhenBacklogged` (and rev-254's re-derived `cycle`/`sendBatch` equivalent, inherited by rev-245.2 and rev-244) all have no counterpart here and were skipped; the game client is the only producer, so the hard caps are the sole bound. `outboundWriter.Backlogged()` is kept (and still pinned by `TestOutboundWriter_Backlogged`) with a comment recording that it currently has no in-world consumer on this pin, so a future producer inherits the same contract. M-2's scope on rev-225 is therefore the writer plus the `closeConn()` conversions and their tests. M-1: `[login]`/`[logout]` trigger calls are wrapped in `recoverPlayer` so one player's panic force-disconnects only that player instead of taking the world down (DEVIATION SEC1-D1); `runTickLoop` recovers an unhandled tick panic, fires `crashSaveAll` — a per-player best-effort `crashSavePlayers` pass that waits on `waitForSaveFlush` — then re-panics so process-exit crash semantics for supervisors are unchanged (DEVIATION SEC1-D2). The per-tick body was extracted from `runTickLoopWithRate` into `tickOnce()` behind the `tickBodyFn` seam; the extraction boundary was re-derived for this branch (rev-225 tracks no `cycleStats`, so `currentTick++`, `stampTick`, the quit-select and the nextTick/drift/sleep bookkeeping stay in the loop, and the body runs `processClientsIn` → `processSessionLogs`), and the move was verified line-for-line pure. `crashSavePlayers` ranges `s.playerLoop` here, exactly as `autosavePlayers` does, rather than the later revisions' `PlayerList` iterator; the `[logout]` call site moved from `s.runScript` to the existing `s.runScriptFn` seam, same default behaviour (`5253149c`). M-8: the account portal gained anonymous-form double-submit CSRF (`goscape_csrf` cookie) via `publicForm()`, session rotation on login, security headers, server read/write/idle timeouts, a 64 KiB request body cap surfaced as 413, and a two-step `/verify-email` flow (GET renders a confirmation form, POST consumes the token) (`69bfe5e5`). M-12: a new `ondemand.debug_status_enabled` config flag (default `false`) gates `/debug/status`; the Helm chart now sets non-root/read-only-rootfs/drop-ALL `securityContext`s, `fsGroupChangePolicy`, pod `resources`, a `tcpSocket` liveness probe, an unmounted service-account token, an `emptyDir` for `/tmp`, `image.digest` support, unconditional `--config.expand-env=true`, and scopes the hiscore `NetworkPolicy` to the Kong proxy when `createGatewayConfig` is set; the Dockerfile pins `USER 65532:65532` (`79f44af5`). [BACKPORT-FIDELITY] Every item is goscape-own process/deployment hardening with no Engine-TS counterpart to diverge from; wire format is untouched, and the batch transplants no later-revision TS behaviour onto this pin. **User-owed smoke test**: confirm a stalled game client is disconnected at `tcp_server_write_timeout` rather than stalling the world tick (rev-274's throttled-OnDemand-download check does not apply on this branch).
- 🧩 **Pack ID index generation (2026-08-31, back-ported from `rev-274` @ `47eb0ed7`)**: goscape could not pack a fresh `git clone` of Content. Content gitignores fourteen `pack/*.pack` ID indexes ("since these are generated for the server only, we don't have to share them"), so a clone carries 15 of 26 here. goscape **read** those indexes and never wrote them: `PackFile.Register`/`Save` were ported but wired only into `pkg/unpack`, and at this pin the pack direction ported neither half — `ValidateConfigPackNames` does not exist yet (`NAI-191-D-VALIDATE-FLAGS-DEFERRED`). The failure was invisible for as long as every tree the project packed already had the indexes — a developer's prepared checkout — and it surfaced only when CI cloned Content fresh. Same shape as the T30 catches: unported, and vacuous on the content actually tested.
  - **Symptom**: `PackConfigs: invalid property value in <file>: param=pyre_level,5` — an `int` param assigned `5`, apparently failing to parse. It never reached parsing: `parseStructConfigFor` missed `paramTypes.ConfigNames[name]`, and `read_typed.go` reports the generic envelope while **discarding** the underlying `unknown param`. Every fix advanced the failure to the next unindexed family, across two revisions and three different config kinds.
  - **Ported**: `validateConfigPack`'s register-and-save half for the ten non-transmitted config families, `regenScriptPack` (`.rs2`, brackets retained — the compiler loads this index as its `runescript` symbol table, and without it `script.dat` is 8 bytes), and `validateCategoryPack` (categories have no source files of their own; names come from `category=` references in `.loc`/`.npc`/`.obj`, and `CrawlConfigCategories` is new). Transmitted families are deliberately NOT auto-assigned — their ids are baked into the client cache. rev-274 also gave them TS's missing-id error; see `PIG-D3` below for why this pin does not.
  - **Closes `NAI-194-D-PACKFILE-SINGLETONS-DEFERRED`.** TS keeps `EnumPack`/`ObjPack`/etc. as module-level singletons; `loadParamLookups` built its own instances via `NewPackFile`, snapshotting each index at construction. Harmless while the files always predated packing, wrong once they are generated mid-run: `ensureLk` runs before anything packs, so a lookup captured an empty `enum.pack` and dbrow then failed with `double-check the reference exists`. The lookups now take the `Registry`'s instances, which `varpPF` already did — `registry.go:26` is the only `PackFile` construction site left in `pkg/pack` outside `NewPackFile` itself. `Registry` gained `Enum` and `Script`.
  - **Ordering**: TS validates each pack on first access, so its family order is irrelevant; goscape's is fixed, and npc resolves `huntmode=` through an index that packs later. `generateConfigPackIndexes` therefore builds all eleven up front, before any family packs.
  - **Deviations**: `PIG-D1` — ids are assigned from `CrawlConfigNames`' ordered slice, never from ranging the `cfgs` map; ids are written into the packed `.dat`, so map order would make two packs of identical content differ. Pinned by `TestRegisterMissingNames_DeterministicAcrossRuns`, mutation-verified on `rev-274` by reintroducing map-order registration. `PIG-D2` — TS's third `validateCategoryPack` gate arm (`didFileSetChange` on a revalidate stamp) is dev-mode hot-reload, which goscape does not model — same reasoning as the existing `revalidatePack` row. `PIG-D3` (CLOSED by the 2026-11 audit, second pass: `validateConfigPack` now runs for every family up front with both `BUILD_VERIFY` arms, so a transmitted config without a pack id is TS's error) — rev-254 and later thread a transmitted flag through `readAndValidate`, which lets a per-family seam self-heal and lets transmitted packs raise TS's missing-id error. rev-225 has neither: no `readAndValidate` helper exists, and config-name validation is not wired into the live path at all (`NAI-191-D-VALIDATE-FLAGS-DEFERRED`). Generation therefore lives entirely in `generateConfigPackIndexes`, and only the five tests this port introduces are back-ported — the two transmitted-pack tests have nothing to exercise here.
  - **Verified on this branch, red → green**: before the change, a bare clone of Content `9901aa27` — the revision `rev-225` pins — failed with exactly the misleading symptom above, `PackConfigs: invalid property value in .../pies.struct: param=product,uncooked_apple_pie`. After it, the same clone goes 15 → 26 indexes and packs successfully with **no Engine-TS involved**, emitting a 27 MB tree, a 4,144,532-byte `script.dat`, and no warnings. The index-for-index byte-parity comparison against Engine-TS was run once, on `rev-274`.
- 🛡 **Pack staleness guard (2026-08-31, back-ported from `rev-274` @ `82772f13`)**: incremental packing was keyed on SOURCE mtimes only, so it could not see that the PACKER's byte layout had changed. That was observed on `rev-274`, where an engine sync moved npc opcodes and a plain `make pack` afterwards left **2,909 artifacts unrebuilt**, including a `hunt.dat` carrying pre-sync opcodes and `mapview/worldmap.jag`; the server refused to boot on the loud path and would have served wrong bytes on the quiet one. Nothing about the hazard is specific to that sync or that branch — freshness is keyed on source mtimes here too — so the guard is back-ported rather than left where it was found. Spec: `docs/superpowers/specs/2026-08-31-pack-staleness-guard-design.md`.
  - **Mechanism**: `pack.FormatVersion` (one global version) is recorded to `<outDir>/.stamps/pack-format.txt` after a successful pack. `pack.BeginPack` compares the recorded version against the running binary's and, on a mismatch — or on an unstamped tree, which cannot be identified and is therefore assumed stale — latches `pack.ForceRebuild()` for the run. The three `ShouldBuild*` helpers consult the latch, which covers the config pipeline, `maps`, and `clientinterface`. The one presence-only gate (`rebuildWorldmap` in `pkg/pack/maps`) consults it explicitly; `graphics`/`midi`/`sprites`/`audio`/`versionlist` rebuild unconditionally and need nothing. The guard lives in `PackAll`, not the CLI, because `modules/world/rebuild_worker.go` calls `PackAll` in-process for the `::rebuild` cheat.
  - **Enforceability** is the load-bearing half. A format version is only as good as remembering to bump it, and that is exactly the discipline that failed during rev-274's sync. `TestPackFormatVersionGolden` hashes the packers' output over fixed fixtures and fails with a message naming the constant and both required steps. Its fixtures cover the fields this revision actually has — no `check_invcat`, no seq `reachforward`/`duplicatebehaviour` — so both the fixture set and the golden hash are this branch's own. Mutation-verified on this branch: reverting `wanderrange` from server opcode 200 to 26 trips it.
  - **`make pack` now wipes `$(CACHE_OUT_DIR)` first**; `make pack-incremental` is the opt-in fast path. Belt-and-braces over the stamp, covering what the stamp cannot see (an interrupted half-finished pack).
  - **Not applicable at this pin**: `packMaps` carries no worldmap gate (the worldmap was a standalone tool outside `packAll` until rev-254), so neither the `rebuildWorldmap` hunk nor the fixtures' worldmap stubs are back-ported, and the `packall`/CLI pack fixtures need no format stamp — an unstamped tree forces a rebuild that is harmless here. `PackAll` also takes no `rawDir` at this pin, so the `pack` target gains only the `rm -rf`; git's merge tried to bring rev-274's `--raw-dir` line with it, which would have broken `make pack`.
  - **Closes a documented PERMANENT omission**: `pkg/pack/maps/pack.go` carried "TS Pack.js:130 `packerUpdated = shouldBuildFile(__filename, mapFile)`; Go has no `__filename` analog; omit packerUpdated (permanent — no script mtime)". The format stamp supplies the identity that comment said was unavailable.
  - **Deviations**: `PSG-D1` — coverage extends to the config families, which TS leaves exposed. Upstream stamps only four stages via `didFileSetChange` (`FsCache.ts:165` @1d25566c: `graphics/pack.ts:15`, `map/Pack.js:244`, `midi/pack.ts:14`, `PackFile.ts:204,327`), and in `packConfigs` only `category` checks the packer sources (`PackShared.ts:360`) while the other twenty families use `shouldBuildConfigOutput`, which does not. **The bug therefore exists upstream too**, masked because TS's documented workflow is `npm run clean && npm run build` whereas goscape's is a bare `make pack`. `PSG-D2` — the stamp records a format version rather than TS's `<packer source>=<mtime>`, forced by goscape shipping a compiled binary with no `.go` files at runtime. Hashing the executable was considered and REJECTED: `make pack` injects a fresh `BuildDate` via ldflags, so every build yields a different binary and the guard would have permanently disabled incrementality while appearing to work.
  - **Verified on this branch** against a pack of Content `9901aa27`: an unstamped tree (one built by the pre-guard packer) forces a full rebuild with the INFO line, then carries `format=1`. With the format unchanged, a second consecutive pack rewrites only **28 of 2,766** artifacts — the unconditional stages — so incrementality is intact. Bumping the version rebuilds the deliberately back-dated artifacts (2 stale → 0) and advances the stamp.
- 2026-11 — **TS-parity audit of rev-225** against Engine-TS `e1dea19f`: 235 commits; see the section above.
- ➕ **Shared secret between the services (2026-12-22, EXTENSION — no Engine-TS counterpart)**: `internal_grpc.token` (`pkg/grpcauth`) makes `modules/login` and `modules/friends` refuse a gRPC caller that does not present it, and makes `modules/world` present it. Engine-TS's login and friend servers accept any WebSocket client that reaches them (`new WebSocketServer({ port, host: '0.0.0.0' })`, no check), and with the token empty — the default — goscape does the same. Set, it changes which processes may call these servers and nothing about what a call does. This sits **outside the TS fidelity ledger**; a future parity audit must not report it as a divergence.
- ➕ **Audit record for bans and mutes issued in game (2026-12-22, EXTENSION)**: `modules/login` `PlayerBan` / `PlayerMute` write a `portal_audit_log` row (`character.ban` / `unban` / `mute` / `unmute`, target `character:<name>`, staff name and end time in details) after storing the timestamp, and log the action. TS `LoginServer.ts` has `// todo: audit log` at both spots and leaves `_staff` unused. The stored `banned_until` / `muted_until` and the reply are unchanged, and a failure to write the row is logged and ignored, so nothing a world or a player observes differs from TS.
- ➕ **World metrics (2026-12-22)**: `modules/world/metrics.go` records Engine-TS's metric set — `src/server/Metrics.ts` and `src/server/login/LoginMetrics.ts`, which goscape had no counterpart of — through the OpenTelemetry meter of the telemetry module instead of prom-client's `/prometheus`. Same values, taken from `cycleStats` (kept on this branch since the same day, `modules/world/world_stats.go`) at the same point of the cycle (TS `World.ts` "push stats to prometheus"), same histogram boundaries; the names are OpenTelemetry-style (`goscape.world.players`, `.npcs`, `.cycle.duration`, `.cycle.phase.duration{phase}`, `.network.io{direction}`, `.login.duration`; the table is in the file). Three differences, none of them game behaviour: (1) TS records only when `node.production` is set, goscape whenever `telemetry.enabled` is; (2) the per-phase histograms are one instrument with a `phase` attribute whose boundaries are the union of TS's three sets, and it also carries `cleanup`, which TS measures and does not export; (3) `lostcity_login_attempts` is the count of the login-duration histogram, and `lostcity_session_events_published` has no counterpart (the telemetry shipper counts what it ships). The byte counters inherit what TS's inherit from `cycleStats` being a `Uint16Array`: each cycle's total modulo 65536. **EXTENSION, no TS counterpart**: `goscape.world.script.duration` / `.instructions` / `.runs`, what scripts cost, by script name for the 20 most expensive of each 100-cycle window and summed as `(other)` for the rest. Nothing a player or a script can observe changes, and with telemetry off no script is timed.
- ➕ **Profiler on the admin listener (2026-12-22, EXTENSION — no Engine-TS counterpart)**: `admin.pprof: true` serves the Go runtime profiler (`net/http/pprof`: CPU, heap, goroutine, block, mutex, trace) under `/debug/pprof/` on the admin listener (`pkg/admin`, itself a goscape addition). Off by default, refused without `admin.listen`, and `/debug/pprof/cmdline` is never served. Chart value `admin.pprof`. It observes the process and changes nothing it does.
- ➕ **OpenAPI description of the hiscores API (2026-12-22, EXTENSION)**: `modules/hiscore/openapi.yaml` describes the three read routes, their parameters, every response and the error shape, and the API serves it at `GET /v1/openapi.yaml`. `modules/hiscore/openapi_test.go` holds it to the code: the routes registered in `handlers.go` and the paths in the document must be the same set, and each handler's real answers — success and every error — are validated against the document's schemas, which are closed and fully required so that an added or dropped field fails the test. No response changed.
