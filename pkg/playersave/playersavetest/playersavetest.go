// Package playersavetest makes saves for the tests of the services.
package playersavetest

import (
	"encoding/binary"
	"hash/crc32"

	"github.com/zsrv/goscape/pkg/playersave"
	"github.com/zsrv/goscape/pkg/skill"
)

// Make returns a save of a player who has played for playtime ticks and has
// the experience xp, by place. It has nothing of what comes after that in a
// save, so the game could not load it.
func Make(playtime int32, xp [skill.Slots]int32) []byte {
	b := binary.BigEndian.AppendUint16(nil, 0x2004)
	b = binary.BigEndian.AppendUint16(b, playersave.MaxVersion)
	b = append(b, make([]byte, 20)...) // where the player is and looks like
	b = binary.BigEndian.AppendUint32(b, uint32(playtime))
	for _, v := range xp {
		b = binary.BigEndian.AppendUint32(b, uint32(v))
		b = append(b, 0) // the level, which nobody reads
	}
	return Seal(b)
}

// Seal ends a save with its checksum.
func Seal(body []byte) []byte {
	return binary.BigEndian.AppendUint32(body, crc32.ChecksumIEEE(body))
}
