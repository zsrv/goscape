// Package rsbuf encodes the per-tick PLAYER_INFO and NPC_INFO packets: for
// one observer, its own movement, every player and npc it tracks, the ones
// that just came into view, and the update blocks (appearance, chat,
// animation, damage, ...) that go with them.
//
// It is a port of Engine-TS's rsbuf module, src/network/rsbuf at the pinned
// revision. (That module was the external Rust crate @2004scape/rsbuf until
// revision 274 folded it into the TS tree; older comments here that cite
// lib.rs, info.rs or build.rs refer to the crate.) The mapping is:
//
//	index.ts     Buf and its methods (buf.go)
//	build.ts     BuildArea, idBitSet (buildarea.go, idbitset.go)
//	grid.ts      zoneMap (zonemap.go)
//	renderer.ts  playerRenderer, npcRenderer (inforenderer.go)
//	info.ts      PlayerInfo, NpcInfo (playerinfo.go, npcinfo.go)
//	messages.ts  the msg* encoders (inforenderer.go)
//
// The world drives it once per tick: ComputePlayer and ComputeNpc for every
// entity, then PlayerInfo.Encode and NpcInfo.Encode for every connected
// player, then Cleanup.
//
// testdata/tsparity holds the output of the TS module for a set of scripted
// scenarios; TestTSParity and TestTSParityCases hold this package to it byte
// for byte.
//
// The package also carries the zone-packet encoders (zone_encoders.go) and
// Renderer, an older whole-block cache the encoders no longer read (see its
// doc comment).
package rsbuf
