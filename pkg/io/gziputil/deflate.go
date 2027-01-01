package gziputil

// Finding the matches: deflate.c of zlib 1.3.1, of which only deflate_slow
// (level 6) and one call with Z_FINISH are needed.

import "hash/crc32"

// Stock-zlib constants — deflate.h / zutil.h (v1.3.1).
const (
	minMatch     = 3                                    // zutil.h:84
	hashShift    = (hashBits + minMatch - 1) / minMatch // (15+2)/3 = 5; deflate.c:447
	minLookahead = maxMatch + minMatch + 1              // 258+3+1 = 262; deflate.h:290
	maxDist      = wSize - minLookahead                 // deflate.h:295
	tooFar       = 4096                                 // deflate.c: TOO_FAR
)

// updateHash applies the rolling multiply-shift hash for one byte.
// deflate.c:141  #define UPDATE_HASH(s,h,c) (h = (((h)<<s->hash_shift)^(c)) & s->hash_mask)
func updateHash(h uint32, c uint8) uint32 {
	return ((h << hashShift) ^ uint32(c)) & hashMask
}

// insertString inserts window[str .. str+MIN_MATCH-1] into the hash table
// using the rolling ins_h and returns the previous head of that chain.
// deflate.c:160 (non-FASTEST INSERT_STRING):
//
//	UPDATE_HASH(s, s->ins_h, s->window[(str)+(MIN_MATCH-1)]),
//	match_head = s->prev[(str)&s->w_mask] = s->head[s->ins_h],
//	s->head[s->ins_h] = (Pos)(str)
//
// IN assertion (deflate.c:150): all calls are made with consecutive input —
// i.e. ins_h already reflects window[str] and window[str+1].
func insertString(s *deflateState, str uint32) uint16 {
	s.insH = updateHash(s.insH, s.window[str+minMatch-1])
	matchHead := s.head[s.insH]
	s.prev[str&wMask] = matchHead
	s.head[s.insH] = uint16(str)
	return matchHead
}

// longestMatch finds the longest match for the string at s.strstart.
// deflate.c default longest_match (non-FASTEST, byte-at-a-time scan).
//
// The byte-at-a-time scan and the UNALIGNED_OK 2-byte scan are
// match-equivalent: both compute the same best_len / match_start, so the
// emitted deflate stream is identical.  We port the byte-at-a-time variant.
func longestMatch(s *deflateState, curMatch uint32) uint32 {
	chainLength := uint32(maxChain)
	scan := s.strstart
	bestLen := int(s.prevLength)
	niceMatch := niceLength
	limit := uint32(0)
	if s.strstart > maxDist {
		limit = s.strstart - maxDist
	}

	// strend = window + strstart + MAX_MATCH (deflate.c, non-UNALIGNED_OK).
	strend := scan + maxMatch
	scanEnd1 := s.window[scan+uint32(bestLen)-1]
	scanEnd := s.window[scan+uint32(bestLen)]

	// Do not waste too much time if we already have a good match.
	if s.prevLength >= goodMatch {
		chainLength >>= 2
	}
	// Do not look beyond the end of the input (determinism).
	if uint32(niceMatch) > s.lookahead {
		niceMatch = int(s.lookahead)
	}

	for {
		match := curMatch

		// Skip if the match cannot improve on best_len.
		// deflate.c:
		//   if (match[best_len]   != scan_end  ||
		//       match[best_len-1] != scan_end1 ||
		//       *match            != *scan     ||
		//       *++match          != scan[1])  continue;
		if s.window[match+uint32(bestLen)] != scanEnd ||
			s.window[match+uint32(bestLen)-1] != scanEnd1 ||
			s.window[match] != s.window[scan] ||
			s.window[match+1] != s.window[scan+1] {
			next := uint32(s.prev[curMatch&wMask])
			chainLength--
			if next > limit && chainLength != 0 {
				curMatch = next
				continue
			}
			break
		}

		// scan += 2, match++ (we already advanced match conceptually by 1
		// in the *++match check above, so the comparison cursor starts at
		// scan+2 vs match+2).  Scan forward 8 bytes at a time.
		sp := scan + 2
		mp := match + 2
		// do { } while (*++scan == *++match && ... ×8 && scan < strend);
		for {
			ok := true
			for range 8 {
				sp++
				mp++
				if s.window[sp] != s.window[mp] {
					ok = false
					break
				}
			}
			if !ok || sp >= strend {
				break
			}
		}

		// len = MAX_MATCH - (strend - scan)
		ln := int(maxMatch) - int(strend-sp)

		if ln > bestLen {
			s.matchStart = curMatch
			bestLen = ln
			if ln >= niceMatch {
				break
			}
			scanEnd1 = s.window[scan+uint32(bestLen)-1]
			scanEnd = s.window[scan+uint32(bestLen)]
		}

		next := uint32(s.prev[curMatch&wMask])
		chainLength--
		if next > limit && chainLength != 0 {
			curMatch = next
			continue
		}
		break
	}

	if uint32(bestLen) <= s.lookahead {
		return uint32(bestLen)
	}
	return s.lookahead
}

// fillWindow fills the lookahead window from src (one-shot variant).
// deflate.c fill_window — with the stock rolling-hash re-seed and the
// `if (insert > strstart) insert = strstart` clamp after a window slide.
func fillWindow(s *deflateState, src []byte, srcOff *int) {
	wsize := uint32(wSize)

	for {
		more := uint32(s.windowSize) - s.lookahead - s.strstart

		// Slide window if almost full and lookahead insufficient.
		if s.strstart >= wsize+maxDist {
			copy(s.window[:], s.window[wsize:wsize+wsize])
			s.matchStart -= wsize
			s.strstart -= wsize
			s.blockStart -= int64(wsize)
			if s.insert > s.strstart {
				s.insert = s.strstart
			}
			// slide_hash: plain subtract, m >= wsize ? m-wsize : 0.
			for i := range hashSize {
				m := s.head[i]
				if m >= uint16(wsize) {
					s.head[i] = m - uint16(wsize)
				} else {
					s.head[i] = 0
				}
			}
			for i := range wSize {
				m := s.prev[i]
				if m >= uint16(wsize) {
					s.prev[i] = m - uint16(wsize)
				} else {
					s.prev[i] = 0
				}
			}
			more += wsize
		}

		if *srcOff >= len(src) {
			break
		}

		// read_buf
		avail := min(len(src)-*srcOff, int(more))
		copy(s.window[s.strstart+s.lookahead:], src[*srcOff:*srcOff+avail])
		*srcOff += avail
		n := uint32(avail)
		s.lookahead += n

		// Initialize/extend the rolling hash now that we have input.
		// deflate.c:307-322
		if s.lookahead+s.insert >= minMatch {
			str := s.strstart - s.insert
			s.insH = uint32(s.window[str])
			s.insH = updateHash(s.insH, s.window[str+1])
			// MIN_MATCH == 3, so no extra UPDATE_HASH calls here.
			for s.insert > 0 {
				s.insH = updateHash(s.insH, s.window[str+minMatch-1])
				s.prev[str&wMask] = s.head[s.insH]
				s.head[s.insH] = uint16(str)
				str++
				s.insert--
				if s.lookahead+s.insert < minMatch {
					break
				}
			}
		}

		if s.lookahead >= minLookahead || *srcOff >= len(src) {
			break
		}
	}

	// Zero WIN_INIT (=MAX_MATCH) bytes past end so longest_match never reads
	// uninitialised window memory.  deflate.c:339-365
	if s.highWater < s.windowSize {
		curr := uint64(s.strstart) + uint64(s.lookahead)
		if s.highWater < curr {
			initN := min(s.windowSize-curr, maxMatch)
			for i := uint64(0); i < initN; i++ {
				s.window[curr+i] = 0
			}
			s.highWater = curr + initN
		} else if s.highWater < curr+maxMatch {
			initN := min(curr+maxMatch-s.highWater, s.windowSize-s.highWater)
			for i := uint64(0); i < initN; i++ {
				s.window[s.highWater+i] = 0
			}
			s.highWater += initN
		}
	}
}

// deflateSlow is the lazy-evaluation compressor for level 6 (stock zlib).
// One-shot variant: flush is always Z_FINISH so we never return need_more.
// deflate.c deflate_slow.
func deflateSlow(s *deflateState, src []byte, srcOff *int) {
	for {
		if s.lookahead < minLookahead {
			fillWindow(s, src, srcOff)
			if s.lookahead == 0 {
				break // flush the current block (Z_FINISH)
			}
		}

		// Insert the current string and get the head of its hash chain.
		hashHead := uint32(0)
		if s.lookahead >= minMatch {
			hashHead = uint32(insertString(s, s.strstart))
		}

		s.prevLength = s.matchLength
		s.prevMatch = s.matchStart
		s.matchLength = minMatch - 1

		if hashHead != 0 && s.prevLength < maxLazy &&
			s.strstart-hashHead <= maxDist {
			s.matchLength = longestMatch(s, hashHead)

			// TOO_FAR: discard a length-3 match at distance > 4096.
			// deflate.c (Z_DEFAULT_STRATEGY, TOO_FAR <= 32767):
			//   if (match_length <= 5 &&
			//       (match_length == MIN_MATCH &&
			//        strstart - match_start > TOO_FAR))
			//       match_length = MIN_MATCH-1;
			if s.matchLength <= 5 &&
				s.matchLength == minMatch &&
				s.strstart-s.matchStart > tooFar {
				s.matchLength = minMatch - 1
			}
		}

		// Output the previous match if the current one is not better.
		if s.prevLength >= minMatch && s.matchLength <= s.prevLength {
			maxInsert := s.strstart + s.lookahead - minMatch

			bflush := trTallyDist(s, s.strstart-1-s.prevMatch, s.prevLength-minMatch)

			// Insert all strings up to the end of the match.
			//   lookahead -= prev_length - 1;
			//   prev_length -= 2;
			//   do { if (++strstart <= max_insert) INSERT_STRING(strstart); }
			//   while (--prev_length != 0);
			//   strstart++;
			s.lookahead -= s.prevLength - 1
			cnt := s.prevLength - 2
			for {
				s.strstart++
				if s.strstart <= maxInsert {
					insertString(s, s.strstart)
				}
				cnt--
				if cnt == 0 {
					break
				}
			}
			s.matchAvail = false
			s.matchLength = minMatch - 1
			s.strstart++

			if bflush {
				flushBlock(s, false)
			}
		} else if s.matchAvail {
			// Output a single literal for the previous position.
			bflush := trTallyLit(s, s.window[s.strstart-1])
			if bflush {
				flushBlock(s, false)
			}
			s.strstart++
			s.lookahead--
		} else {
			// No previous match; wait one step.
			s.matchAvail = true
			s.strstart++
			s.lookahead--
		}
	}

	// Flush remaining.  deflate.c:
	if s.matchAvail {
		trTallyLit(s, s.window[s.strstart-1])
		s.matchAvail = false
	}
	s.insert = min(s.strstart, minMatch-1)
	flushBlock(s, true)
}

// newDeflateState allocates a deflate_state for stock-zlib level 6 gzip.
// deflate.c deflateInit2_ + lm_init (level 6).
func newDeflateState(initialOutCap int) *deflateState {
	s := &deflateState{
		level:      6,
		strategy:   0, // Z_DEFAULT_STRATEGY
		dataType:   zUnknown,
		windowSize: uint64(wSize) * 2,
		blockStart: 0,
		out:        make([]byte, 0, initialOutCap),
	}
	s.symBuf = s.pendingBuf[litBufSize:]
	// Arrays zero-initialised by Go → CLEAR_HASH already done; ins_h = 0.

	// lm_init: match_length = prev_length = MIN_MATCH-1.
	s.prevLength = minMatch - 1
	s.matchLength = minMatch - 1
	trInit(s)
	return s
}

// CompressGz is compressGz of Engine-TS (GZip.ts): src[off:off+length] as
// gzipSync compresses it, with the system's byte of the header set to 0, so
// that the same input gives the same file everywhere.
func CompressGz(src []byte, off, length int) []byte {
	input := src[off : off+length]

	outCap := 18 + length + (length >> 12) + (length >> 14) + (length >> 25) + 13 + 100
	s := newDeflateState(outCap)

	// gzip header (10 bytes): OS zeroed per GZip.ts convention.
	s.out = append(s.out,
		0x1f, 0x8b, // magic
		8,          // CM = Z_DEFLATED
		0,          // FLG = 0
		0, 0, 0, 0, // MTIME = 0
		0, // XFL = 0 (level 6)
		0, // OS = 0
	)

	srcOff := 0
	fillWindow(s, input, &srcOff)

	if s.dataType == zUnknown {
		s.dataType = detectDataType(s)
	}

	deflateSlow(s, input, &srcOff)

	// gzip trailer: CRC32 (IEEE) LE + ISIZE LE.
	crcVal := crc32.ChecksumIEEE(input)
	s.out = append(s.out,
		byte(crcVal),
		byte(crcVal>>8),
		byte(crcVal>>16),
		byte(crcVal>>24),
		byte(length),
		byte(length>>8),
		byte(length>>16),
		byte(length>>24),
	)
	return s.out
}
