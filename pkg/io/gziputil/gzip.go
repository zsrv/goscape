// Package gziputil ports src/io/GZip.ts (Engine-TS 9aadcec4): gzip helpers
// with the byte-9 (OS field) zeroing that keeps pack output deterministic.
package gziputil

import (
	"bytes"
	"compress/gzip"
	"io"
)

// CompressGz mirrors TS compressGz (GZip.ts:3-18). Byte 9 of the gzip
// header (OS) is zeroed for deterministic output.
//
// Implemented via CompressSZGz, the bit-exact port of stock zlib 1.3.1 level 6,
// which is what node's gzipSync runs: upstream packs under node since 6a3536c5,
// under bun before (whose zlib is Cloudflare's fork, CompressCFGz here; nothing
// but its own tests calls that one any more).
func CompressGz(src []byte, off, length int) []byte {
	return CompressSZGz(src, off, length)
}

// DecompressGz mirrors TS decompressGz (GZip.ts:20-31). Returns nil on error.
func DecompressGz(src []byte, off, length int) []byte {
	zr, err := gzip.NewReader(bytes.NewReader(src[off : off+length]))
	if err != nil {
		return nil
	}
	out, err := io.ReadAll(zr)
	if err != nil {
		return nil
	}
	if err := zr.Close(); err != nil {
		// Trailer CRC/ISIZE validation — TS gunzipSync validates the
		// whole stream; mirror that strictness.
		return nil
	}
	return out
}
