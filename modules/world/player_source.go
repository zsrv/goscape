package world

import (
	"github.com/zsrv/goscape/pkg/objtype"
)

// NOTE: Slot() and Coords() are already defined elsewhere on *Player (from sub-spec 2).

func (p *Player) Active() bool         { return p.active }
func (p *Player) StaffModLevel() int32 { return p.staffModLevel }

func (p *Player) Masks() int { return p.masks }

// Mask payload accessors.
func (p *Player) AnimID() int      { return p.animID }
func (p *Player) AnimDelay() int   { return p.animDelay }
func (p *Player) FaceEntity() int  { return p.faceEntity }
func (p *Player) SayText() []byte  { return p.sayText }
func (p *Player) DamageAmt() int   { return p.damageAmt }
func (p *Player) DamageType() int  { return p.damageType }
func (p *Player) Damage2Amt() int  { return p.damage2Amt }
func (p *Player) Damage2Type() int { return p.damage2Type }
func (p *Player) CurHP() int       { return int(p.levels[objtype.PlayerStatHitpoints]) }
func (p *Player) BaseHP() int      { return int(p.baseLevels[objtype.PlayerStatHitpoints]) }

func (p *Player) SpotAnimID() int     { return p.spotanimID }
func (p *Player) SpotAnimHeight() int { return p.spotanimHeight }
func (p *Player) SpotAnimDelay() int  { return p.spotanimDelay }
