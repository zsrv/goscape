// Package gziputil compresses as node:zlib.gzipSync does, to the byte: with it
// Engine-TS packs the game cache, and the files that a client downloads have a
// checksum. compress/gzip writes other bytes.
//
// It is zlib 1.3.1 at level 6 in Go (deflate.c in deflate.go, trees.c in
// trees.go), for input that is all there at the start and with the byte of the
// gzip header that names the system set to 0.
package gziputil

// Constants: deflate.h, trees.c. The places named "cf-zlib" are in Cloudflare's
// copy of zlib (commit 886098f3), which has these parts as zlib does.
const (
	maxMatch = 258

	wBits    = 15         // windowBits for level 6 / memLevel 8
	wSize    = 1 << wBits // 32768
	wMask    = wSize - 1
	hashBits = 8 + 7 // memLevel+7 = 15; cf-zlib deflate.c:250
	hashSize = 1 << hashBits
	hashMask = hashSize - 1

	litBufSize = 1 << (8 + 6) // memLevel+6 = 14 → 16384; cf-zlib deflate.c:260
	// sym_buf starts at pending_buf+lit_bufsize; sym_end = (litBufSize-1)*3
	symEnd = (litBufSize - 1) * 3

	// Huffman tree sizes — cf-zlib deflate.h
	lengthCodes = 29
	literals    = 256
	lCodes      = literals + 1 + lengthCodes // 286
	dCodes      = 30
	blCodes     = 19
	heapSize    = 2*lCodes + 1
	maxBits     = 15
	maxBLBits   = 7
	distCodeLen = 512

	// Block type bits — cf-zlib trees.c
	storedBlock = 0
	staticTrees = 1
	dynTrees    = 2

	endBlock  = 256
	rep36     = 16
	repZ310   = 17
	repZ11138 = 18

	// Data types — cf-zlib zlib.h
	zBinary  = 0
	zText    = 1
	zUnknown = 2

	// Compression parameters for level 6 — cf-zlib deflate.c:119
	goodMatch  = 8
	maxLazy    = 16
	niceLength = 128
	maxChain   = 128
)

// staticTreeDesc describes a static tree for a symbol class.
// cf-zlib trees.c:117-123
type staticTreeDesc struct {
	staticTree []ctData
	extraBits  []int
	extraBase  int
	elems      int
	maxLength  int
}

// treeDesc describes a dynamic tree plus its static counterpart.
// cf-zlib deflate.h:75-79
type treeDesc struct {
	dynTree  []ctData
	maxCode  int
	statDesc *staticTreeDesc
}

// deflateState holds all compression state.
// cf-zlib deflate.h:88-258 (adapted for one-shot Go use)
type deflateState struct {
	// sliding window
	// +8: longestMatch's 8-byte XOR loop may read past window_size near the slide boundary;
	// C zlib allocates MAX_MATCH slack beyond window_size (zutil/deflate WIN_INIT) —
	// 8 bytes covers the widest Go read. Latent-only in one-shot scope; see B6 quality review.
	window [wSize*2 + 8]uint8
	prev   [wSize]uint16
	head   [hashSize]uint16

	// match-finding state
	insH        uint32
	strstart    uint32
	matchStart  uint32
	prevMatch   uint32 // cf-zlib deflate.h:149 prev_match
	lookahead   uint32
	prevLength  uint32
	matchLength uint32
	matchAvail  bool
	blockStart  int64
	insert      uint32
	highWater   uint64

	// Huffman trees
	dynLTree [heapSize]ctData
	dynDTree [2*dCodes + 1]ctData
	blTree   [2*blCodes + 1]ctData

	lDesc  treeDesc
	dDesc  treeDesc
	blDesc treeDesc

	blCount [maxBits + 1]uint16
	heap    [2*lCodes + 1]int
	heapLen int
	heapMax int
	depth   [2*lCodes + 1]uint8

	// pending output buffer (lit_bufsize * 4 bytes).
	// sym_buf overlays pending_buf[litBufSize:] — cf-zlib deflate.c:311.
	// After each block is flushed, flushPending copies pending bytes to out
	// and resets pending to 0.
	pendingBuf [litBufSize * 4]uint8
	pending    int // bytes used in pendingBuf[0:pending]

	// symBuf is pendingBuf[litBufSize:] — the symbol accumulation area.
	symNext uint // running byte index into symBuf
	symBuf  []uint8

	// out collects all compressed bytes (grows across blocks)
	out []byte

	optLen    uint64
	staticLen uint64
	matches   uint32

	// bit buffer
	biBuf   uint64
	biValid int

	// compression params
	level    int
	strategy int

	// data type (Z_TEXT/Z_BINARY)
	dataType int

	// window_size
	windowSize uint64
}

// flushPending moves pendingBuf[0:pending] to s.out and resets pending.
// Mirrors flush_pending in cf-zlib deflate.c:622-640.
func (s *deflateState) flushPending() {
	biFlush(s)
	if s.pending > 0 {
		s.out = append(s.out, s.pendingBuf[:s.pending]...)
		s.pending = 0
	}
}

// flushBlock flushes the current block and moves output to s.out.
// Mirrors FLUSH_BLOCK_ONLY + flush_pending — cf-zlib deflate.c:1436-1445
func flushBlock(s *deflateState, last bool) {
	var buf []byte
	if s.blockStart >= 0 {
		buf = s.window[s.blockStart:s.strstart]
	}
	storedLen := int(int64(s.strstart) - s.blockStart)
	trFlushBlock(s, buf, storedLen, last)
	s.blockStart = int64(s.strstart)
	s.flushPending()
}

// trTallyLit records a literal symbol.
// cf-zlib deflate.h:309-316 (macro _tr_tally_lit)
func trTallyLit(s *deflateState, c uint8) bool {
	s.symBuf[s.symNext] = 0
	s.symBuf[s.symNext+1] = 0
	s.symBuf[s.symNext+2] = c
	s.symNext += 3
	s.dynLTree[c].Code++ // freq++
	return s.symNext == symEnd
}

// trTallyDist records a distance/length match.
// cf-zlib deflate.h:317-327 (macro _tr_tally_dist)
func trTallyDist(s *deflateState, distance, length uint32) bool {
	ln := uint8(length)
	dist := uint16(distance)
	s.symBuf[s.symNext] = uint8(dist)
	s.symBuf[s.symNext+1] = uint8(dist >> 8)
	s.symBuf[s.symNext+2] = ln
	s.symNext += 3
	dist--
	s.dynLTree[int(lengthCode[ln])+literals+1].Code++ // freq++
	s.dynDTree[dCode(uint(dist))].Code++              // freq++
	return s.symNext == symEnd
}
