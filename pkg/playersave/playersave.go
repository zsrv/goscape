// Package playersave reads what the services have to know of a player's save:
// whether it is one, how long the player has played, and their experience.
//
// What a save is, is the game's to say (modules/world writes and reads them,
// after Engine-TS's PlayerLoading.ts). The beginning of it, up to the
// experience, has been the same in every revision. To everybody else it is a
// handful of bytes. modules/world has a test that holds this package to what
// the game writes.
package playersave

import (
	"encoding/binary"
	"hash/crc32"

	"github.com/zsrv/goscape/pkg/skill"
)

const (
	magic = 0x2004
	// MaxVersion is the newest version of the format that there is. A save of
	// a newer one is refused, as the game refuses it.
	MaxVersion = 7

	// playtimeAt is where the playtime is: after magic(2), version(2), x(2),
	// z(2), level(1), body(7), colors(5), gender(1) and run energy(2).
	playtimeAt = 24
	// statSize is the experience (4) and the level that was current (1).
	statSize = 5
	sumSize  = 4
)

// Valid reports whether a save is whole: TS PlayerLoading.verify
// (PlayerLoading.ts:16-27). It begins as one, is of a version that there is,
// and ends with the checksum of everything before it.
func Valid(save []byte) bool {
	if len(save) < 4+sumSize || binary.BigEndian.Uint16(save) != magic {
		return false
	}
	// The world does not read a version 0 either.
	if v := version(save); v < 1 || v > MaxVersion {
		return false
	}
	body, sum := save[:len(save)-sumSize], save[len(save)-sumSize:]
	return crc32.ChecksumIEEE(body) == binary.BigEndian.Uint32(sum)
}

func version(save []byte) uint16 { return binary.BigEndian.Uint16(save[2:]) }

// Playtime is how many ticks the player has been in the game. ok is false when
// the save is too short to say.
func Playtime(save []byte) (ticks int32, ok bool) {
	if len(save) < playtimeAt+4 {
		return 0, false
	}
	return int32(binary.BigEndian.Uint32(save[playtimeAt:])), true
}

// XP is the experience in each of the places for skills, in tenths of a point.
// The save has a level beside each, which is the one that was current and not
// the one that the experience is; the game does not go by it either
// (PlayerLoading.ts:94). ok is false when the save is too short to say.
func XP(save []byte) (xp [skill.Slots]int32, ok bool) {
	if len(save) < 4 {
		return xp, false
	}
	at := playtimeAt + 4
	if version(save) < 2 {
		at = playtimeAt + 2 // the playtime had two bytes
	}
	if len(save) < at+skill.Slots*statSize {
		return xp, false
	}
	for i := range xp {
		xp[i] = int32(binary.BigEndian.Uint32(save[at+i*statSize:]))
	}
	return xp, true
}
