package entity

// ObjReveal is the number of ticks a private drop stays private before
// automatically becoming visible to all players. Mirrors TS Obj.REVEAL = 100.
const ObjReveal = 100

// Obj is a ground item — an entry in the game-world ground-layer inventory.
type Obj struct {
	NonPathing

	// Construction properties.
	Type  int // ObjType id
	Count int // stack size

	// Runtime state.
	// ReceiverID is TS Obj.receiver64 (Obj.ts:17 @2e3bcf43): -1
	// (zone.PublicReceiver, TS Obj.NO_RECEIVER) for an obj anyone may see,
	// otherwise the hash64 of the player it belongs to — the base-37
	// username, script.ActivePlayer.Hash64(). It names the ACCOUNT, not the
	// session: it does not contain the slot, so a private obj is still its
	// owner's after they log out and back in. Set by Server.AddObj.
	ReceiverID int
	Reveal     int // tick countdown until OBJ_REVEAL fires; -1 if already public
	LastChange int // last tick Count was modified; -1 if never

	// IsActive is true while the obj is present in its zone's Objs list.
	// Managed by pkg/zone Zone methods (AddStaticObj, AddObj, RemoveObj).
	// Mirrors TS Zone.ts isActive writes (Zone.ts:208,214,295) and
	// pkg/entity/loc.go:16. NAI-151.
	IsActive bool

	// dropperAccountID is the persistent account_id of the human player
	// who dropped this obj, or 0 if NPC-spawned / world-spawned / respawn.
	// Distinct from ReceiverID (the hash64 the obj is private to, cleared
	// when it is revealed). Required for cross-account drop+pickup attribution.
	// Unexported to avoid Go same-name field+method conflict; accessed via
	// DropperAccountID() which satisfies script.ActiveObj.
	dropperAccountID int64

	// droppedOnDeath is true when the obj lies here because that player died,
	// rather than because they dropped it. Read through DroppedOnDeath(). A
	// goscape extension, like dropperAccountID: it is reported in the pickup's
	// wealth event and decides nothing in the game.
	droppedOnDeath bool
}

// NewObj constructs a 1×1 ground item with public visibility by default
// (ReceiverID -1, Reveal -1). Server.AddObj sets both when it is given a
// receiver, as TS World.addObj does.
func NewObj(level, x, z int, lc Lifecycle, typ, count int) *Obj {
	o := &Obj{
		Type: typ, Count: count,
		ReceiverID: -1, Reveal: -1, LastChange: -1,
	}
	o.Entity = NewEntity(level, x, z, 1, 1, lc)
	o.parent = o
	return o
}

// Slot returns -1 because objs are not slot-indexed (unlike Players
// and Npcs which live in server-wide slot registries). Mirrors
// *entity.Loc.Slot. Required for the world.entity interface so
// objs can be assigned to Npc.huntTarget.
func (o *Obj) Slot() int { return -1 }

// Coords returns the obj's tile position. Reads X/Z/Level from the
// embedded entity.Entity (see entity.go:6-12). Required for the
// world.entity interface.
func (o *Obj) Coords() (x, z, level int) {
	return o.X, o.Z, o.Level
}

// IsValid returns the obj's intrinsic validity. Same layering as Loc:
// zone-membership check lives in the world module.
func (o *Obj) IsValid() bool {
	return true
}

// ObjType returns the obj's type id. Method wrapper around the public
// Type field so *Obj satisfies script.ActiveObj (Go disallows same-name
// field + method, so the method is spelled ObjType).
func (o *Obj) ObjType() int { return o.Type }

// ObjCount returns the obj's current stack size. Method wrapper around
// the public Count field so *Obj satisfies script.ActiveObj. (Go
// disallows same-name field + method; same convention as ObjType().)
func (o *Obj) ObjCount() int { return o.Count }

// IsValidFor is TS Obj.isValid(hash64) (Obj.ts:52-62 @2e3bcf43):
//
//	if (this.reveal > -1 && hash64 && hash64 !== this.receiver64) return false;
//	if (this.count < 1) return false;
//	return super.isValid();          // Entity.isValid(): this.isActive
//
// hash64 is the asking player's script.ActivePlayer.Hash64() — the same
// key ReceiverID holds. Reveal > -1 means the obj is still private, and
// only its receiver finds it valid. Count < 1 means depleted. The trailing
// isActive check is what makes an obj that has already been removed from
// its zone invalid: Zone.RemoveObj clears IsActive but leaves Count alone,
// so without it OBJ_TAKEITEM would hand out an item someone else had just
// picked up (a script holding active_obj across a suspend, or a second
// player's pending op on the same obj), and OBJ_COUNT would report the
// stale stack size instead of 0.
//
// `hash64 &&` is JS truthiness: TS skips the private gate when the hash is
// undefined (an npc asking, PathingEntity.ts:527) or 0n. goscape's npc
// path does not come through here; the 0 arm is kept so a hash64 of 0 —
// toBase37 of a name with no letters or digits — behaves as it does in TS.
//
// Distinct from the no-arg IsValid() (intrinsic base, always true)
// which satisfies the polymorphic entity interface — Go disallows
// method overloading, so the player-aware variant gets its own name.
func (o *Obj) IsValidFor(hash64 int) bool {
	if o.Reveal > -1 && hash64 != 0 && hash64 != o.ReceiverID {
		return false
	}
	if o.Count < 1 {
		return false
	}
	return o.IsActive
}

// IsRespawnLifecycle reports whether o is engine-spawned RESPAWN
// lifecycle. Satisfies script.ActiveObj. NAI-178.
func (o *Obj) IsRespawnLifecycle() bool {
	return o.Lifecycle == LifecycleRespawn
}

// IsDespawnLifecycle reports whether o is a DESPAWN-lifecycle obj (a drop).
// Satisfies script.ActiveObj.
func (o *Obj) IsDespawnLifecycle() bool {
	return o.Lifecycle == LifecycleDespawn
}

// DropperAccountID returns the persistent account_id of the human player
// who dropped this obj, or 0 if NPC-spawned, world-spawned, or respawned.
// Satisfies script.ActiveObj. Distinct from ReceiverID (the hash64 a private obj belongs to).
func (o *Obj) DropperAccountID() int64 {
	return o.dropperAccountID
}

// SetDropperAccountID records the persistent account_id of the dropper.
// Called by Zone.AddObj when the caller supplies a non-zero dropperAccountID.
func (o *Obj) SetDropperAccountID(id int64) {
	o.dropperAccountID = id
}

// DroppedOnDeath reports whether the obj is here because the player in
// DropperAccountID died. Satisfies script.ActiveObj.
func (o *Obj) DroppedOnDeath() bool {
	return o.droppedOnDeath
}

// SetDroppedOnDeath records whether the obj is here because a player died.
func (o *Obj) SetDroppedOnDeath(v bool) {
	o.droppedOnDeath = v
}
