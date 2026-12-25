package entity

// Entity is the shared base for non-pathing world entities (Loc, Obj).
// The spawn pose (Level/X/Z/Width/Length) is fixed at construction; the
// lifecycle fields advance as the tick counter does.
type Entity struct {
	Level, X, Z, Width, Length int
	Lifecycle                  Lifecycle

	// LifecycleTick is TS Entity.lifecycleTick: a COUNTDOWN, the number of
	// zone passes left before the next transition (-1: none scheduled). The
	// owner's turn decrements it once per World.processZones and acts when
	// it reaches 0 (Loc.ts:54-74, Obj.ts:26-49 @1d25566c).
	//
	// It used to hold an absolute tick (set-tick + duration) tested with
	// `== now`. That fires a tick late: TS's first decrement happens in the
	// processZones of the SAME tick the duration was set, so a duration D
	// set at tick T acts at T+D-1 (and D = 1 acts the same tick).
	LifecycleTick int
	// LastLifecycleTick is the world tick on which SetLifecycle last ran.
	LastLifecycleTick int
}

// NewEntity constructs the immutable portion of an Entity. Runtime fields
// (LifecycleTick, LastLifecycleTick) start at their zero values.
func NewEntity(level, x, z, width, length int, lc Lifecycle) Entity {
	return Entity{
		Level: level, X: x, Z: z, Width: width, Length: length,
		Lifecycle: lc,
	}
}

// NOTE: goscape deliberately has no tick-derived liveness predicate.
// TS Entity (Engine-TS/.../Entity.ts:32-34) determines liveness solely
// from the stored `isActive` flag (`isValid()` returns it); there is no
// `checkLifeCycle`/`updateLifeCycle` in TS. Earlier Go ports carried a
// `CheckLifecycle(tick)` (Respawn alive once LifecycleTick<tick, etc.) and
// an `UpdateLifecycle(tick)` helper; both were removed for L49 because they
// had no TS analog and no production callers — production gates on the
// stored IsActive flag (loc_turn.go / obj_turn.go) and inlines the
// transition check on the LifecycleTick countdown. Using the tick-derived form
// was the root cause of the M30 obj-follow bug, so the construct is
// intentionally absent to prevent reintroducing that drift.

// SetLifecycle sets the transition countdown to `tick` zone passes, recording
// `currentTick` as the tick on which it was set. TS Entity.setLifeCycle
// (Entity.ts:36-42 @1d25566c).
func (e *Entity) SetLifecycle(tick, currentTick int) {
	// Every value but the -1 sentinel is clamped to at least 1 (Engine-TS
	// 8139461a): a countdown of 0 would be decremented straight past zero
	// and never act. -1 is "no transition scheduled", not a count.
	if tick == -1 {
		e.LifecycleTick = tick
	} else {
		e.LifecycleTick = max(1, tick)
	}
	e.LastLifecycleTick = currentTick
}
