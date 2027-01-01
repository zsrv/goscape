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
| ℹ LOW | `pkg/pack/compiler/symbols_export.go` (package header) | TS `tools/pack/CompilerSymbols.ts` — **DELETED at 2e3bcf43** | ✅ EXCEPTION-DOCUMENTED | — | `PORTING-EXCEPTION (symbols-export-go-only)` — rev-254 A16. Upstream 254 holds compiler symbols in-memory (`CompilerTypeInfo`, @lostcityrs/runescript 0.9.x) and writes no `.sym` files; the 254 reference cache has no `data/symbols`. goscape KEEPS `WriteCompilerSymbols` (33 `.sym` files) as a Go-only debugging/tooling feature (controller-approved). The `GOSCAPE_REF*` symbols byte-parity gate is retired — coverage is the self-consistency format test in `symbols_export_ref_parity_test.go`. T23's full-tree parity manifest regeneration must EXCLUDE `data/symbols/` (the ref245 manifest included it). |
| ℹ LOW | `pkg/gamedb/migrations/{sqlite,postgres}/000002_drop_chat.up.sql` + `modules/world/handlers_game.go` (`MESSAGE_PUBLIC` handler) + `modules/friends/handler.go` (`PrivateMessage` handler) | `FriendServer.ts:286-297` (public chat persist) + `FriendServer.ts:266-284` (PM persist) | ✅ EXCEPTION-DOCUMENTED | — | **Chat persistence (public_chat / private_chat) — DIVERGENCE.** TS persists public chat (`FriendServer.ts:286-297`) and PMs (`FriendServer.ts:266-284`) to central-DB tables. goscape retires both tables (migration `000002_drop_chat`) and emits `PublicChatEvent` (world module, `MESSAGE_PUBLIC` handler) / `PrivateChatEvent` (friends `PrivateMessage` handler) telemetry events instead — Kafka-only, fire-and-forget. The TS resolve-both-accounts silent-drop for PMs is preserved (`ResolvePrivateMessageEndpoints`). A deployment without a telemetry emitter records chat nowhere. Approved in `docs/superpowers/specs/2026-07-07-chat-kafka-only-design.md`. |
| ℹ LOW | `pkg/pack/packfile.go` (`validateFilesPack`, `validateInterfacePack`, `Add`), `pkg/pack/pack_configs.go` (`registerNames`) | `tools/pack/Pipeline.ts` (`declareFileIds`, `trackPackEdits`), `config/Configs.ts` (`declareConfigs`), `interface/Interfaces.ts` (`declareInterfaces`) @ 8a984057 | ✅ EXCEPTION-DOCUMENTED | — | **A renamed source gets a new id.** With build verification off, a name without an id is given the lowest free one, on both sides. TS also keeps a record of the last pack's names (`.cache`), and a config, component or file that takes the place of one that is gone keeps its id; goscape has no such record. The ids are written to the `.pack` files as they are given, TS writes them when the pack has succeeded: a name that was only in a pack that failed keeps its id here. With verification on (the default) the client's ids are never assigned and both report the same names. 2026-12 sync. |
| ℹ LOW | `pkg/pack/format_stamp.go` (`BeginPack` → `<outDir>/.stamps/pack-format.txt`) | `tools/pack/core/Packer.ts` (`data/pack/.cache/`: the state, journal and lock of the incremental pack) @ 8a984057 | ✅ EXCEPTION-DOCUMENTED | — | **Different stamp files in the output tree.** TS keeps what every source file packed to, and rebuilds what depends on a changed one; goscape emits none of that (NOT-PORTED: a full pack takes six seconds). goscape instead writes one file of its own, `.stamps/pack-format.txt`, holding `pack.FormatVersion`, so a cache packed by an older binary is rebuilt in full. It has no TS counterpart and is allow-listed in the full-tree parity gate. |
| ℹ LOW | `pkg/unpack/**` (config, sprite, clientinterface, maps, midi, sound, graphics, versionlist, worldmap) + `pkg/unpack/testdata/ref245/*.manifest.txt` | `tools/unpack/**` — deleted upstream | ✅ EXCEPTION-DOCUMENTED | — | **The unpack families are Go-only tooling at this pin** (except the sprite one: `Pix.unpackFull` is still in the engine, `src/cache/graphics/Pix.ts`, and goscape's sprite unpack is a port of it). Their parity tests compare with what upstream's tools wrote before they were deleted (`GOSCAPE_REF245_UNPACK_DIR`; the capture cannot be made again). Where the packer has since changed what a source looks like, goscape writes what it reads now: `reachforward` and `duplicatebehaviour` for `stretches` and `duplicatebehavior`, the suffix `_8` on a centrepiece model, one line in a sheet's `.opt` and none for a single sprite, and the frame around the game as one picture. The tests turn exactly those back before they compare (`asUpstreamsTool`, `TestSpriteParity`). |
| ℹ LOW | `pkg/pack/config_number.go` (`keySuffixIndex`), `pkg/pack/inv.go` (stock keys), `pkg/pack/namemap.go` (`LoadOrder`), `pkg/pixpack/convert.go` (`loadTiling`) | `tools/pack/config/*Config.ts` (`arr[parseInt(suffix) - 1] = value`), `NameMap.ts:4-13`, `PixPack.ts:108-114` | ✅ EXCEPTION-DOCUMENTED | — | **Three JavaScript corner cases on malformed input are not reproduced.** The numeric text the pack tools read is parsed with JavaScript semantics (`pkg/util/jsnum`), but: (1) a key suffix that is not a positive number (`frame0`, `stockx`) makes TS assign a *named property* on the array; goscape drops the line, which gives the same output, except that TS's duplicate check `typeof stock[index] !== 'undefined'` then fires on a second `stock0`/`stockx` line ("Duplicate stockNaN lines…") where goscape accepts it; (2) an `.order` line with no number is `NaN` in TS's order list and is skipped here; (3) a negative tile size in a sprite `.opt` passes TS's `Number.isInteger` + modulo test and is rejected here. None of these inputs is meaningful content. |
| ⚠ MED | `modules/world/tick.go` (`processLogins`, tag `DEVIATION C01-D1`) | `World.ts` processLogins reconnect branch; the commented-out rejection in `onLoginMessage` | ✅ EXCEPTION-DOCUMENTED | — | **Reconnect for a player who has just left.** A reconnect the login server accepted with `has_save` (the world still held the live player, so no save was returned) whose player has left the world before `processLogins` runs is rejected with reply 11. TS carries on into a normal login with the empty save — a blank character under the account's name, whose next save overwrites the real one. One-tick window; goscape keeps the save safe. 2026-11 audit. |
| ℹ LOW | `modules/world/inv_update.go` (`sendUpdateInvFullCom`, tag `DEVIATION U19-D1`) | `UpdateInvFullEncoder.ts` (`buf.p1(max)` then `max` slots) | ✅ EXCEPTION-DOCUMENTED | — | **UPDATE_INV_FULL above 255 slots.** TS writes the slot count modulo 256 and still encodes every slot, which desynchronises the client's packet stream when more than 255 slots are in use. goscape caps count and loop at 255. No shipped interface reaches it. 2026-11 audit. |
| ℹ LOW | `modules/world/player_script.go` (`HintCoord`) | `HintArrowEncoder.ts` (no branch for a type outside 1, 2..6, 10, -1) | ✅ EXCEPTION-DOCUMENTED | — | **HINT_ARROW with an offset outside 2..6 (U38-D1).** TS's encoder writes nothing, so the fixed 6-byte packet goes out as a bare opcode and corrupts the stream. goscape still writes the six bytes. No content passes such an offset. 2026-11 audit. |
| ℹ LOW | `pkg/rsbuf` (per-mask payload caches) | `@2004scape/rsbuf` 244 (`info.rs`; panics when a mask's payload was never cached) | ✅ EXCEPTION-DOCUMENTED | — | **Uncached mask payload.** Upstream throws, which ends the observer's session; goscape skips the write. Not reachable while masks and their data are set together. A nil say / chat with the mask set is treated as empty. 2026-11 audit. |
| ℹ LOW | `pkg/io/packet/packet.go` (`PJStr`) | `io/Packet.ts` `pjstr` | ✅ EXCEPTION-DOCUMENTED | — | **PJStr and bytes that happen to be valid UTF-8.** A string that is not valid UTF-8 is written back as its bytes (GJStr→PJStr round-trips). Bytes off the wire that form a valid multi-byte UTF-8 sequence (e.g. `c3 a9`) are still written as the text they spell (`e9`); TS writes them back unchanged. Closing it means strings carrying their origin through every reader. 2026-11 audit. |
| ℹ LOW | `pkg/zone/zone.go` (`AddStaticLoc`) | `Zone.ts` `addStaticLoc` / `addLoc` (move-if-present) | ✅ EXCEPTION-DOCUMENTED | — | **Static locs are appended at boot without a duplicate search.** Differs only if a static loc is added twice. 2026-11 audit. |
| ℹ LOW | `pkg/script/zone_cursor.go` | `ScriptIterators.ts` over `LinkList` nodes | ✅ EXCEPTION-DOCUMENTED | — | **A saved iterator whose next entity moved to another zone.** TS has relinked that same list node into the other zone, so the walk returns it, continues over that zone's entities and then throws at the foreign sentinel. goscape returns the entity once and ends the walk. 2026-11 audit. |
| ℹ LOW | `modules/ondemand` (WebSocket bridge, client pages) | `web.ts`, `view/client.ejs`, `view/java.ejs` | ✅ EXCEPTION-DOCUMENTED | — | **Web surface.** `ondemand.websocket.allowed_origins` is a list (TS takes one origin); `client.html` keeps the cookie line for goscape's `ws_token_protection` (off by default); the rendered `rs2.cgi` page differs from TS's in whitespace and comments only (html/template). 2026-11 audit. |
| ℹ LOW | `modules/world` (`::rebuild`, the content watcher) | `World.ts` (`rebuild`, `applyMapChanges`), `tools/pack/DevThread.ts` @ 8a984057 | ✅ EXCEPTION-DOCUMENTED | — | **Developer rebuilds.** With no content path configured `::rebuild` says "Rebuilding scripts..." and then nothing (TS: no dev thread). A rebuild packs everything and loads the parts with new bytes; TS packs the changed sources only. The watcher waits one second for a burst of saves to end (TS 100 ms) and does not watch `pack/`, which the pack itself writes. TS starts a dev thread that died again; goscape has none. A static npc or loc whose type is not in the pack is left out at boot (TS exits). Players logged out for a map change are counted as `server shutdown` in the logout event. 2026-11 audit, 2026-12 sync. |
| ℹ LOW | `modules/world/player_list.go` (`playerLoopKey`, `ipv6LoopKey`, the slice buckets) | `World.ts` processLogins (the key from the client address); `HashTable.ts` (`all()` stops at a key-0 node) | ✅ EXCEPTION-DOCUMENTED | — | **Player-loop keys TS mishandles.** (1) A player whose key is 0 (e.g. `0.0.0.0`, or an IPv6 address whose groups are all zero) is never yielded by TS's `HashTable.all()`, and neither is anyone behind them in bucket 0: they hold a slot and no pass visits them again. goscape processes them. (2) An IPv6 group with no hex prefix makes TS throw `BigInt(NaN)` inside `World.cycle`, whose catch removes every player and exits; goscape counts the group as 0. (3) An address with neither `.` nor `:` is added to no bucket in TS; goscape uses the headless 127.0.0.1 key. Reproducing any of them would freeze players or stop the world. 2026-11 audit. |
| ℹ LOW | `pkg/pack` (`build_verify.go`, `packfile.go`), `cmd/goscape-cli` (`pack`), `modules/world/config.go` | `WorldConfig.ts:138-140` (`build.verify*` in `data/config/world.json`), `tools/pack/**` | ✅ EXCEPTION-DOCUMENTED | — | **Build verification: where the switches live and when it runs.** The three settings are goscape flags / config keys rather than `world.json` entries, and the error hint names them. The archive stages check the saved file even when no cache handle is passed (a Go-only mode). Validation runs on every pack, not only when a source is newer than its `.pack` (no incremental stamps), and the file-backed packs (model, animset, midi, synth, texture, interface) are validated when first used, so with several violations at once the FIRST error reported can differ from TS's. goscape does not pack at boot, so TS's exit-1-at-boot is `goscape-cli pack` exiting 1; a failed `::rebuild` reports and carries on, like TS's dev thread. 2026-11 audit. |
| ℹ LOW | `modules/world/login_reconnect.go` (tag `DEVIATION C01-D2`) | `TcpServer.ts` close handler, `NetworkPlayer.ts` constructor, `World.ts` processLogins reconnect branch | ✅ EXCEPTION-DOCUMENTED | — | **Reconnect while the old socket is still open.** When the superseded socket closes, TS's close handler nulls the client of the in-world player that has just been given the new socket: the new connection is sent nothing more and the client hangs until it reconnects again. goscape keeps serving the new connection. It is the one scenario of `tools/serverdiff` that differs (`linger-overlap`). 2026-11 audit. |
| ℹ LOW | `modules/world/handlers_game.go` (`gameHandler`, tag `DEVIATION U08-D2`) | `NetworkPlayer.ts` `read()` and the decoders over the shared static `inBuf` | ✅ EXCEPTION-DOCUMENTED | — | **A variable-length packet shorter than its decoder reads.** TS decodes the missing bytes from whatever an earlier packet — possibly another player's — left in the shared buffer. goscape drops the packet and reports it unhandled (an unterminated cheat is read to the end of its own payload). 2026-11 audit. |
| ℹ LOW | `modules/world/player.go` (`readPacket`, tag `DEVIATION U08-D3`) | `NetworkPlayer.ts:116-129` (length taken from the stale opcode byte) | ✅ EXCEPTION-DOCUMENTED | — | **A length prefix split from its opcode.** TS takes the length from the stale opcode byte (`NetworkPlayer.ts:116-129`), and the connection is never in step again. goscape waits for the length. 2026-11 audit. |
| ℹ LOW | `modules/world/npc_hunt.go` (tag `PORTING-EXCEPTION (hunt-inv-throw)`) | `World.ts` processWorld (player hunts, no try), `World.cycle` catch | ✅ EXCEPTION-DOCUMENTED | — | **A hunt whose `check_inv` names an inventory or param that does not exist.** TS throws out of the world cycle, whose catch removes every player and exits the process (confirmed by running `World.cycle`). goscape uses quantity 0 or leaves the item out. 2026-11 audit. |
| ℹ LOW | `modules/world` (friends bridge), `pkg/io/packet` (`RSADec`), `pkg/pack/packfile.go` (`Load`) | `FriendThread` replies written between ticks; `Packet.ts:474` (signed BigInteger); `PackFileBase.ts` (`max` from the largest id) | ✅ EXCEPTION-DOCUMENTED | — | **Three small ones.** Friend-server packets (`FRIENDLIST_LOADED`, `UPDATE_FRIENDLIST`, `UPDATE_IGNORELIST`, `MESSAGE_PRIVATE`) are applied at the start of the next tick where TS writes them between ticks; their order on the wire is identical. goscape accepts an RSA block whose magnitude has its top bit set, which TS reads as negative and answers with reply 6; no real client sends one. A pack line whose id does not fit an int is skipped; TS registers it and every loop over that pack's ids would then never end. 2026-11 audit. |
| ℹ LOW | `pkg/script` (the `*_vectors_test.go` files name each by tag and row count) | `engine/script/handlers/*.ts`, `ScriptState.ts`, `ScriptValidators.ts` | ✅ EXCEPTION-DOCUMENTED | — | **Script command handlers: what is kept different.** `SYNC289-D5`: the run-time pointer guard stays (TS at this pin enforces pointers in the compiler only). It accepts the protected bit or the record of its grant, so it refuses nothing the compiler accepted: an abstract interpretation of all 8,400 reference scripts with both rule sets finds no such instruction (`TestPointerFlow_ReferenceContent`), and no scenario of the whole-server comparison counts a refusal. The bit itself follows `Player.runScript` (also `P_PAUSEBUTTON` and `DB_FIND_REFINE` with no find before it). `partial-before-throw`: `P_DELAY(-1)`, `P_PREVENTLOGOUT(.., -1)`, `NPC_DELAY(-1)` have already assigned one field in TS when the validator throws. `idk-past-array`: `SETIDKIT` of the other gender and `SETIDKCOLOUR` slot 5 write past the array in TS; goscape drops the write. `latin1-string`: `APPEND_CHAR` above 255 keeps the low byte. `pow-libm`: `POW` results of 2^53 and more come from the host libm in V8. `split-linesperpage`: `SPLIT_INIT` with no lines per page loops for ever in TS. 2026-11 audit. |
| ℹ LOW | `modules/world/config.go` (`TickClock`), `pkg/util/random` (`SetSource`) | — | ➕ EXTENSION | — | **Two seams for comparison runs.** A `TickClock` can pace the tick loop instead of the wall clock, and one source can be installed for every engine random draw. Both are unset in production; with no source installed the draws come from `math/rand/v2` (the earlier `math/rand` notes, `NAI-35-D4` among them, now mean `pkg/util/random`). 2026-11 audit. |
| ℹ LOW | `pkg/pack/compiler` (syntax errors, macro files; reproduced reference failures) | `@lostcityrs/runescript` 0.9.8 | ✅ EXCEPTION-DOCUMENTED | — | **Compiler: what is not matched, and two reference failures reproduced.** goscape gives the bundled compiler's verdict, diagnostics, throw text and scripts on the 9,953 sources of the fixture and on fresh random batches (`tools/compilerdiff`). Not matched: the wording of a syntax error and every syntax error after a file's first. Macros (`.macro` files) are ported since the fifth pass, with two differences (`DEVIATION`): a file may take 2^20 expansions that are not repeats, 2^24 characters in one body with its arguments and 2^21 tokens once expanded, where the reference runs until its runtime gives up; and of two definitions of a name in different files the first in name order counts, which is the reference's order under Node. A script header without its `]` is a syntax error here; the reference's pack step stops before it compiles, with "Pack file has an empty name". Constant arithmetic is folded as the reference's optimiser does it, with Go's `math.Pow`: a power above 2^53 may differ in its last bit (`pow-libm` in the script row). Reproduced, by the owner's decision: a `switch_<name>` over a name that is no type fails as the reference's null dereference does; a string with a character outside the BMP compiles to a script that cannot be read back. 2026-11 audit. |
| ℹ LOW | `pkg/script` (`Provider.Load` / `Parse`), `modules/world` (`NewServer`, reload) — tags `DEVIATION` at the three sites | `ScriptProvider.ts` (`process.exit(1)`, uncaught exceptions) | ✅ EXCEPTION-DOCUMENTED | — | **A script pack the reference dies on.** Where the reference exits on a reload or dies of an uncaught exception (a missing `script.dat`, a truncated header, an idx shorter than the entry count, a negative count), goscape returns an error and keeps the tables it has, or starts without scripts; a script size over 16 MiB fails the load where the reference would allocate and decode the padding. 2026-11 audit. |
| ℹ LOW | `modules/world/message_game.go` (tag `DEVIATION MSG-D1`) | `MessageGameEncoder.ts`, `Packet.pjstr` | ✅ EXCEPTION-DOCUMENTED | — | **MESSAGE_GAME text over 254 characters.** The packet has a one-byte length. The reference writes the length modulo 256 and then the whole text, so the client reads the rest as packets and loses the connection. goscape cuts the text at 254 characters; the log of a script error has it whole. Only a script error's text, or a script's own very long message, gets there. 2026-12 audit. |
| ℹ LOW | `pkg/script/handlers_inv.go` (tag `DEVIATION (save loss)`) | `InvOps.ts` | ✅ EXCEPTION-DOCUMENTED | — | **An obj the content no longer has stays in its slot.** INV_DROPSLOT, BOTH_DROPSLOT, INV_DROPALL, BOTH_MOVEINV and INV_MOVEFROMSLOT on such an obj (an old save can hold one) fail with the reference's TypeError on both sides. The reference has emptied the slot by then, so the player loses the obj; goscape keeps it. 2026-12 audit. |
| ℹ LOW | `pkg/script/runner.go` (tag `DEVIATION BACKTRACE-CAP`) | `ScriptRunner.ts` (the catch block) | ✅ EXCEPTION-DOCUMENTED | — | **A backtrace has at most the 1000 newest frames.** The text, frames and log of a script error are the reference's, one message a frame. A script that jumps with `@label` until the instruction limit leaves a frame a jump: the reference sends its starter some 500,000 messages (21 MB), which goscape's bounded send queue answers with a disconnect. Older frames are dropped while the script runs; a script that returns from gosubs just after such a drop can list up to about 50 frames fewer. 2026-12 audit. |
| ℹ LOW | `pkg/rsbuf/playerinfo.go` (tag `DEVIATION RSBUF-D1`) | the reference's player-info writer (traps, or throws "Tried to write a buf not cached!", on a player whose appearance was never built) | ✅ EXCEPTION-DOCUMENTED | — | **A player whose appearance was never built** (a world whose script pack did not load, so no login script ran) is still introduced to others with a well-formed appearance block. The reference fails there and logs both players out — and, with no logout script either, never removes them. 2026-11 audit. |
| ℹ LOW | `modules/world/face_entity.go` (tag `DEVIATION FACE-GONE`) | `Player.ts` `cleanup()` (slot -1), `PathingEntity.ts` `setFaceEntity()` | ✅ EXCEPTION-DOCUMENTED | — | **Facing a player who has just logged out.** The reference sends whoever faces them the number 32767 (slot -1 + 32768) for one tick. Every value under 32768 is an npc to the client, whose list of them is shorter than that, so it stops with an ArrayIndexOutOfBoundsException. goscape sends nothing in that tick and "facing nobody" in the next, as the reference does then. 2027-01 audit. |

---

## ⚡ Open performance hotspots

| Sev | Location | Issue | Size | Note |
|---|---|---|---|---|
| _(none — all rows closed: PERF-1 tick player-snapshot scratch + PERF-2 hunt zone-iteration scratch/iterator (2026-06-03), PERF-3 ScriptState buffer pool (2026-07-09); benchmarks + closure rows in [`docs/PORTING-CLOSED.md`](docs/PORTING-CLOSED.md) §Performance hotspots)_ |

---

## 📋 Open backlog

| ID | Area | Size | Notes |
|---|---|---|---|
| _(none — ARCH-1 CLOSED 2026-06-13: tick error-recovery now TS-faithful (panic-only retry at NPC lifecycle + world-script queue), backported from rev-274. Verified vs rev-245.2 pin `3c16994c`: `Npc.ts:122-150` + `World.ts` world-queue try/catch + `ScriptRunner.execute` internal catch all identical to rev-274's `dee467c8`. Origin commits `c43ab876` (A) + `dc9d16b6` (B); spec `docs/superpowers/specs/2026-06-13-rev274-arch1-tick-recovery-design.md`)_ |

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

## rev-244 Bundle audit trail

Per-bundle record of the Engine-TS 225→244 port (`e1dea19f..9aadcec4`). Each
subsection maps every TS file in the bundle's scope to a goscape commit on the
`rev-244` branch or a deferral/no-op decision row, so the port can be audited
hunk-for-hunk against the upstream cross-pin diff.

### B1 — io/cache/util primitives (2026-06-04)

Scope diff = `git -C ../Engine-TS diff --numstat e1dea19f..9aadcec4 -- src/io src/cache src/util/DoublyLinkList.ts`.
Plan: [`docs/superpowers/plans/2026-06-03-rev244-b1-io-cache-primitives.md`](docs/superpowers/plans/2026-06-03-rev244-b1-io-cache-primitives.md).

**Decision rows**

- 🚧 `src/util/DoublyLinkList.ts` (new, +32) — **NOT-PORTED, dead-at-pin.** Zero
  consumers at `9aadcec4` (`git -C ../Engine-TS grep -l DoublyLinkList 9aadcec4 -- src tools`
  returns only the file itself). Revisit if a later bundle's TS begins importing it.
- 🚧 `src/io/Packet.ts` (±3/3) — **NO-OP.** Delta is import-path moves
  (`#/datastruct/{DoublyLinkable,LinkList}` → `#/util/…`, no Go analog) plus
  `static bitmask` made `private`. goscape's `pkg/io/packet/packetbit.go` bitmask
  is already unexported. No Go change.
- 🚧 `src/cache/CrcTable.ts` (±18/20), `src/cache/PreloadedPacks.ts` (−41, deleted
  upstream), `src/cache/DevThread.ts` (±3/2) — **DEFERRED.** CrcTable +
  PreloadedPacks rewiring is coupled to the new OnDemand engine → **B3**;
  DevThread `packAll` signature change → **B6**. Do not touch
  `pkg/cache/crctable.go` / `pkg/cache/preloaded.go` in B1.
- ✅ **Format-inconsistency window CLOSED at B6.** The config decoders now read
  the 244 cache format and `pkg/pack` writes 244 format (B6 parity test
  `pkg/packall/parity_test.go`, commit `a69634e7`). Closed artifacts:
  `PORTING-EXCEPTION (rev244-b1-format-window)` marker removed from
  `pkg/objtype/seqtype.go` (replaced with closure note, B6 cleanup commit);
  `TestLoadSeqTypes_FromPack` now runs against the Server244-ref reference cache
  (no longer skipped); `TestNewServer_LoadsWordencFilter` now uses the Server244-ref
  244-format pack + `t.Chdir` to project root for `data/raw/wordenc` resolution
  (no longer skipped).
- ℹ `pkg/io/gziputil` divergence note — TS `Uint8Array.subarray(off, off+len)`
  **clamps** out-of-range offsets/lengths; Go's `src[off:off+length]` slicing
  **panics**. Every upstream `compressGz`/`decompressGz` caller passes exact
  bounds, so no clamping shim is coded around it (recorded, not coded).
- ℹ `pkg/pack/clientinterface/pack.go` — the Component `trans` (P1) +
  layer-childCount g1→**g2** writer hunks (TS `PackShared.ts:267-274,428-431`)
  were pulled **FORWARD** from B6 into `e4e881d8` to keep the Component
  round-trip test coherent. **B6 must not double-apply** these two hunks.

**Correspondence audit** — every B1-scope file in the cross-pin diff → Go commit / decision:

| TS file (e1dea19f..9aadcec4) | numstat | goscape commit / decision |
|---|---|---|
| `src/io/FileStream.ts` | +225/0 | `8fcb734e` feat(io): port 244 FileStream dat/idx cache store |
| `src/io/GZip.ts` | +33/0 | `56f2698e` feat(io): port 244 GZip helpers with OS-byte zeroing |
| `src/io/PemUtil.ts` | +29/0 | `8ed60e04` feat(util): port 244 per-deployment PEM token |
| `src/io/Packet.ts` | +3/−3 | **NO-OP** (import moves + `bitmask` already-private in Go) |
| `src/cache/config/SeqFrame.ts` | 0/−43 | `7aa88cb0` SeqType/AnimFrame restructure (SeqFrame deleted → AnimFrame.instances) |
| `src/cache/config/SeqType.ts` | +52/−7 | `7aa88cb0` (frameCount, move anims, postDecode duration) |
| `src/cache/graphics/AnimBase.ts` | +1/−83 | `7aa88cb0` (slimmed alongside AnimFrame) |
| `src/cache/graphics/AnimFrame.ts` | +8/−212 | `7aa88cb0` (+ `b472b436` empty-Instances guard, `2d092b31` transform-decode test/marker) |
| `src/cache/config/Component.ts` | +13/−11 | `e4e881d8` Component decode — trans byte, g2 children, 244 field names (+clientinterface writer pull-forward) |
| `src/cache/config/NpcType.ts` | +12/0 | `d00a4b05` NpcType codes 99-102 |
| `src/cache/config/ObjType.ts` | +25/−8 | `d00a4b05` ObjType members gating |
| `src/cache/wordenc/WordEnc.ts` | +2/−8 | `e4eaec54` wordenc 244 load path — raw jag, unconditional |
| `src/cache/CrcTable.ts` | +18/−20 | **DEFERRED → B3** (OnDemand-coupled) |
| `src/cache/PreloadedPacks.ts` | 0/−41 | **DEFERRED → B3** (deleted upstream; OnDemand-coupled) |
| `src/cache/DevThread.ts` | +3/−2 | ✅ **CLOSED in B6** — `rev244-b6-packall-modelflags` NO-OP (packAll out-param read by no caller at pin; Go keeps `PackAll` with the slice internally; B6 decision row) |
| `src/util/DoublyLinkList.ts` | +32/0 | **NOT-PORTED** (dead-at-pin, zero consumers at `9aadcec4`) |

Every line of the cross-pin diff maps to a commit or decision above — no unmapped hunks.
(`a647f395` gofmt whitespace in `modules/world/server.go` is a follow-up cleanup with no TS counterpart.)

**Gates (2026-06-04):** full `go test ./... -count=1` exit 0; `CGO_ENABLED=0 go build -trimpath ./...` clean; `go vet ./...` clean except the pre-existing `pkg/util/build` self-assignment placeholders.

### B5 early deliverable — worker/multiworld evaluation (2026-06-04)

The umbrella spec's "written worker/multiworld evaluation" (a B5 deliverable,
executed before B2 per the ordering rationale) is complete:
[`docs/superpowers/specs/2026-06-04-rev244-worker-multiworld-eval.md`](docs/superpowers/specs/2026-06-04-rev244-worker-multiworld-eval.md).
**Verdict: the 244 worker architecture is transport-only (browser-bundle mode);
no game-client wire impact — B2 may freeze handler shapes.** Internal
login/friends/logger wire deltas map to goscape's gRPC protos as **B5** work
(itemized in the eval §2-4, §7); the worker files themselves are NOT-PORTED
(architecture-mapped to dskit modules — formal rows land with B5). Flags:
world-side `NODE_RATELIMIT_*` login limiting was removed upstream (B3 removes
`modules/world/login_ratelimit*.go`, B5 lands the login-server replacement —
B3's plan must carry the tracker row); the login handshake re-shape
(seed moved into the opcode-14 reply) stays in B3.

### B2 — wire protocol + rsbuf (2026-06-04)

Scope diff = `git -C ../Engine-TS diff --numstat e1dea19f..9aadcec4 -- src/network`
(115 files, +620/−946) plus the rsbuf crate delta
`git -C ../../2004scape/rsbuf diff 225 origin/244 -- src` (6 files, +64/−8 —
tip `1defefb`, verified identical to the published npm `244.1.0`).
Spec: [`docs/superpowers/specs/2026-06-04-rev244-b2-wire-protocol-design.md`](docs/superpowers/specs/2026-06-04-rev244-b2-wire-protocol-design.md).
Plan: [`docs/superpowers/plans/2026-06-04-rev244-b2-wire-protocol.md`](docs/superpowers/plans/2026-06-04-rev244-b2-wire-protocol.md).
27 commits, `b1cb81d4..a1d8ec70`.

**Decision rows**

- 🚧 TS `ClientGameProt.index` ctor field (NXT packet index) — **NOT-MODELED.**
  Zero readers at the pin (only written into `ClientGameProt.all`). goscape's
  `Ops [256]` stays opcode-keyed. Revisit only if later TS reads `.all`.
- ⚠ **Map-delivery window.** `REBUILD_GETMAPS` + `DATA_LAND/_DONE/DATA_LOC/_DONE`
  removed (`a6fa1e8f` — handler, senders, table rows; TS deletes the files and
  unbinds both repositories). 244 map delivery = engine OnDemand, which lands
  in **B3**. No client map delivery in between; the post-B2+B3 client smoke is
  the closing gate. No staff-rebuild `PORTING-EXCEPTION` marker existed in code
  (bundle-17's row was spec-cited only) — nothing to close.
- ⚠ **Midi-id window.** 244 MIDI_SONG/MIDI_JINGLE carry pack ids; the MidiPack
  name→id registry lands in **B3**. `midiIDByName` returns −1 (mirrors TS's
  `id !== -1` guard) → PlaySong/PlayJingle are silent no-ops.
  `PORTING-EXCEPTION (rev244-b2-midi-window)` at `modules/world/midi_encoders.go`.
- ⚠ **damage2 entity pull-forward (user-approved).** PathingEntity.ts:92-96,
  606-610 / Player.ts:1870-1890 / Npc.ts:475-494 are PORTED HERE (`2afa543c`):
  `damage2Amt`/`damage2Type`/`hitmarkSlot` + alternation in BOTH forks + per-tick
  resets. **B3 must NOT double-apply these hunks.** B3 also owns any wholesale
  `damageAmt`→`hitmarkDamage` rename and the World.ts:1041-1042/1086-1087
  compute-feed hunks (already wired here at tick.go).
- 🚧 rsbuf `renderer.rs` cache-index/count changes (8→9, 7→8, to_index shifts) —
  **NO-OP for Go.** goscape's Renderer composes per-slot payload slices, not
  per-prot cache arrays; the write order lives in `writeMaskPayloads` /
  `writeNpcMaskPayloads` (both removed with the eager Renderer by the 2026-11
  audit; the order is now in the `writeBlocks` methods of `pkg/rsbuf`). T12 spot-check verdicts: all 9 touched pkg/rsbuf files
  clean except the two write-order header comments (fixed in `1684f8f4`).
  Buf-struct `DamageTaken2/DamageType2` are lib.rs-parity bookkeeping — the wire
  reads the Source accessors (Arc-30 #202 insurance, documented in-code).
- 🚧 `IfSetRecolEncoder.ts` + model deleted upstream; repository unbinding —
  **DEFERRED → B4.** The IF_SETRECOL table row is value-identical across pins
  (103/6, unchanged); goscape's emitter stays wired until B4 removes the script
  op (`IF_SETRECOL` is gone from 244 ScriptOpcode.ts).
  **✅ CLOSED in B4 (`b7c9d08f`)** — script op + wire row + name row removed;
  opcode 103 unassigned in both (fused-Op nuance, see §B4 closure row).
- 🚧 `IF_OPENOVERLAY` — table row + `OpIfOpenOverlay` added (`0ef495fb`); the
  encoder is inline-at-call-site per goscape convention and the call site lands
  with **B4**'s IF_OPENOVERLAY script op.
  **✅ CLOSED in B4 (`0d9f0ad4`)** — script op dispatches to B3's
  `Player.OpenOverlay` (raw popInt, −1 passes through); B2→B3→B4 chain complete.
- 🚧 `InvButtonD.mode` byte — decoded and discarded, **matching TS's own
  posture** (`// todo: pass message.mode to script` at the pin). NO-DIVERGENCE;
  no PORTING-EXCEPTION marker (Arc-24 taxonomy: TS-matching ≠ exception).
  Revisit when TS consumes it.
- 🚧 TS `UpdatePid`→`UpdateUid192` model rename — **NOT-ADOPTED** (import alias
  for the same model/encoder; goscape sends inline).
- 🚧 'hidden' op-string gate drops (OpNpc/OpObj/OpLoc) — TS removed the
  `=== 'hidden'` comparisons; "hidden" strings now pass the handler gates in
  both TS and Go. NPC_HASOP-style script semantics are independent and
  unchanged.
- ℹ `LastLoginInfo.warnMembersInNonMembers` ported with its real derivation
  (`!cfg.NodeMembers && p.members`, TS Player.ts:2197); follow-up `010ee146`
  populated `Player.members` from the login response (TS World.ts:1937) — the
  field became wire-load-bearing here (UPDATE_PID byte 3 + the warn flag).

**Correspondence audit** — every file in the B2 scope diff → commit / decision:

| TS surface (e1dea19f..9aadcec4) | goscape commit / decision |
|---|---|
| `ClientGameProt.ts` (81/78) | `b1cb81d4` client renumber + `Opc*` constants + registration (+`803c43ce`, `3b64bae2` doc fixes) |
| `ServerGameProt.ts` (58/61) + `ServerGameZoneProt.ts` (10/10) | `0ef495fb` (+`77d3917c`); zone dup consts in `pkg/rsbuf/zone_encoders.go` renumbered same commit; five size-changed rows in `1e3bd50e` |
| `RebuildNormalEncoder/UpdatePidEncoder/LastLoginInfoEncoder/MidiSongEncoder/MidiJingleEncoder` | `1e3bd50e` table-row+emitter pairs (+`010ee146` members wiring) |
| `RebuildGetMaps*` (handler/decoder/model, −99) + `DataLand*/DataLoc*` (−89) + repository unbindings | `a6fa1e8f` removal |
| `OpHeld*` handlers/decoders/models | `1a4e71fe` (+`6285bd20`) |
| `InvButton*` handlers/decoders/models | `07ce53ca` (+`24f7d54a`) |
| `OpNpc*` | `1989f7ac` (+`65493b7d`) |
| `OpObj*` | `7fa35ba2` (+`10ceb1f6`) |
| `OpLoc*` | `b4cf5b25` (+`e45e92f9`) |
| `OpPlayer*` | `cca7155c` (+`f520bc00`) |
| `IfButtonHandler/Decoder`, `MessagePublicHandler/Decoder`, `MessagePrivateDecoder`, `ChatSetModeHandler`, `IfPlayerDesign*` (renamed), `TutorialClickSide*` (renamed), `NoTimeoutDecoder/model` | `f117b094` (+`9a952e56`) |
| `ClientCheatHandler` (STANDALONE_BUNDLE gating), `IdleTimerHandler` (import-only), `EventTracking`/`ResumePCountDialog` models (formatting) | **NO-OP** (verified in T11 review) |
| Model `com`→`component` renames (×14) + decoder import-only deltas (×8) | **NO-OP for Go** — goscape decodes inline; 244 names adopted in handler locals/comments |
| `ClientGameProtRepository.ts` / `ServerGameProtRepository.ts` | **NO-OP** — TS DI infra; the Go analog is the table + `handlers_game.go` registration (covered above) |
| `HintArrowEncoder/model` (playerSlot→pid rename) | **NO-OP** — wire unchanged; goscape keeps slot terminology (network-layer identity convention) |
| rsbuf `prot.rs`/`renderer.rs`/`info.rs`/`lib.rs`/`player.rs`/`npc.rs` (damage2 commit `1defefb`) | `1684f8f4` (+`c7207bff`, `b34675f7`); entity feed `2afa543c`; end-to-end wire pin `a1d8ec70` |

Every hunk of the scope diff maps to a commit or decision above — no unmapped hunks.

**Gates (2026-06-04):** full `go test ./... -count=1` exit 0;
`CGO_ENABLED=0 go build -trimpath ./...` exit 0; `go vet ./...` exit 0 (only
the pre-existing `pkg/util/build` self-assignment placeholders);
`-race` on `pkg/rsbuf` + `pkg/io/protocol/...` + `modules/world` green.
The B1 format-window skips remain (expire B6).

### B3 — engine core (2026-06-04)

Scope diff = `git -C ../Engine-TS diff --numstat e1dea19f..9aadcec4 -- src/engine
src/server/tcp/TcpServer.ts src/web.ts src/app.ts src/cache/CrcTable.ts
src/cache/PreloadedPacks.ts ':!src/engine/script'` (engine-script files are B4),
plus the `MidiPack` slice of `tools/pack/PackFile.ts` (engine-imported at the
pin) and the world-side login rate-limit removal.
Spec: [`docs/superpowers/specs/2026-06-04-rev244-b3-engine-core-design.md`](docs/superpowers/specs/2026-06-04-rev244-b3-engine-core-design.md).
Plan: [`docs/superpowers/plans/2026-06-04-rev244-b3-engine-core.md`](docs/superpowers/plans/2026-06-04-rev244-b3-engine-core.md).
48 commits, `4384f3e0..` (spec/plan + 24 implementation tasks + per-task review fixes).

**User decisions (recorded in the spec):** 244 runtime cache deferred to B6 —
all FileStream-backed serving built against synthetic fixtures; **the umbrella's
"post-B2+B3 client smoke" gate is AMENDED to B6**, where the map-delivery, midi,
and B1 format windows now ALL close. `pid` adopted wholesale (supersedes B2's
HintArrow keep-slot row — see that row's strike-note below).

**Decision rows**

- 🚧 `World.addPlayer()` (World.ts:1607-1610, new at 244) — **NOT-PORTED,
  dead-at-pin.** Zero callers at `9aadcec4` across src/tools (B1 DoublyLinkList
  precedent). Revisit if a later bundle's TS calls it.
- 🚧 `Npc.spawnTriggerPending` (Npc.ts:67, new at 244) — **NOT-PORTED,
  dead-at-pin.** Declaration only; zero consumers.
- 🚧 `STANDALONE_BUNDLE` branches, `WorkerFactory`/`createWorker`,
  `savePlayers` `typeof self` guard, the `createDevThread` wrapper churn —
  **NOT-PORTED, platform-inapplicable** (browser-bundle mode; worker-eval
  verdict — the formal per-file rows land with B5 as planned).
- ⚠ **`PORTING-EXCEPTION (rev244-b3-crc-compare)`** (markers:
  `pkg/cache/crctable.go`, `modules/world/server.go` handleLogin) — TS 244
  leaves `CrcTable` EMPTY (makeCrcs resets it, CrcTable.ts:13, never pushes)
  and the login check compares the single 32-bit `CrcBuffer32` hash
  (World.ts:2170). goscape — since rev-225 — validates per-slot
  (`slices.Equal(Table, client CRCs)`). Wire bytes identical; the per-slot
  predicate is strictly stronger (a crc32-colliding forged blob passes TS,
  never goscape). Surfaced by the T19 spec review; formerly an UNTRACKED
  divergence — now marked at both sites. Empty/absent cache → empty Table →
  every login rejected out-of-date until B6 produces a real cache.
- ⚠ **`PORTING-EXCEPTION (rev244-b3-ws-origin)`**
  (`modules/ondemand/websocket.go`) — TS 244 commented out the ENTIRE WS
  open() validation block (web.ts:125-154 TODO); goscape KEEPS its
  AllowedOrigins check (user-approved security posture — matching a
  TODO-commented upstream regression would weaken validation for zero
  fidelity gain).
- ⚠ **`PORTING-EXCEPTION (rev244-b3-ws-ondemand-gate)`**
  (`modules/ondemand/config.go`) — TS gates WS state-2 OnDemand routing under
  `NODE_WS_ONDEMAND` at the WS layer (web.ts:165-176). goscape's WS proxy
  cannot see the client state (the world conn handler owns the state machine);
  the `ondemand.websocket-ws-ondemand` config field (default false, matching
  TS) is recorded but **not enforced** until a WS-origin marker exists on the
  world client. Honest limitation, documented at the field.
- ✅ **`PORTING-EXCEPTION (rev244-b2-midi-window)` CLOSED** (`0f1ea964`) —
  MidiPack name→id registry loaded from `<ContentPath>/pack/midi.pack`
  (PackFile.ts:206, PackFileBase.ts:50-84 verbatim-name semantics);
  PlaySong/PlayJingle producers per Player.ts:1919-1933 (songs
  lowercase+underscore+strip, jingles lowercase ONLY — the B2-era jingle
  underscore→space normalization was corrected to the 244 contract).
  TS-faithful quirk reproduced as-is: the real midi.pack keys multi-word
  songs WITH SPACES while playSong normalizes to underscores → multi-word
  songs silently no-op in TS 244 too (upstream's own todo at Player.ts:1918).
  Live verification rides B6 — **CLOSED** (B6 live smoke PASSED; in-game music
  verified; midi registry silence fixed `b26d8dd5`).
- ✅ **`PORTING-EXCEPTION (gap-db-datastruct-4)` CLOSED** (`94f40331`) — the
  225-era playerLoop flat-slice exception is superseded by the faithful 244
  `PlayerList` port: pid-keyed registry, pid-order tick iteration,
  IP-windowed `getNextPid` (`(octets[3] % 20) * 100`, with JS `parseInt` / `%` semantics since the 2026-11 audit, 100-wide priority scan,
  round-robin fallback floor pid 1). Closure notes remain in-code at the
  former marker sites.
- 🚧 **B2 HintArrow keep-slot row SUPERSEDED** — 244 renames the player
  identity field wholesale; `Player.slot`→`pid` adopted across 62 files
  (`fcc7e212`). Inventory/component/hitmark slots keep their names (genuine
  RS2 slots). The shared entity-interface `Slot()` method survives on BOTH
  types (Player→pid, Npc→nid; TS never unified these) with `Pid()` as the
  player-specific accessor.
- 🚧 **Reconnect socket-handover NOT-PORTED (pre-existing architectural
  divergence, T11-verified).** TS World.ts:863-892 finds the resident
  same-username player, swaps `other.client`, sends byte 15, calls
  `cleanupPlayerBuildArea(other.pid)` and `other.onReconnect()`. goscape
  reconnects via a FRESH Player + `addPlayer` (new pid, fresh BuildArea;
  NAI-182 design) — the 244 handover hunks (`other.session` deletion,
  pid-arg cleanup) have no landing site. The duplicate-login case is
  delegated to the login service (`LOGIN_RESULT_ALREADY_LOGGED_IN`).
- 🚧 **Wealth dedup-group NOT-PRESENT (pre-existing 225-era gap,
  T13-verified).** TS `wealthTransactionGroup` (present at BOTH pins,
  World.ts:2276-2284 re-keys it to account_id/recipient_id at 244) was never
  ported; the 244 re-key has no landing site. goscape's wealth events are
  in-memory append only (NAI-162-D-WEALTHEVENT-IN-MEMORY-ONLY).
- ℹ account_id threading (`07e44a61`): `Player.accountID` sourced from the
  existing `PlayerLoginResponse.account_id` proto field (no B5 dependency);
  goscape's zero-value default is 0 vs TS −1 on login-bypass paths (no
  consumer distinguishes; documented at client.go); the TS NetworkPlayer
  `'disconnected'` session state is not modeled (single-Player-type
  simplification, documented); logger/friends proto shapes UNCHANGED
  (dormant seam — adapters convert; B5/private-sibling owns message shapes).
- ℹ T24 residual NO-OP batch (verdicts + evidence in `7797c9f7`'s body):
  writeInner placeholders (Go one-pass length-then-payload, wire-identical),
  writeInner null-client guard, getInventoryFromListener tightening,
  takeStep null→−1 (the plan mis-attributed it to validateDistanceWalked —
  T24 corrected), processHuntFollow guard drop, Zone DoublyLinkList→LinkList
  swap, GameMap CSV split, app.ts lifecycle deltas, LinkList iteration style
  (T12 pinned the queue re-entry semantics: Go slice iteration is
  cursor-free — the 244 queue-cursor save/restore guard is structurally
  unnecessary; clear-during-execute and append-during-execute both match TS),
  shop-restock optional chaining.

**Correspondence audit** — every file in the B3 scope diff → commit / decision:

| TS surface (e1dea19f..9aadcec4) | goscape commit / decision |
|---|---|
| `src/engine/entity/EntityList.ts` (+23, PlayerList) | `60221c4c` playerList port (+`3856f3a2`) |
| `src/engine/World.ts` — playerLoop/players→PlayerList, getNextPid, getTotalPlayers, removePlayer | `94f40331` (+`1f26651b`); closes gap-db-datastruct-4 |
| `src/engine/World.ts` + entity family — slot→pid rename | `fcc7e212` (+`80f18b4d`) 62 files |
| `Player.ts:1857` + `Npc.ts:461` setAnim `>=` | `2f10deb6` (+`c66c5d71`) both forks |
| `Player.ts:692` energy /6; `:1823,1843` WORN rebuild; `:453` cleanup appearanceInv | `2442f390` (+`0886b6a8`) |
| `Npc.ts:514-532` regen countdown rework (regenInterval deleted) | `dc33a57b` (+`34614c66`) |
| `GameMap.ts:127-133` nid-allocation hoist (obj hoist NO-OP — no allocation side effect) | `80248224` (+`d67ca047` spawnBootNpc error-shape) |
| `World.ts:638` AFK literals 0.0833/0.1666; `Npc.ts:249-252` + `World.ts:613` huntAll() | `4891db4f` (+`7d4fd910`) |
| `Player.ts:1928-2021` modal opens (4× suspended-script clear deleted; openMainModalSide rename) | `d5a70fb1` (+`35c24519`) |
| `Player.ts:358-359,1955-1965` + `NetworkPlayer.ts:192-195` overlay plumbing (B4 wires the script op) | `ebce9706` (+`4f70df52`) |
| `Player.ts` 225:554-555 onReconnect masks-resync deletion | `e853dc47` (+`99b00c8f`); D2/D3 NO-OP rows verified |
| `Player.ts:892-919` queue-cursor save/restore | **NO-OP** — Go slice iteration cursor-free; pinned `ab8c3433` (+`9747a9e6`) |
| `Player.ts:306,633-645` + `NetworkPlayer.ts:252-263` + `SessionLog.ts` + `WealthEvent.ts` account_id | `07e44a61` (+`b6a91444`) |
| `InputTrackingBlob.ts` (+11) + `InputTracking.ts` re-shape + `World.ts:2343-2352` | `2f67fed2` (+`c81e56bc`) |
| `World.ts` rate-limit deletion (TTLCaches + NODE_RATELIMIT_*) | `f4e7571e` (+`d3aada38`); replacement → B5 (tracker) |
| `src/engine/OnDemand.ts` (+123) | `b2e7adac` parse/queues (+`e39cfc4a`), `02ce3929` cycle/send/lifecycle (+`59037a70`) |
| `World.ts:2143-2245` handshake (op 14/15, supermod 19) + `TcpServer.ts` seed removal + routing | `1f69f708` (+`0c1554a2`, `bf92e57b`); op 16/18 verified NO-CHANGE |
| `src/cache/CrcTable.ts` (B1-deferred) | `23cbbc02` (+`60066477` crc-compare exception markers) |
| `src/cache/PreloadedPacks.ts` (−41, deleted upstream; B1-deferred) | `59240b70` deletion + consumer dispositions |
| `src/web.ts:63-84` asset routes (versionlist new, models/.mid gone, ondemand.zip+build new) | `1de71136` (+`9e2a20fd`); missing-file 404 decision row (TS 500s) |
| `src/web.ts:101-104` token + `:125-176` WS gates + 225 `:134-137` WS seed removal | `130f6583` (+`8fc18ac2` os.Hostname fix); ws-origin + ws-ondemand-gate exceptions |
| `tools/pack/PackFile.ts:206` MidiPack + `Player.ts:1919-1933` producers | `0f1ea964`; closes rev244-b2-midi-window |
| `Player.ts:452-453` buildArea.clear in cleanup (both-pins gap, handoff flag) | `7797c9f7` |
| `World.ts:1252-1275` savePlayers `world_heartbeat` | **DEFERRED → B5** (gRPC proto surface; per-player autosave unchanged) |
| `World.ts:863-892` reconnect handover hunks | **NO-LANDING-SITE** (architectural divergence row above) |
| `World.ts:2276-2284` wealth dedup re-key | **NO-LANDING-SITE** (dedup never ported — row above) |
| `World.ts:1607-1610` addPlayer; `Npc.ts:67` spawnTriggerPending | **NOT-PORTED** (dead-at-pin rows above) |
| `src/app.ts` (16/19) | ✅ **CLOSED in B6** — NO-OP (worker/exception lifecycle → dskit); `BUILD_STARTUP_UPDATE` NOT-PORTED; `packAll(modelFlags)` → `rev244-b6-packall-modelflags` NO-OP; `createWorker` ×3 NOT-PORTED; `printError` catch NOT-PORTED (B6 correspondence audit) |
| Small entity files (CameraInfo/Entity/LocObjEvent/ModalState/NpcEventRequest/NpcQueueRequest/ObjDelayedRequest/PlayerQueueRequest, 1-2 lines each) + `Zone.ts` list swap + `GameMap.ts` CSV split | **NO-OP** (import moves / Linkable swap / T24 verdicts 6-7) |
| `entity/tracking/SessionLog.ts` (+1) / `WealthEvent.ts` (4/2) | covered by `07e44a61` |

Every hunk of the scope diff maps to a commit or decision above — no unmapped hunks.

**Tracker rows (open work this bundle creates/carries):**

1. **Login rate limiting absent everywhere** until B5 lands the login-server
   replacement (3-in-5s same-account+IP + 45s hop timer, LoginServer.ts:234-269/
   366-379). Accepted dev-branch window (worker-eval §5).
   **✅ CLOSED in B5** (`53715e4d` + `d5240e66` — see §B5 tracker rows).
2. **`world_heartbeat`** producer (World.ts:1252-1275) → B5 (login gRPC proto).
   **✅ CLOSED in B5** as NO-OP — dead-at-pin consumer (§B5 decision row).
3. **Map-delivery + midi + B1 format windows ALL close at B6** — the umbrella's
   post-B2+B3 client smoke is amended to B6 (user decision, spec §User
   decisions); the 244 reference-cache generation (missed B1 de-risk) is now a
   **B6 prerequisite**.
   **✅ CLOSED in B6** — B6 parity test (`pkg/packall/parity_test.go`, `a69634e7`)
   verified byte-identical output vs Server244-ref. Map delivery feeds live
   OnDemand (T19 client smoke gate). Midi window closed by `0f1ea964` (B3,
   already annotated above). B1 format window closed: seqtype marker removed,
   `TestLoadSeqTypes_FromPack` + `TestNewServer_LoadsWordencFilter` un-skipped
   (B6 cleanup commit).
4. **Logger/friends message shapes** → B5/private-sibling (seams compiling,
   adapters in place).
   **✅ CLOSED in B5 for the public repo** (`4e4f8192`/`704dad98`/`1d173abc`;
   proto/events deltas remain private-sibling-owned — §B5 tracker rows).
5. **`messageCount` real query** (Messages.ts) → B5 (proto field exists, wired).
   **✅ CLOSED in B5** (`83a8e6d6`).
6. **ws-ondemand-gate enforcement** needs a WS-origin marker on the world
   client (exception row above) — revisit if/when WS clients matter.

**Gates (2026-06-04):** full `go test ./... -count=1` exit 0;
`CGO_ENABLED=0 go build -trimpath ./...` exit 0; `go vet ./...` clean except
the pre-existing `pkg/util/build` placeholders; `-race` green on
modules/world + modules/ondemand + pkg/cache + pkg/script + pkg/rsbuf +
pkg/zone + pkg/io/protocol/... . Marker audit: 18 `PORTING-EXCEPTION`
mentions (3 new B3 ids: crc-compare ×2, ws-origin ×1, ws-ondemand-gate ×2 +
1 test cross-ref; rev244-b2-midi-window removed; gap-db-datastruct-4 now
closure-notes only).

### B4 — script runtime (2026-06-05)

Scope diff = `git -C ../Engine-TS diff e1dea19f..9aadcec4 -- src/engine/script`
(15 files, +584/−556) plus three B4-assigned externals: the B2-deferred
IF_SETRECOL wire-row removal, the B3-deferred IF_OPENOVERLAY script-op
dispatch, and the world-side `cycleStats`/`lastCycleStats` instrumentation the
new debug ops read (a pre-existing 225-era gap, closed here by user decision).
Spec: [`docs/superpowers/specs/2026-06-04-rev244-b4-script-runtime-design.md`](docs/superpowers/specs/2026-06-04-rev244-b4-script-runtime-design.md).
Plan: [`docs/superpowers/plans/2026-06-04-rev244-b4-script-runtime.md`](docs/superpowers/plans/2026-06-04-rev244-b4-script-runtime.md).
24 commits (spec/plan + 22 implementation/doc commits), `b663bf63..f093d4e6`.

**User decisions (recorded in the spec):** (1) **cycle stats ported fully** —
the 12 new `MAP_LAST*` debug ops are backed by real WorldStat instrumentation
(tick-section stopwatches + bandwidth in/out counters), not stubs, closing a
pre-existing 225-era gap; (2) **renumber-first** — the opcode renumber lands as
one mechanical foundation commit-pair (the B3 pid-rename pattern) before any
behavioral slice, because the compiler name→value map is all-or-nothing.

**Decision rows**

- ⚠ **`PORTING-EXCEPTION (rev244-b4-bwout-reset)` NEW** (markers:
  `modules/world/tick.go:99`, cross-refs `tick.go:272` +
  `world_stats.go:37`) — TS resets `BANDWIDTH_OUT` at World.ts:1111, the head
  of `processClientsOut`, its ONLY write pass, so the stat covers every byte
  written that cycle. goscape emits packets incrementally THROUGHOUT the tick
  (login resync, script-driven sends, relay-action friends/PM packets), so
  resetting at the TS line would silently drop everything written before
  client-out. Reset moved to tick start (`tick.go:109`) to preserve the stat's
  TS-INTENT ("bytes out this cycle") at the cost of the literal reset-line
  position. Intent-over-line.
- ✅ **B2 IF_SETRECOL deferral row CLOSED** (`b7c9d08f`) — script op constant,
  name/pointer rows, `handleIfSetRecol`, the `ActivePlayer.IfSetRecol` seam +
  world impl, AND the wire table row (`OpIfSetRecol`) + name row all removed.
  **Fused-Op nuance:** TS 244 KEEPS the ServerGameProt 103/6 constant
  defined-but-unbound (the encoder/model/repository-binding are deleted);
  goscape's `Op` type fuses constant+encoder, so removing the row is the
  consistent translation — opcode 103 is unassigned in BOTH (no other 244 op
  took it; `prot.go:30` records the gap). `IF_SETRECOL` is gone from 244
  ScriptOpcode.ts.
- ✅ **B2→B3→B4 overlay chain CLOSED** (`0d9f0ad4`) — IF_OPENOVERLAY dispatches
  to B3's `Player.OpenOverlay(com)` via the ActivePlayer seam: raw `popInt`,
  NO `NumberNotNull` check (−1 must pass through to clear), per
  PlayerOps.ts:709-712. Closes the B2 (`0ef495fb` table row + `OpIfOpenOverlay`)
  → B3 (`ebce9706` entity state + per-tick flush) → B4 (script op) chain.
- ✅ **NAI-162-D-STUB-PUSHVARBIT / NAI-162-D-STUB-POPVARBIT CLOSED**
  (`b663bf63`) — 244 comments out the enum entries (ScriptOpcode.ts:18-19);
  `OpPushVarbit`/`OpPopVarbit` + their NAI-162 stubs deleted with a
  TS-deleted-upstream note. (`OpStatTotal`, `OpMapLive`, `OpIfSetRecol` also
  deleted in the same renumber.)
- ℹ **OBJCOUNT naming** (`4268ba95`) — TS `OBJCOUNT` (ServerOps.ts, 1033)
  binds to `OpZoneObjCount` in Go to avoid a collision with the pre-existing
  `OBJ_COUNT`/3503 → `OpObjCount`. Distinct ops, distinct Go names.
- ℹ **Hunt guard-ordering** (`491822b8`, spec-review-caught) — HUNTNEXT /
  NPC_HUNTNEXT drive the iterator's `next()` BEFORE the instanceof/type check
  (TS ServerOps.ts:64-73): an exhausted wrong-type iterator pushes 0, it does
  NOT raise the type-mismatch error. The naïve check-then-drive ordering would
  diverge on exhaustion.
- ℹ **HINT fallout + Self2 observable** (`631737b7` + `1f2a0681`) — HINT_NPC
  pops nid; HINT_PLAYER pops uid via `LookupPlayerByUID`. The `activePlayer2()`
  getter + `requireActivePlayer2` were deleted (sole-caller mirror of TS's
  `activePlayer2` getter deletion). World E2E fixtures had pinned the 225
  contract (5 callers re-pointed; 2 had been silently passing via uid-miss);
  the `Self2`-binding lost its wire observable — coverage note recorded with
  the fixture re-point.
- ℹ **RecipientSession unreachable-`disconnected` adaptation** (`43a0b4dc`) —
  TS computes the recipient session via `isClientConnected ? client.uuid :
  'disconnected'`. goscape's `ActivePlayer.RecipientSession` honesty note
  records that the `'disconnected'` branch is production-unreachable (the
  client is never nilled in goscape's single-Player-type model); the seam
  carries the branch for fidelity but it cannot fire.
- 🚧 **TRADE `recipient_items`/`recipient_value` known-residual** — TS
  populates `recipient_items: toItems` + `recipient_value: toTotal` on the
  TRADE `addWealthEvent` call (InvOps.ts:494-495). goscape's in-memory
  `WealthEvent` (the B4 re-key target — `de628f37`) carries only
  `RecipientID`/`RecipientSession`; the recipient items/value land on the
  SEPARATE telemetry `TradeCompletedEvent` struct as `ItemsReceived`/
  `ValueReceived` (`handlers_inv.go:1793,1795`). This is a pre-existing shape,
  outside the B4 re-key scope — the `WealthEvent.RecipientItems` field exists
  (active.go:43) but is unpopulated on the TRADE path. Recorded, not papered
  over.
- ℹ **Cycle-stats attribution deviations** (`c321e11d` + `aeb70ba7`) —
  (a) TS leaves `processInfo` UNMEASURED (its timing is folded into no stat);
  goscape attributes it to `CLIENT_OUT`, the adjacent phase that consumes its
  rsbuf output, so goscape's CLIENT_OUT reads slightly higher than TS's
  (in-code note at `tick.go:256-260`). (b) `CYCLE` excludes the
  pre-existing-hoisted `processShutdown`/`autosavePlayers` passes (L3/L4 tick
  deviations: TS runs both at cycle END and measures them inside CYCLE,
  goscape hoists both to top-of-body BEFORE the CYCLE stopwatch starts).
  (c) uint16-wrap faithful (TS `Uint16Array` truncation). (d) BANDWIDTH_IN
  counted at the on-tick decode drain — the same delta the lastResponse logic
  reads (TS NetworkPlayer.ts:78-83), keeping the counter tick-goroutine-owned.
- ℹ **TotalNpcs O(n)** (`4268ba95`) — TS `World.getTotalNpcs` returns
  `npcs.count` (O(1), World.ts:1734-1736); goscape has no count field on the
  fixed `[8192]*Npc` array and scans for non-nil slots (O(n)). Acceptable on a
  debug-only count op (`server_varp.go:371`).
- ℹ **NO-OP / already-applied verdict batch** (verified this task; evidence in
  the controller report): RANDOM/RANDOMINC clamp (244 `nextInt(max(0,n))` ≡
  goscape's `n≤0→0`/`n<0→0` — `nextInt(0)` hits JavaRandom's power-of-two
  branch returning 0, `checkIsPositiveInt` rejects only `n<0`); STAT_RANDOM
  `nextInt(256)` ≡ `rand.IntN(256)` (distribution-identical, comment already
  faithful); GETQUEUE/CLEARQUEUE iteration-style only (Go routes through
  QueueCount/UnlinkQueuedScript; B3 T12 pinned re-entry semantics); ScriptFile
  `STANDALONE_BUNDLE` branch NOT-PORTED, platform-inapplicable (B3 taxonomy);
  handler file moves (SPLIT_* ×5 + STRUCT_PARAM → ServerOps, StructOps.ts
  deleted, NPC_HUNT/NPC_HUNTALL → ServerOps) citation-only — re-pointed in
  `f093d4e6`; enum-position moves (AFK_EVENT/GETTIMER/STAT_ADVANCE/TUT_*/
  WALKTRIGGER/STAT/STAT_HEAL/STAT_SUB) covered by the renumber, no citation
  change; InvOps whitespace hunks + DbOps/ScriptRunner/PlayerOps import churn
  one-line NO-OP. World.addPlayer (handoff flag #4) + staffModLevel≥2 (#5)
  verified with no B4-slice consumer — the B3 dead-at-pin rows stand.
- ℹ **B3-shipped, audit-listed (NOT double-applied):** IF_OPENCHAT /
  IF_OPENMAIN_SIDE call-site renames (`d5a70fb1`); PROJANIM_PL `pid` arg
  (`fcc7e212`); `Player.OpenOverlay` + flush (`ebce9706`); `RecipientID` field
  threading into `WealthEventParams` (`07e44a61`).

**Correspondence audit** — every file in the B4 scope diff (+ 3 externals) → commit / decision:

| TS surface (e1dea19f..9aadcec4) | numstat | goscape commit / decision |
|---|---|---|
| `src/engine/script/ScriptOpcode.ts` | +226/−206 | `b663bf63` full renumber (+`e4001b92`, `82020a6a` doc/gofmt sweep); closes NAI-162-D varbit stubs |
| `src/engine/script/ScriptOpcodePointers.ts` | +27/−12 | `b663bf63` (renamed keys + new rows: NPC_HUNTNEXT conditional, LAST_COORD, BUFFER_FULL, IF_OPENOVERLAY) |
| `src/engine/script/ScriptIterators.ts` | 0/−58 | `84b8ea2a` huntIterator unification (only `PlayerHuntAllCommandIterator` deleted; `HuntIterator` etc. survive — handoff correction) |
| `src/engine/script/ScriptState.ts` | +1/−10 | `84b8ea2a` `playerIterator`→`huntIterator` (`PlayerIterator` type survives as the HUNTALL engine) |
| `src/engine/script/ScriptRunner.ts` | +4/−6 | `294f5c24` (unknown-opcode `Unknown opcode <num>`, pid/name in player error log, backtrace `i>0` frame-0 skip — Go shares one impl for TS's two loops) + `c6005b60` (pid attrs on the world-queue player path too; nil-guard) |
| `src/engine/script/ScriptFile.ts` | +6/−1 | **NOT-PORTED** — `STANDALONE_BUNDLE` fileName branch, platform-inapplicable (decision row) |
| `handlers/ServerOps.ts` | +175/−10 | `84b8ea2a`/`491822b8` HUNTALL/HUNTNEXT/NPC_HUNTALL/NPC_HUNTNEXT; `4268ba95` NPCCOUNT/ZONECOUNT/LOCCOUNT/OBJCOUNT; SPLIT_* + STRUCT_PARAM + NPC_HUNT file-move citations (`f093d4e6`) |
| `handlers/DebugOps.ts` | +55/0 | `5cebb3e9` MAP_PRODUCTION + 12 MAP_LAST* (backed by `c321e11d` cycle stats) |
| `handlers/PlayerOps.ts` | +40/−72 | `631737b7` HINT_NPC/HINT_PLAYER; `0d9f0ad4` BUFFER_FULL + IF_OPENOVERLAY; `cb4fab32` MAP_BLOCKED/P_OPOBJ; STAT_RANDOM/GETQUEUE/CLEARQUEUE **NO-OP** (verdict batch); STAT_TOTAL handler deleted (`b663bf63`) |
| `handlers/InvOps.ts` | +35/−31 | `de628f37` untradeable-stop-after-delete ×2 + PVP/STAKE/TRADE wealth re-keys (+`43a0b4dc`, `eae5de71`); whitespace hunks **NO-OP**; TRADE recipient_items residual (row above) |
| `handlers/NpcOps.ts` | +1/−52 | `cb4fab32` NPC_STATHEAL full-heal heroPoints branch removed (`Npc.HeroPointsClear` seam now zero-caller, retained); NPC_HUNT/NPC_HUNTALL moved → ServerOps (covered above) |
| `handlers/DbOps.ts` | +9/−21 | `da896c1a` DB_GETFIELD tuple-index sub-selection removed → pushes full column; import churn **NO-OP** |
| `handlers/NumberOps.ts` | +4/−4 | **NO-OP** — RANDOM/RANDOMINC `nextInt(max(0,n))` ≡ goscape's clamp (verdict batch) |
| `handlers/StringOps.ts` | +1/−51 | SPLIT_* family moved → ServerOps (citation-only, `f093d4e6`); residual StringOps ops unchanged |
| `handlers/StructOps.ts` | 0/−22 | **DELETED upstream** — STRUCT_PARAM moved → ServerOps; Go `handleStructParam` citation re-pointed (`f093d4e6`) |
| **External:** IF_SETRECOL wire-row removal (B2-deferred) | — | `b7c9d08f` (closes B2 deferral row; fused-Op nuance above) |
| **External:** IF_OPENOVERLAY script-op dispatch (B3-deferred) | — | `0d9f0ad4` (closes B2→B3→B4 overlay chain) |
| **External:** `World` cycleStats/lastCycleStats instrumentation (225-era gap) | — | `c321e11d` (+`9a4d9b96` bwout-reset exception, `aeb70ba7` attribution honesty) |

Every hunk of the scope diff (+ the 3 externals) maps to a commit or decision above — no unmapped hunks.

**Tracker rows (open work this bundle creates/carries):**

1. **script.dat opcode-numbering window** — the compiler (`pkg/pack/compiler/
   symbols.go` via `opcode_map.go`) + runtime renumber together, so packed
   `script.dat` opcode numbering shifts. Byte-parity verification rides **B6**
   against the 244 reference cache (extends `rev244-b1-format-window`; B3 user
   decision that ALL windows close at B6).
   **✅ CLOSED in B6** — B6 parity test verified `script.dat` byte-identical vs
   Server244-ref reference (`a69634e7`; convergence commits `fee9d9f1`,
   `effb79f2`, `7bdd56e7`).
2. **Cycle-stats pre-existing gap CLOSED** (user decision) — the 225-era
   WorldStat divergence is closed with real instrumentation; uint16-wrap
   fidelity + the bwout-reset / processInfo-attribution / CYCLE-exclusion
   deviations are recorded (rows above). No further work; tracked as closed.
3. **NPC_FINDNEXT / npc_huntall split** — TS-faithful 225→244 semantic change
   (`84b8ea2a`): NPC_HUNTALL now feeds the unified `huntIterator`, so
   **NPC_FINDNEXT no longer consumes npc_huntall results**. Not a deviation;
   documented here for content authors — any content script pairing
   `npc_huntall` with `npc_findnext` changes behavior at 244. Pinned by the
   hunt-split tests.

**Gates (2026-06-05):** `CGO_ENABLED=0 go build -trimpath ./...` exit 0;
`go vet ./...` exit 1 — ONLY the pre-existing `pkg/util/build` self-assignment
placeholders (B1/B3 precedent); full `go test ./... -count=1 -timeout 20m`
exit 0 (modules/world 145s); `-race` (CGO_ENABLED=1) on
`modules/world` + `pkg/script` + `pkg/pack/...` exit 0 (modules/world 149s).
Marker audit: **21** `PORTING-EXCEPTION` mentions (was 18 at B3); 1 new B4 id
**`rev244-b4-bwout-reset`** with 3 mentions (1 code site `tick.go:99`, 2
cross-refs `tick.go:272` + `world_stats.go:37`). No B4 ids retired.

### B5 — server/login/db (2026-06-05)

Scope diff = `git -C ../Engine-TS diff e1dea19f..9aadcec4 -- src/server/login
src/server/friend src/server/logger src/server/worker prisma` (14 src files +
2 schema.prisma + migrations churn) plus the B3 tracker rows assigned here
(rate-limit replacement, world_heartbeat, logger/friends shapes, messageCount).
Spec: [`docs/superpowers/specs/2026-06-05-rev244-b5-server-login-db-design.md`](docs/superpowers/specs/2026-06-05-rev244-b5-server-login-db-design.md).
Plan: [`docs/superpowers/plans/2026-06-05-rev244-b5-server-login-db.md`](docs/superpowers/plans/2026-06-05-rev244-b5-server-login-db.md).
16 commits, `8fddfb4d..4e4f8192`.

**User decisions (recorded in the spec):** (1) schema delta ports
consumer-backed tables PLUS `account_session`/`wealth_event` as dormant
logger landing sites; website-only models get NOT-PORTED rows; (2)
login-server-7 closes fully with the legacy `account.logout_time` column
dropped; (3) friends goes multi-profile with per-message `profile` fields
(TS-shaped); (4) `world_heartbeat` + `WorldStartupRequest.profile` are
doc-closures.

**Decision rows**

- ✅ **`PORTING-EXCEPTION (login-server-7)` CLOSED** (`8fddfb4d`) — migration
  000005 adds per-profile `account_login.logged_out`/`logout_time`
  (backfilled from `account.logout_time`, which is dropped — closure step v);
  `setLoggedOut` stamps both per (account, profile) (TS LoginServer.ts:484-496);
  the M25 safety reject reads the per-profile column, eliminating the
  multi-profile spurious-reject failure mode. Closure notes in-code at
  db.go's setLoggedOut. Re-login preserves `logged_out`/`logout_time`
  (TS :438-457 writes only logged_in/login_time) — pinned (`d08963c0`).
- ⚠ **`PORTING-EXCEPTION (rev244-b5-startup-profile)` NEW** (marker:
  `modules/login/handler.go` WorldStartup) — TS 244 dropped `profile` from
  the world_startup message (LoginClient.ts:13-27) while LoginServer.ts:160-171
  still filters the account_login reset by the now-undefined value — the
  upstream reset matches nothing at the pin. goscape KEEPS the field and the
  per-profile reset (correct behavior over broken-line fidelity;
  rev244-b3-ws-origin precedent).
- 🚧 **`world_heartbeat` NO-OP, dead-at-pin consumer** — World.ts:1251-1273
  savePlayers posts it; LoginThread.ts:183-185 is `case 'world_heartbeat':
  break;` — the message never reaches the login server (no LoginClient
  method exists). Producer not modeled (B1 DoublyLinkList dead-at-pin
  precedent). Closes B3 tracker row 2. The handoff's "login gRPC proto
  surface" framing was a #177 over-estimate.
- 🚧 **Worker files NOT-PORTED, platform-inapplicable** (formal rows closing
  the worker-eval deferral): `src/util/WorkerFactory.ts` (+11),
  `src/appWorker.ts` (+8), `src/server/worker/WorkerServer.ts` (+50),
  `src/server/worker/WorkerClientSocket.ts` (+24), and the
  `STANDALONE_BUNDLE` branches in LoginThread.ts/FriendThread.ts/
  LoggerThread.ts — browser-bundle mode, architecture-mapped to dskit
  (worker-eval verdict; B3 NOT-PORTED taxonomy).
- 🚧 **Website-only schema models NOT-PORTED** (user decision 1): `newspost`,
  `tag`/`account_tag`, `message_tag`, `mod_action`, `input_report`/
  `input_report_event_raw` re-shape, the `account`
  2FA/email/oauth/notes/password_updated columns, the prisma `session`
  re-shape (goscape's session table already diverged with its own audit
  columns), and the hiscore PK reorder `(profile, account_id, type)`
  (index-order only, no behavior; goscape keeps `(profile, type,
  account_id)`). No goscape consumer for any of these — goscape has no
  website.
- ℹ **`account_session`/`wealth_event` dormant landing tables** (`8fddfb4d`)
  — schema-only (user decision 1), NO Go reader or writer in this public
  repo (the logger sink is slog-only); the private sibling owns consumers.
  The message/dormant tables carry NO FK constraints, mirroring the
  prisma-generated SQL (no `@relation` at the pin — verified against
  migration `20250303210826_message_centre`). The B4 TRADE
  recipient_items known-residual row is unchanged.
- 🚧 **friends `public_chat` account_id resolution NO-LANDING-SITE**
  (`062a3293`) — TS FriendServer.ts:287-305 resolves username→account_id
  against the shared account table; goscape's friends DB is
  username-keyed by design (DB-2 federation, no account table), so the
  username is stored directly. Pre-244 session_uuid rows preserved as
  `public_chat_legacy_225` (two-phase preservation pin `550bade5`).
  **RETIRED (2026-07-06):** DB-2 federation is retired — see the "DB-2
  federation RETIRED" entry in Recent audit history. `public_chat` now
  resolves `username` to `account_id` against the central database's
  shared `account` table (`LogPublicMessage`'s new `accountIDByUsername`
  helper) and writes TS's exact 6-column row shape at this pin
  (`account_id`, `profile`, `world`, `timestamp`, `coord`, `message`); a
  missing account drops the row silently (`errAccountMissing`), matching
  TS's `executeTakeFirstOrThrow` throw + outer try/catch. There is no more
  account_id resolution to land.
- ℹ **FriendServerRepository internals NO-OP/N-A** — the orderBy
  `'f.created', 'asc'` → `'f.created asc'` Kysely-API form change, the
  addFriend select slimming (`account.members` no longer selected), and
  the inline 100-cap all target TS's account-id-keyed repository; goscape's
  username37-keyed repository has no corresponding lines (cap already
  inline as `friendListLimit`). Verified hunk-by-hunk.
  **RETIRED (2026-07-06):** DB-2 federation is retired — see the "DB-2
  federation RETIRED" entry in Recent audit history. The repository is
  now account-id-keyed like TS (owner and target both resolved via the
  shared `account` table), so these lines DO have a corresponding Go
  form — but unlike rev-254/274, this branch's own TS pin (`3c16994c`)
  has no members-aware cap split yet: `friendListLimit` stays a flat
  `100` for both `AddFriend`/`AddIgnore`, matching
  FriendServerRepository.ts:233/268 exactly (no `account.members` read
  anywhere in the TS repository at this pin).
- ℹ **`LoginClient.remaining` drop already-aligned** — goscape never carried
  the field (worker-eval §2); the rest of the LoginClient.ts delta is
  field-order churn (NO-OP).
- ℹ **`TestHandler_WorldConnect_ProfileMismatch` deleted** (`a7234653`) —
  pinned the 225 WORLD_CONNECT profile reject that TS deleted at 244
  (verified: FriendServer.ts:92-103 has no profile comparison at the pin);
  replaced by an any-profile-accepted pin + multi-profile isolation pins
  (hard-rule #2: a test can pin removed behavior).
- ℹ **`friends.node-profile` config field retired** (`a7234653`) — TS 244
  deleted the server-side `profile = Environment.NODE_PROFILE` field; the
  friends server no longer validates a configured profile (the world's
  `world.node-profile` is what it SENDS, unchanged).
- ℹ **Logger seam adaptation scope** (`4e4f8192`) — `report` re-keyed
  session→username + world/profile/timestamp (LoggerClient.ts:48-67);
  `input_track` gains the world/profile envelope (LoggerClient.ts:76-86) —
  its TS `timestamp` param is NOT modeled (goscape's seam has no
  caller-supplied timestamp; the slog record carries its own time).
  `proto/events/v1` message shapes deliberately untouched — the
  telemetry-split posture (dormant seams stay public; the private
  sibling owns message shapes). `session_log`→`account_session` and the
  wealth-event reshape land only as the dormant tables above.
- ℹ **Rate-limit adaptations** (`53715e4d`) — TS's per-socket `uuid`
  becomes goscape's per-attempt sessionUUID (same one-row-per-attempt
  cardinality); TS's `timestamp: toDbDate(nodeTime)` becomes the server
  clock (no world clock on the RPC; both sides of the 5s window use the
  same clock — observable unchanged); TS's `if (account)` guard collapses
  (goscape returns earlier when no account and no auto-register).
- ℹ Pre-existing patterns NOT touched (quality-review verdicts, recorded
  as cleanup-pass candidates, no TS counterpart changed at 244): the
  subscriptions/worldSubscriptions `send` unlock-then-write drop window
  (pre-dates B5, identical shape at the base SHA); admin_bridge
  `context.Background()` posture; parse-failure silent-bypass on
  banned/muted/logout_time timestamp columns (all writers in-package).

**Correspondence audit** — every file in the B5 scope diff → commit / decision:

| TS surface (e1dea19f..9aadcec4) | numstat | goscape commit / decision |
|---|---|---|
| `src/server/login/LoginServer.ts` | +59/−4 | rate limit `53715e4d` (+`6804c746`), hop timer `d5240e66`, messageCount wiring `83a8e6d6` (+`5c05394a`), logged_out stamp `8fddfb4d` (+`d08963c0`) |
| `src/server/login/Messages.ts` | +37 | `83a8e6d6` SQL port (fixture matrix pins the unread semantics) |
| `src/server/login/LoginClient.ts` | 10/9 | world_startup profile drop → rev244-b5-startup-profile exception; `remaining` drop already-aligned; rest field-order churn **NO-OP** |
| `src/server/login/LoginThread.ts` | 27/13 | STANDALONE_BUNDLE **NOT-PORTED**; `world_heartbeat: break` → **NO-OP** row |
| `src/server/login/index.d.ts` | 0/−1 | covered by the `remaining`-drop row |
| `src/server/friend/FriendServer.ts` | 136/101 | multi-profile `a7234653` (+`30d65a1e`), public_chat re-key `062a3293` (+`550bade5`), profile carriage `704dad98`/`1d173abc` |
| `src/server/friend/FriendServerRepository.ts` | 13/13 | **NO-OP/N-A** (username37-keyed repo; verdicts row above) |
| `src/server/friend/FriendThread.ts` | 28/14 | STANDALONE_BUNDLE **NOT-PORTED**; `public_message` username re-key `704dad98`/`1d173abc` |
| `src/server/logger/LoggerClient.ts` | 13/5 | report + input_track seam re-key `4e4f8192` |
| `src/server/logger/LoggerServer.ts` (48/16) + `LoggerThread.ts` (31/17) + `WealthEventType.ts` (1/1) | — | dormant-seam decision row: `account_session`/`wealth_event` tables `8fddfb4d`; consumers private-sibling-owned |
| `src/server/worker/WorkerServer.ts` (+50) + `WorkerClientSocket.ts` (+24) | — | **NOT-PORTED** rows above (with WorkerFactory.ts/appWorker.ts from the B3 surface) |
| `prisma/singleworld/schema.prisma` (214/71) + `prisma/multiworld/schema.prisma` (213/71) + migrations churn | — | consumer-backed + dormant tables `8fddfb4d` (login) / `062a3293` (friends); website-only models **NOT-PORTED** row; multiworld delta observably identical for the ported models (covered-by-singleworld) |
| **External:** login wire mapping (World.ts:1871-1911 reply dispatch) | — | `7eb38361` RATE_LIMITED→16 / HOP_TIMER→9 enum + `loginResultToRS2` |
| **External:** `World.ts:1620-1628` logPublicChat username key + `:677-679` gate | — | `1d173abc` (+`96e5fa60` gofmt) — 225 session gate removed with the re-key |

Every hunk of the scope diff (+ the 2 externals) maps to a commit or decision above — no unmapped hunks.

**Tracker rows (B3 rows closed by this bundle):**

1. **B3 row 1 (login rate limiting absent everywhere) CLOSED** — the 244
   replacement pair shipped: 3-in-5s same-account+IP (`53715e4d`) + 45s hop
   timer (`d5240e66`) over the new `login` attempts table + per-profile
   logged_out columns.
2. **B3 row 2 (world_heartbeat) CLOSED** — NO-OP, dead-at-pin consumer
   (decision row above).
3. **B3 row 4 (logger/friends message shapes) CLOSED for the public repo** —
   report/input_track seam re-keys + public_message re-key shipped;
   `proto/events/v1` deltas remain private-sibling-owned (dormant seams
   stay public and compiling).
4. **B3 row 5 (messageCount real query) CLOSED** — `83a8e6d6`.

**Gates (2026-06-05):** `CGO_ENABLED=0 go build -trimpath ./...` exit 0;
`go vet ./...` — ONLY the pre-existing `pkg/util/build` self-assignment
placeholders (B1/B3/B4 precedent); full `go test ./... -count=1
-timeout 20m` REAL exit 0 (67 packages ok, zero FAIL); `-race`
(CGO_ENABLED=1) on modules/login (9.6s) +
modules/friends (12.7s) + modules/world (148.7s) exit 0. Final
whole-bundle integration review: **READY** (all 7 checks — spec
coverage, SHA-table accuracy, no double-application of B3 surfaces,
fresh-install migrations, no phantom staging, config consistency,
scope-diff coverage). Marker audit: **22** `PORTING-EXCEPTION`
mentions (was 21 at B4); +1 new id `rev244-b5-startup-profile` (1 mention);
`login-server-7` retired (0 mentions; closure notes remain in-code).

### B6 — pack pipeline re-baseline (2026-06-05)

Scope diff = `git -C ../Engine-TS diff e1dea19f..9aadcec4 -- tools/pack src/app.ts`
(all packer tool changes + the top-level orchestration entry point).
Plan: [`docs/superpowers/plans/2026-06-05-rev244-b6-pack-pipeline.md`](docs/superpowers/plans/2026-06-05-rev244-b6-pack-pipeline.md).

**Decision rows**

- 🚧 **`rev244-b6-packall-modelflags` NO-OP boundary** — TS `packAll(modelFlags)`
  out-param is read by NO caller at the pin (`app.ts:28-29`, `DevThread.ts:24-25`,
  `Build.ts:163-166` all discard the returned slice). Go keeps
  `PackAll(srcDir,outDir,dataPackDir,rawDir)` and owns the `[]int` slice
  internally. Closes the B1-deferred DevThread row + B3-deferred `app.ts
  packAll` row. Doc comment in `pkg/packall/packall.go`.
- 🚧 **`updateCompiler()`/BUILD_STARTUP_UPDATE NOT-PORTED** — TS
  `src/app.ts:14-16` downloads the RuneScriptKt JAR via `updateCompiler()`
  when `BUILD_STARTUP_UPDATE` env is set. goscape uses its own native Go
  compiler (`pkg/pack/compiler/`); no JAR download, no env gate needed.
  Architecture-mapped: dskit `--config.file` drives startup behaviour.
- 🚧 **`createWorker()` hunks in app.ts NOT-PORTED** — TS `app.ts:35-37`
  spawns login/friend/logger workers via `WorkerFactory`. goscape uses
  dskit module graph with one binary; these rows close the remaining B3
  app.ts worker-launch hunks (already doc-closed at B5 for WorkerServer /
  WorkerClientSocket).
- 🚧 **`printError` catch blocks NOT-PORTED** — TS `app.ts:27` catches
  `packAll` errors with `printError(err.message)`. Go propagates errors
  via `fmt.Errorf` wraps and the `cmd/goscape-cli` `runPack` function logs
  them via slog + returns exit 1. Architecture-mapped: dskit error
  propagation.
- ⚠ **`PORTING-EXCEPTION (rev244-b6-build-stamp)` NEW** (marker:
  `pkg/packall/packall.go`) — TS writes 4 bytes via `Packet.p4(Date.now()/1000)`
  (signed int32). Go writes `uint32` big-endian. Observable divergence only
  after Unix second overflow of int32 (~2038). Parity-exempt artifact.
- ⚠ **`PORTING-EXCEPTION (rev244-b6-ondemand-zip)` NEW** (markers:
  `pkg/packall/packall.go` x2) — TS uses `fflate.zipSync({level:0})` which
  embeds tool-specific zip headers and timestamps. Go uses `archive/zip`
  with `zip.Store` method and fixed `ModTime=time.Unix(0,0).UTC()` for
  determinism. Entry content is byte-identical; zip container bytes differ.
  Content-level parity.
- ✅ **`rev244-b1-format-window` exception CLOSED** — the seqtype.go
  `PORTING-EXCEPTION (rev244-b1-format-window)` comment replaced with a
  closure note (B6 cleanup commit); `TestLoadSeqTypes_FromPack` and
  `TestNewServer_LoadsWordencFilter` un-skipped and passing green against
  the Server244-ref 244-format reference cache.

**Correspondence audit** — `src/app.ts` B6 scope → commit / decision:

| TS surface (e1dea19f..9aadcec4) | numstat | goscape commit / decision |
|---|---|---|
| `src/app.ts:14-16` BUILD_STARTUP_UPDATE | +3 | **NOT-PORTED** (updateCompiler row above) |
| `src/app.ts:24` `packAll(modelFlags)` | port | `rev244-b6-packall-modelflags` NO-OP doc row |
| `src/app.ts:27` printError catch | +1 | **NOT-PORTED** (printError row above) |
| `src/app.ts:35-37` createWorker x3 | +3 | **NOT-PORTED** (createWorker row above) |
| `tools/pack/PackAll.ts` orchestration | +90 | this commit (`pkg/packall/packall.go`) |
| `tools/pack/PackAll.ts:73-75` build stamp | +3 | `rev244-b6-build-stamp` EXCEPTION |
| `tools/pack/PackAll.ts:77-90` ondemand.zip | +14 | `rev244-b6-ondemand-zip` EXCEPTION |

Marker audit: **22** `PORTING-EXCEPTION` mentions (was 22 at B5); +2 new ids
`rev244-b6-build-stamp` (1 mention) and `rev244-b6-ondemand-zip` (2 mentions);
`rev244-b1-format-window` retired (−1, seqtype.go closure-note replacement,
B6 cleanup commit); net 0 vs B5 actual. Prior B6 audit entry claimed 20 —
corrected here: the actual `grep -rn "PORTING-EXCEPTION (" modules pkg cmd
internal | wc -l` count post-cleanup is **22**.

**Correspondence audit** — `tools/pack/*` B6 scope → commit / decision:

| TS surface (e1dea19f..9aadcec4) | goscape commit / decision |
|---|---|
| `tools/pack/Build.ts` orchestration deltas | `c812b781` (PackAll orchestration); BUILD_STARTUP_UPDATE **NOT-PORTED** row above |
| `tools/pack/Compiler.ts` (deleted at pin) | superseded by native compiler; semantic deltas: `fee9d9f1` (constant case), `8ac35749` (bridge deltas 1-3), `effb79f2` (db_find withCount), `7bdd56e7` (local slot recycling per RuneScriptKt LocalTable) |
| `tools/pack/CompilerSymbols.ts` (new at pin) | `8ac35749` (WriteCompilerSymbols, 32/32 ref-parity) + `0c8a9e0c` (smoke-pack stage) |
| `tools/pack/NameMap.ts` + `tools/pack/Parse.ts` | `481ea70b` (CR normalisation) + `8e0beec0` (pal.png) + `d3cf8ec0` (4-field sprite meta) + `ccf1133a` (citation fixes) |
| `tools/pack/PixPack.ts` | `d3cf8ec0` (4-field sprite meta tolerance) + `ccf1133a` (citation fix) |
| `tools/pack/PackAll.ts` | `c812b781` (orchestration, 15 stages) + `a69634e7` (byte-parity gate) |
| `tools/pack/PackAll.ts:73-75` build stamp | `rev244-b6-build-stamp` EXCEPTION (see decision row) |
| `tools/pack/PackAll.ts:77-90` ondemand.zip | `rev244-b6-ondemand-zip` EXCEPTION (see decision row) |
| `tools/pack/PackFile.ts` registries + name verify | `2cfec7ea` (animset/map/midi registries, universal config-name verification) + `58619dbc` (wire name-verify into live pack path) |
| `tools/pack/chat/pack.ts` | `8e0beec0` (raw wordenc blob replaces four-txt Jagfile) |
| `tools/pack/config/IdkConfig.ts` | `9e3f0d5b` (model/head modelFlags bits) |
| `tools/pack/config/LocConfig.ts` | `9e3f0d5b` (model/origin/offset/scale modelFlags bits) |
| `tools/pack/config/SpotAnimConfig.ts` | `9e3f0d5b` (modelFlags bits) |
| `tools/pack/config/PackShared.ts` (modelFlags plumbing) | `b692e78b` (thread modelFlags through all packXxxConfigs) |
| `tools/pack/config/InvConfig.ts` | `b1d1ce01` (dense stock order, remove sparse-stock 225 pass) |
| `tools/pack/config/NpcConfig.ts` | `b1cb4832` (ambient/contrast/headicon/alwaysontop + model flags) + `658f2f3f` (alwaysontop unconditional emit fix) |
| `tools/pack/config/ObjConfig.ts` | `88a01023` (resize/ambient/contrast + model_index flags) |
| `tools/pack/config/SeqConfig.ts` | `619bd681` (preanim_move/postanim_move/duplicatebehavior) |
| `tools/pack/config/PackShared.ts` (8 CRC verifications) | `c812b781` (eight BuildVerify callbacks wired in pack_configs.go; a mismatch fails the pack by default since the 2026-11 audit) |
| `tools/pack/graphics/pack.ts` | `27cfb146` (per-file gzip model/animset archives, drop 225 jag aggregation) |
| `tools/pack/midi/pack.ts` | `27cfb146` (per-file gzip midi archives, drop 225 jag aggregation) |
| `tools/pack/interface/PackClient.ts` + `PackShared.ts` | `d3cf8ec0` (CRC 316858560, `!layerId`, modelFlags; B1 `e4e881d8` hunks NOT double-applied — pre-244 hunks verified by-SHA) |
| `tools/pack/map/Pack.js` | `a824e218` (maps to gzip + archive 4, level/x/z npc-obj emission, npc-type validation) |
| `tools/pack/map/Worldmap.ts` | `3abb07a9` (packWater retired, underground-pass exception removed, floorcol additions, font members dropped, interleaved jag order) |
| `tools/pack/sound/pack.ts` | `8e0beec0` (+ `ccf1133a` citation fixes; sound CONFIRMED-EXCEPTION documented) |
| `tools/pack/sprites/media.ts` | `8e0beec0` (+ `ccf1133a` citation fix) |
| `tools/pack/sprites/textures.ts` | `8e0beec0` (+ `ccf1133a` citation fix) |
| `tools/pack/sprites/title.ts` | `8e0beec0` (+ `ccf1133a` citation fix) |
| `tools/pack/versionlist/pack.ts` (new at pin) | `0f348913` (new pkg/pack/versionlist, closes B4 script.dat numbering window) |
| **External:** `src/cache/DevThread.ts` | `c812b781` decision row — B1/B3 deferrals CLOSED via `rev244-b6-packall-modelflags` NO-OP boundary; `a977dd5a` flips B1 format window |
| **External:** `src/app.ts` | decision rows above (BUILD_STARTUP_UPDATE / createWorker / printError NOT-PORTED; packAll NO-OP row) |
| **External:** `src/util/RuneScriptCompiler.ts` (new at pin) | **NOT-PORTED** — TS wrapper for RuneScriptKt JAR invocation; goscape uses native Go compiler `pkg/pack/compiler/`; no JAR invocation needed |

Every hunk of the tools/pack scope diff (+ 3 externals) maps to a commit or decision above — no unmapped hunks.

**Gzip parity discovery (2026-06-05):** The B6 reference run revealed that TS's
`node:zlib.gzipSync` (bun 1.2.20) produces byte-identical output to Cloudflare's
zlib fork at commit `886098f3`, not to standard zlib. Go's `compress/gzip` at
default level produces divergent deflate streams. User decision: ship a bit-exact
port of `cf-zlib` deflate level 6 (`cfdeflate.go` / `cftrees.go`) as
`pkg/io/gziputil/`. CompressGz re-routed through `CompressCFGz`. Corpus
verification: 5,626/5,626 files byte-identical. `pkg/io/gziputil/` quality-review
cleanup `79b7bdd8`. REFERENCES.md pin `f43bfe85` on `main`.

**Live smoke record (2026-06-05/06; Client-Java @ pin `01f1608` via
`Server244-ref/javaclient` worktree):** Login, walking, shop/bank interaction,
in-game music, map crossing, NPC kill + despawn + respawn all PASSED. Three live
findings discovered and fixed during the smoke session:

| Finding | Fix SHA | Root cause |
|---|---|---|
| Client login rejected with reply 6 ("RuneScape has been updated!") | `4606660a` | Wire revision constant `225` not updated to `244`; goscape-specific constant with no TS counterpart file — its test pinned the stale value (PORTING-LESSONS §3: a test can pin a bug) |
| No in-game music (every midi_song/midi_jingle no-opped) | `b26d8dd5` | Empty `world.content_path` silently disabled the midi registry load with no log line; warn added + config pointed at pinned 244 content |
| NPC corpses never visually despawned from client view | `973e221b` | `processInfo` NPC compute loop had `if n.dead { continue }` guard preventing `ComputeNpc(active=false)` for dead RESPAWN-lifecycle NPCs; TS `World.ts:1066-1096` iterates dead NPCs deliberately |

**Reference cache:** `ebc46c05` — sha256 manifest (Engine-TS `9aadcec4` + Content
`e5d0282e` + RuneScriptKt-26 jar `38e16e2c`). 2,641 pack files + 32 `.sym` files.

**Byte-parity verdict:** FULL TREE — 2,671/2,671 reference files byte-identical
(acceptance test `pkg/packall/parity_test.go`, env `GOSCAPE_REF244_DIR`; `a69634e7`).
`ondemand.zip` 4,764/4,764 content-identical (container bytes differ per
`rev244-b6-ondemand-zip` EXCEPTION). goscape-extra server/maps csvs documented as
runtime-consumer copies.

**Windows closed by B6:**

1. **B1 format window (`rev244-b1-format-window`)** — `a977dd5a`; seqtype.go
   closure-note replaces the exception comment; `TestLoadSeqTypes_FromPack` and
   `TestNewServer_LoadsWordencFilter` un-skipped, passing green against 244 cache.
2. **B2 map window** — `a977dd5a`; 244 reference cache supplied.
3. **B3 midi window** — `a977dd5a`; 244 reference cache supplied.
4. **B4 script.dat numbering window** — `0f348913` (versionlist closes it) +
   `a977dd5a` confirmation.
5. **B1 DevThread deferral** — `c812b781` via `rev244-b6-packall-modelflags` NO-OP.
6. **B3 `app.ts` packAll row** — same NO-OP boundary.
7. **B3 client-smoke deferral** — live smoke PASSED (see above).
8. **All format windows** — full 244 cache shipped by PackAll.

**Definition-of-done checklist:**

- [x] (a) Correspondence audit — every scope file mapped above (no unmapped hunks)
- [x] (b) Live client smoke — PASSED (Client-Java `01f1608`; login/walk/shop/bank/music/map/npc all green; 3 live findings fixed)
- [x] (c) Byte-parity — FULL TREE 2,671/2,671 reference files identical; ondemand.zip content-identical
- [x] (d) Final gates (2026-06-06): `CGO_ENABLED=0 go build -trimpath ./...` exit 0; `go vet ./...` pre-existing-only (`pkg/util/build` self-assign, B1/B3/B4/B5 precedent); full `go test ./... -count=1 -timeout 20m` exit 0; `-race` (CGO_ENABLED=1) on pack/packall/gziputil/pixpack/script/protocol/world exit 0

### B7 — goscape-cli unpack (2026-06-06)

Scope diff = `git -C ../Engine-TS diff --numstat e1dea19f..9aadcec4 -- tools/unpack`
(31 files, +3,793 — all new at the pin) plus two out-of-slice src/ dependencies
ported on first Go consumption (`src/cache/graphics/Model.ts`, `Pix.ts` —
unchanged across the pin gap, invisible to diff slicing).
Spec: [`docs/superpowers/specs/2026-06-06-rev244-b7-unpack-design.md`](docs/superpowers/specs/2026-06-06-rev244-b7-unpack-design.md).
Plan: [`docs/superpowers/plans/2026-06-06-rev244-b7-unpack.md`](docs/superpowers/plans/2026-06-06-rev244-b7-unpack.md).
46 commits, `bcbeb72a..677da8e6` (+ this audit).

**Verification method — TS-output byte parity.** Each in-scope TS entrypoint
was run AT THE PIN (bun, Server244-ref/engine) against a scratch copy of the
pinned Content tree + the B6 byte-parity client cache copied to `data/unpack`;
the resulting changed-sets (sha256), positive write-sets (mtime-marker), and
normalized stdout were committed as per-family manifests
(`pkg/unpack/testdata/ref244/`, `bcbeb72a`). Every Go family carries an
env-gated parity test (`GOSCAPE_REF244_DIR`) replaying identical inputs through
the shared `pkg/unpack/unpacktest` harness — ALL 16 GREEN. Notable inputs
finding: `maps/ignore.csv` is MISSING at the Content pin, so the `worldmap.jag`
unpack input was generated at the pin via `tools/pack/map/Worldmap.ts` with an
empty `ignore.csv` shim (provenance immaterial to unpack parity — both sides
consume the same jag). TS-Logger stdout timestamps are normalized away
(`STDOUT-NORM`); stderr (console.time timings, console.error diagnostics) is
not a parity channel.

**Gates (2026-06-06):** `CGO_ENABLED=0 go build -trimpath ./...` exit 0;
`go vet ./...` pre-existing-only (`pkg/util/build` self-assign); full
`go test ./... -count=1` exit 0; `-race` (CGO_ENABLED=1) on
pkg/unpack/cmd/goscape-cli/filestream/objtype exit 0; env-gated parity:
all 16 unpack families + the B6 `pkg/packall` full-tree pack gate + the
gziputil corpus exit 0 (B7 did not disturb B6 parity).

#### B7 decision rows

| Decision ID | Description | Commit |
|---|---|---|
| `rev244-b7-png-bytes` | Jimp-vs-image/png encoder byte divergence — parity is decoded-pixel-level. The `unpacktest` harness pixel-compares `.png` files (manifest-side AND result-side extras) against the `<family>.post` reference snapshot instead of sha equality. Marker at the `pkg/unpack/internal/pix` PNG write site. | `f5f6667c` |
| `rev244-b7-synth-curation` | **NOT-PORTED ×6:** `sound/{Generate,Match,Reorganize,RenameFile,PrintDirectory,PrintOrderDirectory}.ts` (~267 lines) — one-off dev-machine curation utilities depending on artifacts goscape does not have (`Generate` shells out to `java -cp data/pack/rs2client.jar jagex2.client.SoundSynth` over a `data/pack/377-synth` dump; the rest read/curate a hand-made `data/pack/synths.json`). Same closure shape as B1's `DoublyLinkList` row. Revisit only if those artifacts enter the tree. | spec §Scope (user-approved) |
| `rev244-b7-pix-encode-half` | Pix.ts `packHeader`/`pack` (sprite ENCODE) intentionally unported — `pkg/pack/sprites` owns encoding (YAGNI; documented in `pkg/unpack/internal/pix/doc.go`, with the dropped `unpackJagToPng` explicit-dims / `preferHorizontal=false` dead branches). | `7ce5d54c` |
| `rev244-b7-sound-keepnames` | sound `Wave.unpack` keepNames=false branch (CRC pre-scan + reuse path, TS ~27-38/60-78) unported — unreachable from the entrypoint (default `keepNames=true`); documented in `pkg/unpack/sound/sound.go`. | `abd2a247` |

**Correspondence audit** — every B7-scope file → Go commit / decision:

| TS file (e1dea19f..9aadcec4) | lines | goscape commit / decision |
|---|---|---|
| `tools/unpack/checksum.ts` | +18 | `2a2aa92f` pkg/unpack/checksum |
| `tools/unpack/config/Common.ts` | +3 | `5031dd67` ConfigIdx |
| `tools/unpack/config/Compare.ts` | +69 | `2a2aa92f` config.Compare |
| `tools/unpack/config/FloConfig.ts` | +47 | `5031dd67` |
| `tools/unpack/config/IdkConfig.ts` | +149 | `3106b0b2` |
| `tools/unpack/config/LocConfig.ts` | +330 | `3106b0b2` (+ `726bd71c` active gbool fix, `2792322b` review fixes) |
| `tools/unpack/config/NpcConfig.ts` | +188 | `3106b0b2` |
| `tools/unpack/config/ObjConfig.ts` | +258 | `3106b0b2` |
| `tools/unpack/config/SeqConfig.ts` | +138 | `5031dd67` (+ `66b3c782` notes) |
| `tools/unpack/config/SpotAnimConfig.ts` | +142 | `3106b0b2` |
| `tools/unpack/config/Unpack.ts` | +368 | `5031dd67` (readConfigIdx) + `6c5ebdb5` (driver/names/reorder/merge/locmodels; + `acb15df9` review fixes) |
| `tools/unpack/config/VarpConfig.ts` | +33 | `5031dd67` |
| `tools/unpack/graphics/UnpackAnims.ts` | +117 | `4ea12286` (+ `9989046e` review fixes) |
| `tools/unpack/graphics/UnpackModels.ts` | +57 | `4ea12286` |
| `tools/unpack/interface/Unpack.ts` | +875 | `13e53d60` (binary decode) + `cc1426d8` (naming/.if export; + `006a6c10`/`be6e36ad` review fixes) |
| `tools/unpack/map/Unpack.ts` | +264 | `07c5e205` (+ `478b06e4` shared-harness parity test) |
| `tools/unpack/midi/Unpack.ts` | +43 | `dd618b46` |
| `tools/unpack/sound/Generate.ts` | +24 | **NOT-PORTED** (`rev244-b7-synth-curation`) |
| `tools/unpack/sound/Match.ts` | +99 | **NOT-PORTED** (`rev244-b7-synth-curation`) |
| `tools/unpack/sound/PrintDirectory.ts` | +30 | **NOT-PORTED** (`rev244-b7-synth-curation`) |
| `tools/unpack/sound/PrintOrderDirectory.ts` | +44 | **NOT-PORTED** (`rev244-b7-synth-curation`) |
| `tools/unpack/sound/RenameFile.ts` | +26 | **NOT-PORTED** (`rev244-b7-synth-curation`) |
| `tools/unpack/sound/Reorganize.ts` | +44 | **NOT-PORTED** (`rev244-b7-synth-curation`) |
| `tools/unpack/sound/Unpack.ts` | +230 | `abd2a247` (+ `c2581295` first-wins lookup) |
| `tools/unpack/sprite/media.ts` | +17 | `f5f6667c` |
| `tools/unpack/sprite/textures.ts` | +19 | `f5f6667c` |
| `tools/unpack/sprite/title.ts` | +39 | `f5f6667c` |
| `tools/unpack/versionlist/anim_index.ts` | +13 | `dd618b46` |
| `tools/unpack/versionlist/midi_index.ts` | +14 | `dd618b46` |
| `tools/unpack/versionlist/model_index.ts` | +62 | `dd618b46` (+ `f26df389` close-error fix) |
| `tools/unpack/worldmap/Unpack.ts` | +33 | `f955613d` (+ `da5d70ca` test cleanup) |
| `src/cache/graphics/Model.ts` | (dep) | `9020486e` pkg/unpack/internal/model (+ `e762a947` review fixes) — first Go consumer |
| `src/cache/graphics/Pix.ts` | (dep) | `7ce5d54c` pkg/unpack/internal/pix (+ `e67b9ea9`/`8d711f52`/`cee67343` — sheet-failure path, errorf threading, degenerate-data TS-equivalence) — first Go consumer; encode half `rev244-b7-pix-encode-half` |

Supporting infrastructure (no TS counterpart): parity manifests `bcbeb72a`;
`pkg/unpack/unpacktest` harness `9d87daa5`+`bf5ec7eb`+`6d87932e`+`d14a82c8`
(+spaced-path fix in `dd618b46`, png changed-set exemption in `f5f6667c`);
`cmd_unpack.go` CLI verb `f21fb0e0`+`2ff21fff` (every family wired —
call-site rule satisfied). Two shared-file changes rode along: `pkg/io/filestream`
decompress now decodes exactly one gzip member (`20b61dc5`, supersedes
`6c5ebdb5`'s broad tolerance — versioned cache entries are a complete member +
2-byte version trailer; node `gunzipSync` ignores trailing garbage =
`Multistream(false)`); `pkg/objtype/flotype.go` gained RGB/Texture/Overlay/
Occlude decode (additive, TS FloType.ts-faithful defaults, `f955613d`).

Every file of the B7 scope maps to a commit or decision row above — no
unmapped hunks.

#### rev-244 umbrella close-out (2026-06-06)

B7 was the LAST bundle. With it, every umbrella definition-of-done item
(spec `docs/superpowers/specs/2026-06-03-rev244-port-design.md`) is met:

- [x] (a) Change-for-change correspondence — per-bundle audit trails B1..B7
  above cover the full cross-pin diff `e1dea19f..9aadcec4`; B7 closes the
  final surface (`tools/unpack`).
- [x] (b) Live 244-client smoke — PASSED at B6.
- [x] (c) Pack byte-parity — FULL TREE at B6; re-verified green after B7.
- [x] (d) Suite green incl. `-race` — B7 final gates above.
- [x] Scope decisions: `tools/unpack` → `goscape-cli unpack` (B7); worker
  evaluation delivered (B5 early deliverable); B7 final integration review:
  READY.

**The rev-244 port is COMPLETE.** Non-blocking residuals carried forward
(not bundle work): `config.yaml` hardcodes the absolute Server244-ref
content path (B6 live-smoke local override); `TestDecodeRealCacheBlob`
Arc-26 residual decoder bug in `pkg/script/file.go` (B7's unpack scope never
reads script blobs — unchanged); `ValidateConfigPackNames` multi-orphan
error is map-iteration-ordered (T4-era minor).

---

## rev-245.2 audit trail (2026-06-10)

Spec `docs/superpowers/specs/2026-06-09-rev245.2-port-design.md` (`e2268540`),
plan `docs/superpowers/plans/2026-06-09-rev245.2-port.md` (`1da4150d`). Work
list = the net cross-pin diff `git -C Engine-TS diff 9aadcec4..3c16994c`
(26 files, +246/−178; the upstream `245.2` branch diverged from the `244`
lineage at merge-base `4095da3b` and cherry-picks cancel). Pins in
`main:REFERENCES.md` §rev-245.2. No toolchain swap: RuneScriptKt-26,
`@2004scape/rsbuf ^244.1.0`, rsmod-pathfinder unchanged.

### Correspondence table (TS surface → Go commit)

| TS @3c16994c | Go |
|---|---|
| `ClientGameProt.ts` full opcode renumber (76 entries, sizes unchanged) | `c3c80e09` — `pkg/io/protocol/game/client` (mechanically verified 76/76 by review) |
| `ServerGameProt.ts` + `ServerGameZoneProt.ts` renumber (68 entries incl. NEW IF_SETSCROLLPOS=226/4) | `f8ae9d23` — `pkg/io/protocol/game/server` + AllOps count guard (68/68 verified); **zone-nested fork in `pkg/rsbuf` missed, caught by the live smoke → `e89f62fb`** (see Live-smoke finds) |
| `IfSetScrollPos.ts` model + `IfSetScrollPosEncoder.ts` (p2 com, p2 y) + repository bind | `f8ae9d23` (wire op) + `b0991f73` (`Player.IfSetScrollPos` emitter + ActivePlayer interface; goscape shape = Op table + player method, no model/encoder files) |
| `ScriptOpcode.ts` IF_SETSCROLLPOS=2131 insert (four varargs shift to 2132–2135; NPC section anchored at 2500) + `ScriptOpcodePointers.ts` + `PlayerOps.ts:751-757` handler | `090fa48e` — all six wiring sites; pin regen `opcode_map_245_pin_test.go` 413→414 entries (exactly +1, mechanically diffed) |
| `Environment.ts` ENGINE_REVISION 245 | `6d53f6b1` — `revision.Expected = 245` (repo-wide old-value grep clean) |
| `LoginServer.ts` updateHiscores banned_until gate REMOVED (245.2 lacks 244-only `ccc263c7`) | `e7af19cf` — gate out of `modules/login/hiscore.go`; pinning test flipped to the new contract |
| `FriendServerRepository.ts:83` staff threshold `>0` | `5d197288` — `isStaffLocked`; pinning test updated (staffLvl 1 now staff) |
| `Component.ts` swappable + activeOverColour decode | `3f6bc599` — `pkg/objtype/componenttype.go` (synthetic fixtures widened, tail-shift guards) |
| `LocType.ts` code 74 breakroutefinding | `3f6bc599` — `pkg/objtype/loctype.go` |
| `tools/pack/interface/PackShared.ts:444,498` + `PackClient.ts:19` CRC 587792799 | `6c1d069d` — packer emission + CRC (absent-key parity verified via the JS NaN-chain: parseInt(undefined)→NaN→p4 writes 0 = Go atoiOr0) |
| `tools/pack/config/LocConfig.ts` breakroutefinding key + code 74 | `e4ce1810` |
| `tools/pack/config/PackShared.ts` 7 config CRCs (idk UNCHANGED) + `tools/pack/sound/pack.ts` CRC | `f9b7080f` (sound returns to the pre-244 value — content moved back; deliberate) |
| `tools/unpack/interface/Unpack.ts` swappable/activeOverColour decode + swappable/activeovercolour/trans emission | `27eb2910` — `pkg/unpack/clientinterface` (ordering gate: trans between height and overlayer) |
| `tools/unpack/config/LocConfig.ts:293-294` code 74 + `Unpack.ts` `unpackConfigs('245')` | `6d46dcac` — unpack loc branch + cli `-revision` default 245 |
| `README.md`, `bun.lock`, `public/client/*.js` (webclient bundles) | NOT-PORTED — no Go surface; goscape serves no TS webclient. The "Build version" commit `6b8e444f` (src/web.ts + PackAll.ts) is NOT in the net cross-pin diff — both branches received it via the sync cherry-picks, so it was rev-244's surface (verified: `git diff 9aadcec4..3c16994c -- src/web.ts tools/pack/PackAll.ts` is empty) |

### Re-baselined verification gates

- **Pack byte-parity (definition-of-done (c)):** 245.2 reference cache
  generated from the pinned toolchain (bun, jar sha = §rev-244 pin,
  BUILD_VERIFY=true, content tree clean after run). Full-tree parity GREEN
  on the first run — 2,755/2,755 files + 4,942/4,942 `ondemand.zip` entries
  (`c77b8e0b`; manifests independently re-derived by review, all 8 gate
  failure modes live-verified non-vacuous; exemption allowlist unchanged).
  gzip corpus 5,832/5,832 (cf-zlib port holds); compiler symbols 32/32
  (`8b893684`). Env renamed `GOSCAPE_REF244_DIR` → `GOSCAPE_REF245_DIR`;
  pinned worktrees `Server245.2-ref/{engine,content,javaclient}`.
- **Unpack parity (d):** all 16 family manifests regenerated at the pin via
  the B7 procedure (`d9cb4fd5`); 16/16 GREEN, 295 PASS / 0 SKIP with the env
  set; anti-circularity verified (manifest shas trace to the TS bun-run
  trees); worldmap ran VANILLA (`maps/ignore.csv` exists at Content
  `cbcfe670` — the 244 empty-shim retired); zero Go-side fixes needed.
  Reference-cache integrity re-verified after the unpack runs.
- **Suite (e):** build/vet/full suite/`-race` green at every phase gate and
  at close-out. (`ada92047` removed pre-existing vacuous ldflags
  self-assignments that go1.26 vet flags — unblocked the vet gate.)

### Live 245.2 client smoke (b) — PASSED 2026-06-10

Client-Java `176a85f7` (clientversion 245): login, walk, shop/bank, music,
map-square hop, NPC kill/despawn/respawn, doors, dropped items — all green.
Two real finds, both fixed same-session:

1. **`f4334477`** — login PANIC with a rev-244-era save: `LoadSave` resized
   `p.varps` to the SAVE's varp count, clobbering the registry-sized
   `initPlayerVarps` allocation; the post-login varp resync indexed out of
   range (302-varp save vs 305-config registry). TS allocates once,
   registry-sized (Player.ts:423), and PlayerLoading only overlays
   (OOB writes are silent no-ops). Latent since the playerloading port —
   fatal the first time the registry grows across a revision boundary.
   Pinned both directions.
2. **`e89f62fb`** — doors didn't visibly open/close until a level change:
   `pkg/rsbuf`'s ZoneOp* constants are a goscape-local fork of the
   ServerGameZoneProt table and still carried 244 bytes — every nested zone
   delta was undecodable by the 245.2 client. The dedicated consistency
   test (`TestZoneOpConsistency244`) compared the constants against its own
   literal copies "to avoid a dependency edge" and was blind by
   construction; rewritten to compare directly against the
   `gameserver.Op*` vars (test-only import).

Adjudicated AUTHENTIC (no goscape action): backspace key-repeat behavior
(client-side; both reference clients accept OS key-repeats — delivery rate
is an OS matter) and death-sound timing (the only death audio is the
`death2` jingle, scripted by `death.rs2` on the same tick as the respawn
teleport — identical by construction in TS).

**Pre-existing find documented as follow-up (NOT fixed, not 245.2 scope):**
Hans's patrol stall + position reset = the collision-follow gap — TS
`PathingEntity.refreshZonePresence` (PathingEntity.ts:163-188) moves
NPC/player block flags on every step/teleport; goscape freezes them at
spawn/login (`zone_refresh.go` swaps zone membership only). Hans spawns on
his own patrol1 point, blocks himself, and hits the 30-tick patrol
force-teleport every lap. Dates to the rev-225-era NAI-28 port; Arc-27
`world-ops-2` fixed only the logout edge of this family.

### rev-245.2 umbrella close-out (2026-06-10)

- [x] (a) Change-for-change correspondence — table above covers the full
  net cross-pin diff `9aadcec4..3c16994c`.
- [x] (b) Live 245.2-client smoke — PASSED (incl. doors/items re-test after
  the zone-opcode fix).
- [x] (c) Pack byte-parity — FULL TREE, first-run green; re-verified after
  the unpack manifest regeneration.
- [x] (d) Unpack parity — 16/16 manifests at the pin.
- [x] (e) Suite green incl. `-race`.

**The rev-245.2 port is COMPLETE.** Residuals carried forward: none — the
last one (`ValidateConfigPackNames` multi-orphan map-order) was fixed
post-close-out (see below). The rev-244 residual "config.yaml hardcodes
the Server244-ref path" now points at Server245.2-ref (same shape, new
target).

**Residual FIXED (2026-06-10, post-close-out):** `ValidateConfigPackNames`
multi-orphan reporting is now deterministic — names are checked in
ascending-id order (TS iterates pack.names, a JS Set in .pack-file line
order, id-ascending for the machine-written packs; Go's map range was
random). Pinned by TestValidateConfigPackNames_MultiOrphanDeterministic
(orphan ids chosen to distinguish id-order from name-sorting).

**Residual FIXED (2026-06-10, post-close-out):** the collision-follow gap
(Hans patrol stall + force-teleport) — `77a6b5dc` ports TS
`PathingEntity.refreshZonePresence` (PathingEntity.ts:163-188 @3c16994c)
into both entity forks: `refreshPlayerZonePresence`/`refreshNpcZonePresence`
move the blockWalk-keyed collision footprint (NPC → npc flags; ALL → npc +
player flags; width-sized) on every step and teleport, ahead of the
zone-membership swap. Spawn/despawn/login/logout seeds verified balanced;
the NPC respawn path deliberately stays zone-only (addNpc re-seeds; a
presence-move would phantom-remove at the death tile). Notable contract
pinned along the way: TS has NO login-time player collision seed — the flag
materialises on the first move and logout removes unconditionally (bitflag
semantics; goscape mirrors exactly). 9 new pin tests incl. the Hans shape
(NPC walks back onto its former spawn tile, no teleport). Pre-existing
TeleJump lastStep deviation noted in-code, unchanged.

**Residual RETIRED (2026-06-10, post-close-out):** `TestDecodeRealCacheBlob`
"bad trailer position" was a PHANTOM — the bug was in the TEST's idx walk
(8-byte idx header assumed; idx has 4, only dat has 8 → Frankenblob sliced
across two scripts, which `Decode` correctly rejected), fixed at `0a068e40`
(2026-05-22) but never retired from the Arc-26 memo / rev-244 close-out,
which mis-classified it as a `pkg/script/file.go` decoder bug. Re-verified
exhaustively: 32,826 blobs across four era-caches (Server225_2 Arc-26-era
artifact, 244 reference, 245.2 reference, current local) all decode with
byte-exact dat consumption; the decoder is unchanged since its initial port
and was never wrong; production `Provider.Load` always used the correct
offsets. The test is upgraded from first-blob-only to an all-blobs sweep
with a full-consumption assertion so a walk misalignment can never again
masquerade as a decoder bug.

---

## 2026-11 TS-parity audit (rev-245.2)

A fresh line-by-line audit of this branch against Engine-TS `3c16994c`, run in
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
  `pkg/rsbuf` is now checked byte-for-byte against the published 244.1.0
  wasm build (the version this pin's lockfile resolves) over about ten
  thousand generated packets (`pkg/rsbuf/testdata/tsparity`). NPC ids are 13
  bits wide here (terminator 8191).
- **The pack pipeline.** The TS number grammar, `'ascii'` reads,
  straight-alpha sprites and id-line validation. This pin compiles scripts
  with the RuneScriptKt jar (release 26), which was run as the oracle for
  the compiler fixes (`case null`, malformed scripts, unknown type names).
  The full-tree parity gate is green again (scripts are compared
  structurally, since their recorded source path depends on where the tree
  was built).

### Second pass (2026-11-26)

The first pass ended with a list of open questions. The owner decided them
— match TS wherever it is TS's behaviour — and the later commits in the
table below carry those decisions out.

- **Build verification fails the pack, as in TS.** `BUILD_VERIFY`,
  `BUILD_VERIFY_FOLDER` and `BUILD_VERIFY_PACK` (all default true,
  `Environment.ts`) are ported with the checks and the error texts of this
  pin's `tools/pack`: a client config, the interface archive or the sound
  archive that does not match its pinned checksum (`.if` and `.synth`,
  checked on the data before it is wrapped; this pin has no title, texture
  or wordenc check), a transmitted config without a pack id, a pack line
  without a config in any family, a script / config / interface outside its
  directory, a `texture.pack` name without a file. This reverses
  `pack-media-compiler-12` and `-13`, which had kept the interface and
  sound mismatches a warning. The switches are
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
- **The login pid window.** `World.getNextPid` follows JS `parseInt` and
  `%` on the address part and uses `octets[3]`, and a login whose socket
  has already closed takes the no-address path (`isClientConnected`). A
  part that parses negative — reachable through a forwarded WebSocket
  address such as `10.0.0.-5` — used to index the player list at a negative
  index and panic on the tick goroutine; TS reads `undefined` there and
  falls back to round-robin. (This pin has no `playerLoop`; it is the
  counterpart of rev-274's player-loop key fix.)
- **An `obj.pack` id with no config stops the pack.** At this pin TS's obj
  packer reads the config unguarded (`ObjConfig.ts:222-227`), so a stale
  `obj.pack` line or a gap in the ids throws and the pack exits 1; later
  pins guard it. goscape packed an empty entry. Only reachable with build
  verification off (with it on, the orphan-line check comes first).
- **Not back-ported:** rev-274's one-line sprite `.opt` sidecar.
  `Pix.unpackFull` at this pin still writes the long form, and this pin's
  packer reads it.
- **Removed:** the eager `rsbuf.Renderer`, which had no TS counterpart and
  which nothing on the wire read after the per-observer encoder landed
  (48 PLAYER_INFO / NPC_INFO payloads compared before and after).
- **Test health.** The whole suite runs clean under the race detector; the
  reference-gated suites (`GOSCAPE_REF245_DIR`) are green, including the
  rat-loot cascade test that had been red since the script logger was split
  out; three tests that failed now and then no longer do: the two
  pool-reuse tests under `-race`, and the smoke-pack identical-run test —
  the pack writes the build time into `server/build`, as TS does, so two
  identical packs differ whenever a second ticks over between them, and
  smoke-pack no longer diffs that file.

#### Possible upstream bugs, reproduced as they are

Found while running the TS for the private-obj work. goscape matches each;
they are listed so that a later reader does not "fix" one by accident.

1. `Obj.isValid` gates the receiver check on `reveal > -1` (`Obj.ts:53`). An
   untradeable private obj whose reveal countdown has run out keeps its
   receiver but passes `isValid` for anyone, so `OBJ_TAKEITEM` /
   `OBJ_COUNT` succeed for whoever holds it as `active_obj` (`getObj`
   still hides it).
2. `OBJ_FINDALLZONE` / `OBJ_FINDNEXT` and the hunt ignore receivers
   (`ScriptIterators.ts:122, 342`), and `OBJ_DEL` checks nothing
   (`ObjOps.ts:112-119`), so a script can get hold of and delete someone
   else's private obj.
3. `hash64 &&` in `Obj.isValid` lets a player whose hash64 is `0n` through
   the private gate.
4. Dropping onto one's own private pile replaces the pile's despawn timer
   but not its reveal countdown (`World.ts:1490-1501`), so late additions
   go public early.
5. At this pin only: `writeFullFollows` skips an obj on `lastLifecycleTick`
   (`Zone.ts:137`), so a player whose zone is replayed on the tick a pile is
   revealed is sent the pile by the replay and again by OBJ_REVEAL. Later
   TS has `Zone.updatedThisTick` for this; it does not exist at this pin.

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
  receives. At this pin Engine-TS runs under bun from a private directory of
  symlinks. Sixteen of the seventeen scenarios — new login, relog, walking
  and running, a drop seen by a second client, a private drop across a
  relog, disconnect / reconnect / forced logout, bank and dialogue, a
  spawned fight, combat with a static npc to its kill, a taken drop and its
  respawn, a shop, real-client-shaped traffic, trade, follow, death, chat,
  bursts above the per-tick packet limits — are byte-identical on every
  connection and every tick, the tick a socket closes on included, with the
  same number of random draws on every tick; the seventeenth,
  `linger-overlap`, is `DEVIATION C01-D2`. The driver routes its clicks over
  a client map that carries the locs' collision, as a real client's does.
  This is the first whole-server check of this branch. Found by it and
  fixed: the input-tracking jitter is drawn when the login is answered, not
  inside the login pass; `RANDOM`, `RANDOMINC` and `STAT_RANDOM` draw from
  the `java.util.Random` port TS uses at this pin (`RANDOMINC` of 2147483647
  aborts the script, as TS throws); a socket the server closes stays open
  for 1000 ms, as `TcpClientSocket.close()` does at this pin — data or the
  peer's close in that second ends it, a refused login waits the same
  second, and an opcode no login starts with ends the socket at once
  (`client.terminate()`); the five timings were measured on both servers.
  Carried from rev-274 and confirmed here: the world queue has the LinkList
  cursor semantics; a player has no orientation until their first focus
  (the wire effect was established with this pin's rsbuf wasm); the friend
  and ignore lists are re-sent after a reconnect; opening a modal over
  another writes `IF_CLOSE` at once per displaced slot; after a reconnect
  the player's socket closing again goes unnoticed, as in TS.
- **Per-tick packet limits (`U08-D1`, closed).** Every incoming-packet
  handler reports TS's boolean (re-made at this pin, the expected
  accounting generated from this pin's own read loop) and the three limits
  are charged as
  `NetworkPlayer.read()` charges them. With it: `::cheat` arguments split as
  TS splits them, a protocol error ending the tick's reading only, a short
  `MOVE_MINIMAPCLICK`, debugproc `INT` / `COORD` / char parameters,
  `::setstat` / `::advancestat`, Latin-1 lowercasing of a cheat.
- **The candidates are closed.** `OBJ_TAKEITEM` calls the bare `invAdd`
  (all-or-nothing at this pin); the npc hunt's `check_inv` reads the
  inventory through `getInventory`; the var-name conflict check runs after
  the pack indexes are revalidated; a param with no type opcode is an int;
  the id=name pack readers split a line as TS does; `goscape-cli compile`
  runs the pack's compile (compared with the jar's output); a throw inside
  the compiler or the rebuild pack is an error, not a panic; the compiler
  follows a symlinked source root and symlinks inside the tree, as the jar
  does. `node_max_npcs` now sizes the npc list and `enable_tcp_server`,
  which TS has no counterpart for, is removed.
- **Build verification, run beside the TS packer.** Three differences found
  on rev-244 by running its packer hold here and were confirmed by running
  this pin's `Build.ts` over small trees: a config pack index is rewritten
  whenever TS saves it, the script index is rewritten on every pack, and
  the pack indexes are revalidated before the cache is opened, so a pack
  that fails verification writes nothing. The symbol generator reads a pack
  file as TS's `loadPack` does (run over crafted pack files).
- **Every RuneScript command handler, run against TS.** All 15 handler files
  of this pin's `engine/script/handlers/` (361 opcodes) were called on a
  real `ScriptState` over generated inputs (about 25,000 calls) and the
  results are replayed against the Go handlers
  (`pkg/script/testdata/ts245gen`, the `*_vectors_test.go` files). Reachable
  from compiled scripts and fixed: `INVPOW` rounding,
  `STRING_INDEXOF_CHAR` with a char code above 255, the `SPLIT_*` commands
  past the last page, `DB_GETFIELD` / `DB_GETFIELDCOUNT` with a bad index
  (a Go panic before), queue and timer commands naming a script that does
  not exist, `STAT_ADVANCE` with negative xp, `SETIDKIT` of the other gender
  (a Go panic before), `.p_opnpc`'s operand, `.npc_heropoints`' entry test
  (TS tests the primary npc), the unsigned wrap of player and
  npc levels, an npc named with the empty string, script arrays
  (unimplemented in TS; goscape ran them). At this pin most player / npc /
  loc / inv commands are wrapped in `checkedHandler`, which tests the
  pointer before the pops, so this branch's entry-time order was right and
  rev-274's reordering was NOT carried over; the handlers TS does not wrap
  read their pointer where TS reads it, and the var opcodes validate their
  var id (`NAI-121-D3` is retired).
- **The script compiler, run against the pinned jar.** Both compilers were
  run over 8,544 generated sources — literals in every radix and size under
  every hint, switch keys, names shared by several symbol types, interface
  and component names, every type name in every position, strings, syntax
  errors — and compared by verdict, by every diagnostic's line, column and
  text, by the text of a throw and by the compiled scripts; 1,908
  differed. A name shared by several symbol types resolves in the order the
  types were loaded (goscape sorted them: `shark` was the obj, the jar
  takes the npc); only an `a:b` name is a `component` symbol (goscape
  handed every `interface.pack` entry over as one); an integer literal is
  always an `int` and a boolean literal a `boolean`, a decimal literal out
  of range stops the compiler, a hex literal is cut to 32 bits, there is no
  binary literal, and a coord's map-square bits are masked with the local
  ones; a config name is looked up as written
  (`NAI-205-D-NORMALIZE-UNICODE-SUBSET` and `NAI-206-D-BOOL-HINT-FIELD` are
  retired); the type names and the game-variable types are the jar's; a
  type code past ASCII is written as its character (`dbrow` 208, `mesanim`
  193 — goscape wrote the UTF-8 lead byte); what the jar's code generator
  and writer throw, goscape fails with in the jar's words; a param command
  whose param does not resolve reports the second diagnostic; a string is
  written one byte per UTF-16 unit; an unterminated string and a number
  after `$`, `%` or `^` are reported where the jar reports them. An identifier
  where a string is expected is its symbol, and the "null" pushed for a
  string-typed null has no source line.
  A last set of 416 probes (152 differed) settled the header parenthesis
  rule, character columns and char literals, the three string escapes, when
  `name*(…)` is a star command, the unhinted key of an enum whose input
  type names no type, `type<any>`, the first-pass report of a
  `switch_<name>` over no type, that the jar has no "Value is discarded."
  warning (the reference content used to draw about 45 of them), that a
  jump inside a proc has no type and throws when read, and that a literal
  the tree builder cannot read throws only in a source that parses. They
  also found a hang: a backslash before a line end, or at the end of the
  file, inside a string made the lexer produce empty tokens until the
  process was out of memory. Not carried from rev-254, because the jar
  differs from the TypeScript compilers: the TypeError on a switch over no
  type, "Infinity", and the balanced-parenthesis form of the star rule.
  A further 495 sources (99 differed) settled `nothing` and `unit`: to a
  type check each is one type, so a jump used where one value is expected
  compiles, as in the jar (goscape refused 64 such label scripts); what
  follows once the check lets it through — a branch the writer has no
  opcode for, `dump`, a db command's column — fails in the jar's words.
  The reference content compiles to the same `script.dat` as before.
- **Verified by running what had only been read:** zone delivery when a
  zone's only event is a loc change or someone else's private drop, and the
  order of a player's active zones.

Not carried from rev-274, because this pin differs: the runescript 0.9.7
integer-literal typing (this pin's compiler is the Kotlin jar) and the
map-pack mapsquare order (see the deviation row on mapsquare order).

### Fourth pass (2026-11-28)

The owner then asked for everything the first three passes had left as
"noticed, not verified", "not compared" or "read, not run" to be closed.

- **The whole-server comparison, widened.** `tools/serverdiff` now plays
  30 scenarios (it had 17) with up to four seeds, 79 runs: the anticheat
  packets a client attaches to clicks, minimap clicks with their trailer
  and with the camera turned, a 700-tick respawn, a whole input-tracking
  session, `items`, `locs`, `magic`, `social` (with an automated ban),
  debugprocs, npc regeneration across its turns, an attack from the npc's
  own tile, the Witch's House, and the content's own 36 interaction tests
  (`itest`). Every run is byte-identical with equal draws on every tick
  except `linger-overlap` (`DEVIATION C01-D2`) and `combat` under one
  seed, which gives up at the same place on both servers. Found by it and fixed:
  - a login sets no APPEARANCE mask (goscape set it at every login; it
    showed on a world whose script pack had not loaded);
  - a tick whose op came with no route, or found the player delayed, does
    not advance input tracking (`World.processClientsIn` continues before
    it; goscape enabled tracking a tick early);
  - a script an NPC starts that takes a player with `p_finduid` and then
    suspends on that player resumes with protected access (the witch
    never threw the player out);
  - a suspended script holds no protected access, and the resume grants
    it or does not, as `Player.runScript` has it (39 hand-assembled cases
    run on the reference's own engine);
  - a script error goes to whoever STARTED the script;
  - a debugproc's `STAT` parameter that names no stat is no int argument
    at all.
  Npc regeneration was already right at this pin. One difference found is
  kept: the second LOGOUT after an automated ban (`DEVIATION SEC1-D3`).
- **The path finder's on-tile step is compared.** The wasm takes its key
  from `globalThis.crypto.getRandomValues`; the harness answers that from
  a second seeded stream and goscape replicates the generator
  (`random.Cardinal`, `SetCardinalSource`, `ThreadRngCardinal`).
- **The script loader is the reference's.** `pkg/script.Decode` gives
  `ScriptFile.decode`'s result on 6,433 malformed, truncated and random
  blobs (before: a Go panic on 1,039, arrays sized by a damaged trailer
  count on 1,252 — 875 of them over 6 GiB — and another script on 1,316).
  The pack load is all-or-nothing as `ScriptProvider.parse` is, a reload
  no longer keeps the previous load's name and key tables (a deleted
  script stayed callable), and an empty pack or one from another compiler
  stops the server at start-up, as it stops the reference.
- **The script compiler, against a generator that walks the grammar.**
  `tools/compilerdiff` is in the repository (reference tree from
  `GOSCAPE_REF245_DIR`, the JDK from PATH); its generator walks the jar's own parser
  ATN. Found and fixed, among others: `db_find_with_count` and
  `db_find_refine_with_count` have no handler in the jar; only a line feed
  ends a line; a script or command without an id ends the compile with the
  jar's exception (goscape left the script out); the trigger table and the
  pointer checker are the jar's (the checker was compared for the first
  time: about 3,050 sources, no difference after the fixes); zone and
  mapzone subjects; a comparison inside a comparison; keywords and
  literals that name a command before `(`; the star command's second list;
  assignment prediction; a string that runs into a line end; an array
  index read without a hint; a script's name is one identifier. The
  fixture has 10,204 sources. The line table and the position of a file's first syntax error
  were closed class by class (a value a handler pushes has no line of its
  own; an error is "no viable alternative" where the jar's parser is still
  deciding; the lexer's errors in step with the parser's). The last two
  fresh batches of 10,000, and 100,000 earlier sources rerun, differ from
  the jar only in sources with no script at all, a kept deviation. The
  position rules are taken from probe runs and from ANTLR's simulator, not
  ported from it, so a shape no batch has produced may still differ. `runescript.Compile` is safe to
  run concurrently. One ledger note was wrong: with verification off, an
  orphan line in `param.pack` is accepted by both sides, with identical
  bytes.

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
- **Two script types of the same printed name are one type only when their
  parameters and returns match**, as in the jar (`def_proc $v = proc_7;`).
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

### Commits (oldest first)

| Commit | Subject |
|---|---|
| `8fa130a8` | fix(script): STRING_INDEXOF_STRING searches the top-of-stack string |
| `fe3c848d` | fix(script): number ops follow JS integer semantics |
| `b57e4480` | fix(script): P_OPPLAYERT sets an APPLAYERT interaction with the spell as component |
| `6ea01d39` | fix(world): Npc.resetDefaults re-seeds hunt and timer state like TS |
| `dcfc1735` | fix(entity): an obj removed from its zone is not valid |
| `c72ad67d` | fix(world): NPC respawn and type revert follow TS |
| `d9c74457` | fix(world): NPC keeps its target with no mode script and through a target's delay |
| `1565f4ab` | fix(world): remove the ungated ::say cheat |
| `dc5feb45` | test(world): TestRespawnAfterKill pins the type to nomove |
| `63d2ffa1` | fix(world): MESSAGE_PRIVATE crown byte clamps to 3 instead of adding 1 |
| `801bc53a` | fix(world): telejump goes through teleport; exact-move clears waypoints |
| `2271e699` | fix(gamemap): canTravel refuses steps onto members tiles on an F2P world |
| `a90030d2` | fix(objtype): F2P obj fix-ups follow the world's node_members setting |
| `d8a04a89` | fix(world): F2P worlds turn away or relocate saves in a members area |
| `ee7ab3ff` | fix(world): apply the mute deadline from the login response |
| `bc907e15` | fix(world): ban and mute take effect on the online target |
| `34a3035d` | fix(world): click handlers test the delayed flag, not the delay deadline |
| `91fa80d8` | fix(world): queues are walked with the TS LinkList cursor semantics |
| `d1640335` | fix(script): npc_find, npc_findcat and npc_findexact use the zone iterator |
| `300825b0` | fix(world): obj_findallzone yields valid objs in reverse order |
| `414a7f97` | fix(world): NPC ids follow the TS allocator and never reach the terminator |
| `cb0150ad` | fix(rsbuf): EXACT_MOVE coordinates are relative to the observer's origin |
| `dbc2ba49` | fix(script): player gates check the slot the instruction addresses |
| `091418e0` | fix(entity): a removed loc is not a valid interaction target |
| `1f606419` | fix(world): target-less players still get their walktrigger and map-flag clear |
| `dc01b9bd` | fix(world): a suspended script is parked on the player or npc it addressed |
| `d862448c` | fix(script,world): npc and stat-op details that differed from Engine-TS |
| `2f36b537` | fix(world): a dropped connection no longer removes the player; reconnects take over the session |
| `aeb80b80` | fix(world): kick, ban and shutdown disconnect the client at once |
| `458306dc` | fix(world): six player-side details that differed from Engine-TS |
| `83df9634` | fix(world): run the tick in Engine-TS order, one whole player turn at a time |
| `df8fda2c` | fix(world): iterate npcs in ascending nid order, live |
| `25e67cea` | fix(world): loc and obj lifecycles count down as in Engine-TS and act a tick earlier |
| `ed03c6ca` | fix(world,script): loc collision uses the loc type's footprint, the footprint check the loc's own |
| `77fee16d` | fix(world): npc wander offsets and loc line-of-sight source size match Engine-TS |
| `a6caf9ea` | fix(world): modal slots start at -1 and are displaced the way Engine-TS displaces them |
| `d7cbf1ce` | fix(world): three wire and login details that differed from Engine-TS |
| `59c0fe8b` | fix(world,login): unbound appearance inventory, new-player reply and keep-alive counting |
| `94a24888` | fix(rsbuf): view distance resizes, rebuilds on a jump, and fills nearest-first |
| `87c583b2` | fix(rsbuf): info blocks are assembled per observer and budgeted as in upstream rsbuf |
| `0f70cd33` | fix(world): zone replay frames objs and locs the way Engine-TS does |
| `12cb7540` | fix(zone): changed and removed locs move to the end of the zone's list |
| `cdf8d1ec` | fix(packet): PJStr writes a string of raw bytes back as those bytes |
| `de16cdf1` | fix(collision): removing a flag from an unallocated zone leaves the tile open |
| `94b26d27` | fix(objtype): obj cost is decoded as a signed int |
| `debec4a0` | fix(friends): the login friend list puts visible online friends first |
| `2347f800` | fix(world): the info packets' byte budget starts at the last packet's size, as in Engine-TS |
| `7ac7185a` | fix(compiler): `case null` compiles to the key -1 |
| `7037ec0b` | fix(compiler): a malformed script is a syntax error, not a panic or a hang |
| `6dd47ad0` | fix(pack): source files without an id line fail the pack, as in PackFile.ts |
| `3650c10e` | fix(pack): regenerating category.pack drops entries no config references |
| `28ec5e7e` | fix(pack): integer config values follow the TS number grammar |
| `808c50f7` | fix(pack): unvalidated numeric config text is parsed as JavaScript parses it |
| `2f5fea79` | fix(pack): config values keep trailing whitespace |
| `c39ba285` | fix(pack): text sources are decoded and split into lines as the TS readers do |
| `542d4230` | fix(pixpack): sprite colours are read with straight alpha, as Jimp reads them |
| `6160ef72` | fix(compiler): a config whose type has no compiler type name stops the build |
| `fdf0a71d` | fix(pack): dbrow and dbtable edge cases follow the TS loops |
| `24e19150` | fix(world): P_EXACTMOVE puts the player on the end tile |
| `9aa560f2` | fix(script): OBJ_TAKEITEM does not re-drop an obj that did not fit |
| `1455664f` | fix(world): the npc wander home-teleport fires on the turn TS fires it |
| `35357e74` | fix(inventory): GetItemCount is capped at the stack limit |
| `66f68efc` | test(world): the rat-loot cascade test runs the pass in which ai_queue3 fires |
| `2cb89b5b` | fix(world): the player list has 2047 entries, so pid 2047 is never allocated |
| `4e382577` | fix(world): a multi-tile npc blocked on both axes gives the waypoint up |
| `c6f36edf` | fix(world): only the third op on a player counts as following in the post-decode pass |
| `5f8e40f8` | fix(world): a move click on the player's own tile stores no path and stops them |
| `7918bd6c` | fix(world): the cycle stats do not wrap at 65536 |
| `a12e581d` | fix(jstring): ToBase37 keeps trailing zero digits, as toBase37 does at this pin |
| `c2a44192` | test(packall): the rev-245.2 full-tree parity gate compares scripts structurally |
| `991c18ae` | fix(script): slot-addressed inventory ops abort on an out-of-range slot |
| `c68ddf88` | fix(script): INV_ITEMSPACE2 clamps only the final result, as Player.invItemSpace does |
| `9464c0ba` | fix(script): INV_TOTALPARAM and INV_TOTALPARAM_STACK fail where Player._invTotalParam fails |
| `4ea0c40a` | fix(script): LOWERCASE maps Latin-1 bytes, not UTF-8 runes |
| `24714493` | fix(script,world): script iterators walk the zone live and go stale only when an element is left |
| `eed3a84a` | fix(script): STRUCT_PARAM and NC_OP validate their operands in the TS order |
| `0111ab1b` | fix(script,world): hero points are keyed by the account hash; stat ops check operands in TS order |
| `4526c8ba` | fix(world): a save that does not decode is refused with reply 13, not replaced by an empty character |
| `c1213908` | fix(world): the login burst is Engine-TS's Player.onLogin, packet for packet |
| `25eade25` | fix(world): script errors reach the player word-wrapped, as in Engine-TS |
| `51b6f711` | fix(world): ::rebuild says what Engine-TS says, to whom it says it |
| `f7828530` | fix(world): BANDWIDTH_OUT is reset at the head of client-out, as in Engine-TS |
| `3c434459` | fix(world): wealth events are filtered, grouped and posted every tick, as in Engine-TS |
| `691bdb31` | fix(world): npc movement honours moveSpeed, as Engine-TS's updateMovement / processMovement do |
| `9cc5a65c` | fix(ondemand): the WebSocket bridge takes Engine-TS's options at this pin |
| `df1404db` | fix(ondemand): the client pages match Engine-TS at this pin |
| `7e816144` | fix(world): debug worlds name the missing trigger for six more inputs |
| `2e138be1` | chore(world): remove three config options nothing read; wire node_debug_profile |
| `d2ea3199` | fix(script): npc_walktrigger(0) clears; trade and death wealth events are complete and ordered |
| `46f02468` | fix(compiler): a boolean switch case key is a build error, not a writer panic |
| `30516982` | fix(world): node_debug_socket lifts the two logout timeouts, as in Engine-TS |
| `dd0a6d15` | test(world): the rat-loot cascade test credits hero points by account hash |
| `f69536ee` | test(script): the pool-reuse tests allow for the race detector dropping pooled items |
| `cf8da967` | fix(world): every watcher of a zone with events gets UPDATE_ZONE_PARTIAL_FOLLOWS |
| `8d21f50c` | fix(world,script,zone): a private ground obj belongs to the account, not the session |
| `3354ee44` | chore(rsbuf,world): remove the eager Renderer nothing on the wire read |
| `a78968f6` | test(world): the rat-loot cascade test sees the script logger and follows the TS two-turn cascade |
| `cb7b4f81` | fix(world): a player's zones are delivered in TS Set order |
| `af8b5cf5` | fix(pack): build verification fails the pack by default, as in Engine-TS |
| `28491da4` | test(world): the build_verify options reach the in-process pack |
| `07fdf43b` | fix(cli): smoke-pack does not diff server/build, the pack's timestamp |
| `19c9c32d` | chore(comments): TS references cite this branch's pin, not rev-274's |
| `f07f105f` | fix(world): the login pid window follows JS parseInt and the connected-client gate |
| `7b93d95c` | fix(pack): an obj.pack id with no config stops the pack, as at this pin |
| `882f6895` | fix(script): OBJ_TAKEITEM calls the bare invAdd, without INV_ADD's gates |
| `5df592bb` | fix(world): the npc hunt's check_inv reads the inventory as getInventory does |
| `d0ef304e` | refactor(world): remove Player.InvTotalParamStack, which nothing calls |
| `c2f0b85b` | fix(pack): the var-name conflict check runs after the pack indexes are revalidated |
| `4924baac` | fix(compiler): a throw inside the compile comes back as an error, not a panic |
| `4f89b1ec` | fix(objtype): a param with no type opcode is an int, as in TS |
| `6163ef41` | test(world): zone delivery pinned against a run of the TS at the pin |
| `451af0a3` | fix(world): a panic inside the rebuild pack is reported, not fatal |
| `ee44efa6` | fix(pack): the id=name readers split a pack line the way TS does |
| `de18f084` | fix(script): obj and inv commands read the player where TS reads it |
| `32d257bc` | fix(cli): compile writes the script.dat the pack writes for the same tree |
| `d77d1a95` | fix(world): packet handlers report Engine-TS's boolean; the per-tick limits are charged as read() charges them |
| `fb0df3a0` | fix(world): ::cheat arguments are split as Engine-TS splits them, so each command is refused where TS refuses it |
| `a03f899c` | fix(world): a protocol error ends the tick's reading, not the tick's input processing |
| `af235724` | docs(world): say in readPacket why a split length prefix is waited for |
| `fdca23a0` | fix(world): a MOVE_MINIMAPCLICK shorter than its trailer is a click on its start tile, not a dropped packet |
| `fa796c68` | docs(world): tag the short variable-length packet difference DEVIATION U08-D2; MESSAGE_PRIVATE gets the guard the others have |
| `a04b2d11` | docs(world): tag the split-length-prefix difference DEVIATION U08-D3 |
| `c82fbf84` | fix(world): a debugproc INT parameter is parseInt(v, 10) / 0, as in Engine-TS |
| `e7cb26c4` | fix(world): a debugproc COORD parameter is packed with JavaScript's numbers — an unreadable level is level 0, not 3 |
| `97f6cc55` | fix(world): ::setstat and ::advancestat do what Engine-TS does with a level it cannot read, and with 100 and above |
| `6a545eee` | fix(world): a cheat is a debugproc when its first character IS node_debugproc_char, not when it starts with it |
| `823f8f0c` | fix(world): a cheat is lowercased as the Latin-1 string it is in Engine-TS |
| `0ab879bd` | feat(random): draw every engine random number through one seam |
| `a3f2f0a1` | feat(world): a TickClock can pace the tick loop instead of the wall clock |
| `eee5955c` | fix(world): the world queue is walked with LinkList cursor semantics |
| `0f8d1411` | fix(world): a player has no orientation until their first focus() |
| `22d93d0f` | fix(world): a reconnected player's socket closing goes unnoticed, as in Engine-TS |
| `f047ac99` | fix(world): a reconnect is sent the friend list and ignore list again |
| `ac567edc` | fix(protocol): world.rsa_private_key_path loads Engine-TS's own key file |
| `9fa0c6ad` | docs(world): note the reconnect case goscape deliberately does not copy |
| `fa5086c9` | docs(world): tag the reconnect-with-open-socket difference DEVIATION C01-D2 |
| `bb0918ab` | fix(pack): the script compiler follows symbolic links in its source tree, as the pinned compiler does |
| `d346bb32` | fix(world): opening a modal over another writes IF_CLOSE at once, once per displaced slot |
| `8aa3041e` | fix(world): node_max_npcs sizes the npc list; enable_tcp_server is removed |
| `bf6dc5b6` | fix(pack): the compiler's constants are read through a symlinked scripts directory |
| `8eac3c6e` | fix(world): the input-tracking jitter is drawn when the login is answered, as in Engine-TS |
| `f0e0e8b9` | feat(tools): serverdiff — run goscape and Engine-TS side by side and compare the packets |
| `d77130d0` | fix(script): INVPOW rounds a perfect power as Math.pow does; a replay harness for every handler |
| `f43a47cd` | fix(script): STRING_INDEXOF_CHAR does not find a char code above 255 |
| `6abf562c` | test(script): DebugOps and EnumOps pinned against a run of the TS |
| `28a0ab76` | fix(script): an npc named with the empty string keeps that name |
| `a20ce4df` | fix(script): DB_GETFIELD and DB_GETFIELDCOUNT no longer panic on a bad index |
| `e909c87f` | fix(script): the var opcodes validate their var id; the array opcodes are unimplemented |
| `47e66031` | fix(script): the SPLIT_* commands abort where TS throws; ServerOps pinned against a run of the TS |
| `40de9be8` | fix(script): the player commands that TS does not wrap read the player where TS reads it |
| `f2801abb` | fix(script): NPC_HEROPOINTS makes the reference's entry test; NpcOps and LocOps pinned against a run of the TS |
| `88336ca4` | fix(pack): the symbol generator reads a pack file as TS loadPack does |
| `21021505` | fix(world): a connection the server closes stays open for a second, as in Engine-TS at this pin |
| `efca9a60` | test(serverdiff): the driver's client map has the locs' collision; `combat` takes a real drop; CLOSED is compared tick by tick |
| `8099ba6b` | fix(pack): a config pack index is rewritten whenever TS saves it |
| `842cb169` | fix(pack): the script index is rewritten on every pack, as regenScriptPack does |
| `5cdfec66` | fix(pack): a pack that fails verification writes nothing; the placeholder component name is skipped again |
| `1027de4e` | fix(compiler): int and boolean literals are typed as the pinned compiler jar types them |
| `b618f80b` | fix(compiler): a name shared by several symbol types resolves in the order the types were loaded, as in the pinned jar |
| `81b8c577` | fix(pack): only an `a:b` name is a `component` symbol, as CompilerSymbols.ts writes component.sym |
| `fe8a214b` | fix(compiler): integer and coord literals are read as the pinned jar reads them |
| `96d5730f` | fix(compiler): a config name is looked up as written; the pinned jar does not fold case or blanks |
| `dde0a6d3` | fix(compiler): a type code outside ASCII is written as its character, not as the lead byte of its UTF-8 form |
| `54350169` | fix(compiler): the type names and the game-variable types are the pinned jar's, not the later TypeScript compiler's |
| `c3830367` | fix(compiler): what the jar's code generator and writer throw, goscape fails with — in the jar's words |
| `728a1e5c` | fix(compiler): `def_intarray` is a TYPE_ARRAY token, and `(` after the parameters opens a type list only before a type |
| `0a67a7a3` | fix(compiler): an identifier where a string is expected is its symbol, not a string, as in the pinned jar |
| `05af16e5` | fix(compiler): the "null" pushed for a string-typed null carries no source line, as in the pinned jar |
| `1991fea4` | test(compiler): 3,953 literal-typing, symbol-lookup and type-name sources, with what the pinned jar makes of each |
| `2cb39c04` | fix(compiler): the any-param prints as `param<any>`, as in the pinned jar |
| `b20cf21e` | fix(compiler): a param command whose param does not resolve also reports "Param return type was not able to be found." |
| `42901ee4` | fix(compiler): a string is written one byte per UTF-16 unit, as the pinned jar writes it |
| `06fdb43e` | fix(compiler): the first syntax error of a string left open is where the pinned jar's is |
| `bceef190` | fix(compiler): a number is no name after `$`, `%` or `^`, as in the pinned jar's grammar |
| `0a861616` | fix(compiler): reading the character code of a script type or an array throws, as in the pinned jar |
| `d6bea58d` | test(compiler): the fixture grows to 8,544 sources — the broader set of the rev-225 comparison, against the jar |
| `a6f1c798` | fix(compiler): the key of an enum whose input type names no type is checked without a hint, as in the pinned jar |
| `f4fcd859` | fix(compiler): the type of `any` prints as `type<any>`, as in the pinned jar |
| `d4355a3d` | fix(compiler): a switch over a name that is no type is reported by the first pass and has the type `error`, as in the pinned jar |
| `0026f910` | fix(compiler): a `(` after a script's header is a statement unless it opens a parameter or type list, as in the pinned jar |
| `c5aa848d` | fix(compiler): an expression statement whose value is unused draws no warning; the pinned jar has none |
| `6b3eb708` | fix(compiler): a jump inside a proc has no type, and reading it throws, as in the pinned jar |
| `602a66c3` | fix(compiler): a literal the tree builder cannot read throws only in a source that parses, as in the pinned jar |
| `d40ded0b` | fix(compiler): a column counts characters, and a char literal holds one character of however many bytes, as in the pinned jar |
| `6f127f72` | fix(compiler): a backslash that begins no string escape is the lexer's error, and the lexer ends on one at the line end, as in the pinned jar |
| `36afddbd` | fix(compiler): `name*(…)` is a star command only where the pinned jar's parser can read it as one |
| `0b222267` | test(compiler): a string cut off by a backslash at the end of a line or of the file ends the compile, within a time limit |
| `cc67bc1b` | test(compiler): the fixture grows to 8,960 sources — 416 probes of seven parser and checker classes, against the jar |
| `384b6a9e` | fix(compiler): `nothing` and `unit` are one type to a type check, as in the pinned jar |
| `ee84f977` | fix(compiler): a branch the server's writer has no opcode for fails in the pinned jar's words |
| `4d4a65e6` | fix(compiler): `dump` refuses a `unit` argument and names a base type it cannot print, as in the pinned jar |
| `967ff126` | fix(compiler): a db command's column that is no dbcolumn is an error or a throw, as in the pinned jar |
| `ea1ad071` | test(compiler): the fixture grows to 9,453 sources — 493 that put a `nothing` or a `unit` where a value is expected, against the jar |
| `c7997866` | feat(tools): compilerdiff — the jar-against-goscape compiler comparison, in the repository |
| `cc04b889` | fix(compiler): db_find_with_count and db_find_refine_with_count have no handler, as in the pinned jar |
| `4b3d12d4` | fix(compiler): a compile writes to nothing another compile reads — runescript.Compile may run concurrently |
| `0a69e220` | fix(compiler): only a line feed ends a line; a carriage return is a character of its line, as in the pinned jar |
| `f79fe07e` | fix(compiler): the source line printed under a diagnostic is the jar's — Java's lines, and none after the file's last line end |
| `7fdfb54b` | fix(compiler): a script or a command without an id ends the compile with the jar's exception |
| `24cc1d58` | fix(pack): a `/*` left open fails the script index in Engine-TS's words |
| `3073c6d5` | fix(compiler): a script's name is one identifier, as in the pinned jar's grammar |
| `6d8961ec` | fix(compiler): a jump in a script whose trigger is unknown throws, as in the pinned jar |
| `088af0fe` | fix(compiler): the trigger table is the pinned jar's — ai_walktrigger, and no if_button1 … if_buttond |
| `4cdff250` | fix(compiler): the dot form of a command with one pointer list has that list, as the pinned jar reads commands.sym |
| `4a894e22` | feat(tools): compilerdiff gen -pointers — every command's pointer requirement, broken and met every way the symbols allow |
| `e7eff3ac` | fix(compiler): the pointer checker is the pinned jar's — its order of questions, its cycles, its jumps |
| `eb54d707` | fix(compiler): a mapzone or zone subject is read as the pinned jar reads it — its messages, its return, its NumberFormatException |
| `33bbd5c4` | fix(compiler): a comparison inside a comparison is an operand like any other, and generating it throws, as in the pinned jar |
| `9d7189ba` | fix(compiler): a hex number, a coord, true, null, `def_x` or `switch_x` before a `(` names a command, as in the pinned jar's grammar |
| `224341ed` | fix(compiler): after an empty first pair of parentheses a star call's second list is its arguments, as the pinned jar builds the tree |
| `d5512b47` | fix(compiler): a statement is an assignment once a `,` or a `=` follows its first variable, as the pinned jar's parser reads it |
| `627db810` | fix(compiler): a string that runs into a line end goes on in the next line, as in the pinned jar's lexer |
| `6c8c6d57` | docs(tools): compilerdiff's README lists the classes it found and what still differs |
| `bb8f0852` | fix(compiler): an array index is typed without a hint, as in the pinned jar |
| `f68c82f9` | fix(cli): `compile --check` of a path outside the tree numbers that path's scripts too |
| `9e6916dc` | docs(tools): compilerdiff's README has the last batches' classes; the tool reads rev-245.2's wording of a switch key failure |
| `1fe91c90` | fix(compiler): the value a handler pushes before its command has no line of its own, as in the pinned jar |
| `da7a2372` | fix(compiler): the first syntax error is where the pinned jar's parser reports it — a star call still open, and the lexer's errors in step |
| `96872160` | fix(compiler): an open `(` group counts however deep the error is inside it, and a malformed char literal is the lexer's error |
| `823e21b1` | fix(compiler): `case default` is the default case only before a colon, as in the pinned jar's grammar |
| `d88d88d5` | fix(compiler): of two literals the tree builder cannot read in a star call, the second list's is thrown, as in the pinned jar |
| `1e5cd1b1` | test(compiler): the writer's first failure in a script is the one reported — vectors for the order, which this branch already has |
| `38849db0` | fix(compiler): an error where the pinned jar's parser still tells a header list from a statement is "no viable alternative" |
| `e85a46f2` | fix(compiler): `null*(…)`, `true*(…)` are the star call's error wherever the pinned jar's parser gave up on the literal |
| `9e96684f` | fix(compiler): a block comment that is never closed is a `/` and a `*`, not a comment and not an error |
| `e83e9135` | fix(compiler): `def_x $` followed by no name is "no viable alternative", as in the pinned jar |
| `fb2fa182` | fix(compiler): an error right after `null`, `true`, a hex number or a coord is "no viable alternative" where the token follows an expression somewhere |
| `e252e93c` | fix(compiler): a lexer error inside a star call the pinned jar's parser gave up on comes before the error at the `*` |
| `e4e06c9b` | fix(compiler): two scripts under one name in runescript.sym end the compile, as in the pinned jar — "Duplicate script: [name]" |
| `143da8b8` | docs(tools): compilerdiff's README has the classes of the follow-up and what the last batches leave |
| `84853c40` | test(serverdiff): seven scenarios for what a real client sends and no scenario played — anticheat packets, minimap clicks, a 700-tick respawn, input tracking |
| `26df1140` | fix(script): Decode reads a malformed script as ScriptFile.decode does, and never panics |
| `b68f9321` | fix(script): a script pack loads whole or not at all, as ScriptProvider.parse does |
| `c2dd6b5e` | fix(world,rsbuf): a login sets no APPEARANCE mask; a never-built appearance is still introduced whole (DEVIATION RSBUF-D1) |
| `3ce23bd6` | fix(world): a debugproc's STAT parameter that names no stat is no int argument at all |
| `8a9bdcce` | test(world,serverdiff): an npc regenerates on turns 1, 101, 201 — the reference's processRegen RUN, and a fight across those turns |
| `9ee210b1` | feat(random): the step off a target's own tile has its own source, and a replica of the path finder wasm's generator |
| `5079ff7f` | test(serverdiff): the step off a target's own tile is compared — the path finder wasm's generator keyed on both sides, scenario `ontile` |
| `842aa9e6` | test(serverdiff): a spell on a player, minimap clicks with the camera turned, and a run that gave up is reported |
| `fa792046` | fix(world): a tick whose op came with no route, or found the player delayed, does not advance input tracking |
| `31f96c97` | fix(world): a script suspended on a player resumes with protected access, whoever started it |
| `68da2710` | test(serverdiff): the content's interaction tests as a scenario — `itest` |
| `92269750` | fix(world): a suspended script holds no protected access; the resume grants it, or does not — as Player.runScript has it |
| `c4a12d05` | docs(serverdiff): the seeds run at the tip, and the harness's own way of differing on a busy machine |
| `13e87e88` | fix(world): an empty script pack, or one from another compiler, stops the server at start-up, as it stops the reference |
| `f6c4144c` | test(serverdiff): an automated ban in `social`, and a client that hangs up at LOGOUT |
| `47b8b96d` | docs(world): DEVIATION SEC1-D3 at logoutAndClose — nothing is written to a connection after its close; the reference writes for a second more |
| `c0db3532` | test(compiler): the one unreadable script is compared like any other vector |
| `74fe0cf7` | fix(script): a script error carries the reference's text, word for word |
| `e9b5325c` | fix(world): the log of a script error is the reference's lines, whoever ran the script |
| `8e495b58` | fix(script): npc_queue and npc_walktrigger take queues 0 to 19, as the reference does — flagged for review (M14) |
| `4d767990` | fix(world): a MESSAGE_GAME text that does not fit the packet's length byte is cut (DEVIATION MSG-D1) |
| `8e0d6a1f` | test(script): every throw a script can reach is in the vectors; an obj the content no longer has is the reference's TypeError |
| `f2c4cd91` | test(serverdiff): `scripterr` and `probe-error` — script errors on both servers, to the player and in the log |
| `00945d7f` | test(world): the friends end-to-end tests wait for the streams they depend on |
| `5972c955` | test(world): the tick-rate test runs on a fake clock |
| `d3592714` | fix(script): both_moveinv fails on an obj the content no longer has in the second player's inventory too; the vectors hold what the inventories hold |
| `ec0649e9` | fix(world): an ordinary logout or an idle connection is not logged as an error |
| `0fff24f1` | fix(script): STAT_RANDOM of an id that is no stat pushes 0 |
| `1fa90a29` | fix(script): a script-error backtrace lists at most 1000 frames |
| `855da4d7` | fix(compiler): the order of a lexer error and the syntax error before it, for a `#` near a broken statement — and no macros at this pin |
| `b53ab229` | fix(compiler): two script types written alike are one type only when their parameters and returns match |
| `1e29674b` | fix(compiler): a command has a dot form only where engine.rs2 declares one |
| `6122f5ee` | fix(world): an npc that is removed leaves the world's npc list at once |
| `9084eb55` | fix(world): a reconnect sends every tab, one that holds component 0 too |
| `74d64134` | fix(world): a script error in production writes LOGOUT at once and requests nothing |
| `d50d9d07` | fix(world): a player becomes active at the end of onLogin, not with its slot |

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
`NAI-162-D-WEALTHEVENT-IN-MEMORY-ONLY` and `pathing-10` (npc move speed).
`rev244-b3-ws-origin` and `rev244-b3-ws-ondemand-gate` stand at this pin.
`PORTING-EXCEPTION
M14` (AI queue ids were [1, 20]) is closed: NPC_QUEUE and NPC_WALKTRIGGER
take 0..19, as TS's `QueueValid` does (fifth pass).

Four world config keys that nothing read were removed
(`node_auto_subscribe_members`, `tcp_server_idle_timeout`,
`tcp_server_read_header_timeout`, `enable_tcp_server`); `node_max_players`
and `node_max_npcs` are now wired (they size the player and npc lists).
Config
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
- A login name that ends in a character other than a letter or digit
  (`alice_`) resolves to the account `invalid_name`, as TS's `toBase37`
  does at this pin; goscape used to strip the trailing character.
- A weak-queue script that calls `getqueue` or `clearqueue` ends that
  tick's weak-queue pass (TS saves and restores the wrong list's cursor at
  this pin); the remaining weak entries run a tick later.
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
Fixes found on later revisions that TS at this pin does not have were NOT
back-ported: the NPC lifecycle clamp, the hunt inventory-category check,
the UPDATE_INV_FULL trim, the loc model shape sort, the 0.9.x pointer and
`null` typing rules, the empty model / anim / midi entry, the obj-reveal
event receiver, the MAP_BLOCKED free-to-play gate, the seq-frame delay
fallback, the SOUND_SYNTH null check, the INV_BUTTON blank option, map
spawns in source order, the compiler-constant loader and `/worldmap.jag`.
Fixed here and not on rev-274 (which already had them): `P_EXACTMOVE`
moves the player server-side, `OBJ_TAKEITEM` no longer re-drops on a failed
add, the wander counter boundary, the `GetItemCount` stack-limit clamp, the
forwarded WebSocket client address, the `node_debug_socket` logout
timeouts, player slot 2047 is never handed out, a wide NPC blocked on both
axes drops its waypoint, the follow check tests the target's type, a move
click on the player's own tile clears the path, `cycleStats` no longer
wraps at 16 bits, and `ToBase37` has no strip loop. The four differences in game behaviour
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
error after a file's first. What the side-by-side run still does
not cover: `OPLOC2`, `OPHELD3`, `OPNPC4`, `OPOBJ1/2/4/5` with a script
behind them, `OPLOCT`, `OPPLAYER1`; a level-up; quest dialogue beyond
Hans; music; a duel, wilderness pvp, ranged combat; a system-update
countdown; a non-debug world (where a tracking window with no report logs
the player out); two clients under input tracking at once; anything after
a `LOGOUT`; the client's own route search (the driver uses goscape's path
finder and sends the same bytes to both servers). The public-chat log the
reference delays on the same ticks as input tracking is not ported
(server-side logging only). In the script compiler: sources of more than one file (the jar follows the file system's
directory order), and any first-syntax-error shape no batch has produced
yet.

---

## Recent audit history (full log in `docs/PORTING-CLOSED.md`)

- Arc 21 — Phase 2 closure (NAI-162 13th-flag CLOSED).
- Arc 22 — ERR-1 + COV-1 N=2 parallel ship; R5 catalogued.
- Arc 23 — R5 mutex fix (`e804649e`), PORTING.md OPEN/CLOSED split (`d8e784e7`), pkg/pack ERR-1 sentinels (`9214f970`), emission stubs cleanup (`ee349b9b`).
- Arc 24 — NAI-201 closed as Case-B TS-parity exception (`cf95634a`); QoL sweep added 6 `PORTING-EXCEPTION` grep-markers (`8dd5f2ef` + `a63661fd`).
- Arc 25 — NAI-30 / NAI-31 closed as Case-B TS-parity exception. Scoping pass confirmed TS PlayerInfo.ts + NpcInfo.ts + encoders are 50 LOC of stub containers delegating to external `@2004scape/rsbuf` Rust crate; Go reimplements that crate's logic natively in `pkg/rsbuf/` (shipped across NAI-30 Bundles 1-4 + NAI-31 Bundles 1-3 + NAI-32 + NAI-116). Backlog row was stale. Closure rationale in `pkg/rsbuf/doc.go`.
- Arc 26 — **Fresh whole-codebase TS-parity audit (2026-05-28, report-only)**. ~67 units (57 main + 10 coverage) walked line-by-line vs Engine-TS `e1dea19f` with adversarial verification; distrusted all prior "fixed"/"by design" claims and re-verified. Ledgers: `docs/superpowers/audits/2026-05-28-ts-parity-audit-fresh.md` (+`-coverage.md`). Surfaced **2 CRITICAL + 5 HIGH + ~58 MEDIUM** (now in the tables above), ~150 LOW, 4 refuted, ~116 confirmed-exceptions, 136 deferred markers adjudicated. **The Arc-30 "100/100 fixed, byte-clean" posture was incomplete** — the worst finding (`gap-login-wire-1`, unauth login-RSA panic → whole-server crash) and `npc-ai-1` (AI trigger keyed by target not the acting NPC) both live in areas Arc-30 punted (rsbuf/pathfinder/AI-trigger). `npc-ai-1`, `pathing-1`, `gap-login-wire-1` independently re-verified against both codebases. No fixes applied. Session memo: `[[ts_parity_fresh_audit_2026_05_28]]`.
- rev-244 B1 — io/cache/util primitives ported (Engine-TS `e1dea19f..9aadcec4`): FileStream `8fcb734e`, GZip `56f2698e`, PemUtil `8ed60e04`, SeqType/AnimFrame `7aa88cb0`, Component `e4e881d8`, NpcType/ObjType `d00a4b05`, WordEnc `e4eaec54`. DoublyLinkList NOT-PORTED (dead-at-pin); Packet NO-OP; CrcTable/PreloadedPacks→B3, DevThread→B6. Full hunk-for-hunk correspondence audit in the §rev-244 Bundle audit trail above.
- Arc 27 — **Fresh-audit fix arc** (working CRIT→HIGH→… one at a time off `main`). `gap-login-wire-1` (CRIT, unauth login-RSA panic → whole-server crash) **FIXED** `6ac72985` on branch `fix/gap-login-wire-1`: per-connection `recover()` in new `Server.serveConn` (TS `TcpServer.ts:29-41` parity) + root-cause/fix-contract tests (RED→GREEN, `-race` clean). `npc-ai-1` (CRIT, NPC AI `ai_op*`/`ai_ap*` triggers keyed by the TARGET's identity instead of the acting NPC's `this.type`+`type.category`) **FIXED** `9677cc71` on branch `fix/npc-ai-1`: all 8 `fireAi*` op/ap helpers now key `GetByTrigger` on the acting npc's `typeId` + new `aiTriggerCategory()` helper for every target kind (TS `Npc.ts:992`); player branch's hardcoded `(0,0)` fixed, dead `objCategory`/`locCategory` removed; new `npc_ai_trigger_subject_test.go` pins the contract + npc-ai-2 wrong-subject tests updated (`-race` unavailable here, no C compiler — plain `go test ./...` green). Both rows moved to `docs/PORTING-CLOSED.md`; both branches merged to `main` (`7175ec5e`). `pathing-1` (HIGH, runtime `MoveRestrict` enum dropped `BLOCKED_NORMAL` so every npc with `moverestrict ≥ 2` was misread via the raw-byte cast in `npc.go:187`) **FIXED** on branch `fix/pathing-1`: inserted `MoveRestrictBlockedNormal` into `movement_consts.go` to restore the canonical 0..6 numbering (matches `MoveRestrict.ts` + `pkg/objtype/npctype.go`) + added the `BLOCKED_NORMAL` case (→`CollisionFlag.NPC` / `CollisionType.LINE_OF_SIGHT`) to the 3 consumer switches (`Npc.blockWalkFlag`, `{Npc,Player}.getCollisionStrategy`); the existing named cases were already TS-correct, only mis-fed. New `npc_moverestrict_test.go` pins enum↔canonical alignment + per-raw-value `blockWalkFlag`/`getCollisionStrategy` (RED→GREEN; `-race` unavailable, no C compiler — `go test ./modules/world/` green). Row moved to `docs/PORTING-CLOSED.md`. `interaction-1` (HIGH, player `processInteraction` ported only validateTarget's level gate — the changetype and `isValid(hash64)` gates were missing, so a player kept interacting with a changed-type/removed/private-now-invalid target) **FIXED** on branch `fix/interaction-1` (`b337b6a0`): added `(*Player).validateTarget` (level / changetype for Npc+Loc / polymorphic `isValid(hash64)` — Npc `!dead && !delayed`, Obj `IsValidFor(UID)` reveal+count, else `Entity.IsValid`) wired into the pre-step interact arm inside the CanAccess gate (TS `Player.ts:1186-1198,1209-1224`), removing the standalone level check. Closes its root cause **interaction-2** (`SetInteraction` now snapshots `targetSubject.typ` for Npc/Loc/Obj else -1, mirroring `(*Npc).SetInteraction` + TS `PathingEntity.ts:521-526`) and consequentially **interaction-3** (the unified validateTarget-fail path uses bundled `unsetMapFlag()` not wire-only `sendUnsetMapFlag`). New `interaction_validate_target_test.go` pins each gate + the changetype clear through `processInteraction` (RED→GREEN); 4 followOp fixtures gained `active=true` on the follow target (gate 3 requires a valid in-world player). `go test ./modules/world/` green (`-race` unavailable). Rows moved to `docs/PORTING-CLOSED.md`. `login-server-1` (HIGH, a login for an account already logged in on the **same** node with `Reconnecting=false` fell through the already-logged-in gate into the full-login tx → OK/NEW_PLAYER, admitting a second concurrent session where TS rejects) **FIXED** on branch `fix/login-server-1` (`ad501486`): restructured `PlayerLogin` step 7 to mirror TS `LoginServer.ts:271,318`'s if/else-if — within the logged-in gate, `same-node && Reconnecting` → reconnect, **else** → ALREADY_LOGGED_IN (different-node behaviour unchanged). `handler_test.go` pins the previously-admitted same-node non-reconnect case (RED→GREEN); `go test ./modules/login/` green (`-race` unavailable). Row moved to `docs/PORTING-CLOSED.md`. `rsbuf-player-1` (HIGH, `writePlayers` set `extend=1` for every tracked other with a non-empty high-def block with no byte-budget check, so a crowded view could overflow the 4997-byte PlayerInfo packet the Java client decodes) **FIXED** on branch `fix/rsbuf-player-1` (`1913914b`): ported Rust `write_players`'s per-other budget gate (rsbuf `info.rs:118-127`) — the movement leaf is always emitted but the high-def block is appended only when `hdLen>0 && fits(...)`, falling to `idle()` once the budget is exhausted, using goscape's existing live-measurement `fits()` (the same convention `writeNewPlayers` already uses); reintroduced the `BITS_RUN/WALK/EXTEND` leaf-size constants retired at NAI-30 B4 T4.6. New `TestPlayerInfo_TrackedOthers_RespectByteBudget` crowds the view with 40 tracked others × 250-byte high-def (~2× over budget) and pins the packet stays ≤ `maxPlayerInfoBytes` while still packing as many blocks as fit (RED: 10000 bytes → GREEN: ≤ 4997). `go test ./pkg/rsbuf/` green (`-race` unavailable). Row moved to `docs/PORTING-CLOSED.md`. `gap-world-reload-events-1` (HIGH, the last open HIGH — `RelayReload()` called `dispatchRebuildRequest()`, triggering a full content PackAll + a `reloadFn(true)` that clobbered every player/shared inventory on each relay; TS `World.ts:2036` handles RELAY_RELOAD as a plain `reload(false)`: config-only reload of the already-packed types, no repack, clearInvs=false) **FIXED** on branch `fix/gap-world-reload-events-1` (`6a7f95b2`): `RelayReload()` now enqueues `s.reloadFn(false)` on the tick goroutine (where Reload runs safely against tick-owned state) and logs any reload error at Error — no repack (the `::rebuild`/fsnotify pipeline owns packing; per-world repacking was both wasteful and incorrect), no inventory clobber. `reload.go`'s own doc comment already anticipated this wiring. Tests: `TestWorldStateOps_Reload_CallsReloadConfigOnly` pins `reload(false)` with no `rebuildReq` post (RED→GREEN); the friends smoke test's RelayReload arm + the prior `rebuildReq`-pinning test re-pointed to the config-only contract. `go test ./modules/world/` green (`-race` unavailable). Row moved to `docs/PORTING-CLOSED.md`. `rsbuf-npc-1` (MED, the NpcInfo sibling of `rsbuf-player-1` — `writeNpcs` set `extend=1` for every tracked NPC with a non-empty high-def block with no byte-budget check, so a crowded NPC view could overflow the 4997-byte NpcInfo packet) **FIXED** on branch `fix/rsbuf-npc-1` (`86840f96`): mirrored the landed `writePlayers` gate — reintroduced the `npcBitsRun/Walk/Extend` leaf-size constants and gated each `writeNpcs` movement arm on `hdLen>0 && fits(...)`, falling to idle once the budget is exhausted (Rust `write_npcs` info.rs:483-491); the movement leaf is always emitted, only the high-def block conditional. New `TestNpcInfo_TrackedNpcs_RespectByteBudget` crowds the view with 40 tracked NPCs × 250-byte high-def (RED: 10000 bytes → GREEN: ≤ 4997). `go test ./pkg/rsbuf/` green (`-race` unavailable). Row moved to `docs/PORTING-CLOSED.md`. `interaction-4` (MED, ClearInteraction omitted the targetSubject identity reset that TS PathingEntity.clearInteraction:550-555 performs, so a stale subject snapshot — typ + goscape's x/z/level loc/obj extension + com — survived an interaction clear) **FIXED** on branch `fix/interaction-4` (`e3146713`): ClearInteraction now resets all five targetSubject fields to -1 (mirrors TS {type:-1,com:-1} plus goscape's x/z/level extension written by handler_oploc/handler_opobj for locStillValid/objStillValid). The non-TS interacted/repathed resets were deliberately retained — removing `interacted` is coupled to interaction-6 (it is reset only on Set/ClearInteraction, never per-tick as TS does in resetPathingEntity:88, so dropping the reset here would let it stay stuck-true), and that cleanup was folded into the interaction-6 row. `TestClearInteraction_ResetsTargetSubject` pins the cleared snapshot (RED {typ:7 x:51 z:50 level:0 com:42} → GREEN all -1); `go test ./modules/world/` green (148s, `-race` unavailable, no C compiler). Row moved to `docs/PORTING-CLOSED.md`. `world-tick-1` (MED, downgraded from HIGH — `processShutdown`'s 1024-tick deadline set a per-player `forceRemove` flag that `processLogouts` honored, but `processLogouts`' inner `if !p.CanAccess() || len(p.engineQueue) > 0 || !queueDiscardable { continue }` gate runs *before* the force branch, so a stuck player — delayed / open-modal / active-protected-script, pending engineQueue, or non-discardable queue — was skipped forever, hanging shutdown past the very deadline meant to evict it) **FIXED** on branch `fix/world-tick-1` (`9b28c5bd`): `processShutdown` now snapshots `playerLoop` and calls `removePlayerOnTick` directly on every remaining player once `duration >= 1024`, bypassing the logout drain (mirrors TS `World.ts:1207-1213`'s inline `removePlayer` loop); the now-unused `forceRemove` field (`player.go`) and its `processLogouts` branch (`tick.go`) were removed. `TestProcessShutdown_ForceRemovesStuckPlayerAfter1024` pins the stuck-player (delayed / !CanAccess) eviction and the two existing 1024/1023 boundary tests were re-pointed from the flag to the direct-removal contract (RED→GREEN; full `go test ./modules/world/` green, 148s, `-race` unavailable). Row moved to `docs/PORTING-CLOSED.md`. `interaction-6` (MED, the per-tick reset half of the interaction-4 coupling — `apRangeCalled` was reset only on Set/ClearInteraction and at the start of an AP-script exec, never per-tick like TS `resetPathingEntity` does at PathingEntity.ts:588, so a stale-true value carried from a prior tick's `p_aprange` suppressed the auto-clear (`else if interacted && !p.apRangeCalled`) on the next tick that fired via the OP path — which, unlike the AP path, never resets `apRangeCalled` — leaving the player stuck on the target an extra tick; `interacted` is a TS-parity cosmetic reset with no goscape control-flow reader) **FIXED** on branch `fix/interaction-6` (`4535a846`): `Player.ResetMasks` now resets both fields each tick, mirroring TS `PathingEntity.ts:587-588` and the NPC sibling at `npc_masks.go:277`; the non-TS `interacted`/`repathed` resets are dropped from `SetInteraction` (TS PathingEntity.ts:517-518 resets only apRange+apRangeCalled) and `ClearInteraction` (TS PathingEntity.ts:554-555 same), closing the deferred half of `interaction-4`. `repathed` is vestigial — NAI-98 retired its reader and no production code ever writes it true. The two SKIP-PINNED NAI-108-D tests (`TestPlayerInteractedDoesNotLeakAcrossIdleTick` / `TestPlayerApRangeCalledDoesNotLeakAcrossIdleTick`) are unskipped (RED→GREEN; toggle-off proof confirms the fix is load-bearing); `TestClearInteractionResetsAll` drops its now-orphaned post-Clear `interacted`/`repathed` assertions. `go test ./modules/world/` green (148.7s, `-race` unavailable, no C compiler). Row moved to `docs/PORTING-CLOSED.md`. `interaction-7` (MED, a goscape-only `delayed && currentTick<delayedUntil` short-circuit at the top of `processInteractionPreMove` pre-empted the post-step HEAD (TS `Player.ts:1227-1239`) for a delayed player, skipping `pathToPathingTarget`'s followOp chase recompute (TS L1039-1042) and the L1237 exhaustion clear — so a delayed follower stopped re-pathing to the leader's `followX/Z` and stalled at their previous tile) **FIXED** on branch `fix/interaction-7` (`bfb7a852`): dropped the short-circuit; TS only gates the *interact* arms on `canAccess` (L1210, L1244) and the post-step HEAD runs unconditionally on `!interacted`. The existing `CanAccess()` call-site gates on the pre-step arm (`interaction.go:355`) and post-step arm (`interaction.go:417`) already handle the actually-delayed case TS-faithfully. New `TestProcessInteraction_CanAccessGate_Delayed_FollowOp_PathRecomputed` pins a delayed follower re-queueing a chase waypoint to the leader's `followX/Z` via TS L1039-1042 (RED `waypointIndex=-1` → GREEN `waypointIndex=0, wp=(3219, 3220)`); the pre-existing delayed-preservation test was renamed (`...EarlyReturnsBeforePathing`→`...PreservesInteraction`) and its comments updated (its load-bearing assertion — target preserved — still holds). `go test ./modules/world/` green (150s, `-race` unavailable, no C compiler). Row moved to `docs/PORTING-CLOSED.md`. `player-script-1` (MED, downgraded from HIGH — `StopAction` (`player_script.go:1261`) called `ClearInteraction()` + `ClearPendingAction()` but omitted the `unsetMapFlag()` call entirely; TS `Player.stopAction` (Player.ts:944-947) is `clearPendingAction() + unsetMapFlag()`, and TS `unsetMapFlag` (Player.ts:2169-2172) is `clearWaypoints() + write(UnsetMapFlag)` — goscape therefore preserved the walk queue AND never sent `OpUnsetMapFlag`, so a content script's `p_stopaction` left the player walking past the stop point and the client's map-click indicator stayed lit; the StopAction doc comment ("Walk queue is preserved") was the symptom-as-spec lie called out by the audit row) **FIXED** on branch `fix/player-script-1` (`4484fbe0`): appended the existing `(*Player).unsetMapFlag()` helper (`interaction.go:61` — the TS-bundled `waypointIndex=-1 + sendUnsetMapFlag` bundle) to `StopAction` and rewrote the doc comment; the leading `ClearInteraction` call stays — it carries the targetSubject reset that goscape's partial `ClearPendingAction` (`player-script-7`, still open) does not. Coupled fixture wiring: TS-faithful `StopAction` now emits a wire packet, so `newApTriggerNpcFixture` (which exercises `script.handleP_OpNpc → StopAction` via `fireOpTriggerNpc`) wires an ISAAC encryptor; tests that assert specific encrypted bytes overwrite with their own key, tests that don't read bytes are unaffected — the other op-fire fixtures (Obj/Player) did not surface failures under the suite. New `TestStopAction_ClearsWaypointAndEmitsUnsetMapFlag` (sibling-shaped to `TestPlayer_UnsetMapFlag_ClearsWaypointAndEmitsPacket`) pins both arms — `waypointIndex=5 → -1` AND the encrypted `OpUnsetMapFlag` byte on the wire (RED before fix, GREEN after); `go test ./modules/world/` green (150.5s, `-race` unavailable — no C compiler). Row moved to `docs/PORTING-CLOSED.md`. `npc-hunt-1/2/3` (MED cluster — TS `Zone.getAll{Npcs,Objs,Locs}Safe` (Zone.ts:399-405, 411-417, 459-465) yields only entities passing `isValid()`; goscape's hunt entry points were missing the corresponding gates: huntNpcs didn't exclude delayed candidate NPCs (TS `Npc.isValid` override at Npc.ts:370-375 never propagated through goscape's `pkg/zone.NpcsSafe` because `(*Npc).IsValid` returned only `!n.dead`), huntObjs omitted the `count≥1 && isActive` gate (TS `Obj.isValid` at Obj.ts:52-62), huntLocs omitted the `isActive` gate (TS `Entity.isValid` base at Entity.ts:32-34)) **FIXED** on branch `fix/npc-hunt-cluster` (`e3a48a7e`): npc-hunt-1 — `(*Npc).IsValid` now returns `!n.dead && !n.delayed`, mirroring TS `Npc.isValid` exactly; the delayed gate now propagates through `NpcsSafe` to huntNpcs and `NpcIterator` transparently. Compensating change at `processNpcHuntPlayers` (`npc_hunt.go:82`) which TS `World.ts:579-580` explicitly allows delayed NPCs ("Hunts will process even if the npc is delayed during this portion") — that site now gates on the base `n.dead` directly rather than the now-stricter IsValid. The previous "DEVIATION: pkg/entity knows nothing about scheduling state" doc comment was a documented mistake: `(*Npc).IsValid` is on `modules/world.Npc`, which already owns the `delayed` field, so the layering excuse never applied. Two stale "Npc.IsValid is only !dead" doc-comments (gate 3 of `(*Player).validateTarget` at `interaction.go:208-214`, gate 4 of `(*Npc).validateTarget` at `npc_interaction.go:644-647`) updated to reflect the new contract; the spelled-out `!t.dead && !t.delayed` bodies kept as redundant-but-safe defense in depth. npc-hunt-2 — added inline `IsActive && Count>=1` filter at huntObjs (`npc_hunt_entities.go:108-110`), mirroring TS `Obj.isValid` (Obj.ts:52-62 → Entity.ts:32-34); the reveal/hash64 arm not exercised — huntObjs passes no hash64; goscape's `Zone.Objs` is a raw slice (no `ObjsSafe` iterator helper), so the gate is inline. npc-hunt-3 — added inline `IsActive` filter at huntLocs (`npc_hunt_entities.go:182-185`), mirroring TS `Entity.isValid` base predicate. Tests: three RED→GREEN pinning tests added — `TestHuntNpcsExcludesDelayedNpc`, `TestHuntObjsExcludesInactiveOrDepletedObj` (inactive + `count=0` both excluded; healthy seed returned), `TestHuntLocsExcludesInactiveLoc`. Four raw-append test helpers (`addObjToZone`/`addObjToZoneAt`/`addLocToZoneAt` + one inline raw-seed in `TestHuntObjsMissingTypeConfigSkipsOnCategoryFilter`) updated to set `IsActive=true` post-append, mirroring `pkg/zone.AddStaticObj`/`AddStaticLoc` — without this, pre-existing huntObjs/huntLocs LoS-pass tests would have spuriously asserted zero results under the new gate. `go test ./modules/world/` green (149.6s, `-race` unavailable — no C compiler). Three rows moved to `docs/PORTING-CLOSED.md`. `pathing-2` (MED — `(*Player).resolveMovement` (`movement.go:41-118`) lacked the TS `PathingEntity.processMovement` (`PathingEntity.ts:134-137`) early-return on `moveSpeed===INSTANT/STATIONARY`; the existing bridge above (NAI-135) preserves Instant when set by `P_TELEJUMP` (`player_script.go:600`) / `RebuildNormal` (`login_resync.go:98`), but the next line just fell through to `validateAndAdvanceStep`, so any queued waypoint from a prior `pathToMoveClick` got stepped on the teleport tick — producing an animated walk-step inside the same tick as the jump) **FIXED** on branch `fix/pathing-2` (`455e008a`): added the early-return (`walkDir=-1`, `runDir=-1`, `tempRun=0`, return) after the lastTickX/Z/Level capture and before the no-waypoints check, mirroring TS `PathingEntity.ts:134-137`. Gate placement is deliberate — capturing lastTickX/Z FIRST (= post-teleport position) makes the next tick's `validateDistanceWalked` baseline correct; if the gate ran before the capture, the pre-teleport coords from the prior tick would carry forward and re-flag `jump=true` on the following tick. The `tempRun=0` reset mirrors TS `Player.updateMovement`'s `!super.processMovement() → tempRun=0` branch (`Player.ts:670-673`). STATIONARY is structurally-parity only for Player (the existing bridge overwrites it to WALK/RUN unless `moveSpeed` entered as INSTANT) but kept to match TS L135 verbatim. Tests: new `TestResolveMovement_InstantMoveSpeed_SuppressesStep` (sibling-shaped to `TestResolveMovementNoPathClearsDirections`) pins `waypointIndex`/position unchanged + `walkDir`/`runDir`/`tempRun`/`stepsTaken` reset (RED→GREEN); `TestResolveMovement_TempRunPreservedDuringSteps` re-pointed to set `moveSpeed=Walk` explicitly so the bridge fires (it relied on the bug — `newTestPlayer`'s default `moveSpeed=Instant` from `player.go:558` previously survived the bridge skip AND step). `go test ./modules/world/` green (150s, `-race` unavailable — no C compiler). Row moved to `docs/PORTING-CLOSED.md`. `player-net-2` (MED — `onReconnect` (`login_resync.go:57-60`) called `CloseModal(false)`, so any pre-disconnect `QueueWeak` entries survived the resync; TS `Player.onReconnect` (Player.ts:543) calls `this.closeModal()` with no args and the default `clearWeakQueue=true` (Player.ts:741) drops the weak queue. The existing doc-comment ("preserves main modal, drops chat/side") was a comment-lie — `false`/`true` only gates the weakQueue arm; per-slot IF_CLOSE dispatch fires identically in both arms once `modalState != None`) **FIXED** on branch `fix/player-net-2` (`40cf18d7`): flipped the call to `p.CloseModal(true)` and rewrote the doc-comment to cite TS Player.ts:543/741. New `TestOnReconnect_ClearsWeakQueue` seeds one `QueueStrong` + one `QueueWeak` entry, runs `onReconnect`, asserts queue len 1 with the strong entry preserved (RED `got 2, want 1` → GREEN). Existing `TestOnReconnect_EmitsResyncSequence` byte-stream unchanged — `newTestPlayer` has `modalState=None`, so `CloseModal(true)` clears the (empty) weak queue then early-returns at the `modalStateNone` check without dispatching any wire packet (the test's `(d) closeModal` comment updated for accuracy). Toggle-off proof confirms the fix is load-bearing. `go test ./modules/world/` green (150s, `-race` unavailable — no C compiler). Row moved to `docs/PORTING-CLOSED.md`. `player-net-3` (MED — `onReconnect` (`login_resync.go:92-94`, block (k)) ORed only `p.entitymask` into `p.masks`, omitting the second OR that TS Player.onReconnect performs at Player.ts:555 (`this.masks |= PlayerInfoProt.APPEARANCE; // resync appearance`); without the appearance dirty bit set, the next mask-block emit after resync skipped the appearance payload, so any appearance change that occurred just before disconnect or between login and reconnect did not propagate to newly-visible observers — the face_entity half (Player.ts:554) was already wired correctly via `p.masks |= p.entitymask`, the appearance half was the gap) **FIXED** on branch `fix/player-net-3` (`9baa0f47`): appended `p.masks |= rsbuf.MaskAppearance` immediately after the existing entitymask OR in block (k), mirroring TS L555 verbatim; `rsbuf.MaskAppearance` is 0x1 (`pkg/rsbuf/visibility.go:16`), independent of `entitymask`'s default `MaskFaceEntity=0x4` (`player.go:614`); doc-comment for block (k) rewritten to cite Player.ts:554-555 (both halves) and document why the appearance OR is load-bearing. New `TestOnReconnect_OrsAppearanceMaskIntoMasks` (sibling to `TestOnReconnect_OrsEntityMaskIntoMasks`) presets `p.entitymask = rsbuf.MaskFaceEntity` so the assertion on `p.masks & rsbuf.MaskAppearance != 0` cannot be coincidentally satisfied by the entitymask OR (RED `MaskAppearance bit (0x1) not set after onReconnect; got 0x4` → GREEN). `go test ./modules/world/` green (149.8s, `-race` unavailable — no C compiler). Row moved to `docs/PORTING-CLOSED.md`. `player-net-1` (MED — `processIn` reset `opcalled` AFTER the `c.state != ClientStateGame` early-return and never reset `userPath`; TS `NetworkPlayer.decodeIn` (NetworkPlayer.ts:55-57) clears both at the very top of the method BEFORE the `isClientConnected` early-return, so a stale path from a prior tick's MoveClick handler cannot leak into the next tick's `processPostDecode` (which gates `moveClickRequest=true` on `len(userPath)>0 || opcalled` at TS Player.ts:613 / `player_post_decode.go:23`)) **FIXED** on branch `fix/med-bundle-1` (`d5cdffb0`): added `p.userPath = nil` + moved `p.opcalled = false` to before the `c.state` check; `decodedThisTick` (NAI-146 T1) stays where it is — it semantically pairs with the readAny loop below, not with TS L55-57. `TestProcessIn_ClearsUserPathAtDecodeStart` pins the steady-state reset (RED `userPath: got [57005 48879]` → GREEN empty) and `TestProcessIn_ClearsUserPathBeforeDisconnectCheck` pins the placement (RED `got [42]` on a disconnected-state player → GREEN) so a future fix that puts the reset inside the connected branch reproduces RED. `go test ./modules/world/` green (149.9s, `-race` unavailable — no C compiler). Row moved to `docs/PORTING-CLOSED.md`. `npc-ai-3` (MED — TS `Npc.ts:69` declares `nextPatrolTick: number = -1` as the field default; the patrol-tele gate at TS `Npc.ts:728` / `npc_interaction.go:123` is structured as `(x != dest.X || z != dest.Z) && nextPatrolTick > -1 && currentTick >= nextPatrolTick`, so a fresh patrol NPC's first tick has the gate dormant and the NPC walks to its first waypoint organically; goscape's `NewNpc` omitted the field from the struct literal, leaving Go's zero value (0), and at `currentTick=0` both halves of the gate trivially held, force-teleporting any patrol NPC to its first waypoint on the first tick after spawn) **FIXED** on branch `fix/med-bundle-1` (`38ff8de0`): added `nextPatrolTick: -1` to the `NewNpc` struct literal. `TestNewNpc_InitsNextPatrolTickToMinusOne` pins the contract on the constructor (RED `got 0, want -1` → GREEN) and `TestPatrolMode_FreshNpcDoesNotForceTeleportOnFirstTick` pins the behavioural consequence (RED NPC at (3210, 3310) → GREEN at start (3200, 3300)). The existing `TestPatrolMode_PreservesDestLevel` explicitly sets `nextPatrolTick=0` to force the patrol-tele branch and is unaffected by the default change. `go test ./modules/world/` green (149.8s, `-race` unavailable — no C compiler). Row moved to `docs/PORTING-CLOSED.md`. `player-core-2` (MED — TS `Player.updateEnergy` (Player.ts:690-693) keeps `weightKg` as float (`this.runweight / 1000`), clamps the float to [0, 64], then truncates only the final `loss` expression via `| 0`; goscape's `weightKg := p.runweight / 1000` int-divided BEFORE the `67*weightKg/64` math, dropping the kg fraction and systematically under-draining for any partial-kg encumbrance — e.g. runweight=32500 (32.5 kg) gave loss=100 vs TS's 101) **FIXED** on branch `fix/med-bundle-1` (`98fec06c`): ported the drain expression to `float64(p.runweight) / 1000` with the final `int(67 + 67*clampWeight/64)` truncate, matching TS L693 placement. `TestUpdateEnergy_DrainFractionalKgUsesFloatMath` pins runweight=32500 → 9899 (RED 9900 → GREEN 9899); the five existing drain tests use integer-kg values (0, 64000, 200000, -1000) where the bug silently agreed with TS, so they remain green under the float port (negative clamps to 0 float, ≥64kg clamps to 64.0 float — both yield identical loss). Companion gofmt-realignment of the `npc.go` struct literal (carried in the same commit). `go test ./modules/world/` green (150.3s, `-race` unavailable — no C compiler). Row moved to `docs/PORTING-CLOSED.md`. `npc-ai-5 / pathing-5 / interaction-5` cluster (MED — TS `PathingEntity.inApproachDistance` at PathingEntity.ts:392-406 gates the footprint-overlap bail on `target instanceof PathingEntity`, so the "you are not within ap distance ... if you are underneath it" bail fires ONLY for Player/Npc targets; Loc and Obj targets skip it. A player standing on a 3x3 Loc footprint (banker counter, shop stall) or sharing a tile with an Obj is still in approach distance to fire its AP script. goscape applied the bail unconditionally at TWO call sites: `(*Npc).inApproachDistance` at `npc_interaction.go:900` — every NPC AP trigger → npc-ai-5 — and the free `inApproachDistance` used by the player's `tryInteract` pre-check at `interaction.go:869` → pathing-5 + interaction-5, suppressing valid AP fires whenever the source overlapped a non-pathing target's footprint) **FIXED** on branch `fix/npc-ai-5-cluster` (`db990a22`): `(*Npc).inApproachDistance` wraps the `coordgrid.Intersects` bail in a `switch target.(type) { case *Player, *Npc: ... }` (Loc/Obj fall through to the distance + LoS gates unchanged); free `inApproachDistance` gains an `isPathingTarget bool` last arg and gates the bail on it; `(*Player).tryInteract` (`interaction.go:540-558`) hoists the existing `isPathing` switch ABOVE the `inApproachDistance` call (was below) and threads the bool through. The bail still fires for Player/Npc targets, so existing pin tests (`TestInApproachDistanceSameTile`, `TestInApproachDistance_EdgeAware_MultiTileTarget` case 4 "source under 3x3 footprint", `TestNpcInApproachDistanceSizeAwareDistance` "player under size-3 footprint", `TestNpcInApproachDistance` "same tile — false") all stay green. New tests: `TestInApproachDistance_NonPathingTarget_SkipsFootprintBail` (Loc-overlap + same-tile Obj + out-of-range Loc control for the free function) and `TestNpcInApproachDistance_NonPathingTarget_SkipsFootprintBail` (size-3 NPC vs overlapping 3x3 Loc + 1x1 Obj cases + out-of-range Loc control on the Npc method) — both RED before fix with `got false, want true` for the overlap cases, GREEN after; toggle-off proof on both halves. All 14 existing free-function test callers updated to pass `true` as the new last arg. `go test ./modules/world/` green (149.6s, `-race` unavailable — no C compiler). Row moved to `docs/PORTING-CLOSED.md`. `h-loc` cluster (MED — TS `Zone.getLoc` → `getLocsSafe` (Zone.ts:259-266, 471-477) and `getAllLocsSafe(reverse)` (Zone.ts:459-465) yield only `loc.isValid()`-passing locs; `Entity.isValid()` === `isActive` (Entity.ts:32-34), and `Loc` does not override that predicate. goscape ported these surfaces without the `isActive` gate at three places, so stale/removed locs (still linked in `zn.Locs` when lifecycle==RESPAWN) re-fired `OpLoc`/`OpLocT`/`OpLocU` clicks (3 callers of `Server.GetLoc` in `handler_oploc.go`), leaked through `LOC_FIND` (via `serverLocOps.GetLoc`), and appeared in `LocIterator`/`LOC_FINDALLZONE` (also yielded forward instead of TS's reversed order from `getAllLocsSafe(true)`)) **FIXED** on branch `fix/h-loc-cluster` (`cd0c6468`): `Server.GetLoc` (`loc_lookup.go`) now gates on `l.IsActive` — closes `entity-base-3` / `h-loc-1` / `zone-sub-5` (LOC_FIND inherits the filter via `serverLocOps.GetLoc`) and makes the existing `serverLocOps.GetLoc`/`LocOps.GetLoc` doc-comments truthful (closes `h-loc-2`). New `LocOps.AllLocsSafe(level, x, z, reverse bool)` method on the `pkg/script` interface, implemented in `serverLocOps` (mirrors TS `getAllLocsSafe(reverse)` — filters `IsActive`, reverses if requested); `LocIterator` (`pkg/script/loc_iterator.go`) routes through it with `reverse=true` per TS `ScriptIterators.ts:378` — closes `h-loc-4`. `AllLocsInZone` stays unfiltered (TS `MAP_LOCADDUNSAFE` at `ServerOps.ts:212-252` uses `getAllLocsUnsafe()` and does its own per-loc `{isActive, type.active, WALL-only-isActive}` checks; filtering `AllLocsInZone` would break the WALL-only branch). Test pin: `TestServerGetLocReturnsLocWhenPresent` / `*FiltersByTypeID` had silently relied on the bug (raw-append leaves `IsActive=false`, GetLoc with no filter still returned them), so the existing seeds now set `IsActive=true` post-append to preserve named intent; new `TestServerGetLoc_FiltersInactiveLoc` pins the negative side — closes `h-loc-6`. Tests: `TestServerGetLoc_FiltersInactiveLoc` + `TestServerLocOps_AllLocsSafe_FiltersInactiveAndReverses` (two subtests: reverse=true and reverse=false, each pins filter + order) + `TestLocIteratorRoutesThroughAllLocsSafeWithReverseTrue` (precise routing-contract pin — fixture populates BOTH mock methods so a regression to `AllLocsInZone` surfaces as "AllLocsSafe call count: got 0, want 1" rather than an upstream empty-iterator path). Three toggle-off proofs verified independently (revert the `IsActive` filter, the `AllLocsSafe` filter, or the LocIterator routing — each goes RED only on its matching test). Coupled test-helper edits: 7 raw `zn.Locs = append` seed sites set `IsActive=true` post-append so component-gate, OpLoc-success-path, viewport-boundary, missing-LocType (3 OpLoc variants), and loctype_nil debug-gate scenarios continue to reach their intended gates instead of bailing at the new `getloc_nil` short-circuit — `seedLocAt` (handler_component_gate_test.go), 5 sites in handler_oploc_test.go, 1 in interaction_debug_test.go. Also added a no-op `AllLocsSafe` to two existing fakes (`fakeLocOps` in `pkg/script/loc_ops_test.go`, `mapLocAddUnsafeOps` in `pkg/script/handlers_map_test.go`) so they still satisfy the (now-larger) `LocOps` interface. `h-loc-3` (LOC_ADD `CoordValid` range check) is a different root cause and remains open; the audit-noted `entity.Loc.IsValid()` always-true behaviour is a deliberate, documented layering divergence (pkg/entity cannot depend on modules/world; the in-world-right-now check lives on `IsActive`, gated by world-module helpers) and not in any cluster row. `go test ./modules/world/` green (150.1s) + `./pkg/script/` green (0.07s) (`-race` unavailable — no C compiler). Six rows moved to `docs/PORTING-CLOSED.md`. `med-bundle-2` (4 MED picks across disjoint files, single ff-merge per the med-bundle-1 template) **FIXED** on branch `fix/med-bundle-2`: `player-net-5` (`503e093f`) — TS `NetworkPlayer.updateStats` (NetworkPlayer.ts:330) gates the per-tick run-energy emit on `Math.floor(re)/100 !== Math.floor(lre)/100`; for integer re/lre that's `re !== lre`, so TS emits on ANY internal change. goscape's int-division gate `re/100 != lre/100` suppressed same-wire-byte changes (e.g. 10000→10050: both bytes 100 → no packet). Fix: gate on `p.runenergy != p.lastRunEnergy` (the wire encoder is unchanged; only emission frequency now matches TS). The pre-existing `TestUpdateStatsRunEnergyCoarseGrain` silently pinned the bug behavior; replaced with `TestUpdateStats_RunEnergy_EmitsOnAnyChange` covering all 4 cases (first-tick / same-byte-bump / cross-byte-bump / no-change). `npc-core-1` (`5df2d406`) — TS `Npc.resetEntity(true)` at Npc.ts:307 calls `resetDefaults()` (Npc.ts:411-425) which clears target/targetOp/apRange/apRangeCalled/targetSubject/faceEntity/timerInterval and sets `masks |= entitymask`. goscape's `resetEntityForRespawn` omitted that call entirely; a respawned NPC kept stale interaction state from its previous life. Fix: invoke `n.resetDefaults()` after the varsString fill, then re-apply the apRange/apRangeCalled/targetSubject/timerInterval resets inline — goscape's `resetDefaults()` is the NAI-11-stripped subset (target/targetOp/faceEntity/masks only), so the stripped fields are handled at the respawn site. `TestResetEntityForRespawn_AppliesResetDefaultsTSFidelity` pins all 8 reset axes. `npc-ai-4` (`b9a31844`) — TS `wanderMode` (Npc.ts:697-715) gates ONLY on `moverestrict !== NOMOVE && Math.random() < 0.125`, then calls `randomWalk(wanderrange)` UNCONDITIONALLY. goscape's pre-fix predicate added `&& n.typ.WanderRange > 0`, suppressing the wander roll entirely for 0-range NPCs (a drifted 0-range NPC could only return home via the 500-tick teleport). Fix: delete the `&& WanderRange > 0` clause; the inner block is already TS-faithful when WanderRange=0 (rand.IntN(1)=0 → dx=dz=0 → queues (startX, startZ) only when off-spawn, matching TS randomWalk(0)). `TestWanderMode_ZeroRange_DisplacedNpc_QueuesSpawnReturn` pins the 1/8 cadence empirically (~100/800 hits post-fix, 0/800 pre-fix). `h-loc-3` (`8dcb08ce`) — TS `LOC_ADD` (LocOps.ts:23) calls `check(coord, CoordValid)` FIRST, before the type/angle/shape/duration validators; CoordValid (ScriptValidators.ts:109) rejects packed coords outside [0, 2^31-1]. goscape's pre-fix `handleLocAdd` skipped CoordValid; with a negative coord, `UnpackCoord` returned garbage and the handler fell through to `LocOps.AddLoc` on a bogus position. Fix: invoke `checkCoord` (handlers_npc.go:55 — the existing TS CoordValid port, reused by every other COORD-typed handler) as the FIRST validator; reuse its (level, x, z) return for the downstream LocsAtCoord/AddLoc calls. `TestLocAddRejectsBadCoord` pins coord=-1 returning `LOC_ADD: coord out of range (-1)` and short-circuiting before any LocOps call. All 4 with toggle-off proofs; `go test ./modules/world/` + `./pkg/script/` green; build/vet/gofmt clean. Four rows moved to `docs/PORTING-CLOSED.md`. `med-bundle-3` (4 MED picks across 2 fresh files: `pkg/script/handlers_player.go` + `pkg/script/handlers_inv.go`; single ff-merge per the med-bundle-1/-2 template) **FIXED** on branch `fix/med-bundle-3`: `h-player-2` (`dbad8450`) — TS `PlayerOps.ts:769,771` wraps DAMAGE amount and uid in `check(state.popInt(), NumberNotNull)`; goscape's `handleDamage` validated only hitType, so `amount=-1` (script null sentinel) reached `player.ApplyDamage(-1, ...)` where TS would have aborted at the popInt site, and `uid=-1` produced a silent lookup miss. Fix: insert `checkNotNull` on amount (after the first PopInt) and on uid (after the third PopInt) in the same order TS pops + validates them; doc-comment updated to enumerate the three validators per slot. `TestDamage_NullAmountRejected` and `TestDamage_NullUIDRejected` pin both abort paths (RED→GREEN); `ApplyDamage` verified not to fire on either reject. `h-player-3` (`f916e5de`) — TS `PlayerOps.ts:240` (FACESQUARE), 440 (P_TELEJUMP), 448 (P_TELEPORT) all wrap `state.popInt()` in `check(..., CoordValid)`; `CoordValid` (ScriptValidators.ts:109) rejects packed coords outside [0, 2147483647] including `-1` (the universal null sentinel for COORD-typed script ints). goscape's three handlers skipped the check and called `unpackCoord` directly on the raw popped int, so a negative packed value was silently bit-masked into a garbage tile and forwarded to `FaceSquare`/`Teleport`/`TeleJump`; sibling `P_WALK` already calls `checkCoord` (internal inconsistency, now closed). Fix: route each handler's popped coord through `checkCoord` (the same helper LOC_ADD now uses post `h-loc-3`) and short-circuit on error; for P_TELEPORT the existing argCoord+(level,x,z) names are preserved so the NodeDebug log block downstream is untouched. Three RED→GREEN tests: `TestPTeleportRejectsBadCoord`, `TestPTeleJumpRejectsBadCoord`, `TestFaceSquareRejectsBadCoord` each push coord=-1, assert the `"<OP>: coord out of range"` error substring, and verify the corresponding `mockPlayer` call counter stays at 0. `h-inv-1` (`a4180f1d`) — TS `InvOps.ts:592-596` calls `player.invAdd(toInvType.id, ..., completed)` with NO 4th arg, so `assureFullInsertion` defaults to true (Player.ts:1496) — destination Add is all-or-nothing. goscape's `handleInvMoveItemUncert` passed `AddOpts{Stackable: ...}` without setting `AssureFullInsertion`, leaving the zero-value false, which produced a silent partial-fill divergence: when `toInv` has insufficient room (`count > free` for non-stackables, or stack overflow for stackables), TS rolls back the Add entirely while goscape added as much as fit and dropped the overflow. Because the source items are already Removed by the time the Add runs, the divergence is observable as: post-fix the destination is unchanged on overflow (TS-faithful); pre-fix it was partial-filled and the overflow disappeared. Fix: set `AssureFullInsertion: true` on the destination `AddOpts` to match the TS default. `TestInvMoveItemUncert_NearFullDest_AssuresFullInsertion` is a RED→GREEN regression pin (destination main inv cap=28 pre-filled with 26 non-stackable swords → free=2; moving 5 swords from bank with count(5)>free(2); post-fix asserts main retains 26 swords; pre-fix observed 28 from partial-fill). The cert-direction sibling `INV_MOVEITEM_CERT` is out-of-scope (separate handler, separate audit pass). `h-inv-2` (`0c780135`) — TS `InvOps.ts:634-640` chains `check(inv, InvTypeValid)` THEN `check(category, CategoryTypeValid)`. goscape's `handleInvTotalCat` ran only the inv check and walked the slot loop with `category=-1` treated as a literal Category value — no obj matched, so the handler silently pushed `total=0` where TS would have aborted at the popInt site. Fix: call `checkCategoryType` (`handlers_npc.go:159` — the existing partial-validator port, S7f-D3, which rejects `-1` only; the count-bound check is gated on the missing CategoryType config loader) after `checkInvType`, mirroring TS's two-stage validator chain. `TestInvTotalCat_RejectsNullCategory` is a RED→GREEN regression pin (`category=-1` must produce `"INV_TOTALCAT: category null(-1)"` error instead of silent `total=0`); existing `TestInvTotalCat` happy-path remains green. All 4 with toggle-off proofs; `go test ./modules/world/` + `./pkg/script/` green (150.1s + 0.07s, `-race` unavailable — no C compiler); build/vet/gofmt clean. Four rows moved to `docs/PORTING-CLOSED.md`. `med-bundle-4` (4 MED picks across disjoint files — `pkg/script/handlers_config.go` (paramLookup), `pkg/script/handlers_inv.go` + `pkg/script/handlers_obj.go` (performInvAdd signature thread + OBJ_TAKEITEM caller + NAI-153-D3 doc rewrite), `modules/world/player_script.go` (AddXP), `pkg/zone/zone.go` (AddLoc reorder + Revert); single ff-merge per the med-bundle-1/-2/-3 template) **FIXED** on branch `fix/med-bundle-4`: `h-config-4 / h-obj-3` (`08fa3fd6`) — TS `ParamHelper.getStringParam` (ParamHelper.ts:10-16) returns `defaultValue ?? 'null'`; when a ParamType's `defaultString` is unset (TS field default `null`, ParamType.ts:63), every TS caller (OC_PARAM, OBJ_PARAM, LC_PARAM, NC_PARAM, NPC_PARAM, STRUCT_PARAM) sees the literal string "null". goscape stores DefaultString as a Go `string` (zero-value ""), so an unset defaultString surfaced as "" — the string-fallthrough in paramLookup unconditionally pushed pt.DefaultString → a script reading a missing-string param off such a ParamType saw "" where TS would have shown "null". Fix: in paramLookup's string-default branch, push "null" when pt.DefaultString == "" and the configured value otherwise; the goscape loader only writes DefaultString when opcode 5 fires, so "" reliably means "unset" in practice. `TestOcParamMissingKeyStringFallback_NullLiteral` pins OC_PARAM(995, 2): Obj 995 (Coins) has no param 2; ParamType 2 has DefaultString="" (RED `got "", want "null"` → GREEN); sibling `TestOcParamMissingKeyStringFallback` (ParamType 3 with DefaultString="fallback") still passes — non-empty defaults are preserved verbatim. `h-obj-2` (`4b45a416`) — TS OBJ_TAKEITEM (ObjOps.ts:147) calls `Player.invAdd(invType.id, obj.type, obj.count)` WITHOUT the 4th arg, so the bare entity method's `assureFullInsertion` default of `true` (Player.ts:1496) governs — the destination Add is all-or-nothing. TS INV_ADD (InvOps.ts:73) is the foil, passing `false` explicitly. goscape's shared performInvAdd hard-coded AssureFullInsertion=false for both opcodes, producing a partial-fill divergence on tight OBJ_TAKEITEM destinations. The original NAI-153-D3 doc-block acknowledged the gate divergence (no-op for realistic call shapes) but understated the assureFullInsertion divergence — the "comment-lie" called out by the fresh audit. Fix: thread `assureFull bool` through performInvAdd; OBJ_TAKEITEM passes `true`, INV_ADD passes `false`; shared helper's Inventory.Add now carries the caller's bit. Rewrote the NAI-153-D3 doc-block to spell out the actual divergence shape; updated performInvAdd's docstring to match. `TestHandleObjTakeItem_NearFullInv_AssuresFullInsertion`: inv 93 cap 28, slots 0..25 pre-filled with 26 non-stackable swords (free=2), active obj is 5 swords. count(5) > free(2) triggers the gate. Post-fix inv slots 26+27 stay nil (RED→GREEN; pre-fix slot 26 held {Id:558 Count:1}); RemoveObj from world still fires once. Existing TAKEITEM happy-path / lifecycle / invalid-obj / depleted-obj / bad-invType tests stay green. `TestPerformInvAdd_DirectCall` re-pointed to pass `false` explicitly (moral INV_ADD shape, preserves its named intent). `player-core-3` (`28e9dd90`) — TS Player.addXp (Player.ts:1742-1744) opens with `if (xp < 0) throw new Error(...)` — a hard pre-mutation throw that aborts the calling script via the runner-level catch. goscape's (*Player).AddXP omitted the guard and fell through to the `next := min(stats+xp, MaxXP)` math, which silently REDUCED stored XP (then clamped to ≥0) on any negative input. Fix: early-return on `xp < 0` after the existing statBounds(id) gate and before the multi/min/clamp math. The entity-layer guard plugs the silent-reduction surface; the full TS-faithful "script error on negative" path lives at handleStatAdvance (pkg/script/handlers_player.go:582) where TS does NumberNotNull + throws via addXp — that script-error surface is a deferred deviation called out in the new doc-comment (NumberNotNull already rejects -1; the remaining gap is xp ∈ {-2, -3, ...} reaching AddXP and silently no-op'ing instead of script-erroring). `TestAddXP_NegativeInputIsNoop` (renamed from `TestAddXPNegativeClampsAtZero` which pinned the BUG asserting stats=0): seed stats=50/baseLevels=1/levels=1, AddXP(stat, -100, false). Pre-fix RED: stats=0 (silent reduce). Post-fix GREEN: all three fields untouched. Existing `TestAddXPOOBIsNoop` / level-up / changestat / advancestat / allowMulti / NodeXPRate tests stay green — non-negative-input shapes are unaffected. `zone-sub-1` (`a5b46400`) — TS Zone.addLoc (Zone.ts:219-228) sequences: pack coord → (Despawn-only) addTail+locsCount++ → loc.revert() → loc.isActive=true → queueEvent. TS Loc.revert (Loc.ts:50-52) restores `currentInfo = baseInfo`, so the LocAddChange built into the queued event reads the BASE type/shape/angle (the Loc.ts getters surface currentInfo). goscape's Zone.AddLoc skipped Revert() entirely AND captured the LocAddChange bytes BEFORE any state mutation — a Loc whose CurrentInfo had been rewritten by a prior Change() retained that state through AddLoc and emitted the CHANGED shape/angle/type, and ended AddLoc still IsChanged(). Fix: reorder to mirror TS — Despawn-append → loc.Revert() → IsActive=true → encode LocAddChange (now reading the reverted CurrentInfo) → queueEvent. (*entity.Loc).Revert() already exists at pkg/entity/loc.go:72 with the TS-equivalent body; this fix just calls it. `TestAddLocRevertsCurrentInfoBeforeEmittingEvent`: NewLoc with BaseInfo (type=100, shape=5, angle=2), Change(101, 6, 1) to mutate CurrentInfo, AddLoc. Pre-fix RED on all four assertions — (1) CurrentInfo stayed 0x298065 (changed) want 0x314064 (base); (2) IsChanged()=true want false; (3) emitted shapeAngle byte=0x19 ((6<<2)|1) want 0x16 ((5<<2)|2); (4) emitted locID=101 want 100. All four GREEN post-fix. Sibling AddLoc/ChangeLoc/RemoveLoc tests stay green — they use unmutated CurrentInfo == BaseInfo locs, so explicit Revert() is a no-op for them. All 4 with clean RED→GREEN proofs; `go test ./pkg/script/ ./pkg/zone/ ./modules/world/` green (0.06s + 0.005s + 150.1s, `-race` unavailable — no C compiler); build/vet/gofmt clean. Four rows moved to `docs/PORTING-CLOSED.md`. `med-bundle-5` (4 MED picks across 3 disjoint code files — `modules/world/obj_lookup.go` (zone-sub-4 — audit-row path `obj_lookup.go:46-54` is at `modules/world/`, not `pkg/zone/`), `pkg/objtype/objtype.go` (cfg-onl-2), `modules/world/player_script.go` (player-core-1/pathing-4 + player-script-7 at far-apart hunks L654 vs L1274 + StopAction at L1294); single ff-merge per the med-bundle-1/-2/-3/-4 template) **FIXED** on branch `fix/med-bundle-5`: `zone-sub-4` (`d7f1a28b`) — TS `Zone.getObjOfReceiver` (Zone.ts:362-369) iterates `getObjsSafe` (Zone.ts:423-429) which gates each yielded obj on `obj.isValid()` — the hash-less form reduces to `count >= 1 && Entity.isActive` (Obj.ts:52-62). goscape's pre-fix `(*Server).getObjOfReceiver` loop matched on (x,z,type,receiver) alone, so a depleted (count<1) or removed-but-still-linked (!isActive) obj with a matching ReceiverID was returned to `World.AddObj`'s merge-decision path (world_zone.go:146), silently merging a fresh drop into a stale pile. Sibling `(*Server).GetObj` (obj_lookup.go:18) already carries the same isValid filter from the h-loc cluster work; this commit closes the gap on the exact-receiver variant. New `TestGetObjOfReceiver_SkipsInvalidObjs` pins both halves (depleted + inactive) with explicit assertion messages and a healthy-private-merge-target control to prove the filter is not over-broad (RED→GREEN; toggle-off reproduces RED on both sub-assertions). `cfg-onl-2` (`0e8d5426`) — TS `ObjType.ts:69-73` (F2P param-autodisable fixup) uses `ParamType.get(key)?.autodisable` — the optional-chain silently no-ops when the ParamType lookup misses, leaving the param in place. goscape's pre-fix `applyPostDecodeFixups` (objtype.go:112) did a raw `ptc.Configs[k]` slice index. Two panic surfaces: (a) out-of-range key — when a config carries a `Params` key `>= len(ptc.Configs)` the slice index panics ("index out of range"); (b) nil slot — a sparse cache leaves `ptc.Configs[k] = nil` and the chained `.AutoDisable` read nil-derefs. TS path is benign on both because optional-chain short-circuits to undefined (falsy). Fix mirrors the chain: bounds-check the index, nil-check the slot, then read AutoDisable. Three new tests: `TestApplyPostDecodeFixupsF2P_OutOfRangeParam_NoPanic` (pre-fix RED panic `"index out of range [99] with length 2"`, post-fix completes and leaves param in place); `TestApplyPostDecodeFixupsF2P_NilParamTypeSlot_NoPanic` (in-range nil slot); `TestApplyPostDecodeFixupsF2P_AutoDisableTrue_DeletesParam` control test proving the AutoDisable=true delete path still fires so the new guards are not over-broad. `player-core-1 / pathing-4` (`77e22412`) — TS `Player.faceSquare` (Player.ts:1898-1900) calls `focus(CoordGrid.fine(x,1), CoordGrid.fine(z,1), true)`. `PathingEntity.focus` (PathingEntity.ts:321-333) unconditionally writes `faceAngleX/Z` BEFORE the client gate (L325-326), then writes `faceSquareX/Z` inside it (L329-330). goscape's pre-fix `(*Player).FaceSquare` only wrote `faceSquareX/Z` plus the mask. The missed `faceAngleX/Z` writes matter because faceAngle is the persistent resting orientation that survives the per-tick faceSquare reset (`effectiveFaceCoord` at player_script.go:645 falls back to it when faceSquare resets to -1 each tick — see `TestResetMasksResetsFaceSquare`); a P_FACESQUARE issued without a follow-up walk step left faceAngle stuck at its prior value (typically south from `unfocus()`), so the next tick's forced FACE_COORD low-def emit silently re-oriented the entity to that stale direction. New `TestFaceSquare_WritesFaceAngle` pins both halves at the focus fine coord (Fine(x,1) = x*2+1) with explicit pre-call capture of the southern faceAngle to prove the write actually changes it (RED `got (6401,6399), want (6421,6421)` → GREEN). `TestResetMasksResetsFaceSquare`'s narrative comment realigned (the "(south)" annotation was the pre-fix accident — TS-faithful faceAngle is now the focus coord). `player-script-7` (`0c41ac98`) — TS `Player.clearPendingAction` (Player.ts:950-953) is just `clearInteraction() + closeModal()`. `clearInteraction` (PathingEntity.ts:550-555) resets target/targetOp/targetSubject/apRange/apRangeCalled. goscape's pre-fix `(*Player).ClearPendingAction` did a partial inline reset (target + targetOp only), leaving apRange / apRangeCalled / targetSubject stuck at their last interaction's values. Many handlers funnel through `ClearPendingAction` (handler_opheld.go, handler_op_player.go, minimap-walk modal-close — 8 callsites), so any of them could carry a stale apRange / apRangeCalled / targetSubject into the next SetInteraction. Post-interaction-6 `(*Player).ClearInteraction` is itself TS-faithful, so delegating gives the full TS-shape with no duplicated knowledge; interactionKind is goscape-specific (outside TS's clearInteraction) — preserved as a defensive reset to InteractionEngine. Coupled cleanup: player-script-1's LANDED `StopAction` added an explicit leading `ClearInteraction` call as a defensive cover for player-script-7's gap; with the gap closed, the explicit leading call is now redundant and dropped to match TS `Player.stopAction` (Player.ts:944-947) = `clearPendingAction() + unsetMapFlag()` exactly (existing `TestStopAction_ClearsWaypointAndEmitsUnsetMapFlag` stays green). New `TestClearPendingAction_FullyClearsInteractionState` pins all three post-fix invariants (apRange=10, apRangeCalled=false, targetSubject fully -1) with explicit pre-call setup at the bug-leaking values (RED on all three sub-assertions → GREEN). All 4 with clean RED→GREEN proofs + toggle-off proofs; `go test ./modules/world/ ./pkg/objtype/` green (150.7s + 0.01s, `-race` unavailable — no C compiler); build/vet/gofmt clean. Four rows moved to `docs/PORTING-CLOSED.md`. `med-bundle-6` (4 MED picks across 4 disjoint code files — `modules/world/player_script.go` + new helper in `modules/world/reboot.go` (world-tick-2 — `CanAccess` shutdown short-circuit and a new `(*Server).shutdown()` getter), `modules/world/npc_interaction.go` (npc-core-2 — wanderMode + updateMovement live `n.typ.MoveRestrict` reads), `pkg/script/handlers_server.go` (h-server-1 — `MOVECOORD` routes through `coordgrid.PackCoord`), `pkg/zone/list.go` + doc-comment update on `modules/world/loc_tracker.go` (datastruct-db-1 — `DoublyLinkList.All` captures next/prev before yield); single ff-merge per the med-bundle-1/-2/-3/-4/-5 template) **FIXED** on branch `fix/med-bundle-6`: `world-tick-2` (`792cd247`) — TS `Player.canAccess` (Player.ts:805-812) short-circuits to `true` whenever `World.shutdown` is true (World.ts:197-199 — `shutdownTick != -1 && currentTick >= shutdownTick`), with the TS comment spelling it out: "once the world has gone past shutting down, no protection rules apply". This relaxation is what lets the shutdown drain complete — handler resolutions, teleport-to-spawn, and other forced operations must not be blocked by a stuck modal, a delayed flag, or a stored protected script. goscape's `(*Player).CanAccess` (modules/world/player_script.go:400-411) omitted that gate entirely; the doc-comment said "goscape has no global shutdown flag to consult" — outdated since NAI-182 wired up `s.shutdownTick` and the just-landed `world-tick-1` fix added direct force-removal at the 1024-tick exhaustion. Fix: added a `(*Server).shutdown()` helper (reboot.go) matching TS `World.shutdown` getter, and inserted a nil-safe early-return at the top of CanAccess: when `p.client.server.shutdown()` is true, return true unconditionally. The two nil guards on `p.client` and `p.client.server` tolerate the bare-Player test fixtures (`newPlayer` / `newTestClient`) that intentionally don't wire a server — those preserve the existing `TestPlayerCanAccess` four-case truth table by falling through to the default path with `shutdown()=false` (zero-value `shutdownTick=-1`). Doc-comment rewritten to cite TS L806-808 with the verbatim "no protection rules apply" rationale. New `TestCanAccess_ShutdownRelaxation` stacks every block predicate (delayed + modalMain + activeScript with PtrProtectedActivePlayer) on a player wired to a server, then walks four shutdown states: shutdownTick=-1 (precondition: blocks fire); pending (currentTick<shutdownTick: blocks fire); past-deadline (currentTick>shutdownTick: relaxation lifts blocks); at-deadline (currentTick==shutdownTick: TS uses >= so also lifts). Toggle-off proof: removing the early-return reproduces RED on both past-deadline and at-deadline. New `TestCanAccess_NilServerSafe`: bare Player from `newPlayer/newTestClient` (no server wired) must reach the default true branch via the nil guard, not nil-deref. `npc-core-2` (`1fa39bf0`) — TS `Npc.updateMovement` (Npc.ts:337-341) and `Npc.wanderMode` (Npc.ts:697-703) both open with `const type = NpcType.get(this.type)` and read `type.moverestrict` on every tick, so a `ChangeType` swap to a NoMove (or out-of-NoMove) type takes effect immediately on the next movement/wander tick. goscape's `n.moveRestrict` is a frozen snapshot captured at NewNpc (npc.go:187 — `moveRestrict: MoveRestrict(typ.MoveRestrict)`); `changeTypeImpl` (npc_masks.go:87) refreshes `n.typ` to point at the new NpcType, but never refreshes `n.moveRestrict` — so an NPC ChangeType'd into a NoMove type kept walking, and one ChangeType'd out of NoMove stayed frozen. The bug is symmetric. Fix: both sites now read `MoveRestrict(n.typ.MoveRestrict)` — the live value from the typ pointer that ChangeType already keeps fresh. `wanderMode` already had `if n.typ == nil { return }` at the top, so the live read is unconditionally safe; `updateMovement` has no such pre-flight, so the new code falls back to the frozen `n.moveRestrict` only when `n.typ == nil` (preserves the existing nil-typ test path at npc_interaction_test.go:653 which asserts that step still proceeds; production NPCs always have typ wired). New `TestUpdateMovement_LiveMoveRestrict`: NPC constructed with MoveRestrict=Normal (frozen `n.moveRestrict=Normal`), then `n.typ.MoveRestrict` mutated to NoMove simulating a ChangeType refresh — updateMovement must return false + reset directions (live NoMove short-circuit). New `TestWanderMode_LiveMoveRestrict`: same setup; over 400 wander ticks ZERO waypoints must be queued (pre-fix queues ~50). Toggle-off proofs on both halves confirmed. Existing wander frequency / 0-range / nil-typ tests stay green. `h-server-1` (`5f3fe9b5`) — TS `ServerOps.ts:106` packs the result via `CoordGrid.packCoord` (CoordGrid.ts:136-138): `(z & 0x3fff) | ((x & 0x3fff) << 14) | ((level & 0x3) << 28)`. goscape pre-fix packed raw at `handlers_server.go:96`: `(level << 28) | (cx << 14) | cz` — any cx (or cz) delta that pushed the post-offset value above 0x3fff (16383) bled into the level field, and any level above 3 bled past bit 31 into the sign bit. Concretely: start cx=0x3fff with delta +1 → cx=0x4000; pre-fix OR-shift lands the 0x4000 bit at bit 28 (lowest level bit) → unpacked level reads as 1 instead of 0. Fix: route the push through `pkg/coordgrid.PackCoord` (coordgrid.go:167 — already the byte-equivalent port of TS CoordGrid.packCoord, used across pack/* + rsbuf for the same wire shape). New `TestMoveCoord_AppliesPackingMasks` starts at (level=0, cx=0x3fff, cz=0) with x=+1 delta and asserts unpacked level=0, cx=0x0000, cz=0x0000 (TS-faithful mask). Pre-fix RED: `level bits: got 1, want 0`. Toggle-off proof: reverting the masked `PackCoord` call to the raw OR-shift reproduces RED with the exact "cx=0x4000 overflow must NOT bleed into level" message. Existing `TestMoveCoord` (small in-bounds values) stays green — masks have no observable effect when cx/cz/level are within their respective ranges. `datastruct-db-1` (`327ca754`) — TS `DoublyLinkList.all` (datastruct/DoublyLinkList.ts:73-87) captures `this.cursor` (which is the NEXT pointer) BEFORE each yield and restores it after, exactly so a yield body that Unlinks the just-yielded node — Unlink clears the node's `next2/prev2` pointers — does not strand the iterator. goscape pre-fix at `pkg/zone/list.go:68-84` advanced via `n = n.next` (or `n = n.prev`) AFTER yield, so if yield called `Unlink` on n the loop terminated at n (n.next was cleared to nil by Unlink). The `loc_tracker.go` doc-comment had a workaround sentence telling callers to snapshot before iterating. Fix: capture next (or prev) BEFORE yield, mirroring TS L77-80 1:1 (goscape doesn't need a cursor field — the local `save` is the same idea). Removing OTHER nodes during a yield body (specifically the saved next pointer) is still unsafe — TS shares the same limitation; snapshot-first remains the right pattern for callers that touch more than the current node, and `loc_tracker.go`'s doc-comment is updated to spell that out. New `TestDoublyLinkList_AllForward_SurvivesMidIterationUnlink`: list `[1,2,3,4,5]`; yield body Unlinks the element with Value=2; full iteration must yield `[1,2,3,4,5]` (pre-fix stops at 2 because Unlink clears `n.next`; post-fix continues). New `TestDoublyLinkList_AllReverse_SurvivesMidIterationUnlink` mirrors the above for reverse=true. Toggle-off proofs verified on both directions. All 4 with clean RED→GREEN proofs + toggle-off proofs; `go test ./modules/world/ ./pkg/zone/ ./pkg/script/` green (`-race` unavailable — no C compiler); build/vet/gofmt clean. Four rows moved to `docs/PORTING-CLOSED.md`. `med-bundle-7` (4 MED picks across 4 fully-disjoint fresh-file packages — `pkg/objtype/seqtype.go` (cfg-media-1 — SeqType opcode-1 bounds-guard removal), `pkg/io/packet/packet.go` (io-packet-4 — GJStr drops final byte on no-terminator), `pkg/pack/compiler/symbols.go` (pack-media-compiler-1 — 7 missing ScriptVarType cases), `modules/world/config.go` (logger-transport-3 — `world.tcp-read-timeout` default 5s→30s); single ff-merge per the med-bundle-1..-6 template) **FIXED** on branch `fix/med-bundle-7`: `cfg-media-1` (`5208b685`) — TS `SeqType.decode` opcode-1 at `SeqType.ts:95-102` unconditionally derefs `SeqFrame.instances[this.frames[i]].delay` when per-frame delay reads 0; if `frames[i]` is OOR, TS throws TypeError and aborts the parse. goscape pre-fix wrapped the deref in `idx >= 0 && idx < len(Instances)`, silently falling through to the L101 default of `d = 1` and masking the bad-data condition. Fix: drop the bounds-check conditions; nil-frames guard preserved as CONFIRMED-EXCEPTION (additive robustness; production callers wire frames before Decode). `TestSeqTypeDecode_DelayZeroOutOfRangeFramesIndex_Panics` pins the new behaviour with deferred recover; existing in-range + nil-frames tests stay green. Coupled `pkg/pack/seq_roundtrip_test.go` fixture re-point: `TestPackSeqRoundTrip` used `&SeqFrameConfigs{}` with empty Instances and packed a frame at index 0; pre-fix the bounds guard caught the OOR and emitted `delay=1`, post-fix it would nil-deref. Added explicit `delay1=1` to the test script to sidestep the L97 fallback entirely (test scope is Loops/Priority/Frames round-trip, not delay-fallback). `io-packet-4` (`17094fdb`) — TS `Packet.gjstr` at `Packet.ts:267-276` reads each byte BEFORE the `(b !== terminator && pos < length)` check; on a buffer with no terminator the final iteration reads the last byte (pos advances past it) and the AND short-circuit exits without appending — so TS drops the final byte from the returned string while still consuming it. goscape pre-fix's no-terminator branch sliced `Data[start : start+length]` with `length = Pos-start`, keeping the final byte TS would have dropped (trailing-garbage character on any unterminated JagString read). Fix: `length := p.Pos - start - 1` in the no-terminator branch only; terminator-found branch unchanged. New `TestPacket_GJStr_NoTerminator_DropsFinalByte` pins both shape ("hello" → "hell") and consumption (Pos advances to len); existing terminator-bearing tests stay green. `pack-media-compiler-1` (`7ee78c9b`) — TS `ScriptVarType.getType` at `ScriptVarType.ts:28-83` has 25 case arms; goscape's `scriptVarTypeName` (pkg/pack/compiler/symbols.go:175-216) covered 18 and fell through to "unknown" for the remaining 7 (`AutoInt` 255, `Varp` 86, `PlayerUid` 112, `NpcUid` 78, `NpcStat` 254, `Idkit` 75, `Dbrow` 208). All seven constants exist in `pkg/objtype/scriptvartype.go:11-35`; only the name-rendering switch was incomplete, so every compiler symbol whose declared type was one of those 7 had its type name rendered as the literal string "unknown" in symbol-table output. Fix: insert the 7 case arms in objtype declaration order, immediately before the default arm. `TestScriptVarTypeName_KnownCodes` table extended with 7 new entries; pre-fix all 7 fail in one run with `scriptVarTypeName(N) = "unknown", want "X"`. `logger-transport-3` (`e6a7f4f9`) — TS `TcpServer.ts:19` sets per-connection idle-socket timeout to 30000 ms via `s.setTimeout(30000)`. goscape's `TCPServerReadTimeout` flag (modules/world/config.go:77) drove the equivalent behaviour via `SetReadDeadline` but defaulted to 5s — six times faster than TS, so idle keep-alive clients could be disconnected aggressively where TS would have waited. Fix: default `5*time.Second` → `30*time.Second`; debug-socket mode (NodeDebugSocket=true at server.go:830) already bypasses the deadline and is untouched. New `TestConfigTCPServerReadTimeoutDefault` pins the new default; no operator config in `deploy/` overrides this flag so production deployments inherit it. All 4 with clean RED→GREEN proofs + toggle-off proofs; `go test ./pkg/objtype/ ./pkg/io/packet/ ./pkg/pack/... ./modules/world/` green (~150s incl. modules/world; `-race` unavailable — no C compiler); build/vet/gofmt clean. Four rows moved to `docs/PORTING-CLOSED.md`. Next: all CRIT+HIGH closed plus sixty MED (`rsbuf-npc-1`, `interaction-4`, `world-tick-1`, `interaction-6`, `interaction-7`, `player-script-1`, `npc-hunt-1`, `npc-hunt-2`, `npc-hunt-3`, `pathing-2`, `player-net-2`, `player-net-3`, `player-net-1`, `npc-ai-3`, `player-core-2`, `npc-ai-5`, `pathing-5`, `interaction-5`, `entity-base-3`, `h-loc-1`, `zone-sub-5`, `h-loc-2`, `h-loc-4`, `h-loc-6`, `player-net-5`, `npc-core-1`, `npc-ai-4`, `h-loc-3`, `h-player-2`, `h-player-3`, `h-inv-1`, `h-inv-2`, `h-config-4 / h-obj-3`, `h-obj-2`, `player-core-3`, `zone-sub-1`, `zone-sub-4`, `cfg-onl-2`, `player-core-1 / pathing-4`, `player-script-7`, `world-tick-2`, `npc-core-2`, `h-server-1`, `datastruct-db-1`, `cfg-media-1`, `io-packet-4`, `pack-media-compiler-1`, `logger-transport-3`, `world-tick-5`, `login-server-4`, `pathfinder-3`, `util-1`, `friend-server-1`, `pathfinder-1`, `inventory-2 / gap-server-codec-models-1`, `world-ops-3`, `world-ops-2`, `world-tick-4`, `h-config-3`, `net-client-h-social-5`); med-bundle-8 also closes the COMMENT-LIE row `npc-ai-8` (the tick.go:912-916 despawn comment's "tick_recovery covers the panic case" claim becomes truthful once recoverNpc is wired) and the explicit dup row `player-core-9` (same lines as util-1) — both ledger-only (never listed in PORTING.md Open). med-bundle-9 closes 4 small MED picks across 4 fully-disjoint packages (`modules/friends/repository.go` for `friend-server-1` — FIRST touch of modules/friends/ by any bundle; `pkg/pathfinder/routefinder/routefinder.go` for `pathfinder-1` — FIRST touch of pkg/pathfinder/routefinder/ in this arc; `modules/world/inv_update.go` for `inventory-2 / gap-server-codec-models-1` — merged-alias finding at the encoder boundary, counted as one slot; `modules/world/npc_registry.go` for `world-ops-3` — at line-range disjoint from med-bundle-2's `npcResetTypeSubsystemTeleportOnRespawn`). All 4 with clean RED→GREEN proofs + toggle-revert proofs; `go test ./modules/friends/ ./pkg/pathfinder/... ./modules/world/` green (~149s + 11s + 1s incl. modules/world; `-race` unavailable — no C compiler); build/vet/gofmt clean on touched files. Four rows moved to `docs/PORTING-CLOSED.md`. med-bundle-10 closes 4 more small MED picks across 4 disjoint files (`modules/world/server.go` for `world-ops-2` — clear NPC-collision footprint on removePlayer matching `World.ts:1601`; `modules/world/reboot.go` for `world-tick-4` — `tickRate=0` acceleration after `duration>2` matching `World.ts:1222-1225`, line-range disjoint from world-tick-1/2's processShutdown hunks; `pkg/script/handlers_config.go` for `h-config-3` — paramLookup falls through to default on type mismatch matching `ParamHelper.ts:10-24`, hunks disjoint from med-bundle-4's h-config-4 default-branch fix at the same function; `modules/world/handler_interface.go` for `net-client-h-social-5` — IdkSaveDesign validates even when `s.idkTypes` is nil matching `IdkSaveDesignHandler.ts:18-35`, with a coupled re-point of `TestHandleIdkSaveDesignColorOutOfBounds` per the cfg-media-1 precedent so the color guard remains the test's discriminator now that the idk gate rejects nil-registry input). One pick-swap mid-bundle: `friend-server-5` was scoped out after the schema-decoupling note in `modules/friends/db.go` clarified the federated-DB design ("no account FK; orphan rows accepted as federation trade-off") — closing it cleanly would require either a cross-RPC existence check into the login store or formalising the federation trade-off as a CONFIRMED-EXCEPTION, neither a bundle-slot decision. `net-client-h-social-5` replaced it. All 4 with clean RED→GREEN proofs + toggle-revert proofs; `go test ./pkg/script/ ./modules/world/` green (~150s incl. modules/world; `-race` unavailable — no C compiler); build/vet clean. Four rows moved to `docs/PORTING-CLOSED.md`. med-bundle-11 closes 4 more small MED picks across 4 disjoint packages (`modules/asset/rs2cgi.go` for `entry-1` — `tryParseIntDefault` ports JS `parseInt(value)` leading-digit semantics matching TS `TryParse.ts:11-26` (whitespace skip, optional sign, `0x`/`0X` hex prefix, then leading decimal digits — `1x`→1 / `10abc`→10 / `3.5`→3 / `0x10`→16 / `  42`→42 vs strict `Atoi` returning 0); `pkg/pathfinder/routefinder/stepvalidator.go` for `pathfinder-2` — `isBlockedSouthEast` default arm gains the leading `(x+size, z-1, FlagBlockSouthEast)` corner check matching rsmod canonical `step_validator.rs`, mirroring the three sibling diagonals' existing leading-corner gates and closing the SE-only omission for size≥3 actors; `pkg/rsbuf/renderer.go` for `rsbuf-player-2` — both low-def builds (`lowDefFull` + `lowDefNoApp`) pass `suppressChat=false` matching Rust `lowdefinition` (`info.rs:296-346`, which never strips CHAT — only the self-echo `highdefinition` arm does at `info.rs:282-293`), preserving CHAT in the add block so a player chatting the same tick they become visible is heard by new observers; `pkg/script/handlers_core.go` + `pkg/script/handlers.go` for `script-core-2` (dup `h-core-5` closes same commit) — both GOSUB handlers gate `FrameSP >= FrameCapacity` at the TOP and return an error matching TS `CoreOps.ts:194-214` throw→Aborted, so a pathological/miscompiled script that nests GOSUB past 50 frames aborts gracefully where the pre-fix `GosubCall` panic crashed the host goroutine). All 4 picks across 4 fully-disjoint pristine-in-this-arc packages (modules/asset and pkg/rsbuf had no prior fix-arc touches; pkg/pathfinder/routefinder had med-bundle-9's pathfinder-1 at a fully different function; pkg/script had several prior touches but handlers_core.go's handleGosub + handlers.go's handleGosubWithParams were both un-touched in this arc) — confirms the "pristine packages still available" thesis from med-bundle-10's NEXT note. A small `style:` followup commit re-aligns the entry-1 table-comments per gofmt (the rs2cgi_test.go controller-side fixup pattern from med-bundle-5). All 4 with clean RED→GREEN proofs + toggle-revert proofs (entry-1: 6 sub-RED cases for the audit-cited divergences; pathfinder-2: cited assertion message reproduces; rsbuf-player-2: both lowDefFull + lowDefNoApp header bits go RED simultaneously; script-core-2: both handlers panic with the GosubCall message pre-fix, gracefully return error post-fix). `go test -count=1 ./modules/asset/ ./pkg/pathfinder/... ./pkg/rsbuf/ ./pkg/script/` green (~15s total; `-race` unavailable — no C compiler); build/vet clean apart from the documented 5 pre-existing `pkg/util/build/build.go` self-assignment warnings (the #274 operator-flip lines). Four IDs closed across 4 fixes (entry-1 / pathfinder-2 / rsbuf-player-2 / script-core-2 + h-core-5 dup); entry-1 was not in PORTING.md's open-table (audit-ledger-only row), so the PORTING.md row removal is 3 lines for the other 3 picks. med-bundle-12 closes 4 more small MED picks across 4 fully-disjoint packages (`modules/login/db.go` + `handler.go` for `login-server-3` — drop `AND node_id = ?` from the setLoggedOut UPDATE and the nodeID param from the signature so a force-logout from a sibling world can still clear a stale `account_login` row, matching TS LoginServer.ts:438-439,484-485; `pkg/io/packet/packet.go` for `net-server-enc-3` — reimplement PJStr to emit `(rune & 0xff)` per UTF-16 code unit (with surrogate-pair handling via `unicode/utf16.EncodeRune` for supplementary planes), matching TS Packet.ts:330-337 `pjstr` and fixing wire-byte divergence on any non-ASCII player chat / username / debug string; `pkg/script/handlers_player.go` for `h-player-4` — extract a pure `statRandomThreshold` helper using `math.Floor` on float64 to match TS Math.floor-toward-`-∞` for the boosted-stat regime where `(99-level)` flips sign, and remove the `checkStatID` abort that TS PlayerOps.ts:578-586 lacks (relies on `(*Player).Stat` returning 0 for OOB ids); `modules/world/player.go` for `player-net-7` (also gap-client-models-1 / gap-configs-snapshot-netbase-1 coupled per the audit row's merged-alias triple) — add a fourth `handled bool` return to `(*Player).readPacket` and gate the per-tick userLimit/clientLimit/restrictedLimit switch on `handled==true`, matching TS NetworkPlayer.ts:143-152's `handler.handle()===true` gate so unhandled opcodes (e.g. EVENT_CAMERA_POSITION at 189 which has no Go handler) no longer burn per-tick budget slots). All 4 picks across 4 fully-disjoint packages (modules/login burned by med-bundle-8's login-server-4 at handler.go:100/117 but db.go was pristine in this arc and login-server-3 is the first touch of setLoggedOut; pkg/io/packet burned by med-bundle-7's io-packet-4 at packet.go:236-252 but the PJStr write path at L407-412 is line-disjoint; pkg/script/handlers_player.go touched by several prior fixes but the STAT_RANDOM handler at L609-628 was un-touched in this arc; modules/world/player.go burned by player-net-1 + player-net-5 at L1163-1169 and L994 but the L1187-1202 hunk plus the readPacket signature change at L1235-1309 are all disjoint). All 4 with clean RED→GREEN proofs + toggle-revert RED proofs (login-server-3: cited assertion message reproduces; net-server-enc-3: 3 non-ASCII subtests go RED while the ASCII regression-guard subtest stays GREEN, confirming the toggle isolated the bug; h-player-4: both the formula-on-boosted-stats and the OOB-abort gates toggled together, the no-divergence formula subtests stay GREEN; player-net-7: clientLimit=5-vs-0 RED on EVENT_CAMERA_POSITION). gofmt -l clean on all 9 touched code files; no style-fixup commit needed. `go test -count=1 ./modules/login/ ./pkg/io/packet/ ./pkg/script/ ./modules/world/` green (login 0.23s, packet 0.004s incl. TestPJStrNoAlloc, script 0.07s, world 149.9s; `-race` unavailable — no C compiler); build/vet clean apart from the documented 5 pre-existing `pkg/util/build/build.go` self-assignment warnings (#274 operator-flip lines). Four IDs closed across 4 fixes (login-server-3 / net-server-enc-3 / h-player-4 / player-net-7), plus 2 coupled aliases via player-net-7 (gap-client-models-1 / gap-configs-snapshot-netbase-1) — PORTING.md row removal count = 4. The MED queue remains — the other MED/LOW rows in the fresh-audit ledger. **2026-06-01 LOW sweep — NAI-91 closed as NO-DIVERGENCE** `8e5441e3` (`fix/nai-91`): the lone `🚧 TIMING` row in Open deviations was a false-deviation. Comments in `modules/world/player_masks.go:99-107` + `modules/world/npc_masks.go:212-218` claimed "TS resetPathingEntity fires at tick start, goscape fires at tick end → 1-tick lag" — but TS actually calls `resetEntity` → `resetPathingEntity` from `World.processCleanup` (W.ts:1138) which runs at tick end AFTER processClientsOut (CLIENT_OUT at W.ts:1122), identical to goscape's tick.go:166-169 cycle order. Both engines arm the entitymask in tick N's cleanup; both consume it in tick N+1's info-pass — byte-equivalent timing. Comment-only fix; removed `PORTING-EXCEPTION (NAI-91, mask-reset-1-tick-lag)` marker from `(*Player).ResetMasks`. Existing trailing-clear tests at `player_masks_test.go:244+` + `npc_masks_test.go:230+` already pin the contract. PORTING.md "Open deviations" lost its only `🚧 TIMING` row; the 2 remaining `🚧 DOC` rows (NAI-30 BuildArea, NAI-111-D1 protect-bool) stay open pending dedicated investigation of their TS-faithful ports. **2026-06-01 LOW sweep continuation — NAI-30 Bundle 4 closed as FIXED** `5eb1856b` (`fix/nai-30`): the `🚧 DOC` row for BuildArea-flattened was a REAL structural-only divergence (TS Player.ts:320 holds a per-player `BuildArea` struct; goscape had flattened the 4 fields + 3 methods onto Player directly). Per the user direction "be true to TS" (option B refused in favor of option A literal port), unflattened into new `modules/world/build_area.go` with `type buildArea struct { player *Player; loadedZones map[int]bool; activeZones map[int]bool; mapsquares map[uint16]bool; lastBuild int }` mirroring TS one-to-one + 5 methods on `*buildArea` (clear, rebuildZones, shouldRebuild, rebuildScenery, rebuildNormal). Player gains `buildArea *buildArea` constructed via `newBuildArea(p)` after the struct literal so the backref mirrors TS `new BuildArea(this)`. Goscape-only `rebuiltOnce bool` stays on Player as the lone NAI-93-divergence-bookkeeping field (forced because tick.go's processLogins sets originX to a real coord BEFORE rebuildNormal runs in processInfo, so TS's originX=-1 first-build sentinel pattern cannot work). TS-fidelity behavior change inside rebuildScenery: stopped clearing activeZones — TS BuildArea.rebuildNormal at BuildArea.ts:71,90 only clears mapsquares + loadedZones, never activeZones (the activeZones clear happens at the top of rebuildZones at BuildArea.ts:33). 28 production + 56 test refs migrated via sed-batched `p.X` → `p.buildArea.X` across 7 files. Existing R-D2 test `TestRebuildScenery_DoesNotPrePopulateActiveZones` → renamed `TestRebuildScenery_DoesNotTouchActiveZones` with strengthened assertion (pre-set sentinel must survive rebuildScenery and be cleared by the subsequent rebuildZones call). Full `go test -count=1 ./modules/world/` green (149.191s); `go test -count=1 ./...` green except the pre-existing `pkg/pack` `TestBuildVerify_BUILD_VERIFY_NotPresent` failure. Sole remaining LOW deviation row: NAI-111-D1 protect-bool. **2026-06-01 LOW sweep continuation — NAI-111-D1 closed as FIXED** `83f1cc7c` (`fix/nai-111-d1`): TS Player.protect (Player.ts:359) is a Player-level "is a protected script executing or suspended" gate, distinct from the script-state PtrProtectedActivePlayer pointer (handler pointerCheck source). Goscape's `protectedScriptActive()` derived the gate from `activeScript.Pointers&PAP`, conflating the two. The conflation blocked TS-faithful CloseModal semantics: TS at Player.ts:746 clears `this.protect=false` unconditionally even mid-flight, but goscape applying that clear by stripping PAP-on-state would re-trigger the NAI-53 T3 regression (tut_close inside [label,tutorial_complete] aborted P_TELEJUMP because the handler pointerCheck failed). Per the user direction "be true to TS", split the concerns: new `protect bool` field on Player mirrors TS Player.ts:359 exactly; protectedScriptActive() rewritten as 1-line wrapper `return p.protect`; set/clear lifecycle now mirrors TS one-to-one — runScript entry sets true (TS L2103), resumeOrFinish unconditionally clears post-Execute (TS L2110), Suspended/PauseButton/CountDialog dispatch arm re-sets true if state.Pointers&PAP still set (TS L2141 preserve-when-delayed — derivation matches because Init at runner.go:38 sets PAP iff protect=true), CloseModal clears unconditionally (TS L746 — does NOT touch activeScript.Pointers, preserving NAI-53 T3 regression-guard), ResetMasks defensive tick-end clear (TS L460). 6 fixture sites updated (5 mechanical adjacency-line `p.protect = true` additions alongside existing `activeScript = {Pointers: PAP}` plants; player_test.go truth-table replaced with p.protect-direct table; modal_close_test.go's TestCloseModal_NotDelayed_ProtectedScriptActiveStaysTrue flipped + renamed `...ProtectClearedTSFaithful` with inverted assertion). Sibling test TestCloseModalPreservesInFlightProtectOnResumedScript stays green unchanged (still pins activeScript.Pointers preservation, the NAI-53 T3 regression-guard at the script-state layer). Third LOW-row sweep closure — completes the 3-of-3 LOW deviation row clearance. Full `go test -count=1 ./modules/world/` green (149.517s); `go test -count=1 ./...` green except the pre-existing pkg/pack failure. **PORTING.md "Open deviations" table now has only the indefinitely-deferred MED ARCH-1 tick_recovery / npc_ai try/catch row remaining; all 3 LOW deviation rows closed.** **2026-06-01 ARC RETROSPECTIVE — Arc 27 fix-arc COMPLETE.** After 106 audit IDs closed across the arc (2 CRIT + 5 HIGH from the 2026-05-28 fresh-audit + ~58 MED via 19 four-pack bundles + 3 MED clusters + 7 MED singletons + the script-core-1/-5 coupled-alias dedicated commit + 3 LOW post-bundle-arc sweep closures), the only OPEN row in PORTING.md is the indefinitely-deferred MED ARCH-1 (tick_recovery / npc_ai try/catch), plus 2 LOW perf hotspots that are not TS-divergences and stay on the watchlist. The "Tracking conventions" section above is expanded with the arc's bundle template + file-disjointness rule + #274 flip-prediction protocol + four-way closure-shape taxonomy (✅ FIXED / ✅ EXCEPTION-DOCUMENTED / ✅ NO-DIVERGENCE / ✅ NOT-A-GAP) + EXCEPTION-pre-classification triage rules + historical-regression-vs-conflation rule + env quirks + sed-batched-rename pattern. Future fix-arcs against this codebase should consult that section before treating any row as "structural-only" or "functionally equivalent" — the 2026-06-01 LOW sweep retrofit found that the NAI-91 / NAI-30 / NAI-111-D1 markers each had hidden behavior deltas inside ostensibly equivalent shapes. **STALE-DEFER comment-cleanup sweep** (`293232bf`, comment-only): purged 7 vestigial "stub" / "skeleton" / "deferred" framings whose underlying behavior had long since shipped — `pkg/script/handlers.go` Camera / SPLIT_* / PushVarn/PopVarn / P_WALK headers + `pkg/rsbuf/npcinfo.go` Encode T3.2-SKELETON narrative + `modules/world/npc_player_modes.go` SMART-deferred claim + `modules/world/npc_masks.go` moveSpeed-deferred reframed to CONFIRMED-EXCEPTION net-equivalent (pathing-10 verdict NONE). Re-verified each site against current TS + Go code per the "Tracking conventions" trace-method-bodies rule before purging. The audit ledger at `2026-05-28-ts-parity-audit-fresh.md:974` explicitly tagged these as "STALE-DEFER markers needing comment cleanup". Most other audit-line-974 targets (heropoints.go Stub headers, loc_iterator.go "equivalent" framing) were already addressed by their underlying closures (util-1/-2 in med-bundle-8, h-loc-4/-5 in the h-loc cluster) — only the 7 entries in this sweep remained.
- Arc 28 (2026-06-01): CategoryType subsystem ported — closes gap-world-reload-events-8 / cfg-var-9 / h-npc-3 cluster (3 audit IDs, 6 commits across TDD per-task). Full TS-faithful CategoryTypeValid bound check at checkCategoryType replaces the partial -1-only stub. See docs/PORTING-CLOSED.md.
- Arc 29 (2026-06-01): login-server-9 / gap-db-datastruct-9 (hiscore write-path port) — FIXED fix/hiscore-port; promoted from EXCEPTION-DOCUMENTED (med-bundle-19). Migration 000004 adds hiscore + hiscore_large tables; PlayerLogout now calls updateHiscores (LoginServer.ts:450). Write-path parity only (TS has no serving endpoint). See docs/PORTING-CLOSED.md.
- rev-244 B3 — engine core ported (Engine-TS `e1dea19f..9aadcec4`): PlayerList+pid `94f40331`/`fcc7e212`, entity deltas (setAnim>= `2f10deb6`, regen `dc33a57b`, modals `d5a70fb1`, overlay `ebce9706`), account_id `07e44a61`, InputTrackingBlob `2f67fed2`, rate-limit removal `f4e7571e`, OnDemand `b2e7adac`+`02ce3929`, handshake `1f69f708`, CrcTable `23cbbc02`, PreloadedPacks deleted `59240b70`, HTTP routes `1de71136`, token/WS `130f6583`, MidiPack `0f1ea964` (closes rev244-b2-midi-window), buildArea.clear `7797c9f7`. gap-db-datastruct-4 CLOSED; 3 new PORTING-EXCEPTION ids (crc-compare, ws-origin, ws-ondemand-gate); client smoke + all windows → B6 (user decision). Full correspondence audit in §rev-244 Bundle audit trail above.
- rev-244 B4 — script runtime ported (Engine-TS `e1dea19f..9aadcec4`, 15 script files + 3 externals): opcode renumber `b663bf63`, huntIterator unify `84b8ea2a`/`491822b8` (NPC_FINDNEXT/npc_huntall split), HINT_NPC/PLAYER `631737b7`, DB_GETFIELD full-column `da896c1a`, InvOps untradeable-stop + wealth re-key `de628f37`, NPC_STATHEAL/MAP_BLOCKED/P_OPOBJ `cb4fab32`, BUFFER_FULL + IF_OPENOVERLAY `0d9f0ad4`, runner deltas `294f5c24`/`c6005b60`, count ops `4268ba95`, cycle stats `c321e11d`+`9a4d9b96`+`aeb70ba7`, MAP_PRODUCTION + MAP_LAST* `5cebb3e9`, IF_SETRECOL wire removal `b7c9d08f`, moved-handler citations `f093d4e6`. CLOSED: B2 IF_SETRECOL deferral, B2→B3→B4 overlay chain, NAI-162-D varbit stubs. 1 new PORTING-EXCEPTION id (`rev244-b4-bwout-reset`); cycle-stats 225-era gap closed (user decision); script.dat numbering window → B6. Full correspondence audit in §rev-244 Bundle audit trail above.
- rev-244 B5 — server/login/db ported (Engine-TS `e1dea19f..9aadcec4`, 14 server files + 2 prisma schemas + 2 externals): login schema 000005 `8fddfb4d` (+`d08963c0` — attempts table, per-profile logged_out/logout_time backfill, message + dormant account_session/wealth_event tables, account.logout_time dropped), RATE_LIMITED/HOP_TIMER enum + bytes 16/9 `7eb38361`, 3-in-5s rate limit `53715e4d` (+`6804c746`), 45s hop timer `d5240e66`, getUnreadMessageCount `83a8e6d6` (+`5c05394a`), friends profile proto `704dad98`, multi-profile server `a7234653` (+`30d65a1e`), public_chat username re-key `062a3293` (+`550bade5`), world-side profile carriage + username public-chat log `1d173abc` (+`96e5fa60`), logger report/input_track seam re-key `4e4f8192`. CLOSED: PORTING-EXCEPTION login-server-7, B3 tracker rows 1/2/4/5 (rate limit, world_heartbeat dead-at-pin NO-OP, logger/friends shapes public-half, messageCount). 1 new PORTING-EXCEPTION id (`rev244-b5-startup-profile`); worker files + website-only schema models formally NOT-PORTED. Full correspondence audit in §rev-244 Bundle audit trail above.
- rev-244 B6 — pack pipeline re-baseline (Engine-TS `e1dea19f..9aadcec4`, 31 tools/pack files + 3 externals): modelFlags plumbing `b692e78b`, PackFile registries `2cfec7ea`+`58619dbc`, CR normalisation `481ea70b`, SeqConfig `619bd681`, NpcConfig `b1cb4832`+`658f2f3f`, ObjConfig `88a01023`, InvConfig `b1d1ce01`, IdkConfig/LocConfig/SpotAnimConfig+CRC pins `9e3f0d5b`, wordenc blob+pal.png+cache-arch-0 `8e0beec0`, gzip model/animset/midi archives `27cfb146`, maps gzip+archive-4 `a824e218`, versionlist `0f348913`, PackAll orchestration `c812b781`, clientinterface CRC/!layerId/modelFlags `d3cf8ec0`, Worldmap 244 `3abb07a9`, CompilerSymbols `8ac35749`, compiler deltas `fee9d9f1`+`effb79f2`+`7bdd56e7`, cf-zlib bit-exact port `5e3cbef4`+`79b7bdd8`, byte-parity gate `a69634e7`, windows closed `a977dd5a`, review cleanup `ccf1133a`. Live smoke PASSED (Client-Java `01f1608`): 3 live-finds fixed `4606660a`/`b26d8dd5`/`973e221b`. Byte-parity: 2,671/2,671 reference files identical. CLOSED: B1 DevThread/format-window, B2 map, B3 midi/app.ts/client-smoke, B4 script.dat — all format windows. NOT-PORTED: `updateCompiler()`/BUILD_STARTUP_UPDATE, `createWorker()`, `printError`, `RuneScriptCompiler.ts`. 2 new PORTING-EXCEPTION ids (`rev244-b6-build-stamp`, `rev244-b6-ondemand-zip`); marker count **22** (confirmed). Full correspondence audit in §rev-244 Bundle audit trail above.
- Strange Plant (triffid) `opnpc`/`apnpc` `npc_delay` continuation fix (2026-06-14): the player-side `resumeOrFinish` switch was missing a `case script.NpcSuspended` arm, so a player-anchored script that suspends via `npc_delay`/`npc_arrivedelay` (every `opnpc`/`apnpc` carries an ActiveNpc) had its continuation DROPPED at the `default` "unsupported execution state" arm. `macro_event_triffid.rs2`'s `[opnpc1]` pick handler ends `npc_delay(22); npc_del;` — the dropped `npc_del` left the picked plant alive, so its hostile `ai_timer` resumed and attacked the player after they had picked the fruit. Fix stores the continuation on the active NPC (`state.ActiveNpc.StoreActiveScript`), mirroring TS `Player.executeScript` (`script.activeNpc.activeScript = script`); pin test `TestOpNpcScriptNpcDelayStoresContinuationOnNpc`. Verified faithful vs rev-245.2 pin `3c16994c` (`Player.ts:2136-2137`; NPC_SUSPENDED arm unchanged since `9d771f26`), so this restores fidelity rather than forward-porting. Backported from rev-274 `59d007f1`; local commit `43fca517`.
- NPC-dispatcher player-suspend continuation fix (2026-06-14): sibling of the Strange Plant fix on the NPC side, found by auditing all three post-`Execute` dispatch sites for this bug class. An NPC-anchored script that carries an active player (`buildNpcScriptState` binds an ActivePlayer target → `state.Self`, e.g. `ai_opplayer`/`ai_applayer`) and suspends ON THAT PLAYER had its continuation DROPPED in `resumeOrFinishNpc`'s `default` arm (clear+warn). TS `Npc.executeScript` stores it on the active player (`Npc.ts:223-224 @3c16994c`: `} else { script.activePlayer.activeScript = script; }`); fix mirrors that (store on `state.Self`, else clear defensively). LATENT — unreachable in pinned content (the player-suspend opcodes require ProtectedActivePlayer, which NPC-anchored scripts don't grant; combat `ai_opplayer` uses `npc_delay`→NpcSuspended), mirrored for fidelity. Pin test `TestResumeOrFinishNpcStoresPlayerSuspendOnActivePlayer`. Origin rev-274 `5d3dcf4d`; local commit `2431d840`.
- NPC-dispatcher protect-cleanup tail (2026-06-14): completes the `resumeOrFinishNpc` TS-fidelity port (follow-on to the player-suspend fix above). Ported the tail of TS `Npc.executeScript` (`Npc.ts:230-237 @3c16994c`) that releases protected access held on the active player(s) — `script._activePlayer[2].protect = false` + `pointerRemove(ProtectedActivePlayer[2])` — so a stale protect flag (protectedScriptActive) can't block the player's later interactions. The player dispatcher needs no equivalent (it clears the protagonist's own protect, which IS the active player there; TS `Player.executeScript` has no such tail — verified, no parallel gap). LATENT — `buildNpcScriptState` never sets the ProtectedActivePlayer pointer in npc context; mirrored for fidelity. Pin test `TestResumeOrFinishNpcReleasesProtectedActivePlayer`. Origin rev-274 `54ecab8a`; local commit `11dde6b2`.
- Arc 28 fidelity backport (2026-07-02): five goscape-vs-TS fidelity fixes ported from rev-274's arch-28 fix arc (`dcb04092..25f554eb`), all restoring behavior the TS engine had that goscape lost. **28.1 sqlite** — `db.SetMaxOpenConns(1)` + DSN-encoded `busy_timeout(5000)`/`foreign_keys(1)` pragmas on both login and friends `openDB`, matching TS better-sqlite3's single-connection posture (origin `2320a18c`; local `87c6d922`, byte-identical apply for friends/db.go, hand-applied to login/db.go since this branch still carries the pre-rev-254 `countRecentLoginAttempts`/`insertLoginAttempt` functions rev-274 had already retired). **28.2 exit code** — `failedServicesError` restores the post-`AwaitStopped` `ServicesByState[Failed]` check so a crashed module exits non-zero (origin `73ba3977`; local `01c6a00b`, byte-identical apply). **28.3 WS recover** — `HandleConn` now gates admission under a mutex and routes through `serveConn` (owns the panic recover + `tcpWg.Done`) instead of calling `handleTCPConn` directly (origin `ec60a488`; local `0d0e2c38`; field named `admissionGateMu` directly, skipping the intermediate `wsGateMu` name rev-274 later renamed). **28.4 teardown cluster**, four commits folding in rev-274's two post-review fix waves (`8733646d`, `668e273a`) into their thematically-matching canonical commit: (a) guaranteed non-lossy `removalQueue`/`drainRemovals` for disconnect removals, run before the lossy relay queue each tick (origin `78d9b0d9`; local `eec3eff9`); (b) `client.teardownRefs` atomic refcount + `dropConnRef`/`dropTickRef` so pooled conn/tick buffers return to their pools only once both owners are done (origin `2ea5e1de`; local `28cbf158`; the rev-274 hunk's "Task 22a" OnDemand `client_closed` round-robin cleanup — `connID` field, `onDemand.clientClosed` call — has no landing site on this branch, which predates that subsystem, and was omitted, see residual note in the commit); (c) `liveConns`/`liveConnsMu` registry + `closeLiveConns()` so `Shutdown` can force-close a chatty connection instead of hanging on `tcpWg.Wait`, plus `worldServiceFns` extraction so `Run` is spawned from `startingFn` (fixing a stop-during-Starting deadlock), with the fix-wave's synchronous `trackConn`-at-admission-site and quit-gated `serveTCP` accept loop folded in (origin `e4141eb7` + `8733646d` + `668e273a`; local `539826d5`); (d) 2s default `TCPServerWriteTimeout` (was 30s) + `flushWriteOrClose` closing the conn on a tick-goroutine flush error (origin `418bdc8a`; local `a1dccfa6`). **28.5 logout retry** — `sendPlayerLogoutWithRetry` bounds a graceful-logout `PlayerLogout` RPC to 3 attempts over `logoutSaveRetryDelay` (2s default), aborting early on `bridgesCtx` cancellation, closing a loss window a login-service restart could otherwise turn into an M25 DataLoss reject; folds in the `9f644730` final-review polish relevant to this branch (tick ref taken before `appendNewPlayer` in `sendLoginOK`; singular `"attempt"` slog key on both retry-loop branches; accept-gate refusal now logs "refusing connection accepted during shutdown") (origin `c2836731` + `9f644730`; local `c39bf88f`). Not backported: arch-28.6 (CI workflow — repo tooling, not fidelity) and the gofmt-stable doc-comment commit `25f554eb` (rev-274-specific file states). `docs/PORTING.md` (this note) is the only other change (origin `43c0afe3`+`3676a46f`, folded here rather than reproduced verbatim). Full world suite (`go test -count=1 ./modules/world/`) ran clean in ~36s with no drainConn hang, so the rev-274 `85876fa7` cherry-pick noted as a contingency in the backport brief was not needed. Gates: build, compile-all, per-fix targeted tests, and `-race` on `modules/login`, `modules/friends`, and the world subset all green. Arch-28.6 (CI workflow), deferred above as repo tooling, landed separately on 2026-07-02: rev-274's final `.github/workflows/go.yml` (`12cf33a2` + `9f644730`/`25f554eb` polish) was copied verbatim, preceded by a gofmt sweep (5 of 29 dirty files hand-restructured to survive Go 1.26's doc-comment reformatter) so the workflow's format gate passes on first push.
- Arc 29 fidelity backport (2026-07-02): five goscape-vs-TS fidelity fixes ported from rev-274's arch-29 fix arc, all restoring behavior the TS engine had (or closing a goscape-only concurrency/integrity gap the arch-28 backport had documented as a residual). **29.1 OnDemand pump transient ref** — closes the arch-28 residual noted in `client.go`'s `teardownRefs` doc comment (previously "tracked as an arch-28 residual — see PORTING.md Arc 28"): `client.tryRef()` (CAS acquire-if-live) lets the OnDemand pump (this branch's chain: `onDemand.cycle` → `onDemand.send` → `clientODAdapter.send`) take a transient buffer ref around each write+flush, so `handleTCPConn`'s teardown can never pool-return `bufr`/`bufw`/`c.in` while a pump send is in flight; a refused `tryRef` returns `net.ErrClosed`, which `onDemand.send` already treats like any other per-chunk send error (stops sending further chunks; does not close the connection — verified by reading `ondemand.go`, no incidental change needed there). `handleTCPConn`'s pre-login flush is also skipped for `ClientStateOndemand` conns (nothing meaningful to flush once the pump owns the connection). New `client_teardown_test.go` coverage: send-refused-after-teardown, a `-race` send-vs-`dropConnRef` stress loop, and `tryRef`'s acquire/refuse lifecycle (origin `47d72a4b`; local `68011a26`). **29.2 gRPC keepalives** — new `modules/world/grpc_keepalive.go` (byte-identical copy: `clientKeepaliveParams`/`worldClientKeepalive`, 30s probe / 10s timeout / `PermitWithoutStream=true`) wired into both `NewLoginClient`/`NewFriendsClient` dial options; matching `KeepaliveEnforcementPolicy` (15s `MinTime`, `PermitWithoutStream=true`) added to both `modules/login/server.go` and `modules/friends/server.go`'s `newGRPCServer` (origin `9a4a55cf`; local `3a23b925`). **29.3 WorldStartup/WorldConnect retry + login gate** — `LoginClient.WorldStartup`/`FriendsClient.WorldConnect` now return `error` (ripples through both fakes plus `logout_save_retry_test.go`'s `flakyLoginClient` stub — compile-all was the proof, all already TS-faithful no-op/pass-through shapes); `Server.retryBridgeRegistration(name, call)` retries an idempotent registration call every `bridgeRetryDelay` (5s default) on a goroutine parented to `bridgesCtx`, tracked in the new `bridgeWg` (`WaitGroup.Go`) so `Shutdown` joins it right after `bridgesCancel`; `world.go`'s `startingBody` calls it instead of blocking inline. Folds in the same arc's reviewer-caught login-integrity fix: `Server.worldStartupDone` (`atomic.Bool`) gates `callPlayerLoginRPC` — while closed, logins get this branch's own byte-identical login-server-offline reject (`loginresp.OpLoginServerOffline.Opcode`, opcode 8), since WorldStartup's blanket `logged_in=0` wipe must complete before any login is admitted or an eventually-successful retry could erase a live session's flag; `worldStartupCall` opens the gate only on a nil `WorldStartup` error (strictly after the wipe); `initLoginGate` opens it immediately for standalone worlds (nil login client). New `world_startup_retry_test.go` (byte-identical copy — no branch-specific content) plus `TestLoginGateBlocksUntilWorldStartup`/`TestLoginGateOpenWhenStandalone` added to `login_client_test.go` (this branch has no hop-timer caching in `callPlayerLoginRPC`, so those origin tests' HopTimer-adjacent context doesn't apply — the two gate tests stand alone); `newTestServer` now seeds `worldStartupDone.Store(true)` so pre-existing login tests keep the gate open by default (origin `b7ff6a5f` + `750ded55`, both fix waves folded into one commit here; local `8318ce3d`). **29.4 friends shutdown** — `(*subscriptions).closeAll`/`(*worldSubscriptions).closeAll` (byte-identical apply to `subscriptions.go`; hand-applied to `world_subscriptions.go` to preserve this branch's own pre-existing `worldSubscriptions` doc comment, which cites a different TS line range/porting-history note than rev-274's current version of that same comment — an unrelated textual divergence, not a fidelity gap) close every registered subscriber's `done` channel and empty the registry under one lock; `Friends.running`'s `ctx.Done` path calls both before `f.srv.shutdown()` (byte-identical apply to `friends.go`); `grpcServer.shutdown` races `GracefulStop` against a `grace` window (`defaultGracefulStopBound` = 5s in production, injectable for tests) and forces `Stop()` if it elapses (hand-applied to `server.go`, preserving this branch's 29.2 `KeepaliveEnforcementPolicy` wiring already in `newGRPCServer`). New `friends_shutdown_test.go` + `server_test.go` (byte-identical copies, taking the origin's final tightened-2s-bound state from the follow-up commit rather than its first commit's looser 6s bound) needed one adaptation: this branch's `friends.Config` has no `Profile` field (a pre-multi-profile-config shape, unrelated to this fix), so the ported fixtures drop that field from their `Config{}` literals; `subscriptions_test.go`/`world_subscriptions_test.go`'s new `TestSubscriptions_CloseAll`/`TestWorldSubscriptions_CloseAll` cases are byte-identical applies (origin `f1955711` + `d061d9b9`, both folded into one commit here; local `2c2cad90`). **29.13 friends FIFO dispatch** — new `friends_dispatcher.go`/`friends_dispatcher_test.go` (byte-identical copies of the two new origin files): `friendsMutationDispatcher` is a single global unbounded FIFO queue served by exactly one worker goroutine, restoring TS's `World.friendThread.postMessage` global ordering guarantee that this branch's per-RPC goroutine fan-out had lost — a login/logout pair for one player could previously apply to the friends server as logout-then-login (leaving the player permanently "online" against its world cap), and an add-then-delete pair could apply as delete-then-add. `grpcFriendsBridge`'s seven mutation methods (`bridges.go`) now enqueue a closure on the dispatcher instead of firing their own goroutine (the admin Relay* bridge is untouched — opposite direction, out of scope); the inline `PlayerLogin` call in `tick.go`'s `processLogins` and the inline `PlayerLogout` call in `server.go`'s `removePlayerOnTick` likewise enqueue (the login-side `sendPlayerLogoutWithRetry` save/retry path — a different RPC to a different server — is untouched); the worker starts from `world.go`'s `startingBody` via `bridgeWg.Go`, mirroring this branch's existing 29.3 `retryBridgeRegistration` acquisition-in-starting convention, so `Shutdown`'s existing `bridgeWg.Wait()` join covers it with no separate wait; `friends_client.go`'s `PlayerLogin` doc comment gets the callback fast/non-blocking contract note (the callback runs synchronously on the dispatcher's worker, outside the per-call ctx's cancellation reach). Naming kept as `friendsMutationDispatcher` (not the plan's `friendsDispatcher`) for cross-branch consistency with origin — this branch also has a pre-existing `Server.friendsDispatcher` field (the opposite-direction friends-server → world push sink), so the same identifier collision origin avoided applies here too. The two ordering tests, `TestFriendsDispatchPreservesLoginLogoutOrder`/`TestFriendsDispatchAddThenDeleteOrder`, were proven RED against a temporary per-call-goroutine stub standing in for the pre-fix fan-out (captured: `got [logout login]`/`got [del add]`) before converting the call sites, then GREEN after with the real FIFO dispatcher restored (origin `adc2fecf`; local `9e862e4a`). Not backported: arch-29.5's config wiring of `friends.graceful_shutdown_timeout` (not fidelity-tagged; this branch already has its own pre-existing, still-unwired `GracefulShutdownTimeout` config key, left untouched). **N/A verdict check**: rev-225 (no OnDemand conn integration per its own arch-28 backport note) was out of scope for this dispatch; this branch (rev-245.2) HAS the OnDemand pump (confirmed by grep for `clientODAdapter`/`onDemand.cycle` before starting), so 29.1 applies here and was NOT skipped. Operator note for 29.3: a persistently-failing WorldStartup registration now blocks ALL logins by design (the offline reject, opcode 8) until the login server recovers and the background retry succeeds — this is a deliberate behavior change from the pre-fix silent-swallow posture, closing a login-integrity gap at the cost of failing loud instead of failing open. Gates: build, compile-all (`go test -run '^$' ./...`), per-fix targeted tests, `-race` on the targeted world/friends sets plus the full friends package, full `go test -count=1 ./modules/world/ ./modules/friends/` (world ~37-41s), and `gofmt -l .` all green throughout.
- USER-DIRECTED follow-up forward-port (2026-07-03): four rev-274-only operational/lifecycle/config/doc improvements ported onto rev-245.2 at the user's explicit request ("port it too"), mirroring the rev-254 pilot. **This is a deliberate DEPARTURE from goscape's normal no-forward-port policy** — unlike the arch-28/arch-29 entries above, NONE of these restore TS fidelity; they replicate later-rev engine behavior onto an older branch on request. (FFP-5) `docs(world)`: the `grpcLoginClient.PlayerForceLogout` wrapper + its `LoginClient` interface entry are documented as retained-but-uncalled (the disconnect-without-save caller was removed for TS parity; the stale "used on disconnect" comment is corrected to say it is kept to mirror the login RPC surface); comment-only, origin rev-274 `707f5b12`, rev-254 template `c0de0527`, local `50b2eb17`. (FFP-2) `fix(ondemand)`: `initOnDemand` binds the HTTP listener via `server.New` then constructs the OnDemand module; when `ondemand.New` errored the bound socket leaked until process exit (no service ever runs to `Shutdown` it). Added `server.Server.Close()` (releases the bound listener for the construct-then-abort path) and call it on the `ondemand.New` error branch; red-green pinned by `TestServerClose_ReleasesListener` (RED: post-close rebind failed "address already in use" with `Close` stubbed to return nil). Origin `086df9c2`, template `a06a0024`, local `78a0393a`. (FFP-3) `feat(friends)`: `friends.graceful_shutdown_timeout` was declared but UNWIRED — `newGRPCServer` hardcoded `defaultGracefulStopBound` (5s) and the flag defaulted to 30s. Wired `newGRPCServer` to consume `Config.GracefulShutdownTimeout` (coercing a non-positive value to `defaultGracefulStopBound`), changed the flag default to `defaultGracefulStopBound` so an unset key stays 5s (**behavior-preserving: effective default shutdown timing is unchanged**), and added a `Validate` rule rejecting a non-positive `graceful_shutdown_timeout`; the one enabled-config test that built a zero-grace `Config` (`TestFriends_Running_StopsWithOpenSubscriberStream`) now sets it explicitly to `defaultGracefulStopBound`. New `config_test.go` red-green pins the rule (RED: `TestConfigValidate_RejectsNonPositiveGrace` failed with the Validate rule removed). **rev-245.2 divergence from rev-254**: `newGRPCServer` already took `cfg Config`, so no signature/call-site threading was needed; and this branch's friends `Config` has no `Profile` field, so `config_test.go`'s `validConfig()` omits it. Origin `fc19df09` (grace-wiring slice) + `c0b80a98` (Validate rule), template `0a42a4e6`, local `e9aca720`. (FFP-1) `feat(observability)`: the full arch-29.6 `/healthz` (tick-liveness) + `/debug/status` feature with the boot deadline. `world.Server` gains three atomics (`lastTickNano`/`currentTickAtomic`/`lastCycleMillis`) stamped once per tick by `stampTick()` right after `s.currentTick++`, plus `HealthSnapshot()`; `modules/ondemand/health.go` defines a mirrored `ondemand.HealthSnapshot` + `RegisterHealthRoutes(mux, snap)` (import-free of `modules/world`), with the app wiring a field-by-field adapter in `initOnDemand` (coexisting with the FFP-2 `serv.Close()` change in the same function). The boot deadline treats a non-positive `LastTick` as "starting" within `healthzBootGrace` (30s), only flipping to 503 once a real timestamp goes stale (>10s) or the grace elapses with no first tick. Helm `_helpers.tpl` swaps the readiness probe from `tcpSocket` to `httpGet /healthz` on `ondemand-http` for SingleBinary/World; Management keeps `tcpSocket` on `login-grpc` (no HTTP port) — verified by `helm template` for all three modes. **rev-245.2 divergence from rev-254**: this branch's `playerList` is the simpler pid-keyed round-robin registry with a plain-`int` `count`, whereas rev-254's is a later structure (playerLoop buckets + `atomic.Int32` count); `count` was promoted to `atomic.Int32` (all readers updated: `getTotalPlayers`, `PlayerCount`, and the count-reading tests) so `HealthSnapshot`'s cross-goroutine `PlayersOnline` read is race-free — this also removes `getTotalPlayers`'s pre-existing lock-free plain-int read. Origin `8fe1a457` + `eb43c055` (boot deadline) + `384701c2` (review fixup), template `a91c4795`, local `5fe4fd2d`. Gates: `go build ./...`, compile-all (`go test -run '^$' ./...`), `go test ./modules/{ondemand,world,friends}/ ./pkg/dskit/server/ ./cmd/goscape/app/`, `-race` on the touched non-world packages, and `gofmt -l .` (outside `.claude/`) empty — all green.
- Tech-debt cleanup batch (2026-07-03), ported from rev-274's three-agent debt audit of the mature post-Arc-31 tree, mirroring the rev-254 pilot. **Behavior-preserving** — no wire/gameplay/cache-output change; A7 (the `fire{Op,Ap}Trigger{Npc,Loc,Obj}` consolidation) was reviewed and **deliberately skipped** at the rev-274 go/no-go (~180 LOC not worth the hot-path fidelity risk). Items A1-A6 and A8-A10 landed per the rev-274 template. **rev-245.2 divergences**: A4 — 18 `packAndSave*` funcs / 8 in the transmitted set (no `varbit`); `readAndValidate` has one fewer arg than rev-274 (no `transmitted bool`, predates the gate). A5 was a pure move (a couple of import-only bugs were caught and fixed during derivation, not behavior changes). Merge tip `684eff7d`. NOT pushed. Cross-ref rev-274 `1953b743` for the full 5-branch record.
- ✅ **DB-2 federation RETIRED (2026-07-06)** — login+friends now share one central database (`pkg/gamedb`, spec `2026-07-05-central-db-consolidation-postgres`), ported to rev-245.2 per the phase audit (`.superpowers/sdd/audit-port2452.md`, `3c16994c` pin — rev-245.2's OWN TS pin, NOT rev-254's `2e3bcf43` or rev-274's `dee467c8`; `merge-base --is-ancestor` confirms neither pin is an ancestor of the other). **Audit finding: unlike rev-254 (whose pin was byte-identical to rev-274's friends surface), THIS pin has real behavioral deltas from rev-274's already-ported contract.** (1) **No members-aware cap** — `addFriend`/`addIgnore` both select `id`-only from `account` and cap at a flat literal `100` (FriendServerRepository.ts:222/233 addFriend, :258/268 addIgnore, all @3c16994c); the `account.members ? 200 : 100` split rev-254/274 have does not exist yet at this pin. (2) **`public_chat` is still the OLDER 6-column account_id+profile+world-keyed shape**, not the LATER 4-column `session_uuid` shape rev-254/274 target — `LogPublicMessage` resolves the wire `username` (a raw string on this branch, unlike every other Repository method's username37) to `account_id` via a new `accountIDByUsername` helper mirroring TS's `executeTakeFirstOrThrow` (FriendServer.ts:294); a missing account surfaces `errAccountMissing`, mapped by the `PublicMessage` handler to a silent success — matching TS's throw + outer per-connection try/catch drop. (3) rev-245.2's own multi-profile `FriendServer` architecture (per-profile repositories/`req.Profile` wiring throughout `handler.go`) is **preserved, not collapsed** — TS @3c16994c is itself still multi-profile; the single-`Environment.NODE_PROFILE` collapse + `WORLD_CONNECT` profile-mismatch reject are LATER TS changes (present at 2e3bcf43/dee467c8), out of scope for this port. `pkg/gamedb` (sqlite + postgres backends, pgx/v5) copied from rev-274 (source tip `311e0502`; landed here as `b2eb6388`), with one schema delta applied at copy time: `public_chat` gets the 6-column shape above (FK + ON DELETE CASCADE, `idx_public_chat_account` replacing rev-274's `idx_public_chat_session`) instead of rev-274's session_uuid shape; `friendlist`/`ignorelist`/`private_chat`/`login`/`account` and every other table are unchanged, verbatim from rev-274 (audit confirms identical shapes across pins). Restored TS behaviors previously excepted: `addFriend`/`addIgnore` owner+target account resolution (FriendServerRepository.ts:210-247/249-294 @3c16994c) with the flat-100 cap noted above (no profile filter on the COUNT, matching TS exactly); PM account-existence check (FriendServer.ts:275-276 @3c16994c — the `NAI-S4A-D-FED-NO-ACCOUNT-EXISTENCE-CHECK` exception blocks in `repository.go`/`handler.go` are deleted, `LogPrivateMessage` now returns `errAccountMissing` and `PrivateMessage` maps it to a silent success matching TS's throw-inside-catch drop); `public_chat` account_id resolution described above. Deliberate non-FKs (matching TS): `ignorelist.value` (TS's `addIgnore` never resolves its target `value37` against `account` at any pin — no target-account resolution exists in `addIgnore`, so the raw username string is stored as-is). Deletes the federation-era `modules/friends/{db.go,db_test.go,migrations/*.sql}` (superseded by `pkg/gamedb/migrations/`); `friends.go`/`config.go` retire `SQLiteDSN` in favor of `gamedb.Config` (independent-clients model, same posture as login); `cmd/goscape/app/modules.go`'s `initFriends` now passes `g.cfg.Database`. Supersedes the "friends `public_chat` account_id resolution NO-LANDING-SITE" and "FriendServerRepository internals NO-OP/N-A" rows above, both marked retired with a pointer back to this entry. Full audit/citation/test record: `.superpowers/sdd/audit-port2452.md`, `.superpowers/sdd/port2452-t2-report.md`..`t6-report.md`. Phase commits `b2eb6388`..`37241640` (direct on rev-245.2, no merge). NOT pushed.
- Reboot process-exit parity fix (2026-07-06, ORIGIN): a production `::reboot`/`::slowreboot` that finishes draining players must stop the WHOLE process — TS `World.ts` `processShutdown` calls `process.exit(0)` once the last player drains (`src/engine/World.ts:1242` @3c16994c), so an external supervisor restarts a fully-dead node. goscape's world runFn returned `nil` on the graceful-exit branch, so the world service Terminated cleanly and left its sibling modules (ondemand/login/friends) running half-alive under `target: all`. Fixed by returning `modules.ErrStopProcess` from the graceful branch (`modules/world/world.go`) — the service manager's Failure listener turns that sentinel into `sm.StopAsync()`, tearing down every module, while `app.go`'s `failedServicesError` still classifies it as a requested shutdown (process exits 0, logged info not error). `TestWorldServiceFnsRunFnOutcomes` updated from the old nil contract to pin the `ErrStopProcess` return (RED→GREEN). Landed on rev-245.2 in this commit; ported to all five rev branches.
- ➕ **Hiscores read API (2026-08-20, EXTENSION — no Engine-TS counterpart)**: `modules/hiscore` serves public JSON player-card and leaderboard reads over the `hiscore`/`hiscore_large` central-database tables that `modules/login`'s `updateHiscores` already populates on logout (write path ported at `login-server-9`, `ffa2c2c2`/`39172737`). Engine-TS has no hiscore serving endpoint at any pinned revision — `hiscore` appears there only in `db/types.ts`, the Prisma migrations, and the write path in `LoginServer.ts`. This subsystem therefore sits **outside the TS fidelity ledger**; a future parity audit must not report it as an unclosed divergence. The only central-database change is additive indexes — migration `000004_hiscore_indexes` (both `sqlite` and `postgres` variants under `pkg/gamedb/migrations/`), which adds `idx_hiscore_rank`/`idx_hiscore_account`/`idx_hiscore_large_rank`/`idx_hiscore_large_account` and changes no existing table shape. `modules/login`'s write path is untouched by this backport. **Revision-specific note**: on rev-245.2 the write path (`modules/login/hiscore.go`) skips only staff and does NOT gate on `banned_until` — this branch reverts 244-only `ccc263c7` (see the `banned_until gate REMOVED` correspondence-table row above, commit `8046cd75`), so a banned account's stats are exported normally at logout. The read-time visibility filter in `modules/hiscore/store.go` (`staff_mod_level <= 1 AND (banned_until IS NULL OR expired)`) is therefore the **only** place a ban is honoured for hiscores on this branch — unlike rev-274, whose write path also gates on `banned_until`, here a ban is enforced exclusively at read time, and the store's doc comment is worded accordingly. Backported from rev-274 (`a4283a78`); `modules/hiscore` (all 15 files), both `000004_hiscore_indexes` migrations, and the Helm Kong/values/service/networkpolicy templates ported verbatim (every package `modules/hiscore` imports — `pkg/objtype`, `pkg/util/jstring`, `pkg/dskit/middleware`, `pkg/dskit/services`, `pkg/gamedb`/`gamedbtest` — is byte-identical across branches). Hand-adapted: `cmd/goscape/app/{config.go,modules.go,app.go,modules_test.go}` (app wiring — `initHiscore`'s disabled branch follows this branch's own `services.NewIdleService(nil, nil)` convention, matching `initOnDemand`/`initAccount`/etc. here, rather than rev-274's later `arch-29.8` "contribute no service" convention, which this branch's other init funcs don't use either); `production/helm/goscape/templates/_helpers.tpl` (this branch's `goscape.baseConfig` has no `account:` block — same as rev-274 at this point — so the `hiscore:` section was inserted after `friends:`, before `world:`, matching rev-274's ordering); `examples/{bundled/goscape.yaml,full-config-reference.yaml}` (the `hiscore:` block content is identical to rev-274's; only its slot in each branch's existing file differs). Not copied: `docs/hiscores-api.md` (published separately from the docs site, out of scope for this backport) and the `docs/superpowers/specs/2026-08-19-hiscore-api-design.md` spec (rev-274-only planning artifact). Gates: `go build ./...`, `go test ./...` (full suite, 0 FAIL), `go test -race ./modules/hiscore/...`, `gofmt -l` clean, `go vet ./modules/hiscore/...`, both example configs pass `--config.verify=true` (strict YAML decoding), and the three documented `helm template`/`helm lint` gates (default render has zero Kong objects; `hiscoreGateway.createGatewayConfig=true` without the Kong CRD API fails with the prerequisite-guard error; with `--api-versions configuration.konghq.com/v1` it renders 4 `KongPlugin` + 1 `KongConsumer` + 1 `Ingress`).
- 🔒 **SEC1 — Security hardening batch 1 (2026-08-22, back-ported from `rev-274` @ `33f61845`)**: five independent hardening fixes, user-directed onto this branch (spec `docs/superpowers/specs/2026-08-22-sec1-hardening-design.md`, which carries a rev-245.2 back-port note). M-7: `GameLogin.LogValue` redacts the password, ISAAC seed and CRC table from the login debug log (`7c463f16`). M-2: outbound socket writes move off the tick goroutine onto a per-client `outboundWriter` (`modules/world/outbound.go`) behind a bounded async queue, with `client.closeConn()` draining-then-closing at every `*client` teardown site; caps are 512 frames / 1 MiB, and a zero/negative `tcp_server_write_timeout` stamps a 250 ms `fallbackDrainTimeout` on the socket instead of leaving per-write deadlines off indefinitely (`850804e1`, DEVIATION SEC1-D3). **rev-245.2 adaptation**: this branch's OnDemand is the pre-274 scheduler (`OnDemand.ts` @9aadcec4 — a fixed 50 ms cycle draining urgent/extra/ingame in full), not 274's round-robin pump, so the producer-side yield lives in `onDemand.cycle`/`sendBatch`: a client whose `odClient.backlogged()` reports the soft high-water mark has its pending requests put back at the HEAD of their queue, untouched and in order, and retried on the next 50 ms cycle — the connection is never closed for being slow. 274's `serveClient` slice-end, `pump` per-pass progress bound and `backloggedRetryInterval` have no counterpart here (the ticker already re-arms); the check is per request, never mid-file, because this scheduler has no resumable per-client cursor. This adaptation (and the `outbound.go` comment wording that goes with it) was taken over verbatim from the rev-254 back-port, whose pre-port `ondemand.go`, `ondemand_test.go`, `server_accept.go` and `req.go` were byte-identical to this branch's. M-1: `[login]`/`[logout]` trigger calls are wrapped in `recoverPlayer` so one player's panic force-disconnects only that player instead of taking the world down (DEVIATION SEC1-D1); `runTickLoop` recovers an unhandled tick panic, fires `crashSaveAll` — a per-player best-effort `crashSavePlayers` pass that waits on `waitForSaveFlush` — then re-panics so process-exit crash semantics for supervisors are unchanged (DEVIATION SEC1-D2). The per-tick body was extracted from `runTickLoopWithRate` into `tickOnce()` behind the `tickBodyFn` seam (quit-select, nextTick/drift/sleep and cycle-stat bookkeeping stay in the loop, and the move was verified line-for-line pure); the `[logout]` call site moved from `s.runScript` to the existing `s.runScriptFn` seam, same default behaviour (`2ca162c7`). M-8: the account portal gained anonymous-form double-submit CSRF (`goscape_csrf` cookie) via `publicForm()`, session rotation on login, security headers, server read/write/idle timeouts, a 64 KiB request body cap surfaced as 413, and a two-step `/verify-email` flow (GET renders a confirmation form, POST consumes the token) (`289176ec`). M-12: a new `ondemand.debug_status_enabled` config flag (default `false`) gates `/debug/status`; the Helm chart now sets non-root/read-only-rootfs/drop-ALL `securityContext`s, `fsGroupChangePolicy`, pod `resources`, a `tcpSocket` liveness probe, an unmounted service-account token, an `emptyDir` for `/tmp`, `image.digest` support and unconditional `--config.expand-env=true`; the Dockerfile pins `USER 65532:65532` (`35ad5f40`). [BACKPORT-FIDELITY] Every item is goscape-own process/deployment hardening with no Engine-TS counterpart to diverge from; wire format is untouched, and the batch transplants no later-revision TS behaviour onto this pin. **User-owed smoke test**: confirm a throttled OnDemand cache download is served slowly rather than disconnected under the new queue.
- 🧩 **Pack ID index generation (2026-08-31, back-ported from `rev-274` @ `47eb0ed7`)**: goscape could not pack a fresh `git clone` of Content. Content gitignores fourteen `pack/*.pack` ID indexes ("since these are generated for the server only, we don't have to share them"), so a clone carries 19 of 30. goscape **read** those indexes and never wrote them: `PackFile.Register`/`Save` were ported but wired only into `pkg/unpack`, and the pack direction ported just the orphan half of TS `validateConfigPack` (as `ValidateConfigPackNames`, itself dead code until `2cfec7ea`). The failure was invisible for as long as every tree the project packed already had the indexes — a developer's prepared checkout — and it surfaced only when CI cloned Content fresh. Same shape as the T30 catches: unported, and vacuous on the content actually tested.
  - **Symptom**: `PackConfigs: invalid property value in <file>: param=pyre_level,5` — an `int` param assigned `5`, apparently failing to parse. It never reached parsing: `parseStructConfigFor` missed `paramTypes.ConfigNames[name]`, and `read_typed.go` reports the generic envelope while **discarding** the underlying `unknown param`. Every fix advanced the failure to the next unindexed family, across two revisions and three different config kinds.
  - **Ported**: `validateConfigPack`'s register-and-save half for the ten non-transmitted config families, `regenScriptPack` (`.rs2`, brackets retained — the compiler loads this index as its `runescript` symbol table, and without it `script.dat` is 8 bytes), and `validateCategoryPack` (categories have no source files of their own; names come from `category=` references in `.loc`/`.npc`/`.obj`, and `CrawlConfigCategories` is new). Transmitted families are deliberately NOT auto-assigned — their ids are baked into the client cache. rev-274 also gave them TS's missing-id error; see `PIG-D3` below for why this pin does not.
  - **Closes `NAI-194-D-PACKFILE-SINGLETONS-DEFERRED`.** TS keeps `EnumPack`/`ObjPack`/etc. as module-level singletons; `loadParamLookups` built its own instances via `NewPackFile`, snapshotting each index at construction. Harmless while the files always predated packing, wrong once they are generated mid-run: `ensureLk` runs before anything packs, so a lookup captured an empty `enum.pack` and dbrow then failed with `double-check the reference exists`. The lookups now take the `Registry`'s instances, which `varpPF` already did — `registry.go:52` is the only `PackFile` construction site left in the pack path. `Registry` gained `Enum` and `Script`.
  - **Ordering**: TS validates each pack on first access, so its family order is irrelevant; goscape's is fixed, and npc resolves `huntmode=` through an index that packs later. `generateConfigPackIndexes` therefore builds all eleven up front, before any family packs.
  - **Deviations**: `PIG-D1` — ids are assigned from `CrawlConfigNames`' ordered slice, never from ranging the `cfgs` map; ids are written into the packed `.dat`, so map order would make two packs of identical content differ. Pinned by `TestRegisterMissingNames_DeterministicAcrossRuns`, mutation-verified on `rev-274` by reintroducing map-order registration. `PIG-D2` — TS's third `validateCategoryPack` gate arm (`didFileSetChange` on a revalidate stamp) is dev-mode hot-reload, which goscape does not model — same reasoning as the existing `revalidatePack` row. `PIG-D3` (CLOSED by the 2026-11 audit, second pass: `validateConfigPack` is ported with both `BUILD_VERIFY` arms, so a transmitted config without a pack id is TS's error and transmitted names are auto-assigned only with verification off) — this pin had no transmitted/non-transmitted split in `readAndValidate`; that arrives with rev-254's T30 correspondence audit at TS pin `2e3bcf43`. Generation therefore lives entirely in `generateConfigPackIndexes`, `readAndValidate` keeps its orphan-only `validatePackNamesAgainstCfgs`, and neither the self-healing per-family seam nor the transmitted missing-id error is back-ported — adopting them here would import rev-254-era TS behaviour into a rev-245.2 pin.
  - **Verified on this branch**: a bare clone of Content `cbcfe670` — the revision `rev-245.2` pins — goes 18 → 29 indexes and packs successfully with **no Engine-TS involved**, emitting a 38 MB tree and two benign `missing model` warnings alongside the pre-existing `Value is discarded` compiler warnings. `script.dat` is 4,346,779 bytes. The index-for-index byte-parity comparison against Engine-TS was run once, on `rev-274`.
- 🛡 **Pack staleness guard (2026-08-31, back-ported from `rev-274` @ `82772f13`)**: incremental packing was keyed on SOURCE mtimes only, so it could not see that the PACKER's byte layout had changed. That was observed on `rev-274`, where an engine sync moved npc opcodes and a plain `make pack` afterwards left **2,909 artifacts unrebuilt**, including a `hunt.dat` carrying pre-sync opcodes and `mapview/worldmap.jag`; the server refused to boot on the loud path and would have served wrong bytes on the quiet one. Nothing about the hazard is specific to that sync or that branch — freshness is keyed on source mtimes here too — so the guard is back-ported rather than left where it was found. Spec: `docs/superpowers/specs/2026-08-31-pack-staleness-guard-design.md`.
  - **Mechanism**: `pack.FormatVersion` (one global version) is recorded to `<outDir>/.stamps/pack-format.txt` after a successful pack. `pack.BeginPack` compares the recorded version against the running binary's and, on a mismatch — or on an unstamped tree, which cannot be identified and is therefore assumed stale — latches `pack.ForceRebuild()` for the run. The three `ShouldBuild*` helpers consult the latch, which covers the config pipeline, `maps`, and `clientinterface`. The one presence-only gate (`rebuildWorldmap` in `pkg/pack/maps`) consults it explicitly; `graphics`/`midi`/`sprites`/`audio`/`versionlist` rebuild unconditionally and need nothing. The guard lives in `PackAll`, not the CLI, because `modules/world/rebuild_worker.go` calls `PackAll` in-process for the `::rebuild` cheat.
  - **Enforceability** is the load-bearing half. A format version is only as good as remembering to bump it, and that is exactly the discipline that failed during rev-274's sync. `TestPackFormatVersionGolden` hashes the packers' output over fixed fixtures and fails with a message naming the constant and both required steps. Its fixtures cover the fields this revision actually has — no `check_invcat`, no seq `reachforward`/`duplicatebehaviour` — so both the fixture set and the golden hash are this branch's own. Mutation-verified on this branch: reverting `wanderrange` from server opcode 200 to 26 trips it.
  - **`make pack` now wipes `$(CACHE_OUT_DIR)` first**; `make pack-incremental` is the opt-in fast path. Belt-and-braces over the stamp, covering what the stamp cannot see (an interrupted half-finished pack).
  - **Not applicable at this pin**: `packMaps` carries no worldmap gate (the worldmap was a standalone tool outside `packAll` until rev-254), so neither the `rebuildWorldmap` hunk nor the fixtures' worldmap stubs are back-ported. The `packall` and CLI pack fixtures need no format stamp either: an unstamped tree forces a rebuild that is harmless here, and they pass unchanged.
  - **Closes a documented PERMANENT omission**: `pkg/pack/maps/pack.go` carried "TS Pack.js:130 `packerUpdated = shouldBuildFile(__filename, mapFile)`; Go has no `__filename` analog; omit packerUpdated (permanent — no script mtime)". The format stamp supplies the identity that comment said was unavailable.
  - **Deviations**: `PSG-D1` — coverage extends to the config families, which TS leaves exposed. Upstream stamps only four stages via `didFileSetChange` (`FsCache.ts:165` @1d25566c: `graphics/pack.ts:15`, `map/Pack.js:244`, `midi/pack.ts:14`, `PackFile.ts:204,327`), and in `packConfigs` only `category` checks the packer sources (`PackShared.ts:360`) while the other twenty families use `shouldBuildConfigOutput`, which does not. **The bug therefore exists upstream too**, masked because TS's documented workflow is `npm run clean && npm run build` whereas goscape's is a bare `make pack`. `PSG-D2` — the stamp records a format version rather than TS's `<packer source>=<mtime>`, forced by goscape shipping a compiled binary with no `.go` files at runtime. Hashing the executable was considered and REJECTED: `make pack` injects a fresh `BuildDate` via ldflags, so every build yields a different binary and the guard would have permanently disabled incrementality while appearing to work.
  - **Verified on this branch** against a pack of Content `cbcfe670`: an unstamped tree (one built by the pre-guard packer) forces a full rebuild with the INFO line, then carries `format=1`. With the format unchanged, a second consecutive pack rewrites only **37 of 2,728** artifacts — the unconditional stages — so incrementality is intact. Bumping the version rebuilds the deliberately back-dated artifacts (2 stale → 0) and advances the stamp.
- 2026-11 — **TS-parity audit of rev-245.2** against Engine-TS `3c16994c`: 267 commits; see the section above.
- ➕ **Shared secret between the services (2026-12-22, EXTENSION — no Engine-TS counterpart)**: `internal_grpc.token` (`pkg/grpcauth`) makes `modules/login` and `modules/friends` refuse a gRPC caller that does not present it, and makes `modules/world` present it. Engine-TS's login and friend servers accept any WebSocket client that reaches them (`new WebSocketServer({ port, host: '0.0.0.0' })`, no check), and with the token empty — the default — goscape does the same. Set, it changes which processes may call these servers and nothing about what a call does. This sits **outside the TS fidelity ledger**; a future parity audit must not report it as a divergence.
- ➕ **Audit record for bans and mutes issued in game (2026-12-22, EXTENSION)**: `modules/login` `PlayerBan` / `PlayerMute` write a `portal_audit_log` row (`character.ban` / `unban` / `mute` / `unmute`, target `character:<name>`, staff name and end time in details) after storing the timestamp, and log the action. TS `LoginServer.ts` has `// todo: audit log` at both spots and leaves `_staff` unused. The stored `banned_until` / `muted_until` and the reply are unchanged, and a failure to write the row is logged and ignored, so nothing a world or a player observes differs from TS.
- ➕ **World metrics (2026-12-22)**: `modules/world/metrics.go` records Engine-TS's metric set — `src/server/Metrics.ts` and `src/server/login/LoginMetrics.ts`, until now NOT-PORTED as web-stack infra — through the OpenTelemetry meter of the telemetry module instead of prom-client's `/prometheus`. Same values, taken from `cycleStats` at the same point of the cycle (TS `World.ts` "push stats to prometheus"), same histogram boundaries; the names are OpenTelemetry-style (`goscape.world.players`, `.npcs`, `.cycle.duration`, `.cycle.phase.duration{phase}`, `.network.io{direction}`, `.login.duration`; the table is in the file). Three differences, none of them game behaviour: (1) TS records only when `node.production` is set, goscape whenever `telemetry.enabled` is; (2) the per-phase histograms are one instrument with a `phase` attribute whose boundaries are the union of TS's three sets, and it also carries `cleanup`, which TS measures and does not export; (3) `lostcity_login_attempts` is the count of the login-duration histogram, and `lostcity_session_events_published` has no counterpart (the telemetry shipper counts what it ships). The byte counters are each cycle's whole total: at this pin `cycleStats` is a plain number array in TS and an `int` array here, so nothing wraps. **EXTENSION, no TS counterpart**: `goscape.world.script.duration` / `.instructions` / `.runs`, what scripts cost, by script name for the 20 most expensive of each 100-cycle window and summed as `(other)` for the rest. Nothing a player or a script can observe changes, and with telemetry off no script is timed.
- ➕ **Profiler on the admin listener (2026-12-22, EXTENSION — no Engine-TS counterpart)**: `admin.pprof: true` serves the Go runtime profiler (`net/http/pprof`: CPU, heap, goroutine, block, mutex, trace) under `/debug/pprof/` on the admin listener (`pkg/admin`, itself a goscape addition). Off by default, refused without `admin.listen`, and `/debug/pprof/cmdline` is never served. Chart value `admin.pprof`. It observes the process and changes nothing it does.
- ➕ **OpenAPI description of the hiscores API (2026-12-22, EXTENSION)**: `modules/hiscore/openapi.yaml` describes the three read routes, their parameters, every response and the error shape, and the API serves it at `GET /v1/openapi.yaml`. `modules/hiscore/openapi_test.go` holds it to the code: the routes registered in `handlers.go` and the paths in the document must be the same set, and each handler's real answers — success and every error — are validated against the document's schemas, which are closed and fully required so that an added or dropped field fails the test. No response changed.
- ➕ **Three operational events (2026-12-22, EXTENSION — no Engine-TS counterpart)**: through the existing telemetry seam (a no-op unless the telemetry module is on), three things that until now reached at most the log leave an event. None changes a reply, a packet or anything a script can observe. (1) **Script errors** — `WorldEnvelope.script_error` (`ScriptErrorEvent`), emitted from `logScriptError`, the one place every script failure passes: whose script it was by TS's `state.self` rule (player, npc or nobody), the failing script and the one the run began with, the error, the server's own printout with the stack, the tile, and for a player the account and the login session a recording is stored under. TS `ScriptRunner.execute`'s catch prints and tells the player and keeps nothing. (2) **Refused logins** — `AuthEnvelope.login_failed` (`LoginFailedEvent`), emitted by a wrapper around the `PlayerLogin` RPC for every result that does not admit the player, with the address, the client uid, the reason and the originating world's origin; the account id when the login service knows it, and never the name the client typed (people type passwords into that field). An RPC that fails instead of answering is not a refused login. Refusals the world makes before asking the login service are not covered. (3) **Bans and mutes** — `AuthEnvelope.restriction` (`RestrictionEvent`), emitted beside the audit row for a ban or mute issued in game or the lifting of one: kind, lifted or not, the end time, the game accounts of the target and of the staff member's character. It is sent independently of the audit row; nothing is sent when the name belongs to no account. `pkg/eventspb` is in the revision-neutral tier, so the three messages are identical on every revision branch.
- ➕ **Limit on guessing an account's password (2026-12-23, EXTENSION — no Engine-TS counterpart; account mode only)**: `modules/account` counts wrong passwords per portal account, in one count for the website's login form, its "confirm with your current password" forms and the game's `VerifyGameLogin` together (`throttle.go` `loginGuard`, tables `portal_login_throttle` / `portal_known_network`, migration 000006). Until now nothing was per account: the world limits attempts per address and per device, the portal per address-and-email pair, and `VerifyGameLogin` ignored the address it was sent, so a guesser with many addresses was not slowed at all. After `account.login_throttle.threshold` (5) wrong passwords in a row the account waits — `base_delay` (30s), doubling with each further wrong one up to `max_delay` (15m) — and during a wait the password is not looked at: the account service answers the new `VERIFY_RESULT_THROTTLED`, `modules/login` turns that into `LOGIN_RESULT_RATE_LIMITED`, and the client shows its own "Login attempts exceeded" screen (the response the world already sends for its per-address limit); the website answers 429. The attempt is counted before the check, and the attempt that reaches the threshold sets the wait in the statement that counts it, so requests sent side by side cannot all get in first. The right password ends the run, as does `reset_after` (24h) without an attempt, as does a password reset by emailed link. A network the account has logged in from (`account.network`: IPv4 /24, IPv6 /64) has a counter of its own, so guessing from elsewhere cannot keep the owner out where they usually play; such a network is limited too, only separately. At the first wait of a run the owner is mailed once and the audit log gets one `login.throttled` row. An email address with no account is held back on the same schedule from memory, so the website's refusal does not say which addresses are registered. **`local` mode is untouched**: there is no portal account to count for, and Engine-TS has no such limit. On rev-225 `LOGIN_RESULT_RATE_LIMITED` is new to `loginpb` (the later revisions already had it). `threshold: 0` turns the limit off.
- ➕ **Auth events name the portal account that owns the character (2026-12-23, EXTENSION — no Engine-TS counterpart)**: `AuthEnvelope.portal_account_id` (tag 8). The game's `account` row is one character; with `login.auth_mode: account` a portal account — the person — owns up to `account.character_limit` of them, and until now nothing downstream could tell that two characters were one person's: the account service returned the owner's id from `VerifyGameLogin` and `modules/login` dropped it. It is now set on all three auth events: on `login` from the account service's answer; on `login_failed` from `portal_character` by the name the world sent (`refusedAccount`), which also fills the envelope's `account_id` for the account service's own refusals — a wrong password and a held-back guess included — that used to carry 0; on `restriction` for the character the ban or mute was put on. `0` means none is known. With the default `auth_mode: local` a login reads no portal table and its events are what they were. The other envelopes are unchanged: they carry `account_id`, and the auth topic is where a character is tied to its owner. `pkg/eventspb` stays identical on every revision branch.
- ➕ **Bans, mutes and staff level stay on the character (2026-12-23, decision; EXTENSION context)**: with portal accounts a person can own several characters, and the question was whether a ban should follow the person. It does not: an offence is answered on the character it was committed with, exactly as in Engine-TS, where the `account` row is all there is. `PlayerBan` / `PlayerMute` write `banned_until` / `muted_until` on the one `account` row named (`TestRestrictionEvent_NamesTheOwnerAndStaysOnTheCharacter` holds the owner's other character free), and `staff_mod_level` likewise stays per character: a staff member's staff character has the privileges, their own characters on the same portal account do not. The control that covers the whole person is the portal account's own `disabled` status (`SetAccountStatus`), which refuses every character's login and is an operator action, not a game one. The restriction event's `portal_account_id` lets a reviewer see a person's other characters without the ban reaching them.
- ➕ **Disabling an account or replacing its password logs its characters out of the game (2026-12-23, EXTENSION — no Engine-TS counterpart)**: the portal ended its own sessions in both cases, but a character that was already in the game stayed there — for as long as it liked, on a disabled account or on a password that no longer existed — because the account service had no line to the worlds. `modules/account/gamesessions.go` gives it one: it reads the account's characters that the login service has marked logged in (`portal_character` ⋈ `account_login`) and asks the friends service to relay a kick to the world each is on — `RelayKick`, the request a staff member's kick already travels on, so the friends service and the worlds are unchanged (TS `FriendServer` relay → `World` RELAY_KICK). Four places call it: `SetAccountStatus` to `disabled` (gRPC and the admin page), a password reset by emailed link, and a password change by the owner. It runs off the request path, sweeps twice (a login that had passed the password check when the account was disabled lands a moment later), and writes one `account.game_logout` audit row naming the characters. A kicked client that reconnects is refused by `VerifyGameLogin` like any other login. New key `account.friends_server_addresses` (a list; empty = off, the default; the Helm chart points it at the friends service of the same pod). The call carries `internal_grpc.token`. The relay request's `profile` field is set by reflection where the message has one, because rev-225's friends protocol has none and `modules/account` is the same file on every revision branch.
- ➕ **Changing a portal account's email address (2026-12-23, EXTENSION — no Engine-TS counterpart)**: an account's address was fixed at registration; the only way to change one was by hand in the database. The settings page now has a form for it (`modules/account/handlers_email.go`, `store_email.go`, table `portal_email_change`, migration 000007). The address is the login name and where password-reset links go, so the change is guarded on both sides: asking for it needs the current password (through the login guard, so wrong ones count) and, on an account with two-factor login, a code; it takes effect only when a link mailed to the NEW address is opened and its button pressed (a GET changes nothing: mail scanners open links), within one hour; and the OLD address is mailed twice — when the change is asked for, with the advice that setting a new password cancels it, and when it has happened. A password change or reset deletes a change that is still waiting. On completion every portal session of the account ends; characters in the game are not touched (they log in with a character name and the password). The form answers the same whether or not the new address already has an account (no link is sent then), as the registration form does. Audit rows `account.email_change_request`, `account.email_change` (old and new address, so an admin can put one back) and `account.email_change_cancel`. Routes `POST /settings/email`, `POST /settings/email/cancel`, `GET`/`POST /confirm-email`. Not done: a link in the old address's mail that undoes a completed change.
- ➕ **A second factor for game logins: the owner approves where they come from (2026-12-23, EXTENSION — no Engine-TS counterpart)**: two-factor login covered the website only. The game client sends a character name and a password and has nowhere to type a code, so whoever had the password could play the account's characters. The second factor is moved to where it can be asked for: the PLACE. `modules/account/gameaddress.go` (`addressGate`), tables `portal_trusted_network` and `portal_login_approval` (migration 000008), `account.game_login.confirm_new_address`: `off`, `two_factor` (default — accounts with two-factor login) or `all` (every account; needs `smtp.host`). A game login from a network the owner approved goes through on the password; one from anywhere else is refused after the password was found right, kept as a request for `approval_ttl` (1h) and the owner is mailed once per request. An account WITH two-factor login approves a network by completing a website login from it, by turning two-factor login on from it, or with a button on the dashboard (from anywhere); mail never approves for it. An account WITHOUT (mode `all`) approves by a link mailed to its address — a GET shows a button, the POST approves — or by verifying its address from that place; nothing a password-only website session does approves anything. An approved network lapses after `trust_ttl` (90 days) without a game login; the dashboard lists them with a Forget button; a new password drops the requests that wait. New results `VERIFY_RESULT_ADDRESS_UNCONFIRMED` (accountpb 6), `LOGIN_RESULT_ADDRESS_UNCONFIRMED` (loginpb 12) and event reason `REASON_ADDRESS_UNCONFIRMED` (9); the world sends **client byte 11** ("Login server rejected session. Please try again.") — the client has no screen for this, and that one neither blames the password nor says the account is banned. Audit rows `game_login.unconfirmed`, `.approve` (with `via=`), `.refuse`, `.forget`. A held account whose login reaches the account service without the player's address is refused (and logged): there is no place to check. Limits: the address family matters (a website login over IPv6 does not approve the IPv4 network the game connects from — the dashboard button does); a network is a /24 or /64, so a neighbour on the same block is inside it; behind a load balancer that hides player addresses every player is one network.
- ➕ **The game website shares the portal's login (2026-12-23, EXTENSION — no Engine-TS counterpart)**: there was no way for anything but the portal's own pages to learn who a browser is logged in as, so a game website would have needed a second login. The portal keeps the login pages, the session and the second factor, and shares the result (`modules/account/site.go`): `GET /api/v1/session` answers `authenticated`, the account (`id`, `email`, `email_verified`, `two_factor`, `admin`, `created_at`), its characters, a `csrf_token` for posting the logout form, and the portal's `urls`; it answers 200 for nobody too, and a disabled account's session is nobody's. Contract: `modules/account/openapi.yaml` (OpenAPI 3.0.3, served at `GET /api/v1/openapi.yaml`, held to the code by `openapi_test.go`). Three settings, all off by default: `account.website.origins` (who may read the call from a browser — CORS with credentials, exact origin match, never a wildcard — and where `return_to` may point), `account.session.cookie_domain` (the session cookie on a parent domain, so the website's own server is sent it; setting it also removes the host-only cookie a browser holds from before), and `return_to` on `/login` (carried through the two-factor step; a browser already logged in is sent straight back) and `/logout`. `return_to` is honoured only for a path on the portal or an address on one of the origins (`returnTarget`): `//host`, `///host`, `/\host`, userinfo, another scheme or port and anything over 2048 bytes fall back to the portal's own page, and a login page never echoes a value it would not use. `admin` is the portal's admin group and says nothing about game staff rights, which stay on the character (decision of 2026-12-23). Limits: the website must be on the same site (registrable domain) as the portal, because browsers do not send the session cookie along from another site; the portal is not mountable under a path prefix (its pages link to `/login`, `/static/…`), so it wants its own host name; software on another site, or not the operator's own, needs an OpenID Connect provider over the same accounts — not built, and what is here is shaped to take one (the session call is a userinfo answer, `account.id` the subject).
- ➕ **A logout event (2026-12-24, EXTENSION — no Engine-TS counterpart)**: `AuthEnvelope.logout` (`LogoutEvent`) had been in the schema since the first version and nothing ever sent one, so a consumer could see players arrive and never leave. The world now emits it from `removePlayerOnTick`, beside TS's "Logged out" session log (`World.removePlayer`), for every player with an account: how long they were in the world by the clock (`session_seconds`, from `processLogins` letting them in to their removal, reconnects included) and why they left. The reason is recorded by `Player.markLoggingOut`, which replaces every `loggingOut = true`; the assignments and their order are TS's, only the reason is new. `REASON_SERVER_ERROR` (6) is added for a player the server failed on (a script it could not finish in production, a contained panic). The packet capture's close reason is left as it is: it is written when a logout is requested, and a request can be refused. The login service's reply carries the owning portal account (`PlayerLoginResponse.portal_account_id`, tag 10, `auth_mode: account` only) so that the event can name it. Not sent: for the players of a world that crashes, and for a login the world turns away before the player enters. Nothing a player or a script can observe changes.
- ➕ **Duel stakes and deaths in the wealth events (2026-12-24, EXTENSION — no Engine-TS counterpart)**: two things TS writes to its own wealth log and a downstream consumer could not see. **(1)** `WealthEnvelope.stake_lost` (`StakeLostEvent`, tag 103): a duel-arena stake changing hands, emitted by `BOTH_MOVEINV` out of `dueloffer`, beside TS's `STAKE` log entry and under its condition (something was staked). The duel scripts run it as the loser, so `account_id` is who lost the stake and `winner_account_id` who got it; the winner's own stake goes back to them and has no event. **(2)** `ItemPickedUpEvent.dropped_on_death` (tag 7): the item was on the ground because its owner died. `INV_DROPALL` and `BOTH_DROPSLOT` add their objs through `WorldVars.AddObjOnDeath` when the inventory is `SCOPE_PERM` — TS's own test for logging these as `DEATH` and `PVP` — so the winnings of a duel that do not fit are an ordinary drop. The obj carries the mark (`entity.Obj.DroppedOnDeath`) from before it enters the world, because `World.addObj` may merge it into a pile; a pile is a death's only if every part of it is, so that wealth dropped onto a victim's pile does not pass for loot. Limit, as before: a pile names the dropper of its first part. Nothing a player or a script can observe changes.
- ➕ **Passwords a guesser would try first are refused (2026-12-25, EXTENSION — no Engine-TS counterpart; account mode only)**: a portal password had to be 8-20 characters the game client can type and nothing else, so `password` and `12345678` were accepted, for a password that opens the website and every character. A new one (registration, change, reset) is now refused when it comes down to a common word, a run of keys, a short repetition, or a word known of the account: its address, a character's name, the site's name (`modules/account/guessable.go`). Passwords already set keep working. `login.auth_mode: local` is unchanged and accepts what TS accepts. The portal's password fields also say what they are (`autocomplete`), so a password manager fills and saves the right one.
- ➕ **The browsers an account is logged in to the website with (2026-12-25, EXTENSION — no Engine-TS counterpart)**: a player could not see where they were logged in to the portal, and could end another session only by changing the password. Settings now lists the account's live sessions (browser and system as the browser describes itself, the address it logged in from, when, last used) and ends one or all but the one asking. Migration `000009` adds `portal_session.last_used_at`. Neither action asks for the password, and neither touches the game: a character is logged out by what replaces the password or disables the account.
- ➕ **Rows that have run out are deleted (2026-12-25, EXTENSION — no Engine-TS counterpart)**: mailed links, website sessions nobody came back to, unanswered address changes and game login requests, lapsed approved places and finished runs of wrong passwords were treated as gone by everything that reads them, and stayed in the database for good. The account module deletes them when it starts and every hour (`modules/account/housekeeping.go`), by the same conditions the readers use. The accounts themselves have no end; `portal_audit_log` and `portal_known_network` were given one on 2026-12-27, below.
- ➕ **The audit log and the known networks have an end (2026-12-27, EXTENSION — no Engine-TS counterpart)**: `account.retention.audit_log` (default a year) and `account.retention.known_networks` (default 180 days from the last login), deleted with the rest by `housekeeping.go`; 0 keeps them for good. The login service's rows for bans and mutes are in the same log and go with it; the ban itself is on the character and does not.
- ➕ **Deleting an account (2026-12-27, EXTENSION — no Engine-TS counterpart: TS deletes no account)**: an owner can ask for it under Settings, or an admin for one who cannot log in, and until `account.deletion.wait` (30 days) is over can take it back; resetting the password takes it back too (`modules/account/deletion.go`, `store_deletion.go`, migration `000010`). Then the portal's rows go, and of the characters the sessions, hiscores and friend lists. The game's `account` row stays, marked `deleted_at`: it reserves the name and carries a ban. `modules/login/deleted.go` deletes the save files of marked characters, hourly and in every profile directory, because a world that was still holding one saves it afterwards; `updateHiscores` skips a marked character and a login of one is refused. A linked Discord account leaves a hash (`portal_burned_identity`), so that deleting an account does not free it to vouch for another. Nothing changes for a character that is not marked, which is every character under `login.auth_mode: local`.
- ➕ **A staff character needs two-factor login on its account (2026-12-27, EXTENSION — no Engine-TS counterpart; account mode only)**: `VerifyGameLogin` refuses a character whose `staff_mod_level` is above 0 while its portal account has no two-factor login (`account.two_factor.staff_required`, on by default): `VERIFY_RESULT_STAFF_NEEDS_TWO_FACTOR` → `LOGIN_RESULT_STAFF_NEEDS_TWO_FACTOR` → client byte 11, and `REASON_STAFF_NEEDS_TWO_FACTOR` on the refused-login event. The staff level stays on the character (decision of 2026-12-23, above), so the account's other characters are untouched, and turning two-factor login off takes only the staff characters out of the game. The dashboard says what is wrong. `login.auth_mode: local` is unchanged.
- ➕ **A warning where every login is a developer (2026-12-27, EXTENSION)**: with `world.node_production: false` — TS's default, and still goscape's — a login gets staff level 4 (`LoginThread.ts`). The world now says so at startup, as a warning when it listens on an address other machines can reach. The behaviour is TS's and unchanged; the Helm chart sets `true`.
- ➕ **The game's website (2026-12-27, EXTENSION — no Engine-TS counterpart)**: `modules/website` (target `website`, off by default, `127.0.0.1:8084`) serves the news, the hiscores and the number of players online. It has no accounts and writes nothing: people log in at the account portal, which the website asks whose session a visitor has (`GET /api/v1/session`), the hiscores are read through `modules/hiscore`'s store, and the news are Markdown files in a directory (rendered by goldmark, a new dependency). Players online are `account_login.logged_in` for `website.profile`, so a world that crashed keeps its players until it is back. The portal's reading of a client's address and its request counter moved to `pkg/clientip` and `pkg/ratelimit`, which both sites use.
- ➕ **The name an account goes by outside the game (2026-12-27, EXTENSION — no Engine-TS counterpart)**: a portal account had an address and no name. Its owner picks one of its characters' names (`modules/account/displayname.go`, migration `000011`); the website's header shows it, `GET /api/v1/session` carries it as `account.display_name`.
- ➕ **Characters without Discord (2026-12-27, EXTENSION — no Engine-TS counterpart)**: `account.gate.providers` knows `email`, and the default is `[email, discord]`: an account whose address is verified can create characters. One mailbox vouches for one account (`portal_mailbox`, migration `000012`), a throwaway one for none (`modules/account/disposable.go`, corrections under `account.disposable_email`). The default used to be Discord or an admin's approval.
- ➕ **Two-factor login with a code by mail, and mail about the account (2026-12-27, EXTENSION — no Engine-TS counterpart)**: for people without an authenticator app the website mails a code (`modules/account/mailstep.go`, migration `000013`). It counts as the second factor for approving where game logins come from, and does not count where one is required (staff characters, the admin pages). The owner is mailed about a login from a new place, the website's or the game's, and about every change to how the account is got into (`notices.go`). Settings can log an account out everywhere else, the game included.
- ➕ **OpenID Connect provider (2026-12-27, EXTENSION — no Engine-TS counterpart)**: other software (a forum, a wiki) logs people in with their portal account (`modules/account/oidc*.go`, migration `000014`, `account.oidc`, off without clients). Authorization code flow with PKCE, RS256 ID tokens, userinfo, logout started by the software; the person is asked once per site, and picks there which of their characters' names they go by. The staff level is told as `groups`, for that character alone.
- ➕ **Account facts in login events, and deletions announced (2026-12-27, EXTENSION — no Engine-TS counterpart)**: with `auth_mode: account` a login event carries the age of the portal account, whether its address is a throwaway one, and the age of the linked Discord account; never the address or the id (`modules/account/grpc.go` `ownerFacts`). The login service announces every character whose account was deleted (`AuthEnvelope.account_deleted`), daily for 30 days (`modules/login/deleted.go`).
- ➕ **Experience and level-ups as events (2026-12-27, EXTENSION — no Engine-TS counterpart)**: through the same telemetry seam. `WorldEnvelope.experience` (`ExperienceEvent`) is sent for every change of a player's experience in a skill: the change in tenths, the new total and level, the world's multiplier, the tile, and the script the run began with (`ScriptState.FirstScript`, which looks through jumps); `WorldEnvelope.level_up` (`LevelUpEvent`) follows when the level rose, with the total level, the combat level and the time the character has been played. TS writes only the "Levelled up" session log, which stays as it is. `Player.addXp` and `setLevel` are untouched: `Player.recordXP` (`modules/world/experience_event.go`) compares before and after, around the STAT_ADVANCE opcode and the `::setstat`, `::advancestat` and `::minme` commands. What a command did, a script's `[debugproc]` included, is marked `by_command`. Nothing a player or a script can observe depends on it, and a player without an account leaves no event. The two messages are identical on every revision branch.
- ➕ **Public ids for characters, and one way to write our APIs (2026-12-28, EXTENSION — no Engine-TS counterpart)**: `account.public_id` (migration `000015`) is a random UUID by which other software remembers a character: the name may be changed one day, and `account.id` tells how many characters there are, so it stays inside. The database makes it, by a default on PostgreSQL and a trigger on SQLite, for every row whoever creates it. The hiscores API names a player as `player: {id, name}` everywhere and takes either at `/v1/players/{player}`; its cursor carries the public id where it had `account.id`; the session call gives each character's `id`. The JSON of both APIs is in camelCase (`nextCursor`, `updatedAt`, `csrfToken`, `displayName`, …; `return_to` of the portal's pages is `returnTo`), an error is RFC 9457 problem details with a stable `code` and `retryable` (`pkg/problem`), and an unknown board is a 404. None of the old names is kept. `tools/apicheck` holds the two documents to one set of rules and to what they said before (`make api-lint`, `make api-breaking`, `.github/workflows/api.yml`).
- ➕ **The developer portal (2026-12-28, EXTENSION — no Engine-TS counterpart)**: `modules/developer` (target `developer`, off by default, `127.0.0.1:8085`, migration `000016`) is the site on which people register the software they write for goscape's APIs. They log in at the account portal, which this site asks whose session a visitor has (`pkg/portallogin`, taken out of `modules/website`), and need two-factor login with an authenticator app (`twoFactorMethod`, new in `GET /api/v1/session`). Teams own the apps; an app has an id and up to two secrets for each of `test` and `production`, stored as hashes. The next entry is what they are for.
- ➕ **Tokens for the hiscores API, and a test environment (2026-12-28, EXTENSION — no Engine-TS counterpart)**: apps of the developer portal exchange a secret for a token at the account portal (`/oidc/token`, client credentials) and have a limit of their own at the hiscores API; without a token it answers as before, up to `hiscore.backstop_rate`. `pkg/apiaccess` has the rules (migration `000017`: grants, requests, tokens, usage). `/test/v1` serves the API with 120 made-up players. The developer portal lists the APIs (`developer.apis`), gives out access at once or after a review, shows usage by the day, and lets the account portal's administrators set limits and pause an app. A Bearer token that is not one of these used to be ignored and is now refused with `401`.
- ➕ **The public event feed (2026-12-28, EXTENSION — no Engine-TS counterpart)**: `modules/feed` (target `feed`, off by default, `127.0.0.1:8086`, migration `000018`) tells registered software which player has reached a new level, from 15 on, and which was deleted, as a list (`GET /v1/events`) and as Server-Sent Events (`GET /v1/events/stream`), with a week of them to go back to. The world reports a level-up to the login service (`ReportFeedEvents`, new in `proto/login`) from where it already sends its `LevelUpEvent`; what a command did is not reported, and neither a tick nor a player ever waits for it. `pkg/feed` decides who may be in it: no staff, nobody who is banned, and nobody who keeps the character out in the account portal (`account.feed_hidden`). It needs the `feed:read` permission of the developer portal, given after a review by default, and has a test environment under `/test`.
- ➕ **Players let apps see what is their own (2026-12-29, EXTENSION — no Engine-TS counterpart)**: an app of the developer portal can ask a player for one of their characters (migration `000019`). The account portal asks them (`/oidc/authorize`, `modules/account/appconsent.go`: authorization code grant with PKCE) and gives the app a refresh token that lasts until the player ends it or the app has not used it for 90 days (`pkg/apiaccess/consent.go`). The first thing to see is the history of their experience: the world adds up what each player gains, in memory, and reports it to the login service once a minute (`ReportExperience`, new in `proto/login`), which keeps it by the hour for a year (`pkg/experience`, migration `000020`); neither a tick nor a player ever waits for it, what a command did is not in it, and nothing is kept unless `modules/playerdata` (target `playerdata`, off by default, `127.0.0.1:8087`) serves it. An administrator has to give the app access first, and that cannot be made automatic.
- ➕ **The event feed as webhooks (2026-12-29, EXTENSION — no Engine-TS counterpart)**: teams of the developer portal have the public feed sent to an address of their software's (migration `000021`, `feed.webhooks.enable`, off by default). A delivery is a POST of up to 100 events, signed after the Standard Webhooks specification (`pkg/webhook`), in order, and again until it arrives: after 5 seconds at first, then up to an hour apart, for three days. The address has to answer a challenge before anything is delivered, and is looked at with every connection, so that it cannot lead into the operator's network. One process sends (`modules/feed/webhooks.go`), and only what `pkg/feed` lets anybody see. It is outside the game: no world and no tick knows of it.
- ➕ **How a version of an API ends (2026-12-29, EXTENSION — no Engine-TS counterpart)**: an administrator of the account portal deprecates a version of the hiscores, feed or player data API in the developer portal, with the day it ends on and what to use instead (migration `000022`). Every reply then has `Deprecation` (RFC 9745), `Sunset` (RFC 8594) and a link to what the portal says; apps that have access go on and no more get it; the leads of their teams are mailed when it is announced, 30 and 7 days before, on the day, and when the day is put off (`modules/account/endings.go`). From that day every request is answered with `410 VersionRetired`, and after 7 days of that the version can be retired, which deletes the access, consents and webhooks that only it needed. The rules are in `pkg/apiaccess/ending.go`. The hiscores need no token, so who uses them without one cannot be mailed; the headers and the answer are all they get.
- ➕ **Two versions of an API (2026-12-29, EXTENSION — no Engine-TS counterpart)**: what holds once one of our APIs has a second version, which none has yet. Apps that have access to the first have it to the second, without asking. An app that gets access after the first was deprecated gets it to the second alone. Retiring the first leaves access and the consent of players as they are, and deletes only its own webhooks. Requests are counted for each version (migration `000023`: `developer_usage.version`, `developer_webhook.version`; what was there is version 1), so the developer portal shows who still uses the first, and the mails about its end leave out the teams whose apps have moved on. A version that shows more of a player than the one before has to have a permission of its own, for which players are asked. The rules are in `pkg/apiaccess/ending.go`.
- ➕ **The APIs behind any gateway (2026-12-29, EXTENSION — no Engine-TS counterpart)**: the per-address limits of the hiscores, feed and player data APIs (`backstop_rate`) went by whatever address a caller claimed in `Forwarded`, `X-Real-IP` or `X-Forwarded-For`, so that changing the header got round them. They go by `pkg/clientip` now, as the account portal, the website and the developer portal do: the connection's own address, or the last `X-Forwarded-For` hop that is not in the module's `trusted_proxies`. **An operator with a proxy in front has to set that**, or all callers share one limit. The hiscores API answers browsers on other sites by itself (`hiscore.cors_origins`, off by default).
- ➕ **Gateway API routes in the chart (2026-12-29, EXTENSION — no Engine-TS counterpart)**: one route for each site and API (`gateway.routes`), attached to a Gateway that the cluster brings. `gateway.trustedProxies` tells every module that goes by addresses where the gateway is, the client's WebSocket (`ondemand.websocket.trusted_proxies`) included: without it all who play in a browser had one address. The game's own port stays off the gateway, which would hide the players' addresses, and has a Service of its own (`gameService`). Who may use an API is goscape's own business (`pkg/apiaccess`), with any gateway in front or none. The image has the word filter's lists (`data/raw/wordenc`) now: a world in a container ended at the start for want of them.
- 🔄 **What the world tells the login service arrives (2026-12-29)**: a leaving player's save was given up after three attempts in four seconds, and the player fell back to their last autosave. It is kept until the login service has it, as in TS (`World.ts:795-804`, `logoutRequests`), and a reboot waits for it (`World.ts:1227-1231`): `Server.untilAccepted` (`modules/world/login_delivery.go`). Different from TS: the first pauses are shorter than its 15 seconds (2, 4 and 8); a refusal that names the request itself ends it; the world goes on at its normal tick rate while only saves are left, where TS spins; and bans and mutes are sent again too, in order, where TS has `// todo: wait for confirmation? resend?`. A world that is stopped from outside waits for `world.shutdown_save_timeout` (1 minute). On the other side the login service handles one save of a character at a time, and a logout that comes when the character is in another world by then changes nothing (TS writes the save and ends that session): when an answer was lost, the same logout comes twice. The chart gives pods 90 seconds to stop, and never has two worlds of the same number at once (`strategy: Recreate`).
- 🔄 **Services (2027-01-01): a character is in one world**: what says so is the row of `account_login`, and every change of it goes by what the row holds at that moment. A login takes it only while nobody has it (TS overwrites it, `LoginServer.ts:438-457`; two login servers on one database would let a character into two worlds). A logout clears it only for the world that the character is in (TS: whatever world sends it, `LoginServer.ts:484-496`, known here as login-server-3), together with the save, so that one that comes late changes nothing. `PlayerForceLogout` names the login that is taken back (TS clears whatever there is, `LoginServer.ts:532-541`), so that a world can send it until it arrives. An autosave is kept only from the world that the character is in (TS keeps any). The world gives each login its id, as TS does (`client.uuid`); before, the login service made it up and a world that did not hear the answer could not say which login it meant.
- 🔄 **Services (2027-01-01): who is online**: a world says who is in it each time it connects to the friends service, and that replaces what the service held. TS keeps the old table (`FriendServerRepository.ts:48-54` returns when there is one), so that after a restart of the friends server nobody is shown online until they log in again, and after a crash of a world its players stay online. Besides: the players of a world that has had no stream for a minute are shown offline; a logout counts only for the world that the player is in (TS goes by the name alone, `FriendServer.ts:143-165`, so that the word of the world left, when it arrives late, shows a player offline who is in another); in which world a friend is is looked up when it is sent, not when it changed; a player is told of each friend once however often something changed, and no such news is dropped; and a relay answers that it was sent when it has gone out to the world, within 3 seconds, not when it was queued. How many friends a member may have goes by the revision of the world (100 at 225, 200 from 244 on).
- 🔄 **World (2027-01-01): a login that came to nothing**: a login that the world turns away after the login service has accepted it is taken back until the service has accepted that (`Server.takeLoginBack`). TS says it once (`World.ts:1632-1645`), and a login server that is away at that moment leaves the character logged in until the world restarts. goscape does the same for a login that was asked for and not answered in time, which the service may have accepted; TS does not notice those.
- ➕ **Characters can be renamed (2026-12-30, EXTENSION — no Engine-TS counterpart)**: the owner of a character gives it another name in the account portal, once in 28 days (`account.rename.every`), and an administrator can at any time. TS has one name for good: `account.username` is the key of the save file, of what a world tells the login server and of the ignore lists. What stays TS here: all of that still goes by the name; nothing a world, a client or a script sees has changed. What is added, in `pkg/charname`: save files keep the name they were created under (`account.save_name`, migration `000024`), so that no file is ever moved; the old name is held for the character for 90 days (`account.rename.hold`, table `former_name`), and a ban, a mute or a save that arrives under it is the character's; ignore lists follow the character. A character in the game is not renamed. A login that was under way under the old name is refused with "invalid username or password". The public event feed tells of it (`PlayerRenamed`), without the old name.
- 🔄 **rev-245.2 engine sync — Engine-TS `3c16994c`→`8a984057`, Content `cbcfe6706`→`8e793e291`, the script compiler from `RuneScriptCompiler.jar` to `@lostcityrs/runescript` `0.9.8` (2026-12-25)**. Client-Java has not moved (`176a85f`). Upstream replaced its 245.2 engine with the one of its 274 branch, and this branch follows: its code is rev-274's at `fba2f4a3`, less what the 245.2 protocol, cache format and scripts do not have, the last step being the difference between upstream's 254 and 245.2 heads. How that code came to be is in the logs of the later branches ("rev-254 port", "rev-274 engine sync"). A citation in a comment names the commit it was checked against, which for most shared code is a commit of 274; the lines are the same in `8a984057` unless the comment says otherwise.
  - **What stays particular to 245.2**: the login reply is one byte (2, 18 or 19 by staff level); there is no hop timer, no FRIENDLIST_LOADED, no varbits, no `p_transmogrify` / `set_player_op` and no OPPLAYER5; an npc index has 13 bits (8191 npcs); a script gives a projectile's heights in units of four; a loc without options is clickable only when its one shape is 10; the client's formats keep `hasalpha` and `code9`; the order inside the title, media and texture archives; its packet numbers and checksums.
  - **Commands**: 398. The names follow the later revisions (`bas_readyanim` is `readyanim`, `hint_player` is `hint_pl`, `lowmemory` is `lowmem`, `setskincolour` is `setidkcolour`, `if_setresumebuttons` is `if_addresumebutton`, …); new are `map_live`, `map_loc`, `midi_length`, `npc_destination`, `p_temprun`, `stat_total`, `date_minutes` and `date_runeday`; gone are the `map_last…` statistics, the four world counts, `npc_huntnext`, `player_findallzone` / `player_findnext`, `buffer_full`, `if_multizone`, `if_openmainoverlay`, `last_coord` and `map_production`. Songs and jingles are compiled to ids; the server no longer reads `pack/midi.pack`.
  - **World**: a world-queue entry holds the tick it is due on, so `world_delay(n)` comes back after n+1 ticks; a click no longer ends a player's turn before the input tracking; `PLAYERFOLLOW` npcs give up outside their range; an item used on something must still be in its slot when the script starts; closing the modals drops a script that waits for a count or a button also when none is open; a negative count is 0; an inventory that is already on screen is updated slot by slot.
  - **Input tracking**: a client that uploads nothing while it is recorded is logged out (not with `world.node_debug`). A recording is kept only for a player who was reported or is being tracked (`submitInput`), and like TS only its first upload is handed on.
  - **Network**: the login block must carry the seed its own connection was given on op 14 (reply 6 otherwise, 11 without an op 14); logins are limited per address and per device by the world, before they reach the login server; game files come over the file connection only — **`GET /ondemand.zip` is gone**, and a client that still loads it (goscape-client before its file socket) cannot start; `GET /worldmap.jag` is gone with upstream's; `ondemand.websocket.trusted_proxies` is TS's `web.trustProxy`; a connection the server closes is closed at once.
  - **Scripts**: pointer requirements are checked by the compiler; the run-time guard stays as DEVIATION SYNC289-D5 (row above). A script whose instruction count is not the trailer's does not load; the report of a script error, and who is shown it.
  - **Friends**: the friend server keeps its worlds apart by profile (`friends.profile`), and its world-connect carries it.
  - **Saves**: a save the login server refuses is kept as `<username>.sav.rejected`, and the hiscores do not read it.
  - **Path finder**: Engine-TS's own route finder in TypeScript instead of the wasm one; goscape's port follows it, and the second seeded generator (`random.SetCardinalSource`) that stood in for the wasm's is gone. RANDOM and its relatives draw from `JavaRandom.nextDouble`.
  - **Pack**: the new pipeline's output — the frame of `media` cut from one picture, macros and the script optimiser, model flags from the packed game, maps held to `data/raw/maps.crc`, ids for new files, node's gzip — with this revision's checksums. A pack that fails leaves the old one in place, and a rebuild loads what changed, mapsquares included. The jar is no longer needed by any tool or test.
  - **Unpack**: goscape-only from here on (row above).
  - **Settings that are gone** (an unknown key stops the start): `login.graceful_shutdown_timeout` and `world.graceful_shutdown_timeout` (neither did anything), `world.node_max_npcs`, `world.node_max_players`, `world.node_walktrigger_setting`, `world.node_submit_input`, `world.node_limit_bytes_per_tracking_session`, `ondemand.websocket.ws_ondemand`. New: `friends.profile`, `world.node_ratelimit_address_login`, `world.node_ratelimit_device_login`, `ondemand.websocket.trusted_proxies`. Defaults that changed: `ondemand.websocket.max_payload_bytes` 1600, `friends.graceful_shutdown_timeout` 5s.
  - **Not ported**: as on 274 — the setup screen and `validateWorldConfig`, the incremental pack with its state, journal, lock and compile cache, the compiler's `optimizationLevel` option, `tools/pack/PruneIds.ts`.
  - **Verified**: all 54 files of the pack are byte for byte those of Engine-TS's own packer, `script.dat` and `script.idx` included, and the loose maps equal its `server/maps` store. The vectors of the script commands, the decoder, the compiler (9,953 sources), the collision map after eleven map edits, the packet limits and protected access are regenerated at `8a984057`; 14,770 further generated scripts compile alike. `tools/serverdiff`: 31 of 32 scenarios are identical in every packet, tick and random draw (44 connections, 38,501 packets, 4,934 ticks); `linger-overlap` differs by DEVIATION C01-D2; the 77 failing probe scripts are reported alike. goscape-client's `cmd/smoke` loads its cache from this server into an empty directory and plays its whole session with no finding.
  - `GOSCAPE_REF245_DIR` is an Engine-TS checkout at `8a984057` with its content packed. The unpack tests compare with what upstream's deleted tools wrote and take that from `GOSCAPE_REF245_UNPACK_DIR`.
- 🔄 **rev-245.2 content sync — Content `8e793e291`→`ea36254da` (2026-12-25)**. Engine-TS and the compiler have not moved. An npc without a `combat_xp_multiplier` gets one from its levels and bonuses when it spawns, in place of the parameter's default of 1000 (#816); names in place of numbers in the checks of gender and hitmark (#675); the wolfbane dagger has its own stab animation and a werewolf that changes shape its sound (#814). No Go code changes: the scripts use nothing that was not there.
  - **Verified**: the pack is byte for byte that of Engine-TS's own packer (`TestPackAll_Ref245FullTreeParity`; what changed: `obj.dat`, `param.dat`, `param.idx`, `script.dat`, `script.idx`, `seq.dat`, `seq.idx`). `tools/serverdiff` on the new content: 31 of 32 scenarios are identical in every packet, tick and random draw (44 connections, 38,501 packets, 4,934 ticks); `linger-overlap` differs by DEVIATION C01-D2.
- 🔧 **The WebSocket bridge answers with the subprotocol the client asks for (2026-12-30, fidelity fix)**: the web clients open the game's connection with the subprotocol `binary` (`ClientStream.ts`), and Engine-TS's `ws` library answers with the first one asked for. goscape answered with none, and a Chromium browser ends such a connection at once, so nobody could play in one. Go's own client does not mind, which is why the tests passed. `TestWebSocketHandler_Subprotocol`.
