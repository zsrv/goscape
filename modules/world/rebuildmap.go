package world

import (
	"fmt"

	"github.com/zsrv/goscape/pkg/cache"
	"github.com/zsrv/goscape/pkg/io/packet"
	gameserver "github.com/zsrv/goscape/pkg/io/protocol/game/server"
)

// sendRebuildNormal writes a RebuildNormal packet for the player: p2 zoneX, p2
// zoneZ, and for every mapsquare p1 x, p1 z and the checksums of its land and
// its loc file, p4 each (RebuildNormalEncoder.ts @ba0a2ae0). The client asks for
// the files it does not have with REBUILD_GETMAPS. A file that is not in the
// pack has checksum 0.
func sendRebuildNormal(p *Player, mapsquares []uint16) {
	crc := cache.Preload().CRC
	buf := packet.NewPacket(nil)
	buf.P2(uint16(p.x >> 3))
	buf.P2(uint16(p.z >> 3))
	for _, square := range mapsquares {
		x, z := square>>8, square&0xff
		buf.P1(uint8(x))
		buf.P1(uint8(z))
		buf.P4(crc[fmt.Sprintf("m%d_%d", x, z)])
		buf.P4(crc[fmt.Sprintf("l%d_%d", x, z)])
	}
	p.writeOut(gameserver.OpRebuildNormal, buf.Bytes())
}
