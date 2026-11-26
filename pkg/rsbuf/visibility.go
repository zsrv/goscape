// Package rsbuf is a pure-Go port of the @2004scape/rsbuf Rust crate's
// PlayerInfo bitstream encoder. Reference: github.com/2004scape/rsbuf branch 225.
package rsbuf

// Visibility controls who can see a player.
type Visibility int

const (
	VisibilityDefault Visibility = iota // normal: everyone sees
	VisibilitySoft                      // only staff sees (admin invisibility)
	VisibilityHard                      // nobody sees (hidden-online, invis-to-all)
)

// PlayerInfo mask bit constants — matches rsbuf branch 244 PlayerInfoProt.
const (
	MaskAppearance = 0x1
	MaskAnim       = 0x2
	MaskFaceEntity = 0x4
	MaskSay        = 0x8
	MaskDamage     = 0x10
	MaskFaceCoord  = 0x20
	MaskChat       = 0x40
	MaskBig        = 0x80
	MaskSpotAnim   = 0x100
	MaskExactMove  = 0x200
	MaskDamage2    = 0x400 // rsbuf 244 prot.rs DAMAGE2 — appended LAST in write order (info.rs:402-404)
)

// NPC mask bit constants — matches rsbuf branch 244 NpcInfoProt.
// DAMAGE2 = 0x1 fills the previously-unused slot; no existing constants change.
const (
	NpcMaskDamage2    = 0x1 // rsbuf 244 prot.rs DAMAGE2 — written FIRST in write order (info.rs:683-685)
	NpcMaskAnim       = 0x2
	NpcMaskFaceEntity = 0x4
	NpcMaskSay        = 0x8
	NpcMaskDamage     = 0x10
	NpcMaskChangeType = 0x20
	NpcMaskSpotAnim   = 0x40
	NpcMaskFaceCoord  = 0x80
)
