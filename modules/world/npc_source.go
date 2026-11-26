package world

import (
	"github.com/zsrv/goscape/pkg/objtype"
)

// Slot already defined in npc.go.

func (n *Npc) Nid() int                  { return n.nid }
func (n *Npc) Coords() (x, z, level int) { return n.x, n.z, n.level }
func (n *Npc) Active() bool              { return !n.dead }
func (n *Npc) Masks() int                { return n.masks }

func (n *Npc) AnimID() int      { return n.animID }
func (n *Npc) AnimDelay() int   { return n.animDelay }
func (n *Npc) FaceEntity() int  { return n.faceEntity }
func (n *Npc) SayText() []byte  { return n.sayText }
func (n *Npc) DamageAmt() int   { return n.damageAmt }
func (n *Npc) DamageType() int  { return n.damageType }
func (n *Npc) Damage2Amt() int  { return n.damage2Amt }
func (n *Npc) Damage2Type() int { return n.damage2Type }
func (n *Npc) CurHP() int       { return n.levels[objtype.NpcStatHitpoints] }
func (n *Npc) BaseHP() int      { return n.baseLevels[objtype.NpcStatHitpoints] }

// There is no accessor for the CHANGE_TYPE mask payload: it is the NPC's
// CURRENT type, n.typeId. TS World.ts:1068-1073 passes npc.type to
// rsbuf.computeNpc, which stores it as ntype, and the renderer caches
// NpcInfoChangeType(npc.ntype) (rsbuf crate, branch 244,
// renderer.rs:329-335); processInfo passes n.typeId the same way. It is
// deliberately not a separate field:
// goscape used to keep a changeTypeID that only npc_changetype wrote, so a
// revert (which resets typeId and raises the mask) re-sent the MORPHED id and
// the NPC never visibly reverted.

func (n *Npc) SpotAnimID() int     { return n.spotanimID }
func (n *Npc) SpotAnimHeight() int { return n.spotanimHeight }
func (n *Npc) SpotAnimDelay() int  { return n.spotanimDelay }
