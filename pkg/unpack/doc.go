// Package unpack is goscape's cache-unpacking toolchain: it decodes a packed
// RS2 cache back into the source-tree formats the packer consumes. It backs
// the `goscape-cli unpack` subcommand and covers 16 families (config, sprite,
// model, anim, midi, sound, map, interface, versionlist, worldmap, …).
//
// # PORTING-EXCEPTION (unpack-tools-go-only) — DEVIATION SYNC289-D2
//
// This package no longer has an upstream counterpart. Engine-TS deleted
// tools/unpack/** and tools/render/** on its 245.2 branch between 3c16994c and
// 8a984057, as it had on 274 before (8139461a).
// goscape deliberately KEEPS its equivalent, following the precedent set by
// symbols-export-go-only (see docs/PORTING.md).
//
// Rationale: the upstream deletion is repo housekeeping with no runtime,
// packed-byte or wire consequence — no server code path, no cache artifact and
// no protocol message depends on it. goscape's counterpart, by contrast, is a
// shipped capability with a documented CLI surface and a decoder-conformance
// fixture corpus (Server245.2-ref/unpack-ref). Mirroring the deletion would
// remove working functionality and its tests to track a change that means
// nothing on the Go side.
//
// Consequence for future parity work: from the 8a984057 pin forward this
// package is goscape-owned. An audit must NOT report its divergence from a
// (now absent) TS reference as unclosed drift. The last upstream unpack change
// ported is Pix.ts's write-only-if-changed / .opt-cleanup behaviour.
package unpack
