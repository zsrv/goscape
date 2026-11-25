// Package rsbuf encodes the per-tick PLAYER_INFO and NPC_INFO packets: for
// one observer, its own movement, every player and npc it tracks, the ones
// that just came into view, and the update blocks (appearance, chat,
// animation, damage, ...) that go with them.
//
// It is a port of the rsbuf build Engine-TS uses at this branch's pin
// (3c16994c, revision 245.2): the Rust crate @2004scape/rsbuf 244.1.0 (the
// version package.json's ^244.1.0 resolves to in the lockfile), compiled to
// wasm and pulled in as a dependency. Revision 274 folded that crate into
// the TS tree as src/network/rsbuf, and the encoders and renderers here were
// ported from that TypeScript (1d25566c) before being checked against the
// crate, so comments cite both: `info.ts`, `build.ts`, `renderer.ts`,
// `index.ts` and `grid.ts` are the 274 TypeScript, `lib.rs`, `info.rs`,
// `build.rs`, `renderer.rs` and `grid.rs` the crate. Where the two differ —
// zone-set iteration order, the take-before-filter cut in the candidate
// walks, the npc add entry (35 bits here, with a 13-bit nid and the 13-bit
// terminator 8191; the crate's 254 branch widens the nid to 14 bits and 274
// adds a jump bit) — this package follows the crate. The mapping is:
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
// testdata/tsparity holds the output of the 244.1.0 wasm build for a set of
// scripted scenarios; TestTSParity and TestTSParityCases hold this package to
// it byte for byte.
//
// The package also carries the zone-packet encoders (zone_encoders.go) and
// Renderer, an older whole-block cache the encoders no longer read (see its
// doc comment).
package rsbuf
