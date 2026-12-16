package script

import (
	"strconv"
	"strings"

	jstring "github.com/zsrv/goscape/pkg/util/jstring"
)

// checkMesanimType mirrors TS MesanimValid (ScriptValidators.ts:132).
func checkMesanimType(s *ScriptState, id int, op string) error {
	if s.Configs == nil || s.Configs.MesanimType(id) == nil {
		return errConfigType("Mesanim", id)
	}
	return nil
}

// checkFontType mirrors TS FontTypeValid (ScriptValidators.ts:131).
func checkFontType(s *ScriptState, id int, op string) error {
	if s.Configs == nil || s.Configs.FontType(id) == nil {
		return errConfigType("Font", id)
	}
	return nil
}

func handleAppend(s *ScriptState) error {
	suffix := s.PopString()
	base := s.PopString()
	s.PushString(base + suffix)
	return nil
}

func handleAppendNum(s *ScriptState) error {
	n := s.PopInt()
	base := s.PopString()
	s.PushString(base + strconv.Itoa(n))
	return nil
}

func handleAppendChar(s *ScriptState) error {
	ch := s.PopInt()
	base := s.PopString()
	// L26: TS APPEND_CHAR (StringOps.ts:48-51) is `text + String.fromCharCode(char)`
	// — one UTF-16 code unit, which pjstr later serialises as a single byte
	// (char & 0xff). goscape strings are raw cp1252-style bytes (one byte per
	// character; see Packet.gjstr/pjstr + javaStringCompare), so string(rune(ch))
	// was wrong for chars 128-255: it produced a 2-byte UTF-8 sequence, breaking
	// byte-length parity (STRING_LENGTH) and emitting 2 wire bytes where TS writes
	// 1. Append the single low byte to match TS's one-byte-per-char model.
	s.PushString(base + string([]byte{byte(ch)}))
	return nil
}

func handleAppendSignNum(s *ScriptState) error {
	n := s.PopInt()
	base := s.PopString()
	// Mirrors TS APPEND_SIGNNUM (StringOps.ts:18-27): non-negative
	// values (including zero, per `num >= 0`) get an explicit '+'
	// prefix; negative values render with the leading '-' that
	// strconv.Itoa produces.
	if n >= 0 {
		s.PushString(base + "+" + strconv.Itoa(n))
	} else {
		s.PushString(base + strconv.Itoa(n))
	}
	return nil
}

// handleLowercase (LOWERCASE) ports TS StringOps.ts:29-31:
//
//	state.pushString(state.popString().toLowerCase())
//
// A TS script string is a JS string with ONE char per byte: Packet.gjstr
// builds it with String.fromCharCode(b) for each byte b (Packet.ts:267-276),
// so every code unit is 0..255, i.e. the string is Latin-1. goscape holds the
// same string as the raw bytes (Packet.GJStr converts the byte slice
// directly), one byte per TS char — which makes it a Go string that is NOT
// UTF-8 whenever a byte is >= 0x80.
//
// strings.ToLower reads its argument as UTF-8. A lone byte >= 0x80 is invalid
// UTF-8 and comes back as U+FFFD — three bytes, EF BF BD — so "caf\xe9"
// became "caf\xef\xbf\xbd"; and two bytes that happen to form a UTF-8
// sequence were case-mapped as one rune (C3 89 → C3 A9) where TS lowercases
// the two chars it actually has (→ E3 89).
//
// lowerLatin1 is String.prototype.toLowerCase restricted to code units
// 0..255: A-Z, and À-Þ except × (0xD7), move up by 0x20; nothing else
// changes, every result stays below 256, and no mapping depends on its
// neighbours (all checked under bun for the 256 units).
func handleLowercase(s *ScriptState) error {
	s.PushString(jstring.LowerLatin1(s.PopString()))
	return nil
}

func handleCompare(s *ScriptState) error {
	rhs := s.PopString()
	lhs := s.PopString()
	// M19: TS COMPARE (StringOps.ts:37) uses javaStringCompare — Java
	// String.compareTo semantics: the char-code MAGNITUDE difference at the
	// first differing position, or the length difference. strings.Compare only
	// returns the sign (-1/0/1).
	s.PushInt(javaStringCompare(lhs, rhs))
	return nil
}

// javaStringCompare mirrors TS StringOps.javaStringCompare (= Java
// String.compareTo): return (c1-c2) at the first differing code unit, else
// (len1-len2). Iterates bytes — identical to TS charCodeAt over the ASCII /
// Latin-1 text RuneScript uses; the UTF-8-byte vs UTF-16-unit distinction for
// non-BMP input is the separate L26 concern.
func javaStringCompare(a, b string) int {
	lim := min(len(a), len(b))
	for k := range lim {
		if a[k] != b[k] {
			return int(a[k]) - int(b[k])
		}
	}
	return len(a) - len(b)
}

func handleStringLength(s *ScriptState) error {
	// L26: TS STRING_LENGTH (StringOps.ts:54-55) pushes str.length (UTF-16 code
	// units). This matches Go len() here — NOT by coincidence: gjstr decodes each
	// wire byte via String.fromCharCode(b) into one UTF-16 unit, and goscape
	// stores those same bytes raw (one byte per character). So unit-count ==
	// byte-count for every RuneScript string, and APPEND_CHAR (above) preserves
	// the one-byte-per-char invariant. A rune/UTF-16 re-count would be WRONG: the
	// raw bytes are not UTF-8, so decoding them would mis-measure Latin-1 chars.
	s.PushInt(len(s.PopString()))
	return nil
}

func handleSubstring(s *ScriptState) error {
	end := s.PopInt()
	start := s.PopInt()
	src := s.PopString()
	// M20: TS SUBSTRING (StringOps.ts:58) is JS String.prototype.substring —
	// each index is clamped to [0, len] (negatives → 0) and the two are SWAPPED
	// when start > end. goscape only clamped end on the high side (a negative
	// end produced a slice panic) and set start = end (empty) instead of
	// swapping.
	n := len(src)
	clamp := func(v int) int {
		if v < 0 {
			return 0
		}
		if v > n {
			return n
		}
		return v
	}
	start, end = clamp(start), clamp(end)
	if start > end {
		start, end = end, start
	}
	s.PushString(src[start:end])
	return nil
}

func handleStringIndexOfChar(s *ScriptState) error {
	ch := s.PopInt()
	src := s.PopString()
	// L26: TS STRING_INDEXOF_CHAR (StringOps.ts:64-67) is
	// `text.indexOf(String.fromCharCode(char))` — searches for one UTF-16 unit
	// and returns its unit index. goscape strings are raw cp1252 bytes, so the
	// faithful search is by byte: IndexByte returns the byte index (== unit index
	// for one-byte-per-char strings). IndexRune was wrong for chars 128-255 — it
	// hunts for that rune's multi-byte UTF-8 encoding, which never appears in the
	// raw-byte string, so a present Latin-1 char reported -1. (Same byte-vs-unit
	// family as APPEND_CHAR/STRING_LENGTH.)
	// String.fromCharCode takes its argument modulo 2^16; a unit above 255
	// cannot be in a one-byte-per-char string, so the search fails (-1 as an
	// argument is U+FFFF, not 0xFF).
	if unit := uint16(ch); unit > 0xff {
		s.PushInt(-1)
		return nil
	}
	s.PushInt(strings.IndexByte(src, byte(ch)))
	return nil
}

// handleStringIndexOfString mirrors TS StringOps.ts:70-74:
//
//	const text = state.popString();
//	const find = state.popString();
//	state.pushInt(text.indexOf(find));
//
// The text being searched is the TOP of the string stack and the string to
// look for is beneath it — the reverse of the argument order one would guess.
// Content relies on it: leather.rs2 calls
// string_indexof_string("Dragonhide", $a_dragonhide_x) to find where
// "Dragonhide" starts inside the variable. goscape used to pop them the other
// way round and so searched for the variable inside the literal.
func handleStringIndexOfString(s *ScriptState) error {
	text := s.PopString()
	find := s.PopString()
	s.PushInt(strings.Index(text, find))
	return nil
}

// handleTextSwitch (TEXT_SWITCH, opcode see opcode.go:1172) is the
// string conditional operator: pops int value and 2 strings; pushes
// s1 when value==1 (strict equality), else s2. Mirrors TS
// StringOps.ts:42-46 verbatim:
//
//	[ScriptOpcode.TEXT_SWITCH]: state => {
//	    const value = state.popInt();
//	    const [s1, s2] = state.popStrings(2);
//	    state.pushString(value === 1 ? s1 : s2);
//	}
//
// TS popStrings(2) (ScriptState.ts:341-346) fills strings[i] for
// i=amount-1..0 by calling popString() each iteration — strings[0] is
// second-from-top, strings[1] is top. Destructured as [s1, s2]:
// s1=second-from-top, s2=top. Goscape PopString returns top-of-stack
// (verified against handleAppend at handlers_string.go:9-14).
func handleTextSwitch(s *ScriptState) error {
	value := s.PopInt()
	s2 := s.PopString() // top (TS strings[1])
	s1 := s.PopString() // second-from-top (TS strings[0])
	if value == 1 {
		s.PushString(s1)
	} else {
		s.PushString(s2)
	}
	return nil
}

// -- SPLIT_* dialog pagination handlers (NAI-75 light-fidelity port;
// NAI-179 wired font.Split + MesanimType resolution).

// handleSplitInit ports TS SPLIT_INIT (StringOps.ts:76-94 @e1dea19f):
//
//	const [maxWidth, linesPerPage, fontId] = state.popInts(3);
//	let text = state.popString();
//	const font = check(fontId, FontTypeValid);
//	if (text.startsWith('<p,') && text.indexOf('>') !== -1) {
//	    const mesanim = text.substring(3, text.indexOf('>'));
//	    state.splitMesanim = MesanimType.getId(mesanim);
//	    text = text.substring(text.indexOf('>') + 1);
//	} else {
//	    state.splitMesanim = -1;
//	}
//	state.splitPages = [];
//	const lines = font.split(text, maxWidth);
//	while (lines.length > 0) {
//	    state.splitPages.push(lines.splice(0, linesPerPage));
//	}
//
// The font is validated after the pops and before anything is assigned, so a
// bad font id aborts the script with splitMesanim and splitPages untouched.
// goscape used to log a warning and fall back to a '|'-only split, and reset
// SplitMesanim first.
//
// DELIBERATE DIFFERENCE (split-linesperpage): with linesPerPage <= 0 the TS
// loop never ends — splice(0, n) removes nothing for n <= 0, so `lines` never
// empties and splitPages grows until the process dies out of memory. No catch
// gets a say in that, so goscape does not reproduce it: it puts every line
// on one page.
func handleSplitInit(s *ScriptState) error {
	fontId := s.PopInt()
	linesPerPage := s.PopInt()
	maxWidth := s.PopInt()
	text := s.PopString()

	// goscape-only guard: a fixture without Configs.
	if err := requireConfigs(s, "SPLIT_INIT"); err != nil {
		return err
	}
	if err := checkFontType(s, fontId, "SPLIT_INIT"); err != nil {
		return err
	}
	font := s.Configs.FontType(fontId)

	s.SplitMesanim = -1
	if strings.HasPrefix(text, "<p,") {
		if end := strings.IndexByte(text, '>'); end != -1 {
			name := text[3:end]
			s.SplitMesanim = int32(s.Configs.MesanimByName(name))
			text = text[end+1:]
		}
	}

	lines := font.Split(text, maxWidth)
	if linesPerPage < 1 {
		s.SplitPages = [][]string{lines}
		return nil
	}
	pages := make([][]string, 0, (len(lines)+linesPerPage-1)/linesPerPage)
	for i := 0; i < len(lines); i += linesPerPage {
		end := min(i+linesPerPage, len(lines))
		pages = append(pages, lines[i:end])
	}
	s.SplitPages = pages
	if s.Log != nil {
		s.Log.Debug("SPLIT_INIT processed",
			"script", s.Script.Name, "pages", len(pages), "mesanim", s.SplitMesanim)
	}
	return nil
}

// splitPage returns splitPages[page], or the error that stands for the
// TypeError TS dies of when it reads a property of `state.splitPages[page]`
// and there is no such page (a negative index is as absent as one past the
// end). ScriptRunner.execute catches it and aborts the script.
//
// The TypeError's text quotes the expression that read it, so expr is that
// expression as the TS handler writes it: `state.splitPages[page][line]`
// (SPLIT_GET, StringOps.ts:101) or `state.splitPages[page].length`
// (SPLIT_LINECOUNT :111, SPLIT_GETANIM :121).
func splitPage(s *ScriptState, page int, expr string) ([]string, error) {
	if page < 0 || page >= len(s.SplitPages) {
		return nil, errTypeError("undefined is not an object (evaluating '" + expr + "')")
	}
	return s.SplitPages[page], nil
}

// handleSplitGet ports TS SPLIT_GET (StringOps.ts:98-102 @e1dea19f):
//
//	const [page, line] = state.popInts(2);
//	state.pushString(state.splitPages[page][line]);
//
// A page that does not exist throws (see splitPage). A line that does not
// exist on an existing page is `undefined`, which pushString stores and
// popString reads back as ” — so that one pushes the empty string.
// goscape used to push "" for a missing page too and carry on.
func handleSplitGet(s *ScriptState) error {
	line := s.PopInt()
	page := s.PopInt()
	pg, err := splitPage(s, page, "state.splitPages[page][line]")
	if err != nil {
		return err
	}
	if line < 0 || line >= len(pg) {
		s.PushString("")
		return nil
	}
	s.PushString(pg[line])
	return nil
}

// handleSplitGetAnim ports TS SPLIT_GETANIM (StringOps.ts:114-122 @e1dea19f):
//
//	const page = state.popInt();
//	if (state.splitMesanim === -1) {
//	    state.pushInt(-1);
//	    return;
//	}
//	state.pushInt(check(state.splitMesanim, MesanimValid).len[state.splitPages[page].length - 1]);
//
// In evaluation order: the mesanim is validated (an id no mesanim has
// throws), then the page is read (a missing page throws, see splitPage),
// then `len[lines - 1]` — which is `undefined` for a page of no lines or of
// more than four, and pushInt(undefined) pushes 0. goscape answered -1 in
// all three cases.
func handleSplitGetAnim(s *ScriptState) error {
	page := s.PopInt()
	if s.SplitMesanim == -1 {
		s.PushInt(-1)
		return nil
	}
	if err := checkMesanimType(s, int(s.SplitMesanim), "SPLIT_GETANIM"); err != nil {
		return err
	}
	typ := s.Configs.MesanimType(int(s.SplitMesanim))
	pg, err := splitPage(s, page, "state.splitPages[page].length")
	if err != nil {
		return err
	}
	idx := len(pg) - 1
	if idx < 0 || idx >= len(typ.Len) {
		s.PushInt(0)
		return nil
	}
	s.PushInt(typ.Len[idx])
	return nil
}

// handleSplitLineCount ports TS SPLIT_LINECOUNT (StringOps.ts:108-112
// @e1dea19f): `state.pushInt(state.splitPages[page].length)`. A missing page
// throws (see splitPage); goscape used to push 0.
func handleSplitLineCount(s *ScriptState) error {
	page := s.PopInt()
	pg, err := splitPage(s, page, "state.splitPages[page].length")
	if err != nil {
		return err
	}
	s.PushInt(len(pg))
	return nil
}

// handleSplitPageCount ports TS SPLIT_PAGECOUNT (StringOps.ts:104-106).
// Pushes len(s.SplitPages). Returns 0 before any SPLIT_INIT call
// (Go zero-value: SplitPages is nil, len(nil) == 0).
func handleSplitPageCount(s *ScriptState) error {
	s.PushInt(len(s.SplitPages))
	return nil
}
