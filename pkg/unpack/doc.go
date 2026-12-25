// Package unpack is goscape's cache-unpacking toolchain: it decodes a packed
// RS2 cache back into the source-tree formats the packer consumes. It backs
// the `goscape-cli unpack` subcommand and covers 16 families (config, sprite,
// model, anim, midi, sound, map, interface, versionlist, worldmap, …), each
// the port of a program under tools/unpack in Engine-TS (d27dc320; a comment
// that names another commit was written when that was the pin and the code is
// the same now).
//
// The tools read the names of the content tree they write to (pack/*.pack) and
// write the files that are there already in place, so that running them over
// the tree a cache was packed from changes next to nothing.
//
// The reference tests of each family compare all it writes and prints with
// what Engine-TS's own tool does on the same cache and content:
// testdata/ref289, made by tools/unpackref/capture.sh.
//
// Not ported, because they are no unpack tools but helpers for working on the
// content, which nothing in the engine calls: config/SortNpc.ts,
// sound/{Generate,Match,PrintDirectory,PrintOrderDirectory,RenameFile,Reorganize}.ts
// and sprite/{bmfont,bmfont-parser}.ts.
package unpack
