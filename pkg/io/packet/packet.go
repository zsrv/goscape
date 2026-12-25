package packet

import (
	"bufio"
	"fmt"
	"hash/crc32"
	"io"
	"math/big"
	"os"
	"path/filepath"
	"sync"
	"unicode/utf16"
	"unicode/utf8"
)

// GetCRC returns the checksum of length bytes in src beginning at offset.
//
// TS Packet.getcrc (Packet.ts:54-60) loops `for (i = offset; i < length; i++)`
// — its end index is length, not offset+length, so for a non-zero offset it
// hashes the wrong span (an off-by bug in the TS source). Every caller in both
// engines passes offset=0, where the two agree exactly, so this is latent. Go
// keeps the correct offset+length span the doc comment describes rather than
// mirroring the TS bug; if a non-zero offset is ever needed, revisit parity. L38.
func GetCRC(src []uint8, offset int, length int) uint32 {
	return crc32.ChecksumIEEE(src[offset : offset+length])
}

// CheckCRC returns true if the checksum of length bytes in src
// beginning at offset matches expected.
func CheckCRC(src []uint8, offset int, length int, expected uint32) bool {
	return GetCRC(src, offset, length) == expected
}

var (
	packet100Pool = sync.Pool{
		New: func() any { return NewPacket(make([]byte, 0, 100)) },
	}

	packet5000Pool = sync.Pool{
		New: func() any { return NewPacket(make([]byte, 0, 5_000)) },
	}

	packet30000Pool = sync.Pool{
		New: func() any { return NewPacket(make([]byte, 0, 30_000)) },
	}

	packet100000Pool = sync.Pool{
		New: func() any { return NewPacket(make([]byte, 0, 100_000)) },
	}

	packet500000Pool = sync.Pool{
		New: func() any { return NewPacket(make([]byte, 0, 500_000)) },
	}

	packet2000000Pool = sync.Pool{
		New: func() any { return NewPacket(make([]byte, 0, 2_000_000)) },
	}
)

// poolForCapacity returns the pool whose capacity tier covers size,
// or nil if size exceeds all tiers.
func poolForCapacity(size int) *sync.Pool {
	switch {
	case size <= 100:
		return &packet100Pool
	case size <= 5_000:
		return &packet5000Pool
	case size <= 30_000:
		return &packet30000Pool
	case size <= 100_000:
		return &packet100000Pool
	case size <= 500_000:
		return &packet500000Pool
	case size <= 2_000_000:
		return &packet2000000Pool
	}
	return nil
}

// Alloc returns a reset Packet from the pool tier that covers size.
// If the pool is empty or size exceeds all tiers, a new Packet is allocated.
func Alloc(size int) *Packet {
	pool := poolForCapacity(size)
	if pool != nil {
		if v := pool.Get(); v != nil {
			p := v.(*Packet)
			p.Reset()
			return p
		}
	}
	return NewPacket(make([]byte, 0, size))
}

func (p *Packet) Peek(n int) ([]byte, error) {
	if p.Len() < n {
		return nil, io.EOF
	}
	return p.Data[p.Pos : p.Pos+n], nil
}

func (p *Packet) Unused() int {
	return cap(p.Data) - p.Pos
}

func (p *Packet) Length() int {
	return len(p.Data)
}

// Release resets the Packet and returns it to the appropriate pool tier.
func (p *Packet) Release() {
	p.Reset()
	if pool := poolForCapacity(cap(p.Data)); pool != nil {
		pool.Put(p)
	}
}

func (p *Packet) Save(filePath string, length int, start int) error {
	// default length = p.Pos
	// default start = 0
	dir := filepath.Dir(filePath)
	_, err := os.Stat(dir)
	if os.IsNotExist(err) {
		if err := os.MkdirAll(dir, 0755); err != nil {
			return err
		}
	} else if err != nil {
		return err
	}

	f, err := os.Create(filePath)
	if err != nil {
		return err
	}
	defer f.Close()

	w := bufio.NewWriter(f)
	_, err = w.Write(p.Data[start : start+length])
	if err != nil {
		return err
	}
	err = w.Flush()
	if err != nil {
		return err
	}

	return nil
}

// Readers

// G1 gets 1 unsigned byte.
func (p *Packet) G1() uint8 {
	if p.Pos >= len(p.Data) {
		panic(io.EOF)
	}
	b := p.Data[p.Pos]
	p.Pos++
	return b
}

// G1B gets 1 signed byte.
func (p *Packet) G1B() int8 {
	return int8(p.G1())
}

// G2 gets 2 unsigned bytes.
func (p *Packet) G2() uint16 {
	if p.Pos+2 > len(p.Data) {
		panic(io.EOF)
	}
	v := uint16(p.Data[p.Pos])<<8 | uint16(p.Data[p.Pos+1])
	p.Pos += 2
	return v
}

// G2S gets 2 signed bytes.
func (p *Packet) G2S() int16 {
	return int16(p.G2())
}

// IG2 gets 2 unsigned bytes represented in little-endian byte order.
func (p *Packet) IG2() uint16 {
	if p.Pos+2 > len(p.Data) {
		panic(io.EOF)
	}
	v := uint16(p.Data[p.Pos]) | uint16(p.Data[p.Pos+1])<<8
	p.Pos += 2
	return v
}

// G3 gets 3 unsigned bytes.
func (p *Packet) G3() uint32 {
	if p.Pos+3 > len(p.Data) {
		panic(io.EOF)
	}
	v := uint32(p.Data[p.Pos])<<16 | uint32(p.Data[p.Pos+1])<<8 | uint32(p.Data[p.Pos+2])
	p.Pos += 3
	return v
}

// G4 gets 4 unsigned bytes.
func (p *Packet) G4() uint32 {
	if p.Pos+4 > len(p.Data) {
		panic(io.EOF)
	}
	v := uint32(p.Data[p.Pos])<<24 | uint32(p.Data[p.Pos+1])<<16 |
		uint32(p.Data[p.Pos+2])<<8 | uint32(p.Data[p.Pos+3])
	p.Pos += 4
	return v
}

// IG4 gets 4 unsigned bytes represented in little-endian byte order.
func (p *Packet) IG4() uint32 {
	if p.Pos+4 > len(p.Data) {
		panic(io.EOF)
	}
	v := uint32(p.Data[p.Pos+3])<<24 | uint32(p.Data[p.Pos+2])<<16 |
		uint32(p.Data[p.Pos+1])<<8 | uint32(p.Data[p.Pos])
	p.Pos += 4
	return v
}

// G8 gets 8 unsigned bytes.
func (p *Packet) G8() uint64 {
	return (uint64(p.G4()) << 32) + uint64(p.G4())
}

// GBool gets one byte and returns true if the value is 1,
// or false if the value is anything else.
func (p *Packet) GBool() bool {
	return p.G1() == 1
}

// GJStr gets a JagString, reading from the Packet
// until terminator is reached. Returns "" on an empty buffer
// (Arc 18 LOG-2: bare log.Println removed; the empty-buffer case
// is handled gracefully by the early-return).
//
// Mirrors TS Packet.gjstr at Engine-TS/src/io/Packet.ts:267-276. TS reads
// each byte BEFORE the (b !== terminator && pos < length) check, so the
// no-terminator path consumes the final byte's read but drops it from the
// returned string (the && pos < length short-circuit exits without appending).
// io-packet-4 (2026-05-28 audit): pre-fix kept the final byte in the
// no-terminator branch, leaking a trailing-garbage byte TS would have
// dropped.
func (p *Packet) GJStr(terminator byte) string {
	if p.Len() == 0 {
		return ""
	}
	start := p.Pos
	for p.Pos < len(p.Data) && p.Data[p.Pos] != terminator {
		p.Pos++
	}
	if p.Pos >= len(p.Data) {
		// Terminator not found; pos has advanced past the last byte. TS drops
		// that final byte from the result (read-but-not-appended). length is
		// Pos-start-1 to match: same consumed-byte count, one fewer in the
		// returned string.
		length := p.Pos - start - 1
		return string(p.Data[start : start+length])
	}
	p.Pos++
	length := p.Pos - start - 1
	return string(p.Data[start : start+length])
}

// GJStrLF gets a newline-terminated JagString.
func (p *Packet) GJStrLF() string {
	return p.GJStr(10)
}

// GJStrNUL gets a NUL-terminated JagString.
func (p *Packet) GJStrNUL() string {
	return p.GJStr(0)
}

// GData gets data.
//
// dest must have at least length bytes of capacity; GData panics loudly
// (arch-29.7) rather than silently under-copying and still advancing Pos by
// length — a short dest previously desynced the caller's read position with
// no signal that fewer bytes were actually delivered.
func (p *Packet) GData(dest []byte, length int) {
	if len(dest) < length {
		panic(fmt.Sprintf("packet: GData dest %d < length %d", len(dest), length))
	}
	copy(dest, p.Data[p.Pos:p.Pos+length])
	p.Pos += length
}

// GSmart gets a signed Smart value (range -16384 to 16383). Matches TS gsmart().
func (p *Packet) GSmart() int32 {
	// int32 cast precedes subtraction so the offset is applied in signed
	// space; the prior `int32(p.G2() - 49152)` shape wrapped in uint16
	// space (e.g. 0x80CA encoded -16182 but decoded as 49354).
	if p.Pos >= len(p.Data) {
		panic(io.EOF)
	}
	if p.Data[p.Pos] >= 128 {
		return int32(p.G2()) - 49152
	} else {
		return int32(p.G1()) - 64
	}
}

// GSmartS gets an unsigned Smart value (range 0 to 32767). Matches TS gsmarts().
func (p *Packet) GSmartS() uint16 {
	if p.Pos >= len(p.Data) {
		panic(io.EOF)
	}
	if p.Data[p.Pos] >= 128 {
		return p.G2() - 32768
	} else {
		return uint16(p.G1())
	}
}

// GVarInt gets a variable-length int written by PVarInt: bytes with the
// MSB set are continuation groups carrying 7 payload bits each; the
// first byte without the MSB terminates. Matches TS gVarInt
// (Packet.ts:291-300 @Engine-TS 2e3bcf43): TS accumulates in int32
// space (JS bitwise ops) and returns `(result | byte) >>> 0`; callers
// store into an Int32Array, wrapping back to int32 — Go returns the
// int32 bit pattern directly, which is bit-identical.
func (p *Packet) GVarInt() int32 {
	b := p.G1()
	var result int32
	for b&0x80 != 0 {
		result = (result | int32(b&0x7F)) << 7
		b = p.G1()
	}
	return result | int32(b)
}

// Writers

// P1 puts 1 unsigned byte.
func (p *Packet) P1(value uint8) {
	if err := p.WriteByte(value); err != nil {
		panic(err)
	}
}

// P2 puts 2 unsigned bytes.
func (p *Packet) P2(value uint16) {
	p.lastRead = opInvalid
	i, ok := p.tryGrowByReslice(2)
	if !ok {
		i = p.grow(2)
	}
	p.Data[i] = uint8(value >> 8)
	p.Data[i+1] = uint8(value)
}

// IP2 puts 2 unsigned bytes represented in little-endian byte order.
func (p *Packet) IP2(value uint16) {
	p.lastRead = opInvalid
	i, ok := p.tryGrowByReslice(2)
	if !ok {
		i = p.grow(2)
	}
	p.Data[i] = uint8(value)
	p.Data[i+1] = uint8(value >> 8)
}

// P3 puts 3 unsigned bytes.
func (p *Packet) P3(value uint32) {
	p.lastRead = opInvalid
	i, ok := p.tryGrowByReslice(3)
	if !ok {
		i = p.grow(3)
	}
	p.Data[i] = uint8(value >> 16)
	p.Data[i+1] = uint8(value >> 8)
	p.Data[i+2] = uint8(value)
}

// P4 puts 4 unsigned bytes.
func (p *Packet) P4(value uint32) {
	p.lastRead = opInvalid
	i, ok := p.tryGrowByReslice(4)
	if !ok {
		i = p.grow(4)
	}
	p.Data[i] = uint8(value >> 24)
	p.Data[i+1] = uint8(value >> 16)
	p.Data[i+2] = uint8(value >> 8)
	p.Data[i+3] = uint8(value)
}

// IP4 puts 4 unsigned bytes represented in little-endian byte order.
func (p *Packet) IP4(value uint32) {
	p.lastRead = opInvalid
	i, ok := p.tryGrowByReslice(4)
	if !ok {
		i = p.grow(4)
	}
	p.Data[i] = uint8(value)
	p.Data[i+1] = uint8(value >> 8)
	p.Data[i+2] = uint8(value >> 16)
	p.Data[i+3] = uint8(value >> 24)
}

// P8 puts 8 unsigned bytes.
func (p *Packet) P8(value uint64) {
	p.lastRead = opInvalid
	i, ok := p.tryGrowByReslice(8)
	if !ok {
		i = p.grow(8)
	}
	p.Data[i] = uint8(value >> 56)
	p.Data[i+1] = uint8(value >> 48)
	p.Data[i+2] = uint8(value >> 40)
	p.Data[i+3] = uint8(value >> 32)
	p.Data[i+4] = uint8(value >> 24)
	p.Data[i+5] = uint8(value >> 16)
	p.Data[i+6] = uint8(value >> 8)
	p.Data[i+7] = uint8(value)
}

// PBool puts 1 if the value is true, or 0 if the value is false.
func (p *Packet) PBool(value bool) {
	v := uint8(0)
	if value {
		v = 1
	}
	err := p.WriteByte(v)
	if err != nil {
		panic(err)
	}
}

// PJStr puts a JagString, terminated by terminator.
//
// TS Packet.pjstr (io/Packet.ts:342-349 @1d25566c) writes
// `str.charCodeAt(i)`, truncated to a byte, for every position of a JS
// string: one byte per UTF-16 code unit. What that means for a Go string
// depends on where the string came from, because Go has two ways of holding
// what TS holds as one:
//
//   - Text: a literal, or something parsed from a UTF-8 source file. 'é' is
//     the two bytes c3 a9 in Go and the single code unit e9 in TS. Each rune
//     is written as the low byte of its code unit (both halves of the
//     surrogate pair for a rune above U+FFFF), so "café" ends in e9 as it
//     does in TS.
//   - Bytes: a string read off the wire or out of the cache with GJStr,
//     which is the bytes as they were. TS's gjstr turns each byte into the
//     character with that code (Packet.ts:267-276), so pjstr writes the
//     same bytes back. These must go out unchanged.
//
// A string that is not valid UTF-8 cannot be text, so it is written as
// bytes. Before this rule every such byte at or above 0x80 was decoded as
// U+FFFD and written as fd: a name or message holding '£' (a3) or a
// non-breaking space (a0) came back out corrupted.
//
// The two cases cannot be told apart when a byte string happens to be valid
// UTF-8 with a multi-byte sequence in it (the bytes c3 a9, which TS would
// write back as c3 a9). That is read as text and written as e9. Text made of
// Latin-1 characters never looks like that unless it was double-encoded.
//
// ASCII paths remain alloc-free.
func (p *Packet) PJStr(str string, terminator byte) {
	if !utf8.ValidString(str) {
		if _, err := p.WriteString(str); err != nil {
			panic(err)
		}
		if err := p.WriteByte(terminator); err != nil {
			panic(err)
		}
		return
	}
	for _, r := range str {
		if r <= 0xFFFF {
			if err := p.WriteByte(byte(r)); err != nil {
				panic(err)
			}
			continue
		}
		hi, lo := utf16.EncodeRune(r)
		if err := p.WriteByte(byte(hi)); err != nil {
			panic(err)
		}
		if err := p.WriteByte(byte(lo)); err != nil {
			panic(err)
		}
	}
	if err := p.WriteByte(terminator); err != nil {
		panic(err)
	}
}

// PJStrLF puts a newline-terminated JagString.
func (p *Packet) PJStrLF(str string) {
	p.PJStr(str, 10)
}

// PJStrNUL puts a NUL-terminated JagString.
func (p *Packet) PJStrNUL(str string) {
	p.PJStr(str, 0)
}

// PData puts data.
func (p *Packet) PData(src []byte) {
	_, err := p.Write(src)
	if err != nil {
		panic(err)
	}
}

// PSize1 puts a 1 byte size?
func (p *Packet) PSize1(length int) {
	if length < 0 || length+1 > len(p.Data) {
		panic(fmt.Errorf("PSize1: length %d out of range (buffer %d)", length, len(p.Data)))
	}
	p.Data[len(p.Data)-length-1] = uint8(length)
}

// PSize2 puts a size of 2 bytes?
func (p *Packet) PSize2(length int) {
	if length < 0 || length+2 > len(p.Data) {
		panic(fmt.Errorf("PSize2: length %d out of range (buffer %d)", length, len(p.Data)))
	}
	p.Data[len(p.Data)-length-2] = uint8(length >> 8)
	p.Data[len(p.Data)-length-1] = uint8(length)
}

// PSize4 puts the size of a byte sequence in the buffer
// as 4 bytes preceding the sequence.
func (p *Packet) PSize4(length int) {
	if length < 0 || length+4 > len(p.Data) {
		panic(fmt.Errorf("PSize4: length %d out of range (buffer %d)", length, len(p.Data)))
	}
	p.Data[len(p.Data)-length-4] = uint8(length >> 24)
	p.Data[len(p.Data)-length-3] = uint8(length >> 16)
	p.Data[len(p.Data)-length-2] = uint8(length >> 8)
	p.Data[len(p.Data)-length-1] = uint8(length)
}

// PSmart puts a Smart value.
func (p *Packet) PSmart(value int32) {
	if value >= 0 && value < 128 {
		p.P1(uint8(value))
	} else if value >= 0 && value < 32768 {
		p.P2(uint16(value + 32768))
	} else {
		panic("value out of range")
	}
}

// PSmartS puts a Smart value (signed?).
func (p *Packet) PSmartS(value int32) {
	if value < 64 && value >= -64 {
		p.P1(uint8(value + 64))
	} else if value < 16384 && value >= -16384 {
		p.P2(uint16(value + 49152))
	} else {
		panic("value out of range")
	}
}

// PVarInt puts a variable-length int: big-endian base-128 groups, MSB
// continuation bit on every byte except the last (which carries the
// low 7 bits). 1 byte for 0..0x7F, up to 5 bytes for values with bit
// 28+ set. Negative values always encode as 5 bytes (the TS bit-mask
// checks coerce to int32, so a negative has every high group non-zero).
// Matches TS pVarInt (Packet.ts:388-404 @Engine-TS 2e3bcf43).
func (p *Packet) PVarInt(value int32) {
	u := uint32(value)
	if u&0xFFFFFF80 != 0 {
		if u&0xFFFFC000 != 0 {
			if u&0xFFE00000 != 0 {
				if u&0xF0000000 != 0 {
					p.P1(uint8(u>>28) | 0x80)
				}
				p.P1(uint8(u>>21) | 0x80)
			}
			p.P1(uint8(u>>14) | 0x80)
		}
		p.P1(uint8(u>>7) | 0x80)
	}
	p.P1(uint8(u & 0x7F))
}

// RSA

// RSAEnc RSA-encrypts the buffer contents.
func (p *Packet) RSAEnc(modulus *big.Int, exponent *big.Int) {
	//length := p.Pos
	length := p.Len()
	//p.Pos = 0

	plaintextBytes := make([]byte, length)
	p.GData(plaintextBytes, length)

	plaintext := new(big.Int).SetBytes(plaintextBytes)
	ciphertext := plaintext.Exp(plaintext, exponent, modulus)
	ciphertextBytes := ciphertext.Bytes()

	//p.Pos = 0
	p.Reset()
	p.P1(uint8(len(ciphertextBytes)))
	p.PData(ciphertextBytes)
}

// RSADec RSA-decrypts the next block in the buffer using the provided modulus and
// private exponent, mirroring the RSAEnc signature.
func (p *Packet) RSADec(modulus *big.Int, exponent *big.Int) (*Packet, error) {
	// we aren't using BigInteger, so we have to do this manually
	numBytes := p.G1()
	// arch-29.7: bounds-check before GData rather than letting a declared
	// block length longer than what's actually buffered fall through to a
	// slice-out-of-range panic. RSADec's signature already promises an
	// error return; honor it instead of only being safe via the caller's
	// panic recovery (gap-login-wire-1).
	if int(numBytes) > p.Len() {
		return nil, fmt.Errorf("rsa block truncated: declared %d, have %d", numBytes, p.Len())
	}
	rsax := make([]byte, numBytes)
	p.GData(rsax, int(numBytes))
	if len(rsax) == 65 && rsax[0] == 0 {
		// Java BigInteger adds a 0 to indicate it's unsigned
		rsax = rsax[1:]
	} else if len(rsax) == 63 {
		// Java BigInteger didn't pad to 64
		temp := make([]byte, 64)
		copy(temp[1:], rsax)
		rsax = temp
	}

	// RSA raw decryption (no padding)
	// better: take decrypt() from crypto/rsa/rsa.go
	c := new(big.Int).SetBytes(rsax)
	decrypted := c.Exp(c, exponent, modulus).Bytes()
	decryptedBuf := NewPacket(decrypted)

	// BigInteger would also remove all the preceding 0s, so we seek past them
	for decryptedBuf.Pos < len(decryptedBuf.Data) && decryptedBuf.Data[decryptedBuf.Pos] == 0 {
		decryptedBuf.G1()
	}

	return decryptedBuf, nil
}
