// Package rsbuf encodes the per-tick PLAYER_INFO and NPC_INFO packets: for
// one observer, its own movement, every player and npc it tracks, the ones
// that just came into view, and the update blocks (appearance, chat,
// animation, damage, ...) that go with them.
//
// It is a port of the rsbuf build Engine-TS uses at this branch's pin
// (e1dea19f, revision 225): the Rust crate @2004scape/rsbuf 225.1.7, compiled
// to wasm and pulled in as a dependency. Revision 274 folded that crate into
// the TS tree as src/network/rsbuf, and the encoders and renderers here were
// ported from that TypeScript (1d25566c) before being checked against the
// crate, so comments cite both: `info.ts`, `build.ts`, `renderer.ts`,
// `index.ts` and `grid.ts` are the 274 TypeScript, `lib.rs`, `info.rs`,
// `build.rs`, `renderer.rs` and `grid.rs` the crate. Where the two differ —
// zone-set iteration order, the take-before-filter cut in the candidate
// walks, the npc add entry (35 bits here: a 13-bit id and no jump bit) — this
// package follows the crate. The mapping is:
//
//	lib.rs / index.ts          Buf and its methods (buf.go)
//	build.rs / build.ts        BuildArea, idBitSet (buildarea.go, idbitset.go)
//	grid.rs / grid.ts          zoneMap, idSet (zonemap.go)
//	renderer.rs / renderer.ts  playerRenderer, npcRenderer (inforenderer.go)
//	info.rs / info.ts          PlayerInfo, NpcInfo (playerinfo.go, npcinfo.go)
//	message.rs / messages.ts   the msg* encoders (inforenderer.go)
//
// The world drives it once per tick: ComputePlayer and ComputeNpc for every
// entity, then PlayerInfo.Encode and NpcInfo.Encode for every connected
// player, then Cleanup.
//
// testdata/tsparity holds the output of the 225.1.7 wasm build for a set of
// scripted scenarios; TestTSParity and TestTSParityCases hold this package to
// it byte for byte.
//
// The package also carries the zone-packet encoders (zone_encoders.go) and
// Renderer, an older whole-block cache the encoders no longer read (see its
// doc comment).
package rsbuf
