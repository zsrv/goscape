# Reference Sources

The upstream sources each Go revision was ported **from**. Branch names move, so the **commit hash is the real pin** — treat this file like a lockfile for the port. To port a new revision, diff the new reference commit against the commit recorded here for the revision you branch from (see the "Porting workflow" section of `PORTING-LESSONS.md`).

Local working-copy paths are machine-specific and do not belong here; only the portable URL / branch / commit do.

Each revision branch names the commits of Engine-TS and of Content itself, in `engine.lock` and `content.lock`, which its tools and tests go by. A pin moves there and here together.

## rev-225 — Go branch `rev-225`

| Repo | Role | URL | Branch | Pinned commit |
| --- | --- | --- | --- | --- |
| Engine-TS | **primary** — authoritative translation source; every ported Go region maps to a TS function | [https://github.com/LostCityRS/Engine-TS](<https://github.com/LostCityRS/Engine-TS>) | `225` | `b6191b0c30f02311fcb349d46b4885ca2b8d95e4` |
| Content | game content (`.rs2` scripts, configs, maps) packed and served by the server | [https://github.com/LostCityRS/Content](<https://github.com/LostCityRS/Content>) | `225` | `96e0bf579393f77917c42ebc1a64374d8f237ebe` |
| Client-Java | the client this server speaks to; wire-protocol cross-check | [https://github.com/LostCityRS/Client-Java](<https://github.com/LostCityRS/Client-Java>) | `225-clean` | `cc3781de9e45265c52711dca850cd154f03c3a2c` |
| RuneScriptTS | RuneScript compiler — `@lostcityrs/runescript` `0.9.8`, bundled by Engine-TS at the pin above; reference for `pkg/pack/compiler` | [https://github.com/LostCityRS/RuneScriptTS](<https://github.com/LostCityRS/RuneScriptTS>) | `main` | `64c548431590b1177d70f616fb93139d263a4117` (what the published 0.9.8 is made from) |
| Engine | engine reference (Java) | [https://github.com/LostCityRS/Engine](<https://github.com/LostCityRS/Engine>) | `main` | `5b5584280d910511ac5635e1025b9fd2912a8264` |
| Server | runnable meta-repo whose `engine/` checkout is Engine-TS at the pinned commit; the TS-packed-cache **byte-parity baseline** for the pack pipeline | [https://github.com/LostCityRS/Server](<https://github.com/LostCityRS/Server>) | `main` | `326bb4a3b24fbf7a1bf503ec598a4c2cab118ee1` |

**The commit of Client-Java is no longer on GitHub**, and neither is its branch: upstream's `225` is an older state of the same work. goscape's maintainers hold a copy. A claim about the 225 client that cites this commit cannot be checked against upstream by anybody else.

(Commits captured 2026-06-03 from the goscape-client `REFERENCES.md` 225 pins plus the local reference checkouts. The local working copies have since moved to 244 branches — the pins above are what the rev-225 port corresponds to, regardless of where those branches point now.)

Notes:

> **Re-pinned 2027-01-01** — Engine-TS `ba0a2ae0` → `b6191b0c`, which only changes how its packer talks to the compiler; Content `db45ea28d` → `96e0bf579`, 7 commits: food that heals as in 2005, experience by the npc fought, and a run of fixes. Scripts and parameters only; nothing to port. docs/PORTING.md on the Go branch has the detail.
>
> **Content moved again the same day**, `88b48be9c` → `db45ea28d`: scripts and parameters only, no engine change. docs/PORTING.md on the Go branch, "rev-225 content sync", has the detail.
>
> **Re-pinned 2026-12-25** — Engine-TS `e1dea19f` → `ba0a2ae0`, Content `9901aa27` → `88b48be9c`; Client-Java has not moved. Upstream replaced this branch's engine with the one of its 274 branch, so `git -C Engine-TS diff e1dea19f..ba0a2ae0` is not a work list: the Go branch was made from `rev-274` (at `fba2f4a3`) and the difference between the upstream heads of the neighbouring revisions (`git -C Engine-TS diff aade159f..ba0a2ae0`). docs/PORTING.md on the Go branch, "rev-225 engine sync", says what changed and how it was checked. The notes below are the history of the pins before.

- The packer writes `jagFileVersion=27` since the 2026-12-25 re-pin (26 before it), like every other revision: the engine refuses a script archive of any other version, so a cache packed before has to be packed again.

## rev-244 — Go branch `rev-244`

| Repo | Role | URL | Branch | Pinned commit |
| --- | --- | --- | --- | --- |
| Engine-TS | **primary** — authoritative translation source | [https://github.com/LostCityRS/Engine-TS](<https://github.com/LostCityRS/Engine-TS>) | `244` | `5514f75457b774109b8b627859b86606ce1f8820` |
| Content | game content packed and served by the server | [https://github.com/LostCityRS/Content](<https://github.com/LostCityRS/Content>) | `244` | `ac563634fe53d0670f9baee704659f02701345cd` |
| Client-Java | the client this server speaks to; wire-protocol cross-check | [https://github.com/LostCityRS/Client-Java](<https://github.com/LostCityRS/Client-Java>) | `244` | `01f1608842acb12901f7e4f3df25553f641cc86e` |
| RuneScriptTS | RuneScript compiler — `@lostcityrs/runescript` `0.9.8`, bundled by Engine-TS at the pin above; reference for `pkg/pack/compiler` | [https://github.com/LostCityRS/RuneScriptTS](<https://github.com/LostCityRS/RuneScriptTS>) | `main` | `64c548431590b1177d70f616fb93139d263a4117` (what the published 0.9.8 is made from) |
| gzip | the pack's gzip is node's `node:zlib` (Node 24), as on 274; bun's cloudflare/zlib is no longer the baseline | — | — | — |

(Commits captured 2026-06-03 from the local reference checkouts, matching the goscape-client `REFERENCES.md` rev-244 pins. Go branch `rev-244` is cut from `rev-225` at `b1bfd65a`. Engine (Java) and Server — pinned at `main` for rev-225 — have no 244-specific checkout yet; record them here if/when a 244-specific need arises, otherwise the rev-225 pins remain the last-known reference.)

Notes:

> **Re-pinned 2027-01-01** — Engine-TS `aade159f` → `5514f754`, which only changes how its packer talks to the compiler; Content `2b4ea53eb` → `ac563634f`, 7 commits: food that heals as in 2005, experience by the npc fought, and a run of fixes. Scripts and parameters only; nothing to port. docs/PORTING.md on the Go branch has the detail.
>
> **Content moved again the same day**, `f1b50fa24` → `2b4ea53eb`: scripts and parameters only, no engine change. docs/PORTING.md on the Go branch, "rev-244 content sync", has the detail.
>
> **Re-pinned 2026-12-25** — Engine-TS `9aadcec4` → `aade159f`, Content `e5d0282e0` → `f1b50fa24`; Client-Java has not moved. Upstream replaced this branch's engine with the one of its 274 branch, so `git -C Engine-TS diff 9aadcec4..aade159f` is not a work list: the Go branch was made from `rev-274` (at `fba2f4a3`) and the difference between the upstream heads of the neighbouring revisions (`git -C Engine-TS diff 8a984057..aade159f`). docs/PORTING.md on the Go branch, "rev-244 engine sync", says what changed and how it was checked. The notes below are the history of the pins before.

- **The 225→244 diff is a clean work list.** Unlike the client's Java references (divergent deob lineages), the Engine-TS `225` and `244` pins share history (merge-base `de5fa4db`), so `git -C Engine-TS diff e1dea19f..9aadcec4` is the real server delta.
- **Compiler swap:** 244 drops the `@lostcityrs/runescript` npm dependency. `src/util/RuneScriptCompiler.ts` auto-downloads `RuneScriptCompiler.jar` from RuneScriptKt releases at `ScriptProvider.COMPILER_VERSION = 26` and verifies its sha256. Pack byte-parity work on rev-244 must track RuneScriptKt-26 output, not RuneScriptTS.
- **`@2004scape/rsbuf` bumps `^225.1.7` → `^244.1.0`** — `pkg/rsbuf` (the Go reimplementation of that crate, see `pkg/rsbuf/doc.go`) must be re-audited against the 244 crate. `@2004scape/rsmod-pathfinder` is unchanged (`^5.0.4`).

## rev-245.2 — Go branch `rev-245.2`

| Repo | Role | URL | Branch | Pinned commit |
| --- | --- | --- | --- | --- |
| Engine-TS | **primary** — authoritative translation source | [https://github.com/LostCityRS/Engine-TS](<https://github.com/LostCityRS/Engine-TS>) | `245.2` | `3838c452bf2ebacd77ca727202a022276589590e` |
| Content | game content packed and served by the server | [https://github.com/LostCityRS/Content](<https://github.com/LostCityRS/Content>) | `245.2` | `17f3561e3f0de2eef5f34ff7f053e55d50664f07` |
| Client-Java | the client this server speaks to; wire-protocol cross-check | [https://github.com/LostCityRS/Client-Java](<https://github.com/LostCityRS/Client-Java>) | `245.2` | `176a85f7b423111c878a476e1ead048745e377c0` |
| RuneScriptTS | RuneScript compiler — `@lostcityrs/runescript` `0.9.8`, bundled by Engine-TS at the pin above; reference for `pkg/pack/compiler` | [https://github.com/LostCityRS/RuneScriptTS](<https://github.com/LostCityRS/RuneScriptTS>) | `main` | `64c548431590b1177d70f616fb93139d263a4117` (what the published 0.9.8 is made from) |
| gzip | the pack's gzip is node's `node:zlib` (Node 24), as on 274; bun's cloudflare/zlib is no longer the baseline | — | — | — |

(Commits captured 2026-06-09, matching the goscape-client `REFERENCES.md` rev-245.2 pins. Go branch `rev-245.2` is cut from `rev-244` at `602586fd`.)

Notes:

> **Re-pinned 2027-01-01** — Engine-TS `8a984057` → `3838c452`, which only changes how its packer talks to the compiler; Content `ea36254da` → `17f3561e3`, 8 commits: food that heals as in 2005, experience by the npc fought, and a run of fixes. Scripts and parameters only; nothing to port. docs/PORTING.md on the Go branch has the detail.
>
> **Content moved again the same day**, `8e793e291` → `ea36254da`: scripts and parameters only, no engine change. docs/PORTING.md on the Go branch, "rev-245.2 content sync", has the detail.
>
> **Re-pinned 2026-12-25** — Engine-TS `3c16994c` → `8a984057`, Content `cbcfe6706` → `8e793e291`; Client-Java has not moved. Upstream replaced this branch's engine with the one of its 274 branch, so `git -C Engine-TS diff 3c16994c..8a984057` is not a work list: the Go branch was made from `rev-274` (at `fba2f4a3`) and the difference between the upstream heads of the neighbouring revisions (`git -C Engine-TS diff 6a3536c5..8a984057`). docs/PORTING.md on the Go branch, "rev-245.2 engine sync", says what changed and how it was checked. The notes below are the history of the pins before.

- **Lineage:** the upstream `245.2` branch diverged from the `244` lineage at merge-base `4095da3b`; most 244-era fixes were cherry-picked onto both sides and cancel out, so the net cross-pin diff `git -C Engine-TS diff 9aadcec4..3c16994c` (26 files, +246/−178) is the real work list.
- **The diff reverts two 244-only commits** and goscape follows the 245.2 pin: the hiscores banned-accounts gate (`ccc263c7`, absent from 245.2) and the friends staff threshold (`staffLvl > 1` → `> 0`).
- **No toolchain swap:** `@2004scape/rsbuf` stays `^244.1.0` (no `pkg/rsbuf` re-audit), `@2004scape/rsmod-pathfinder` stays `^5.0.4`, the compiler stays the RuneScriptKt release-26 jar.

## rev-254 — Go branch `rev-254`

| Repo | Role | URL | Branch | Pinned commit |
| --- | --- | --- | --- | --- |
| Engine-TS | **primary** — authoritative translation source | [https://github.com/LostCityRS/Engine-TS](<https://github.com/LostCityRS/Engine-TS>) | `254` | `078a6c8b622206e146fca1f1dcfac899e8b147b6` |
| Content | game content packed and served by the server | [https://github.com/LostCityRS/Content](<https://github.com/LostCityRS/Content>) | `254` | `abeed6f953c486d489067dc3ba3e31f1ab27cb45` |
| Client-Java | the client this server speaks to; wire-protocol cross-check | [https://github.com/LostCityRS/Client-Java](<https://github.com/LostCityRS/Client-Java>) | `254` | `2e629784c3dcb671ee3aab134f9cb91d614d8094` |
| rsbuf | renderer/info reference crate — `@2004scape/rsbuf` bumps `^244.1.0` → `254.1.0` at the 254 pin; `pkg/rsbuf` re-audited against it | [https://github.com/2004scape/rsbuf](<https://github.com/2004scape/rsbuf>) | `254` | `304955d5cd6896dbcd76fb2bb17736ea426cae3e` |
| RuneScriptTS | RuneScript compiler — `@lostcityrs/runescript` `0.9.8`, bundled by Engine-TS at the pin above; reference for `pkg/pack/compiler` | [https://github.com/LostCityRS/RuneScriptTS](<https://github.com/LostCityRS/RuneScriptTS>) | `main` | `64c548431590b1177d70f616fb93139d263a4117` (what the published 0.9.8 is made from) |
| gzip | the pack's gzip is node's `node:zlib` (Node 24), as on 274; bun's cloudflare/zlib is no longer the baseline | — | — | — |

(Engine pin ADVANCED 2026-06-10 from the original capture `43e02957` — see the pin-advance note below. Content/Client-Java/rsbuf match the goscape-client `REFERENCES.md` rev-254 pins; their upstream tips have not moved. Go branch `rev-254` is cut from `rev-245.2` at `17602d17`.)

Notes:

> **Re-pinned 2027-01-01** — Engine-TS `6a3536c5` → `078a6c8b`, which only changes how its packer talks to the compiler; Content `a490bb8bc` → `abeed6f95`, 13 commits: food that heals as in 2005, experience by the npc fought, and a run of fixes. Scripts and parameters only; nothing to port. docs/PORTING.md on the Go branch has the detail.
>
> **Content moved again the same day**, `8753909ab` → `a490bb8bc`: scripts and parameters only, no engine change. docs/PORTING.md on the Go branch, "rev-254 content sync", has the detail.
>
> **Re-pinned 2026-12-25** — Engine-TS `2e3bcf43` → `6a3536c5`, Content `caee3f2eb` → `8753909ab`; Client-Java has not moved. Upstream replaced this branch's engine with the one of its 274 branch, so `git -C Engine-TS diff 2e3bcf43..6a3536c5` is not a work list: the Go branch was made from `rev-274` (at `fba2f4a3`) and the difference between the upstream heads of the neighbouring revisions (`git -C Engine-TS diff fba2f4a3..6a3536c5`). docs/PORTING.md on the Go branch, "rev-254 engine sync", says what changed and how it was checked. The notes below are the history of the pins before.

- **Pin advance (2026-06-10, user decision):** the original capture pinned Engine-TS at the then-tip `43e02957`, but that engine cannot pack the pinned Content — Content `caee3f2e` uses a `midi` dbtable column type that Engine-TS only gained in `2dc4a811` (post-pin). The pin was advanced to the current `254` tip `2e3bcf43` (57 commits, 200 files, +4506/−3655 over `43e02957`) rather than cherry-picking. Wire prot tables and `ENGINE_REVISION = 254` are unchanged across the advance; the compiler swaps back to RuneScriptTS (above) and the `tools/pack/CompilerSymbols.ts` .sym export pipeline is deleted upstream.
- **Lineage:** the upstream `254` branch shares history with `245.2` (merge-base `cc487e8c`); the net cross-pin work list is `git -C Engine-TS diff 3c16994c..2e3bcf43` — plus the rsbuf crate diff `origin/244..origin/254` (2 commits; `origin/244` tip `1defefb1` IS the merge-base).
- **Toolchain: rsbuf bumps to `254.1.0`** — NPC ids widen to 14 bits on the wire (terminator 8191 → 16383, capacity 8192 → 16384, `NODE_MAX_NPCS` 8191 → 16383). `@2004scape/rsmod-pathfinder` stays `^5.0.4`.
- **The zone-op table is renumbered at 254** alongside both prot tables; `pkg/rsbuf`'s zone-op fork moves with it (cross-table pin test).
- **jagFileVersion:** the §rev-225 note ("do not bump to 27 unless the upstream pins `@lostcityrs/runescript` past `750291c`") now triggers — the advanced 254 pin depends on `^0.9.6`. The pack-parity work must re-verify the version byte against the new reference cache.

## rev-274 — Go branch `rev-274`

| Repo | Role | URL | Branch | Pinned commit |
| --- | --- | --- | --- | --- |
| Engine-TS | **primary** — authoritative translation source | [https://github.com/LostCityRS/Engine-TS](<https://github.com/LostCityRS/Engine-TS>) | `274` | `23a77b952bcb174c50ece08bdbbb834f1555e467` |
| Content | game content packed and served by the server | [https://github.com/LostCityRS/Content](<https://github.com/LostCityRS/Content>) | `274` | `3df1439d3b7e5097b6c6ae793a76b9411af5c155` |
| Client-Java | the client this server speaks to; wire-protocol cross-check | [https://github.com/LostCityRS/Client-Java](<https://github.com/LostCityRS/Client-Java>) | `274` | `32f30626156783de9f142306eb73a2243909dacf` |
| rsbuf | cross-check reference only; the crate dependency is DROPPED at 274 (ported into Engine-TS `src/network/rsbuf/`) | [https://github.com/2004scape/rsbuf](<https://github.com/2004scape/rsbuf>) | `274` | `669116109588ab5f5d9de8c24aace1d335da5399` |
| RuneScriptTS | RuneScript compiler — `@lostcityrs/runescript` `0.9.8`, bundled by Engine-TS at the pin above; reference for `pkg/pack/compiler` | [https://github.com/LostCityRS/RuneScriptTS](<https://github.com/LostCityRS/RuneScriptTS>) | `main` | `64c548431590b1177d70f616fb93139d263a4117` (what the published 0.9.8 is made from) |

(Commits captured 2026-06-12 from the Server274-ref reference worktrees; Engine-TS/Content re-pinned 2026-07-16 (see note 5) and again 2026-08-31 (see note 6). Go branch `rev-274` is cut from `rev-254` at `39857fbb`.)

Notes:

1. Go branch cut from `rev-254` at `39857fbb`.
2. Work list = `git -C Engine-TS diff 2e3bcf43..dee467c8` (188 files, +13,792/−3,694, merge-base `93b6e557`).
3. **Toolchain: bun → Node 24** at the 274 pin — `node:zlib` 1.3.1 replaces bun/cloudflare-zlib `886098f3` as the gzip byte-parity baseline (resolution recorded by the Phase-3 gzip-baseline task of the rev-274 plan).
4. **rsbuf crate + rsmod-pathfinder WASM dependencies DROPPED upstream** — both internalized into TS (`src/network/rsbuf/`, `src/engine/routefinder/`); the TS files at the Engine-TS pin are the authoritative reference from 274 on.
5. **Re-pinned 2026-07-16**: Engine-TS advanced `dee467c8` → `4c95f87e` (4 engine commits); Content advanced `7f97b0a5` → `37607266` (31 content commits). Superseding work list = `git -C Engine-TS diff dee467c8..4c95f87e`. Note 2's work list above remains the historical record of the original 274 cut.
6. **Re-pinned 2026-08-31**: Engine-TS advanced `4c95f87e` → `1d25566c` (2 engine commits); Content advanced `37607266` → `2b62ae68d`. Superseding work list = `git -C Engine-TS diff 4c95f87e 1d25566c`, which is effectively the single commit `8139461a` "Synced engine with 289 improvements" (94 files, +2,455/−6,716) — the other commit, `1d25566c` itself, touches only `public/client/*.js` and is a no-op for goscape. Notes 2 and 5 remain the historical record of the earlier work lists.

`@lostcityrs/runescript` advanced `0.9.6` → `0.9.7` with this sync. The one behavioural delta found: the `logout` trigger no longer declares a boolean return, and Content `687b6a1a1` rewrote `logout.rs2` to match. Byte parity of `server/script.dat` against the 0.9.7-built reference is the evidence that no further codegen delta exists.

**Caution for the next porter:** the `274-GOSCAPE` bookmarks in the Engine-TS and Content checkouts were 4 commits stale between 2026-07-16 and this sync, which made the apparent work list four commits larger than it really was. This file — not the bookmark — is the authority on the porting baseline.

1. **Re-pinned 2026-12-25**: Engine-TS advanced `1d25566c` → `fba2f4a3`, Content `2b62ae68d` → `77056a8b9`, `@lostcityrs/runescript` `0.9.7` → `0.9.8`. The large pieces are a new pack pipeline (with macros and a script optimiser), checks of the login seed, the trusted-proxy setting and a run of engine fixes; upstream's unpack tools were deleted, so goscape's are its own from here on. docs/PORTING.md on `rev-274` has the list.
2. **Content moved again the same day**: `77056a8b9` → `cc79618bf`, scripts and parameters only, no engine change. docs/PORTING.md on the Go branch, "rev-274 content sync", has the detail.
3. **Re-pinned 2027-01-01**: Engine-TS `fba2f4a3` → `23a77b95`, which only changes how its packer talks to the compiler; Content `cc79618bf` → `3df1439d3`, 16 commits: food that heals as in 2005, experience by the npc fought, and a run of fixes. Scripts and parameters only; nothing to port. docs/PORTING.md on the Go branch has the detail.

## rev-289 — Go branch `rev-289`

| Repo | Role | URL | Branch | Pinned commit |
| --- | --- | --- | --- | --- |
| Engine-TS | **primary** — authoritative translation source | [https://github.com/LostCityRS/Engine-TS](<https://github.com/LostCityRS/Engine-TS>) | `289` | `5ff1ee8e5cdee80c5ddd21a0a28a8b75e214bec4` |
| Content | game content packed and served by the server | [https://github.com/LostCityRS/Content](<https://github.com/LostCityRS/Content>) | `289` | `8b055829b5e3c4356e35a8f50fed11d921595c8a` |
| Client-Java | the client this server speaks to; wire-protocol cross-check | [https://github.com/LostCityRS/Client-Java](<https://github.com/LostCityRS/Client-Java>) | `289` | `6834c7255f559db5f1702b8b0e5e7286a7d61244` |
| Client-TS | second client reference: reads better than the 289 Client-Java (note 3), and the source of goscape-client's icon references | [https://github.com/LostCityRS/Client-TS](<https://github.com/LostCityRS/Client-TS>) | `289` | `5368ee96217eedcd37f9ad645826ec24a007dc0d` |
| RuneScriptTS | RuneScript compiler — `@lostcityrs/runescript` `0.9.8`, bundled by Engine-TS at the pin above; reference for `pkg/pack/compiler` | [https://github.com/LostCityRS/RuneScriptTS](<https://github.com/LostCityRS/RuneScriptTS>) | `main` | `64c548431590b1177d70f616fb93139d263a4117` (what the published 0.9.8 is made from) |

(Commits captured 2026-12-25. Go branch `rev-289` is cut from `rev-274` at `9208aa8c`.)

Notes:

1. Work list = `git -C Engine-TS diff fba2f4a3..d27dc320`: 27 files outside `tools/unpack`. It is short because most of what upstream calls "289" was on its 274 branch first and came to goscape with the re-pins of rev-274 (its notes 6 and 7). docs/PORTING.md on `rev-289`, "rev-289 audit trail", has the correspondence table and how it was checked.
2. **Upstream has its unpack tools again** on this branch, so goscape's are held to them here, which they are not on rev-274.
3. The 289 Client-Java is a first deobfuscation: parameters are in another order than in 274, many fields and methods have only numbers for names, and constants are folded into the code. Diff it against 274 with that in mind; `tools/javaref/followup/README.md` on goscape-client's `rev-289` branch says what not to take from it.
4. **Re-pinned 2027-01-01**: Engine-TS `d27dc320` → `5ff1ee8e`, which only changes how its packer talks to the compiler; Content `a922d4220` → `8b055829b`, 20 commits: food that heals as in 2005, experience by the npc fought, and a run of fixes. Scripts and parameters only; nothing to port. docs/PORTING.md on the Go branch has the detail.

## rev-291 — Go branch `rev-291`

| Repo | Role | URL | Branch | Pinned commit |
| --- | --- | --- | --- | --- |
| Engine-TS | **primary** — authoritative translation source | [https://github.com/LostCityRS/Engine-TS](<https://github.com/LostCityRS/Engine-TS>) | `291` | `e7dcb1f921b414898e3c5bc790c9df349e26c643` |
| Content | game content packed and served by the server | [https://github.com/LostCityRS/Content](<https://github.com/LostCityRS/Content>) | `291` | `0547baf42f3472d56c13c777847a35158ed2e019` |
| Client-Java | the client this server speaks to; wire-protocol cross-check | [https://github.com/LostCityRS/Client-Java](<https://github.com/LostCityRS/Client-Java>) | `291` | `5f3450abc438eecf1f6ad4ffb1afbf20ce07365f` |
| Client-TS | second client reference, and the source of goscape-client's icon references | [https://github.com/LostCityRS/Client-TS](<https://github.com/LostCityRS/Client-TS>) | `291` | `635441bd2e2463356b00b080e3d579faccd97941` |
| RuneScriptTS | RuneScript compiler — `@lostcityrs/runescript` `0.9.8`, bundled by Engine-TS at the pin above; reference for `pkg/pack/compiler` | [https://github.com/LostCityRS/RuneScriptTS](<https://github.com/LostCityRS/RuneScriptTS>) | `main` | `64c548431590b1177d70f616fb93139d263a4117` (what the published 0.9.8 is made from) |

(Commits captured 2026-12-29. Go branch `rev-291` is cut from `rev-289`.)

Notes:

1. Work list = `git -C Engine-TS diff d27dc320..4da090de`: 27 files in two commits. docs/PORTING.md on `rev-291`, "rev-291 audit trail", has the correspondence table and how it was checked.
2. **No packet changed** between 289 and 291, on either side.
3. The 291 Client-Java is a cleaned-up deobfuscation: names are back and the parameters that did nothing are gone, so its diff against 289 is noise. The `@ObfuscatedName` of a class, field or method is the same in both and says what became of it.
4. **Re-pinned 2027-01-01**: Engine-TS `4da090de` → `e7dcb1f9`, which only changes how its packer talks to the compiler; Content `53addb862` → `0547baf42`, 24 commits: the Slayer skill, food that heals as in 2005, more of the music tab and a run of fixes. Scripts and parameters only; nothing to port. docs/PORTING.md on the Go branch has the detail.

## Future revisions

When porting revision *N*:

1. Add a `## rev-N` section below recording the reference commits used.
2. Branch the Go code `rev-N` from `rev-225` (or the nearest prior revision).
3. Diff the primary reference across the gap — `git -C Engine-TS diff b6191b0c..<rev-N commit>` — and apply the corresponding Go deltas on the `rev-N` branch, so the Go branch diff mirrors the TS revision diff.
4. Bump the **Content** and **compiler** pins in the same section (since 2026-12 every revision's Engine-TS bundles the same compiler, RuneScriptTS) — the pack pipeline is byte-parity-checked against the cache the upstream packs, so engine, content, and compiler move together.
