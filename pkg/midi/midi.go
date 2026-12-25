// Package midi ports TS src/cache/midi/Midi.ts (@ba0a2ae0): the names of the
// songs and jingles by their id, and how long each of them plays. A script
// names a track by its id, this revision's client by its name; the lengths
// feed the delay of a jingle (Player.playJingle) and the MIDI_LENGTH op.
package midi

import (
	"fmt"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/zsrv/goscape/pkg/io/jagfile"
)

// PackFileName is the list of ids and names, below the packed cache. It is the
// content's pack/midi.pack, which the packer copies there (audio.PackMidi): TS
// reads the content itself, goscape's world has only the packed cache.
const PackFileName = "server/midi.pack"

// Cache holds the names and the parsed lengths, by track id. Mirrors the
// `static names` and `static lengths` of the TS Midi class.
type Cache struct {
	names   map[int]string
	lengths map[int]int
}

// NewCache builds a Cache from names and lengths (milliseconds) by track id.
// For tests / injection; production paths use Load.
func NewCache(names map[int]string, lengths map[int]int) *Cache {
	return &Cache{names: names, lengths: lengths}
}

// Load reads the track list of the packed cache and the length of every track
// in it. TS Midi.load (Midi.ts @ba0a2ae0) takes the .mid files from the
// content, songs/<name>.mid before jingles/<name>.mid; here they come from the
// packed client/songs and client/jingles, which are the same files compressed.
//
// warnf receives the TS printWarning lines (nil → discard). A cache without a
// list has no names, so no song and no jingle is played, as in TS. Always
// returns a non-nil *Cache.
func Load(cachePath string, warnf func(format string, args ...any)) *Cache {
	if warnf == nil {
		warnf = func(string, ...any) {}
	}
	c := &Cache{names: map[int]string{}, lengths: map[int]int{}}
	list, err := os.ReadFile(filepath.Join(cachePath, PackFileName))
	if err != nil {
		warnf("No MIDI pack found.")
		return c
	}
	for line := range strings.SplitSeq(strings.ReplaceAll(string(list), "\r", ""), "\n") {
		number, name, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		id, err := strconv.Atoi(strings.TrimSpace(number))
		if err != nil {
			continue
		}
		c.names[id] = name
		c.lengths[id] = 0

		data, err := readTrack(cachePath, name)
		if err != nil {
			if os.IsNotExist(err) {
				warnf("Missing midi id=%d", id)
			} else {
				warnf("Failed to parse midi id=%d", id)
			}
			continue
		}
		// TS `if (!length)`: a track of 0 ms is reported like one that
		// cannot be parsed, and either stays at 0.
		length, ok := ParseLength(data)
		if !ok || length == 0 {
			warnf("Failed to parse midi id=%d", id)
			continue
		}
		c.lengths[id] = length
	}
	return c
}

// readTrack returns the .mid file of a track: the song of that name, or the
// jingle if there is no such song.
func readTrack(cachePath, name string) ([]byte, error) {
	var packed []byte
	var err error
	for _, dir := range []string{"songs", "jingles"} {
		packed, err = os.ReadFile(filepath.Join(cachePath, "client", dir, name+".mid"))
		if err == nil || !os.IsNotExist(err) {
			break
		}
	}
	if err != nil {
		return nil, err
	}
	// The packed file is bzip2 without its own header, the length in front.
	data, err := jagfile.BZip2Decompress(packed, 0, true, true)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", name, err)
	}
	return data, nil
}

// Name returns a track's name, "" for an id that has none (Midi.names[id]).
func (c *Cache) Name(id int) string {
	if c == nil {
		return ""
	}
	return c.names[id]
}

// GetLength returns the track's length in MILLISECONDS, or 0 for an
// unknown/out-of-range id. Mirrors TS Midi.getLength (Midi.ts:293-295):
//
//	static getLength(id: number): number {
//	    return this.lengths[id] ?? 0;
//	}
func (c *Cache) GetLength(id int) int {
	if c == nil {
		return 0
	}
	return c.lengths[id]
}

// GetTickLength returns the track's length in 600ms GAME TICKS, rounded
// up, plus one. Mirrors TS Midi.getTickLength (Midi.ts:297-299):
//
//	static getTickLength(id: number): number {
//	    return Math.ceil(this.getLength(id) / 600) + 1;
//	}
//
// Note the units: getLength is milliseconds; getTickLength is ticks
// (ceil(ms/600) + 1) — an unknown id yields 1, not 0.
func (c *Cache) GetTickLength(id int) int {
	return (c.GetLength(id)+599)/600 + 1
}

// tempoEvent mirrors the TS MidiTempoEvent {tick, tempo, order} triple.
type tempoEvent struct {
	tick  int
	tempo int
	order int
}

func readU16BE(data []byte, offset int) int {
	return int(data[offset])<<8 | int(data[offset+1])
}

func readU32BE(data []byte, offset int) int {
	return int(data[offset])<<24 | int(data[offset+1])<<16 | int(data[offset+2])<<8 | int(data[offset+3])
}

func readU32LE(data []byte, offset int) int {
	return int(data[offset]) | int(data[offset+1])<<8 | int(data[offset+2])<<16 | int(data[offset+3])<<24
}

func readChunkID(data []byte, offset int) string {
	return string(data[offset : offset+4])
}

// readVarLen ports TS readVarLen (Midi.ts:27-42): up to 4 bytes of MIDI
// variable-length quantity. Returns (value, nextOffset, ok).
func readVarLen(data []byte, offset, limit int) (int, int, bool) {
	value := 0
	for range 4 {
		if offset >= limit {
			return 0, 0, false
		}
		b := data[offset]
		offset++
		value = value<<7 | int(b&0x7f)
		if b&0x80 == 0 {
			return value, offset, true
		}
	}
	return 0, 0, false
}

// ParseLength derives a MIDI blob's playback length in milliseconds.
// Full port of TS parseMidiLength (Midi.ts:44-224 @2e3bcf43): walks every
// MTrk's delta-time stream collecting Set Tempo (FF 51) meta events and
// the maximum tick, then integrates tick→µs over the tempo map (default
// 500000 µs/quarter; PPQ from the MThd division) or, for SMPTE division,
// converts ticks/second directly. Returns ok=false where TS returns null
// (malformed header/track data).
func ParseLength(src []byte) (int, bool) {
	data, ok := unwrapRiffMidi(src)
	if !ok {
		return 0, false
	}
	if len(data) < 14 {
		return 0, false
	}

	offset := 0
	if readChunkID(data, offset) != "MThd" {
		return 0, false
	}

	headerLength := readU32BE(data, offset+4)
	offset += 8
	if headerLength < 6 || offset+headerLength > len(data) {
		return 0, false
	}

	format := readU16BE(data, offset)
	trackCount := readU16BE(data, offset+2)
	division := readU16BE(data, offset+4)
	offset += headerLength

	if format > 2 || trackCount <= 0 {
		return 0, false
	}

	maxTick := 0
	var tempos []tempoEvent
	tempoOrder := 0

	for range trackCount {
		if offset+8 > len(data) {
			return 0, false
		}
		if readChunkID(data, offset) != "MTrk" {
			return 0, false
		}

		trackLength := readU32BE(data, offset+4)
		offset += 8
		trackEnd := offset + trackLength
		if trackEnd > len(data) {
			return 0, false
		}

		tick := 0
		runningStatus := 0

		for offset < trackEnd {
			delta, next, ok := readVarLen(data, offset, trackEnd)
			if !ok {
				return 0, false
			}
			tick += delta
			offset = next

			if offset >= trackEnd {
				break
			}

			status := int(data[offset])
			if status < 0x80 {
				if runningStatus == 0 {
					return 0, false
				}
				status = runningStatus
			} else {
				offset++
				if status < 0xf0 {
					runningStatus = status
				}
			}

			switch {
			case status == 0xff:
				if offset >= trackEnd {
					return 0, false
				}
				metaType := int(data[offset])
				offset++
				metaLength, next, ok := readVarLen(data, offset, trackEnd)
				if !ok {
					return 0, false
				}
				offset = next
				if offset+metaLength > trackEnd {
					return 0, false
				}
				if metaType == 0x51 && metaLength == 3 {
					tempo := int(data[offset])<<16 | int(data[offset+1])<<8 | int(data[offset+2])
					tempos = append(tempos, tempoEvent{tick: tick, tempo: tempo, order: tempoOrder})
					tempoOrder++
				}
				offset += metaLength
				if metaType == 0x2f { // End of Track
					offset = trackEnd
				}
			case status == 0xf0 || status == 0xf7:
				sysexLength, next, ok := readVarLen(data, offset, trackEnd)
				if !ok {
					return 0, false
				}
				offset = next + sysexLength
				if offset > trackEnd {
					return 0, false
				}
			case status >= 0xf0:
				dataBytes := 0
				if status == 0xf1 || status == 0xf3 {
					dataBytes = 1
				} else if status == 0xf2 {
					dataBytes = 2
				}
				offset += dataBytes
				if offset > trackEnd {
					return 0, false
				}
			default:
				typ := status & 0xf0
				dataBytes := 2
				if typ == 0xc0 || typ == 0xd0 {
					dataBytes = 1
				}
				offset += dataBytes
				if offset > trackEnd {
					return 0, false
				}
			}
		}

		if tick > maxTick {
			maxTick = tick
		}
	}

	if division&0x8000 != 0 {
		// SMPTE division: frames/second is the two's-complement of the
		// high byte; ticks/frame is the low byte (TS Midi.ts:191-198).
		smpte := (division >> 8) & 0xff
		framesPerSecond := 0x100 - smpte
		ticksPerFrame := division & 0xff
		ticksPerSecond := framesPerSecond * ticksPerFrame
		if ticksPerSecond <= 0 {
			return 0, true
		}
		return int(math.Round(float64(maxTick) / float64(ticksPerSecond) * 1000)), true
	}

	ppq := division
	if ppq == 0 {
		ppq = 1
	}
	// Stable (tick, order) sort — TS Midi.ts:201
	// `tempos.sort((a, b) => (a.tick - b.tick) || (a.order - b.order))`.
	slices.SortFunc(tempos, func(a, b tempoEvent) int {
		if a.tick != b.tick {
			return a.tick - b.tick
		}
		return a.order - b.order
	})

	currentTempo := 500000
	lastTick := 0
	totalUs := 0.0

	for _, tempo := range tempos {
		if tempo.tick < lastTick {
			continue
		}
		deltaTicks := tempo.tick - lastTick
		totalUs += float64(deltaTicks) * float64(currentTempo) / float64(ppq)
		currentTempo = tempo.tempo
		lastTick = tempo.tick
	}

	if maxTick > lastTick {
		totalUs += float64(maxTick-lastTick) * float64(currentTempo) / float64(ppq)
	}

	return int(math.Round(totalUs / 1000)), true
}

// unwrapRiffMidi strips the RIFF/RMID container some tracks ship in
// ("attack1.mid has a RIFF header" — TS Midi.ts:226-258). Non-RIFF data
// passes through unchanged; a RIFF without an RMID form-type or a 'data'
// chunk fails.
func unwrapRiffMidi(data []byte) ([]byte, bool) {
	if len(data) < 12 {
		return data, true
	}
	if readChunkID(data, 0) != "RIFF" {
		return data, true
	}
	if readChunkID(data, 8) != "RMID" {
		return nil, false
	}

	offset := 12
	for offset+8 <= len(data) {
		id := readChunkID(data, offset)
		size := readU32LE(data, offset+4)
		offset += 8
		if size < 0 || offset+size > len(data) {
			return nil, false
		}
		if id == "data" {
			return data[offset : offset+size], true
		}
		offset += size + size%2
	}

	return nil, false
}
