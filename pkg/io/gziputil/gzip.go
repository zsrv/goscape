package gziputil

import (
	"bytes"
	"compress/gzip"
	"io"
)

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
