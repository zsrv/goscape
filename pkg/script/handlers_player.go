package script

import (
	"errors"
	"fmt"
	"math"

	"github.com/zsrv/goscape/pkg/objtype"
	applog "github.com/zsrv/goscape/pkg/util/log"
	"github.com/zsrv/goscape/pkg/util/random"
)

// NumStats is the authentic skill count in rev 225. Stat ops validate
// that the requested id is within [0, NumStats) and return an error
// otherwise; they do not silently clamp.
const NumStats = 21

// unpackCoord returns (level, x, z) from the packed coord int used by
// TS CoordGrid.packCoord: `(level << 28) | (x << 14) | z` with a 2-bit
// level mask (rev 225 only has 4 levels) and 14-bit x/z masks.
func unpackCoord(c int) (level, x, z int) {
	level = (c >> 28) & 0x3
	x = (c >> 14) & 0x3fff
	z = c & 0x3fff
	return
}

// checkStatID validates id is a valid skill slot. Used by every stat op.
func checkStatID(id int, op string) error {
	if id < 0 || id >= NumStats {
		return errors.New(op + ": stat id out of range")
	}
	return nil
}

// requireActivePlayer returns ErrNoActivePlayer unless the player this
// instruction addresses is bound: Self for an ordinary command, Self2 for a
// `.`-prefixed one (int operand 1). It checks the SAME slot the handler body
// then reads through s.activePlayer().
//
// That is how TS resolves it at every pin: the ScriptState.activePlayer
// getter picks _activePlayer or _activePlayer2 by intOperand and throws
// 'Attempt to access null active_player' only if THAT one is null
// (ScriptState.ts:185-191 @1d25566c); before 274, checkedHandler tested
// `pointer[state.intOperand]` — again the operand's slot (254
// ScriptPointer.ts:47-56).
//
// goscape used to test slot 0 whatever the operand (recorded as the
// H-PLAYER-1 "confirmed exception", on the grounds that the int operand is
// overloaded for some opcodes; none of the handlers that call this gate use
// it for anything but the 0/1 secondary flag). The difference is not
// academic: an NPC-anchored script has no primary player, and binds a
// secondary one with `.huntnext`. `[proc,.sound_area]` (general sound.rs2) and
// `[proc,toad_explode]` (bloated_toad.rs2) do exactly that and then call
// `.sound_synth` / `.mes` / `.queue`; with the slot-0 test those aborted with
// "no active player" at the first `.`-command — no sound, no toad damage, and
// in production a script error removes the NPC.
//
// Wraps ErrNoActivePlayer for errors.Is.
//
// Note: requireActivePlayer2 (deleted at rev-244 B4 when HINT_PLAYER popped
// a uid) was reintroduced at the 254 pin-advance — TS restored the
// ScriptState.activePlayer2 getter at 2e3bcf43 (ScriptState.ts:223-229) and
// HINT_PL reads it again. See active_player.go.
func requireActivePlayer(s *ScriptState, op string) error {
	if s.Pointers&s.activePlayerPointer() == 0 || s.activePlayer() == nil {
		if s.activePlayer() != nil {
			guardRefusals.Add(1)
		}
		return fmt.Errorf("%s: %w", op, ErrNoActivePlayer)
	}
	return nil
}

// requireProtectedActivePlayer is requireActivePlayer plus a check that
// the script holds protected access to that same player. Used by opcodes
// that pre-274 TS wrapped in checkedHandler(ProtectedActivePlayer, ...).
// Chains through requireActivePlayer first so the "no active player" error
// message matches the unprotected variant.
// DEVIATION SYNC289-D5: goscape KEEPS its runtime pointer checks. Engine-TS
// 8139461a deleted checkedHandler, ScriptState.pointerCheck, pointerPrint and
// ScriptPointerNameMap, unwrapping ~340 handler lines across the five *Ops.ts
// files and leaving ScriptOpcodePointers — a COMPILE-TIME table — as the only
// enforcement.
//
// goscape's ScriptOpcodePointers is likewise compile-time only: its sole
// consumers are pkg/pack/compiler (symbols.go, symbols_export.go,
// run_server_compiler.go), feeding the bytecode typechecker. The require*
// helpers here are a separate RUNTIME layer with no TS counterpart left.
//
// Dropping them to match upstream would mean trusting that every executed
// script was produced by this compiler. Bytecode is read from the cache at
// startup, so a hand-edited or corrupt script.dat would reach a handler with
// an unset active player and nil-deref instead of returning a clean script
// error — turning a contained failure into a panic that SEC1-D1's
// recoverPlayer then has to catch. The checks are cheap (a bitmask test) and
// are what the NAI-53-T3 regression guards in modules/world assert against.
// Recorded in docs/PORTING.md rather than silently retained.
func requireProtectedActivePlayer(s *ScriptState, op string) error {
	if err := requireActivePlayer(s, op); err != nil {
		return err
	}
	// Operand-aware, like requireActivePlayer: a `.`-prefixed protected
	// command needs protected access to the SECONDARY player
	// (PtrProtectedActivePlayer2, granted by `.p_finduid`), which is what
	// pre-274 TS checkedHandler(ProtectedActivePlayer, ...) tested via
	// `pointer[state.intOperand]`.
	//
	// The guard accepts the protected bit or the record of its grant
	// (PtrGuardProtected, which see): the bit is taken away where the
	// compiler still counts on protected access.
	protected := PtrProtectedActivePlayer | PtrGuardProtected
	if s.intOperand() != 0 {
		protected = PtrProtectedActivePlayer2 | PtrGuardProtected2
	}
	if s.Pointers&protected == 0 {
		guardRefusals.Add(1)
		return fmt.Errorf("%s: %w", op, ErrScriptNotProtected)
	}
	return nil
}

// checkNotNull mirrors TS NumberNotNull (ScriptValidators.ts:36-41) — rejects
// the script "null number" sentinel -1, accepts every other int. Used by
// handlers wrapping a popInt result with TS check(..., NumberNotNull).
func checkNotNull(v int, op string) error {
	if v == -1 {
		return fmt.Errorf("%s: input number was null(-1)", op)
	}
	return nil
}

// checkGender validates a player gender wire value. Mirrors TS
// GenderValid (ScriptValidators.ts:136) —
// ScriptInputRangeValidator(0, 1, 'Gender'), inclusive range [0, 1].
// 0 = male, 1 = female.
func checkGender(v int, op string) error {
	if v < 0 || v > 1 {
		return fmt.Errorf("%s: gender out of range (%d)", op, v)
	}
	return nil
}

// checkPlayerOpIndex validates a right-click player-menu slot. Mirrors TS
// PlayerOpIndexValid (ScriptValidators.ts:140 @43e02957) —
// ScriptInputRangeValidator(1, 8, 'PlayerOpIndex'), inclusive range [1, 8].
func checkPlayerOpIndex(v int, op string) error {
	if v < 1 || v > 8 {
		return fmt.Errorf("%s: PlayerOpIndex out of range (%d)", op, v)
	}
	return nil
}

// checkPlayerOpState validates a player-menu primary state. Mirrors TS
// PlayerOpStateValid (ScriptValidators.ts:141 @43e02957) —
// ScriptInputRangeValidator(0, 7, 'PlayerOpState'), inclusive range [0, 7].
func checkPlayerOpState(v int, op string) error {
	if v < 0 || v > 7 {
		return fmt.Errorf("%s: PlayerOpState out of range (%d)", op, v)
	}
	return nil
}

// checkLocAngle mirrors TS LocAngleValid (ScriptValidators.ts:106) — a
// ScriptInputRangeValidator over [LocAngle.WEST=0, LocAngle.SOUTH=3].
// Rejects values outside that range.
//
// Note: pkg/entity.Loc.Angle() is mask-bounded to [0,3] by construction
// ((l.CurrentInfo >> 19) & 0x3 at loc.go), so this validator is unreachable
// when fed from the entity layer. Retained for TS-fidelity parity per
// true_to_ts_gate.md — future ActiveLoc producers (e.g. LOC_FIND results
// from external sources) may bypass the bit mask.
func checkLocAngle(v int) error {
	if v < 0 || v > 3 {
		return fmt.Errorf("LocAngle out of range: %d", v)
	}
	return nil
}

// checkLocShape mirrors TS LocShapeValid (ScriptValidators.ts) — a
// ScriptInputRangeValidator over [LocShape.WALL_STRAIGHT=0,
// LocShape.GROUND_DECOR=22]. Rejects values outside that range.
//
// Note: pkg/entity.Loc.Shape() returns (l.CurrentInfo >> 14) & 0x1F which
// covers [0,31] — wider than the LocShape valid range. Caller wraps
// the error with "LOC_SHAPE: %w" so the script abort message names
// the opcode.
func checkLocShape(v int) error {
	if v < 0 || v > 22 {
		return fmt.Errorf("LocShape out of range: %d", v)
	}
	return nil
}

// checkStringNotNull mirrors TS StringNotNull
// (ScriptInputStringNotNullValidator at ScriptValidators.ts:50-55) —
// rejects empty strings, accepts any non-empty string. Used by handlers
// wrapping a popString result with TS check(..., StringNotNull). TS
// error literal: "An input string was null(-1)." — goscape drops the
// "(-1)" suffix since strings have no -1 sentinel (the sentinel is "").
func checkStringNotNull(v, op string) error {
	if v == "" {
		return fmt.Errorf("%s: input string was null", op)
	}
	return nil
}

// checkInvType mirrors TS InvTypeValid (ScriptValidators.ts:122) — a
// ScriptInputConfigTypeValidator over InvType. Both the range check
// (0 <= id < InvType.count) and the registry-present check collapse
// into "s.Configs.InvType(id) != nil" per the Configs interface contract
// at configs.go:7 ("return nil when the type isn't loaded or the id is
// out of range"). State-aware signature diverges from sibling check
// helpers because the bound is runtime-loaded.
func checkInvType(s *ScriptState, id int, op string) error {
	if s.Configs == nil || s.Configs.InvType(id) == nil {
		return fmt.Errorf("%s: no InvType with value (%d) found", op, id)
	}
	return nil
}

// checkSeqType validates a SeqType id is registered in s.Configs.
// Mirrors TS check(id, SeqTypeValid) (ScriptValidators.ts).
func checkSeqType(s *ScriptState, id int, op string) error {
	if s.Configs == nil || s.Configs.SeqType(id) == nil {
		return fmt.Errorf("%s: no SeqType with value (%d) found", op, id)
	}
	return nil
}

// checkIdkType mirrors TS IDKTypeValid (ScriptValidators.ts:124).
// Goscape lowercase "Idk" follows the objtype.IdkType naming convention
// and the sibling checkSeqType (not "checkSEQType") precedent.
func checkIdkType(s *ScriptState, id int, op string) error {
	if s.Configs == nil || s.Configs.IdkType(id) == nil {
		return fmt.Errorf("%s: no IdkType with value (%d) found", op, id)
	}
	return nil
}

// handlePAnimProtect (P_ANIMPROTECT, opcode 2124) sets the active player's
// animProtect flag. While nonzero, the (*Player).PlayAnim reader gate at
// TS Player.ts:1842 suppresses in-engine animation requests (NAI-56).
// Mirrors TS PlayerOps.ts:1171-1172.
func handlePAnimProtect(s *ScriptState) error {
	// `state.activePlayer.animProtect = check(state.popInt(), NumberNotNull)`: the assignment reads the player first.
	if err := requireProtectedActivePlayer(s, "P_ANIMPROTECT"); err != nil {
		return err
	}
	v := s.PopInt()
	if err := checkNotNull(v, "P_ANIMPROTECT"); err != nil {
		return err
	}
	s.activePlayer().SetAnimProtect(v)
	return nil
}

// handleAllowDesign (ALLOWDESIGN, opcode 2000) sets the active player's
// allowDesign flag. Pops one int, rejects -1 via NumberNotNull, and stores
// (v == 1) as a bool. Gate is ActivePlayer (not Protected). Mirrors TS
// PlayerOps.ts:1022-1024. The gate permits `IfPlayerDesign` inbound packets
// (character-design recustomise) — reader path unported, see S7e-D1.
func handleAllowDesign(s *ScriptState) error {
	// `state.activePlayer.allowDesign = check(state.popInt(), NumberNotNull) === 1`: the assignment reads the player first.
	if err := requireActivePlayer(s, "ALLOWDESIGN"); err != nil {
		return err
	}
	v := s.PopInt()
	if err := checkNotNull(v, "ALLOWDESIGN"); err != nil {
		return err
	}
	s.activePlayer().SetAllowDesign(v == 1)
	return nil
}

// handleBuildAppearance (BUILDAPPEARANCE, opcode 2010) validates the popped
// InvType id and stages an appearance refresh on the active player. Mirrors
// TS PlayerOps.ts:202-204. Gate is ActivePlayer (not Protected). Validator
// mirrors TS InvTypeValid. The setter writes both Player.appearanceInv and
// flags MaskAppearance — MaskAppearance is consumed by tick.go:325-335 which
// regenerates the appearance buffer. NAI-21 Bundle 1 closed S7c-D1:
// generateAppearance now honors p.appearanceInv.
func handleBuildAppearance(s *ScriptState) error {
	// `state.activePlayer.buildAppearance(check(state.popInt(), InvTypeValid).id)`: the player is read first.
	if err := requireActivePlayer(s, "BUILDAPPEARANCE"); err != nil {
		return err
	}
	id := s.PopInt()
	if err := checkInvType(s, id, "BUILDAPPEARANCE"); err != nil {
		return err
	}
	s.activePlayer().SetAppearanceInv(id)
	return nil
}

// handleSetIdKit (SETIDKIT, opcode 2116) sets one body-part slot on the
// active player's appearance. Pops (idkit int, color int) from the stack.
// Validates idkit via Configs.IdkType; writes body[slot] and
// colors[colorSlot] (slot adjusted for gender). Script must call
// BUILDAPPEARANCE separately to trigger the appearance rebuild.
// Mirrors TS PlayerOps.ts:1066-1106.
func handleSetIdKit(s *ScriptState) error {
	color := s.PopInt()
	idkit := s.PopInt()
	if err := checkIdkType(s, idkit, "SETIDKIT"); err != nil {
		return err
	}
	idk := s.Configs.IdkType(idkit)
	if err := requireActivePlayer(s, "SETIDKIT"); err != nil {
		return err
	}
	gender := s.activePlayer().Gender()
	slot := idk.Type
	if gender == 1 {
		slot -= 7
	}
	// DELIBERATE DIFFERENCE (idk-past-array): a kit of the other gender
	// lands on slot 7..13 (a female kit on a male) or -7..-1 (the reverse).
	// TS assigns `body[slot]` all the same: the array grows, or gains a
	// property, and nothing reads either. goscape's body is a fixed [7] and
	// the assignment would panic; it is dropped.
	if slot >= 0 && slot < playerBodyLength {
		s.activePlayer().SetBodyPart(slot, idkit)
	}
	if cs := idkColorSlot(slot); cs >= 0 {
		s.activePlayer().SetColorPart(cs, color)
	}
	return nil
}

// idkColorSlot maps the gender-adjusted body-part type (0-6) to the
// colors array index. Returns -1 when no color write is needed (type=4,
// hands/skin — set via SETIDKCOLOUR instead).
// Mirrors TS PlayerOps.ts:1082-1103 color-slot mapping.
func idkColorSlot(t int) int {
	switch t {
	case 0, 1:
		return 0 // hair / jaw
	case 2, 3:
		return 1 // torso / arms
	case 5:
		return 2 // legs
	case 6:
		return 3 // feet
	default:
		return -1 // type=4 (hands/skin): no color write
	}
}

// -- Stat read ops -------------------------------------------------------

// handleStat pushes the active player's current (boosted/drained) level
// for the popped stat id.
func handleStat(s *ScriptState) error {
	id := s.PopInt()
	if err := checkStatID(id, "STAT"); err != nil {
		return err
	}
	if err := requireActivePlayer(s, "STAT"); err != nil {
		return err
	}
	s.PushInt(s.activePlayer().Stat(id))
	return nil
}

// handleStatBase pushes the player's base level for the popped stat id.
func handleStatBase(s *ScriptState) error {
	id := s.PopInt()
	if err := checkStatID(id, "STAT_BASE"); err != nil {
		return err
	}
	if err := requireActivePlayer(s, "STAT_BASE"); err != nil {
		return err
	}
	s.PushInt(s.activePlayer().StatBase(id))
	return nil
}

// handleStatTotal implements STAT_TOTAL (restored in 254). Sums ALL of the
// player's base levels (NOT current levels) and pushes the total; no pops.
// TS PlayerOps.ts:493-500 @43e02957 — checkedHandler(ActivePlayer), loops
// over state.activePlayer.baseLevels.
func handleStatTotal(s *ScriptState) error {
	total := 0
	for id := range NumStats {
		if err := requireActivePlayer(s, "STAT_TOTAL"); err != nil {
			return err
		}
		total += s.activePlayer().StatBase(id)
	}
	s.PushInt(total)
	return nil
}

// -- Stat mutation ops ---------------------------------------------------
//
// TS `popInts(3)` fills [stat, constant, percent] top-down: the stack
// top is `percent`, middle is `constant`, bottom is `stat`. We mirror
// that pop order exactly.

// handleStatAdd implements STAT_ADD.
// TS formula (PlayerOps.ts:501-519):
//
//	added = current + ((constant + (base*percent)/100) | 0)
//	levels[stat] = min(added, 255)
//
// Tail (TS PlayerOps.ts:513-515): when stat == HITPOINTS and the
// post-update HP meets or exceeds base, the heroPoints contributor
// ledger is cleared. NAI-120 Bundle 2D follow-up.
func handleStatAdd(s *ScriptState) error {
	percent := s.PopInt()
	constant := s.PopInt()
	id := s.PopInt()
	// TS pops all three, then checks them in source order — stat,
	// constant, percent (PlayerOps.ts @1d25566c: `check(stat,
	// PlayerStatValid); check(constant, NumberNotNull); check(percent,
	// NumberNotNull);`). With two bad operands the order decides which
	// error the script gets; goscape checked them in pop order.
	if err := checkStatID(id, "STAT_ADD"); err != nil {
		return err
	}
	if err := checkNotNull(constant, "STAT_ADD"); err != nil {
		return err
	}
	if err := checkNotNull(percent, "STAT_ADD"); err != nil {
		return err
	}
	if err := requireActivePlayer(s, "STAT_ADD"); err != nil {
		return err
	}
	base := s.activePlayer().StatBase(id)
	cur := s.activePlayer().Stat(id)
	unclamped := cur + statDelta(constant, base, percent)
	added := min(unclamped, 255)
	s.activePlayer().SetCurLevel(id, added)
	// TS PlayerOps.ts:513-515 — when STAT_ADD targets HITPOINTS and the
	// post-update HP meets or exceeds base, clear the heroPoints ledger.
	// Predicate matches TS exactly (>= comparison, stat-gate). NAI-120
	// Bundle 2D follow-up.
	if id == objtype.PlayerStatHitpoints && s.activePlayer().Stat(objtype.PlayerStatHitpoints) >= s.activePlayer().StatBase(objtype.PlayerStatHitpoints) {
		s.activePlayer().HeroPointsClear()
	}
	// TS PlayerOps.ts:516-518 — fire [changestat,<skill>] when the
	// PRE-CLAMP `added` differs from the prior current level. The
	// pre-clamp predicate means a 255-capped boost still fires if the
	// unclamped value differs.
	if unclamped != cur {
		s.activePlayer().ChangeStat(id)
	}
	return nil
}

// handleStatSub implements STAT_SUB.
// TS formula (PlayerOps.ts:521-536):
//
//	subbed = current - ((constant + (base*percent)/100) | 0)
//	levels[stat] = max(subbed, 0)
func handleStatSub(s *ScriptState) error {
	percent := s.PopInt()
	constant := s.PopInt()
	id := s.PopInt()
	// TS pops all three, then checks them in source order — stat,
	// constant, percent (PlayerOps.ts @1d25566c: `check(stat,
	// PlayerStatValid); check(constant, NumberNotNull); check(percent,
	// NumberNotNull);`). With two bad operands the order decides which
	// error the script gets; goscape checked them in pop order.
	if err := checkStatID(id, "STAT_SUB"); err != nil {
		return err
	}
	if err := checkNotNull(constant, "STAT_SUB"); err != nil {
		return err
	}
	if err := checkNotNull(percent, "STAT_SUB"); err != nil {
		return err
	}
	if err := requireActivePlayer(s, "STAT_SUB"); err != nil {
		return err
	}
	base := s.activePlayer().StatBase(id)
	cur := s.activePlayer().Stat(id)
	unclamped := cur - statDelta(constant, base, percent)
	subbed := max(unclamped, 0)
	s.activePlayer().SetCurLevel(id, subbed)
	// TS PlayerOps.ts:534-536 — pre-clamp predicate.
	if unclamped != cur {
		s.activePlayer().ChangeStat(id)
	}
	return nil
}

// handleStatBoost implements STAT_BOOST.
// TS formula (PlayerOps.ts:538-558):
//
//	boost = (constant + (base*percent)/100) | 0
//	boosted = max(min(current + boost, base + boost), current)
//	levels[stat] = min(boosted, 255)
//
// The max(..., current) clamp means a boost never lowers the stat —
// useful when the stat is already boosted above base + boost.
//
// Tail (TS PlayerOps.ts:552-554): when stat == HITPOINTS and the
// post-update HP meets or exceeds base, the heroPoints contributor
// ledger is cleared. NAI-120 Bundle 2D follow-up.
func handleStatBoost(s *ScriptState) error {
	percent := s.PopInt()
	constant := s.PopInt()
	id := s.PopInt()
	// TS pops all three, then checks them in source order — stat,
	// constant, percent (PlayerOps.ts @1d25566c: `check(stat,
	// PlayerStatValid); check(constant, NumberNotNull); check(percent,
	// NumberNotNull);`). With two bad operands the order decides which
	// error the script gets; goscape checked them in pop order.
	if err := checkStatID(id, "STAT_BOOST"); err != nil {
		return err
	}
	if err := checkNotNull(constant, "STAT_BOOST"); err != nil {
		return err
	}
	if err := checkNotNull(percent, "STAT_BOOST"); err != nil {
		return err
	}
	if err := requireActivePlayer(s, "STAT_BOOST"); err != nil {
		return err
	}
	base := s.activePlayer().StatBase(id)
	cur := s.activePlayer().Stat(id)
	boost := statDelta(constant, base, percent)
	boosted := cur + boost
	if ceiling := base + boost; boosted > ceiling {
		boosted = ceiling
	}
	if boosted < cur {
		boosted = cur
	}
	// `boosted` here matches TS PlayerOps.ts:550 boosted (pre-`min(..., 255)`).
	// The subsequent 255-clamp matches TS line 551
	// `player.levels[stat] = Math.min(boosted, 255)`; the predicate at TS
	// line 555 reads the unclamped `boosted`.
	unclamped := boosted
	if boosted > 255 {
		boosted = 255
	}
	s.activePlayer().SetCurLevel(id, boosted)
	// TS PlayerOps.ts:552-554 — same HP-full clear tail as STAT_ADD.
	// NAI-120 Bundle 2D follow-up.
	if id == objtype.PlayerStatHitpoints && s.activePlayer().Stat(objtype.PlayerStatHitpoints) >= s.activePlayer().StatBase(objtype.PlayerStatHitpoints) {
		s.activePlayer().HeroPointsClear()
	}
	// TS PlayerOps.ts:555-557 — pre-clamp predicate (`if (boosted !== current)`).
	if unclamped != cur {
		s.activePlayer().ChangeStat(id)
	}
	return nil
}

// handleStatDrain implements STAT_DRAIN. Unlike STAT_SUB, the percent
// is applied to the CURRENT level (not base).
//
// TS formula (PlayerOps.ts:560-575):
//
//	subbed = current - ((constant + (current*percent)/100) | 0)
//	levels[stat] = max(subbed, 0)
func handleStatDrain(s *ScriptState) error {
	percent := s.PopInt()
	constant := s.PopInt()
	id := s.PopInt()
	// TS pops all three, then checks them in source order — stat,
	// constant, percent (PlayerOps.ts @1d25566c: `check(stat,
	// PlayerStatValid); check(constant, NumberNotNull); check(percent,
	// NumberNotNull);`). With two bad operands the order decides which
	// error the script gets; goscape checked them in pop order.
	if err := checkStatID(id, "STAT_DRAIN"); err != nil {
		return err
	}
	if err := checkNotNull(constant, "STAT_DRAIN"); err != nil {
		return err
	}
	if err := checkNotNull(percent, "STAT_DRAIN"); err != nil {
		return err
	}
	if err := requireActivePlayer(s, "STAT_DRAIN"); err != nil {
		return err
	}
	cur := s.activePlayer().Stat(id)
	unclamped := cur - statDelta(constant, cur, percent)
	subbed := max(unclamped, 0)
	s.activePlayer().SetCurLevel(id, subbed)
	// TS PlayerOps.ts:572-574 — pre-clamp predicate.
	if unclamped != cur {
		s.activePlayer().ChangeStat(id)
	}
	return nil
}

// handleStatHeal implements STAT_HEAL.
// TS formula (PlayerOps.ts:596-616):
//
//	healed = current + ((constant + (base*percent)/100) | 0)
//	levels[stat] = max(min(healed, base), current)
//
// The max(..., current) clamp means healing never drops the stat below
// its current (boosted) value; min(..., base) caps at base.
//
// Tail (TS PlayerOps.ts:609-611): when stat == HITPOINTS and the
// post-update HP meets or exceeds base, the heroPoints contributor
// ledger is cleared. NAI-120 Bundle 2D follow-up.
func handleStatHeal(s *ScriptState) error {
	percent := s.PopInt()
	constant := s.PopInt()
	id := s.PopInt()
	// TS pops all three, then checks them in source order — stat,
	// constant, percent (PlayerOps.ts @1d25566c: `check(stat,
	// PlayerStatValid); check(constant, NumberNotNull); check(percent,
	// NumberNotNull);`). With two bad operands the order decides which
	// error the script gets; goscape checked them in pop order.
	if err := checkStatID(id, "STAT_HEAL"); err != nil {
		return err
	}
	if err := checkNotNull(constant, "STAT_HEAL"); err != nil {
		return err
	}
	if err := checkNotNull(percent, "STAT_HEAL"); err != nil {
		return err
	}
	if err := requireActivePlayer(s, "STAT_HEAL"); err != nil {
		return err
	}
	base := s.activePlayer().StatBase(id)
	cur := s.activePlayer().Stat(id)
	unclamped := cur + statDelta(constant, base, percent)
	healed := min(unclamped, base)
	if healed < cur {
		healed = cur
	}
	s.activePlayer().SetCurLevel(id, healed)
	// TS PlayerOps.ts:609-611 — same HP-full clear tail as STAT_ADD / STAT_BOOST.
	// NAI-120 Bundle 2D follow-up.
	if id == objtype.PlayerStatHitpoints && s.activePlayer().Stat(objtype.PlayerStatHitpoints) >= s.activePlayer().StatBase(objtype.PlayerStatHitpoints) {
		s.activePlayer().HeroPointsClear()
	}
	// TS PlayerOps.ts:613-615 — pre-clamp predicate (`if (healed !== current)`).
	// `healed` in TS at the predicate read is the raw `cur + (constant +
	// (base*percent)/100)` BEFORE both the min(base) cap and max(cur) floor.
	if unclamped != cur {
		s.activePlayer().ChangeStat(id)
	}
	return nil
}

// handleStatAdvance implements STAT_ADVANCE. TS pops (stat, xp); stack
// top is xp. Forwards to Self.AddXP with allowMulti=true, mirroring TS
// PlayerOps.ts:765 (`state.activePlayer.addXp(stat, xp)` — addXp's
// allowMulti defaults to true), so the node_xp_rate multiplier is applied
// (M7).
//
// TS asymmetry: STAT_ADVANCE wraps stat with NumberNotNull (not
// PlayerStatValid like sibling stat ops); both stat and xp get NumberNotNull
// (PlayerOps.ts:762-763), then it forwards stat straight to addXp. L16: TS
// does NOT bound stat to [0, NumStats) here — an out-of-range stat reaches
// addXp, where the TypedArray write is silently ignored (no-op, script
// continues). goscape mirrors this exactly: AddXP bounds-guards internally
// (player_script.go statBounds → return), so we drop the prior checkStatID
// guard that aborted the script where TS does not.
func handleStatAdvance(s *ScriptState) error {
	// `const [stat, xp] = state.popInts(2)`: both are popped before either
	// is validated, the stat first.
	xp := s.PopInt()
	id := s.PopInt()
	if err := checkNotNull(id, "STAT_ADVANCE"); err != nil {
		return err
	}
	if err := checkNotNull(xp, "STAT_ADVANCE"); err != nil {
		return err
	}
	if err := requireActivePlayer(s, "STAT_ADVANCE"); err != nil {
		return err
	}
	// Player.addXp throws on a negative amount (Player.ts:1819-1823
	// @1d25566c), which aborts the script; goscape's AddXP ignores one.
	if xp < 0 {
		return fmt.Errorf("STAT_ADVANCE: Invalid xp parameter for addXp call: Stat was: %d, Exp was: %d", id, xp)
	}
	s.activePlayer().AddXP(id, xp, true)
	return nil
}

// statRandomThreshold computes the STAT_RANDOM success threshold per TS
// PlayerOps.ts:583-586 @4c95f87e:
//
//	clampedLevel = min(level, 99)
//	value = floor(low*(99-clampedLevel)/98) + floor(high*(clampedLevel-1)/98) + 1
//
// math.Floor is retained for the OOB-stat level=0 regime (the
// (level-1) numerator is still negative there; JS Math.floor rounds
// toward -∞ where Go int division truncates toward zero).
//
// The function is pure on (low, high, level) — no Player or random
// dependencies — so the formula can be pinned directly without rand-seed
// gymnastics.
func statRandomThreshold(low, high, level int) int {
	clamped := min(level, 99)
	return int(math.Floor(float64(low)*float64(99-clamped)/98)) +
		int(math.Floor(float64(high)*float64(clamped-1)/98)) + 1
}

// handleStatRandom implements STAT_RANDOM. TS uses JavaRandom's next
// double * 256; we use math/rand/v2.IntN(256) — close enough for
// smoke-testing script flow but *not* bit-identical at the RNG level.
//
// TS formula (PlayerOps.ts:583-586 @4c95f87e):
//
//	clampedLevel = min(level, 99)
//	value = floor(low*(99-clampedLevel)/98) + floor(high*(clampedLevel-1)/98) + 1
//	chance = floor(random * 256)          // [0, 255]
//	pushInt(value > chance ? 1 : 0)
//
// TS does NOT gate the op on a checkStatID-style abort: it indexes
// `player.stats[id]` directly. An out-of-range id yields undefined →
// NaN propagation → value=NaN → `value > chance` is false → pushes 0.
// Goscape's pre-fix `checkStatID` aborted the whole script with
// "STAT_RANDOM: stat id out of range" instead. Remove the abort; rely
// on (*Player).Stat returning 0 for OOB ids (player_script.go:687) so
// the formula evaluates safely. The residual delta (Go pushes 0 or 1
// based on `chance` vs the NaN-derived value=−98 with level=0 low=10
// high=10; TS pushes 0 deterministically via NaN) is left as
// documented behaviour — the audit row is explicit that the gate is
// the bug, not the NaN propagation tail.
//
// probability tuning TBD — revisit once we have authentic RNG seeds.
func handleStatRandom(s *ScriptState) error {
	high := s.PopInt()
	low := s.PopInt()
	id := s.PopInt()
	if err := requireActivePlayer(s, "STAT_RANDOM"); err != nil {
		return err
	}
	level := s.activePlayer().Stat(id)
	value := statRandomThreshold(low, high, level)
	chance := random.IntN(256)
	if value > chance {
		s.PushInt(1)
	} else {
		s.PushInt(0)
	}
	return nil
}

// -- Coord / facing / teleport ops --------------------------------------

// handleCoord pushes the player's packed coord.
func handleCoord(s *ScriptState) error {
	if err := requireActivePlayer(s, "COORD"); err != nil {
		return err
	}
	s.PushInt(s.activePlayer().CoordPacked())
	return nil
}

// handleDisplayName (DISPLAYNAME, opcode 2022) pushes the active
// player's display name. Mirrors TS PlayerOps.ts:235-237.
//
// Pointer gate: require active_player (TS ScriptOpcodePointers.ts
// :95-98 require: ['active_player']).
func handleDisplayName(s *ScriptState) error {
	if err := requireActivePlayer(s, "DISPLAYNAME"); err != nil {
		return err
	}
	s.PushString(s.activePlayer().DisplayName())
	return nil
}

// handleFaceSquare pops a packed coord and calls Self.FaceSquare(x, z).
// The level component of the packed coord is ignored — facing is always
// on the player's current level. CoordValid (TS PlayerOps.ts:240,
// ScriptValidators.ts:109) rejects packed coords outside [0, 2^31-1].
func handleFaceSquare(s *ScriptState) error {
	_, x, z, err := checkCoord(s.PopInt(), "FACESQUARE")
	if err != nil {
		return err
	}
	if err := requireActivePlayer(s, "FACESQUARE"); err != nil {
		return err
	}
	s.activePlayer().FaceSquare(x, z)
	return nil
}

// handlePTeleport pops a packed coord and calls Self.Teleport(x, z, level).
// CoordValid (TS PlayerOps.ts:448, ScriptValidators.ts:109) rejects
// packed coords outside [0, 2^31-1].
func handlePTeleport(s *ScriptState) error {
	argCoord := s.PopInt()
	level, x, z, err := checkCoord(argCoord, "P_TELEPORT")
	if err != nil {
		return err
	}

	if err := requireProtectedActivePlayer(s, "P_TELEPORT"); err != nil {
		return err
	}

	if s.NodeDebug && s.Log != nil {
		var (
			scriptName string
			selfCoord  int
			selfName   string
		)
		if s.Script != nil {
			scriptName = s.Script.Name
		}
		if s.Self != nil {
			selfCoord = s.activePlayer().CoordPacked()
			selfName = s.activePlayer().Username()
		}
		applog.Trace(s.Log, "p_teleport",
			"script_name", scriptName,
			"script_pc", s.PC,
			"self_username", selfName,
			"self_coord_pre", selfCoord,
			"arg_coord", argCoord,
			"arg_x", x,
			"arg_z", z,
			"arg_level", level,
		)
	}

	s.activePlayer().Teleport(x, z, level)
	return nil
}

// handlePTeleJump pops a packed coord and calls Self.TeleJump(x, z, level).
// CoordValid (TS PlayerOps.ts:440, ScriptValidators.ts:109) rejects
// packed coords outside [0, 2^31-1].
func handlePTeleJump(s *ScriptState) error {
	level, x, z, err := checkCoord(s.PopInt(), "P_TELEJUMP")
	if err != nil {
		return err
	}
	if err := requireProtectedActivePlayer(s, "P_TELEJUMP"); err != nil {
		return err
	}
	s.activePlayer().TeleJump(x, z, level)
	return nil
}

// handlePExactMove implements OpPExactMove (TS P_EXACTMOVE at
// PlayerOps.ts:881-890). Pops 5 ints, validates two packed coords,
// clears the map-flag, then calls ExactMove with horizontal coords only
// (TS-faithful: the unpacked `level` component is discarded —
// NAI-160-D-EXACTMOVE-COORDLEVEL-IGNORE per spec §3).
//
// Pop order: TS `state.popInts(5)` destructures
// [start, end, startCycle, endCycle, direction] from push order;
// direction is top-of-stack. Goscape pops top-first: dir → endCycle →
// startCycle → endPacked → startPacked. Critical per
// handler_pop_order_test_masking.md. NAI-160 T4.
func handlePExactMove(s *ScriptState) error {
	direction := s.PopInt()
	endCycle := s.PopInt()
	startCycle := s.PopInt()
	endPacked := s.PopInt()
	startPacked := s.PopInt()
	_, sX, sZ, err := checkCoord(startPacked, "P_EXACTMOVE")
	if err != nil {
		return err
	}
	_, eX, eZ, err := checkCoord(endPacked, "P_EXACTMOVE")
	if err != nil {
		return err
	}
	if err := requireProtectedActivePlayer(s, "P_EXACTMOVE"); err != nil {
		return err
	}
	s.activePlayer().UnsetMapFlag()
	s.activePlayer().ExactMove(sX, sZ, eX, eZ, startCycle, endCycle, direction)
	return nil
}

// handlePWalk implements P_WALK (opcode 2090). Pops a packed coord,
// validates via CoordValid, and queues a path from the player's current
// position to (destX, destZ). The coord's level component is validated
// but not used — TS uses player.level for the pathfinder call
// (PlayerOps.ts:455-460). Gate: ProtectedActivePlayer.
func handlePWalk(s *ScriptState) error {
	packed := s.PopInt()
	_, destX, destZ, err := checkCoord(packed, "P_WALK")
	if err != nil {
		return err
	}
	if err := requireProtectedActivePlayer(s, "P_WALK"); err != nil {
		return err
	}
	s.activePlayer().Walk(destX, destZ)
	return nil
}

// handlePRun implements P_RUN (opcode 2130). Pops the run-mode int and
// writes it to the player's run field, then mirrors it to the
// cache-resolved run-mode varp id (`RunVarpID()`, the config with
// `ClientCode==7`). Mirrors TS PlayerOps.ts:1204-1209 line-for-line.
//
// Two-step (field write + varp mirror) is intentional per
// ts_helper_method_bundles memory; TS itself flags the duplication
// with `// todo: better way to sync engine varp` (PlayerOps.ts:1207).
// Gate: ProtectedActivePlayer (TS checkedHandler).
//
// NAI-117 T1.
// handlePTempRun (P_TEMPRUN, opcode 2088) raises the one-tick temporary run
// flag. Mirrors TS PlayerOps.ts:1276-1278 @1d25566c:
//
//	[ScriptOpcode.P_TEMPRUN]: state => {
//	    state.activePlayer.tempRun = 1;
//	},
//
// RuneScript signature `[command,p_temprun]` — no arguments, no return
// (Content engine.rs2 @2b62ae68d).
func handlePTempRun(s *ScriptState) error {
	if err := requireProtectedActivePlayer(s, "P_TEMPRUN"); err != nil {
		return err
	}
	s.activePlayer().SetTempRun(1)
	return nil
}

// handlePTransmogrify (P_TRANSMOGRIFY, opcode 2092) transforms the player into
// an npc for appearance purposes. Mirrors TS PlayerOps.ts:2466-2473 @1d25566c:
//
//	const id = state.popInt();
//	if (id < -1 || id >= NpcType.count) {
//	    throw new Error('Invalid npc.');
//	}
//	state.activePlayer.npcId = id;
//
// The gate is a raw bounds check against NpcType.count, NOT the NpcTypeValid
// validator — and it deliberately admits -1, the "stop transmogrifying"
// sentinel. goscape's npc registry is dense (LoadNPCTypes allocates one
// NpcType per id in [0, count)), so `Configs.NpcType(id) == nil` is exactly
// `id >= count` for id >= 0.
//
// RuneScript signature `[command,p_transmogrify](npc $npc)` (Content
// engine.rs2 @2b62ae68d, promoted out of the commented-out block).
func handlePTransmogrify(s *ScriptState) error {
	id := s.PopInt()
	if id < -1 {
		return fmt.Errorf("P_TRANSMOGRIFY: Invalid npc.")
	}
	if id != -1 && (s.Configs == nil || s.Configs.NpcType(id) == nil) {
		return fmt.Errorf("P_TRANSMOGRIFY: Invalid npc.")
	}
	if err := requireProtectedActivePlayer(s, "P_TRANSMOGRIFY"); err != nil {
		return err
	}
	s.activePlayer().SetNpcID(id)
	return nil
}

func handlePRun(s *ScriptState) error {
	// `state.activePlayer.run = state.popInt()`: the assignment reads the player first.
	if err := requireProtectedActivePlayer(s, "P_RUN"); err != nil {
		return err
	}
	v := s.PopInt()
	s.activePlayer().SetRun(v)
	varpID := s.activePlayer().RunVarpID()
	if s.NodeDebug && s.Log != nil {
		var (
			scriptName string
			tick       int
			varpPre    int32
		)
		if s.Script != nil {
			scriptName = s.Script.Name
		}
		if s.World != nil {
			tick = s.World.CurrentTick()
		}
		varpPre = s.activePlayer().Varp(varpID)
		applog.Trace(s.Log, "nai138.p_run",
			"script_name", scriptName,
			"script_pc", s.PC,
			"tick", tick,
			"value", v,
			"varp_id", varpID,
			"varp_pre", varpPre,
		)
	}
	// todo: better way to sync engine varp (mirrored from TS PlayerOps.ts:1207)
	s.activePlayer().SetVarp(varpID, int32(v))
	return nil
}

// handleRunEnergy implements RUNENERGY (opcode 2125). Pushes the active
// player's current run-energy as an int (range [0, 10000]). Mirrors TS
// PlayerOps.ts:1175-1178. Gate: ActivePlayer (no Protected requirement).
//
// NAI-117 T2.
func handleRunEnergy(s *ScriptState) error {
	if err := requireActivePlayer(s, "RUNENERGY"); err != nil {
		return err
	}
	s.PushInt(s.activePlayer().RunEnergy())
	return nil
}

// -- Animation ops -------------------------------------------------------

// handleAnim implements ANIM. TS pops (seq, delay); stack top is delay.
func handleAnim(s *ScriptState) error {
	delay := s.PopInt()
	seq := s.PopInt()
	if err := requireActivePlayer(s, "ANIM"); err != nil {
		return err
	}
	s.activePlayer().PlayAnim(seq, delay)
	return nil
}

// handleSpotAnimPl implements SPOTANIM_PL. TS pops three ints; stack
// top is delay, then height, then spotanim id at bottom. TS wraps only
// delay with NumberNotNull (PlayerOps.ts:589); height and spotanim are
// raw popInts.
func handleSpotAnimPl(s *ScriptState) error {
	delay := s.PopInt()
	if err := checkNotNull(delay, "SPOTANIM_PL"); err != nil {
		return err
	}
	height := s.PopInt()
	spotanim := s.PopInt()
	if err := requireActivePlayer(s, "SPOTANIM_PL"); err != nil {
		return err
	}
	s.activePlayer().PlaySpotAnim(spotanim, height, delay)
	return nil
}

// handleReadyAnim implements READYANIM (the BAS_READYANIM name reverted at 2e3bcf43) —
// pops a seq id, stores as the player's idle/stand animation.
// Mirrors TS PlayerOps.ts:935-937 (check(state.popInt(), SeqTypeValid).id).
func handleReadyAnim(s *ScriptState) error {
	// `state.activePlayer.readyanim = check(state.popInt(), SeqTypeValid).id`: the assignment reads the player first.
	if err := requireActivePlayer(s, "READYANIM"); err != nil {
		return err
	}
	seq := s.PopInt()
	if err := checkSeqType(s, seq, "READYANIM"); err != nil {
		return err
	}
	s.activePlayer().SetReadyAnim(seq)
	return nil
}

// handleTurnAnim implements TURNANIM (the BAS_TURNONSPOT name reverted at 2e3bcf43).
// Mirrors TS PlayerOps.ts:939-941 (check(state.popInt(), SeqTypeValid).id).
func handleTurnAnim(s *ScriptState) error {
	// `state.activePlayer.turnanim = check(state.popInt(), SeqTypeValid).id`: the assignment reads the player first.
	if err := requireActivePlayer(s, "TURNANIM"); err != nil {
		return err
	}
	seq := s.PopInt()
	if err := checkSeqType(s, seq, "TURNANIM"); err != nil {
		return err
	}
	s.activePlayer().SetTurnAnim(seq)
	return nil
}

// handleWalkAnim implements WALKANIM (the BAS_WALK_F name reverted at 2e3bcf43).
// Mirrors TS PlayerOps.ts:943-945 (check(state.popInt(), SeqTypeValid).id).
func handleWalkAnim(s *ScriptState) error {
	// `state.activePlayer.walkanim = check(state.popInt(), SeqTypeValid).id`: the assignment reads the player first.
	if err := requireActivePlayer(s, "WALKANIM"); err != nil {
		return err
	}
	seq := s.PopInt()
	if err := checkSeqType(s, seq, "WALKANIM"); err != nil {
		return err
	}
	s.activePlayer().SetWalkAnim(seq)
	return nil
}

// handleWalkAnimB implements WALKANIM_B (the BAS_WALK_B name reverted at 2e3bcf43).
// Mirrors TS PlayerOps.ts:947-949 (check(state.popInt(), SeqTypeValid).id).
func handleWalkAnimB(s *ScriptState) error {
	// `state.activePlayer.walkanim_b = check(state.popInt(), SeqTypeValid).id`: the assignment reads the player first.
	if err := requireActivePlayer(s, "WALKANIM_B"); err != nil {
		return err
	}
	seq := s.PopInt()
	if err := checkSeqType(s, seq, "WALKANIM_B"); err != nil {
		return err
	}
	s.activePlayer().SetWalkAnimB(seq)
	return nil
}

// handleWalkAnimL implements WALKANIM_L (the BAS_WALK_L name reverted at 2e3bcf43).
// Mirrors TS PlayerOps.ts:951-953 (check(state.popInt(), SeqTypeValid).id).
func handleWalkAnimL(s *ScriptState) error {
	// `state.activePlayer.walkanim_l = check(state.popInt(), SeqTypeValid).id`: the assignment reads the player first.
	if err := requireActivePlayer(s, "WALKANIM_L"); err != nil {
		return err
	}
	seq := s.PopInt()
	if err := checkSeqType(s, seq, "WALKANIM_L"); err != nil {
		return err
	}
	s.activePlayer().SetWalkAnimL(seq)
	return nil
}

// handleWalkAnimR implements WALKANIM_R (the BAS_WALK_R name reverted at 2e3bcf43).
// Mirrors TS PlayerOps.ts:955-957 (check(state.popInt(), SeqTypeValid).id).
func handleWalkAnimR(s *ScriptState) error {
	// `state.activePlayer.walkanim_r = check(state.popInt(), SeqTypeValid).id`: the assignment reads the player first.
	if err := requireActivePlayer(s, "WALKANIM_R"); err != nil {
		return err
	}
	seq := s.PopInt()
	if err := checkSeqType(s, seq, "WALKANIM_R"); err != nil {
		return err
	}
	s.activePlayer().SetWalkAnimR(seq)
	return nil
}

// handleRunAnim implements RUNANIM (the BAS_RUNNING name reverted at 2e3bcf43).
// Mirrors TS PlayerOps.ts:959-966 — -1 is a clear-sentinel that bypasses
// SeqTypeValid; any other id is validated against SeqTypeValid before storing.
func handleRunAnim(s *ScriptState) error {
	// `const seq = state.popInt()`, then either branch assigns to
	// `state.activePlayer.runanim` — which reads the player before the
	// right-hand side validates the seq.
	seq := s.PopInt()
	if err := requireActivePlayer(s, "RUNANIM"); err != nil {
		return err
	}
	if seq == -1 {
		s.activePlayer().SetRunAnim(-1)
		return nil
	}
	if err := checkSeqType(s, seq, "RUNANIM"); err != nil {
		return err
	}
	s.activePlayer().SetRunAnim(seq)
	return nil
}

// handleWalkTrigger (WALKTRIGGER, opcode 2095) sets the active player's
// queued walktrigger script id. Pops one int. Mirrors TS PlayerOps.ts:1035-1037.
// Consumed by (*Player).processWalktrigger on the next interaction tick.
func handleWalkTrigger(s *ScriptState) error {
	if err := requireActivePlayer(s, "WALKTRIGGER"); err != nil {
		return err
	}
	s.activePlayer().SetWalkTrigger(s.PopInt())
	return nil
}

// handleGetWalkTrigger (GETWALKTRIGGER, opcode 2118) pushes the active
// player's current walktrigger script id. Returns -1 when unset.
// Mirrors TS PlayerOps.ts:1039-1042.
func handleGetWalkTrigger(s *ScriptState) error {
	if err := requireActivePlayer(s, "GETWALKTRIGGER"); err != nil {
		return err
	}
	s.PushInt(s.activePlayer().WalkTrigger())
	return nil
}

// S5h: action-clear.

func handlePStopAction(s *ScriptState) error {
	if err := requireProtectedActivePlayer(s, "P_STOPACTION"); err != nil {
		return err
	}
	s.activePlayer().StopAction()
	return nil
}

func handlePClearPendingAction(s *ScriptState) error {
	if err := requireProtectedActivePlayer(s, "P_CLEARPENDINGACTION"); err != nil {
		return err
	}
	s.activePlayer().ClearPendingAction()
	return nil
}

// handleSessionLog ports TS PlayerOps.ts:1184-1189 (SESSION_LOG opcode).
// Pops eventType (with TS +2 offset — script-content domain collapses
// the engine-only ENGINE/WEALTH values out, leaving 0=MODERATOR and
// 1=ADVENTURE for content authors) and event string, then dispatches
// to ActivePlayer.AddSessionLog. NAI-74.
func handleSessionLog(s *ScriptState) error {
	eventType := s.PopInt() + 2
	event := s.PopString()
	if err := requireActivePlayer(s, "SESSION_LOG"); err != nil {
		return err
	}
	s.activePlayer().AddSessionLog(eventType, event)
	return nil
}

// handlePLogout (P_LOGOUT, opcode 2077) flags the active player for
// logout processing. The tick loop's processLogouts pass tears the
// session down at the next boundary. Mirrors TS PlayerOps.ts:622-624.
func handlePLogout(s *ScriptState) error {
	if err := requireProtectedActivePlayer(s, "P_LOGOUT"); err != nil {
		return err
	}
	s.activePlayer().RequestLogout()
	return nil
}

// handlePApRange pops the approach range (in tiles) and sets it on
// the active player along with apRangeCalled=true. Called from APLOC
// trigger scripts to extend the approach-distance at which the trigger
// re-fires. Matches TS PlayerOps.ts:352-355.
//
// TS wraps with NumberNotNull (PlayerOps.ts:353); -1 is rejected.
// Other negatives functionally disable the trigger (inApproachDistance
// returns false for apRange<=0) but TS accepts them — scripts passing
// negative are misconfigured, not a security concern.
func handlePApRange(s *ScriptState) error {
	// `state.activePlayer.apRange = check(state.popInt(), NumberNotNull)`: the assignment reads the player first.
	if err := requireProtectedActivePlayer(s, "P_APRANGE"); err != nil {
		return err
	}
	n := s.PopInt()
	if err := checkNotNull(n, "P_APRANGE"); err != nil {
		return err
	}
	s.activePlayer().SetApRange(n)
	return nil
}

// -- p_op* script-queued interaction anchoring (S6v) --------------------

// handleP_OpLoc (P_OPLOC, opcode 2080) re-anchors the active player on
// the active loc with AP trigger APLOC<op>. Matches TS
// PlayerOps.ts:386-402.
//
// S6v-D1 closed in S6w: gates on PtrProtectedActivePlayer via
// requireProtectedActivePlayer, matching TS checkedHandler(ProtectedActivePlayer).
//
// Mirrors TS LocType.op[type-1] null-skip (PlayerOps.ts:391-394):
// looks up the active loc's LocType and silently returns when the
// op slot is missing or empty.
//
// Dispatch order (TS PlayerOps.ts:395-399): StopAction →
// inOperableDistance-guarded QueueWaypoint → SetInteractionScriptLoc.
// Sibling P_OPOBJ (PlayerOps.ts:1001-1005) queues unconditionally;
// P_OPLOC gates on geometry because a loc's shape/angle/force-approach
// can already satisfy operable distance even when the player has not
// stepped adjacent.
func handleP_OpLoc(s *ScriptState) error {
	// TS order (PlayerOps.ts P_OPLOC @1d25566c): the op is popped and
	// validated, the loc's type is read (so a missing loc is reported here),
	// a loc without that op returns quietly, and only then is the player
	// touched.
	op := s.PopInt()
	if err := checkNotNull(op, "P_OPLOC"); err != nil {
		return err
	}
	if op < 1 || op > 5 {
		return fmt.Errorf("P_OPLOC: invalid op %d (must be 1..5)", op)
	}
	if s.activeLoc() == nil {
		return errors.New("P_OPLOC: no active loc")
	}
	if s.Configs != nil {
		locType := s.Configs.LocType(s.activeLoc().LocType())
		if locType == nil || op-1 >= len(locType.Op) || locType.Op[op-1] == "" {
			return nil
		}
	}
	if err := requireProtectedActivePlayer(s, "P_OPLOC"); err != nil {
		return err
	}
	s.activePlayer().StopAction()
	if !s.activePlayer().InOperableDistance(s.activeLoc()) {
		x, z, _ := s.activeLoc().Coords()
		s.activePlayer().QueueWaypoint(x, z)
	}
	s.activePlayer().SetInteractionScriptLoc(s.activeLoc(), op)
	return nil
}

// handleP_OpNpc (P_OPNPC, opcode 2081) re-anchors on the active npc.
// Matches TS PlayerOps.ts:404-415.
//
// S6v-D1 closed in S6w: gates on PtrProtectedActivePlayer via
// requireProtectedActivePlayer, matching TS checkedHandler(ProtectedActivePlayer).
func handleP_OpNpc(s *ScriptState) error {
	// TS order (PlayerOps.ts P_OPNPC @1d25566c): op popped and validated,
	// the npc's type read, a quiet return for an npc without that op, then
	// the player.
	op := s.PopInt()
	if err := checkNotNull(op, "P_OPNPC"); err != nil {
		return err
	}
	if op < 1 || op > 5 {
		return fmt.Errorf("P_OPNPC: invalid op %d (must be 1..5)", op)
	}
	if s.activeNpc() == nil {
		return fmt.Errorf("P_OPNPC: %w", ErrNoActiveNpc)
	}
	if s.Configs != nil {
		nt := s.Configs.NpcType(s.activeNpc().NpcType())
		if nt == nil || int(op-1) >= len(nt.Op) || nt.Op[op-1] == "" {
			return nil
		}
	}
	if err := requireProtectedActivePlayer(s, "P_OPNPC"); err != nil {
		return err
	}
	s.activePlayer().StopAction()
	s.activePlayer().SetInteractionScriptNpc(s.activeNpc(), op)
	return nil
}

// handleFindUID resolves the popped uid via PlayerLookup and binds it
// to the slot selected by intOperand: 0 → Self + PtrActivePlayer,
// 1 → Self2 + PtrActivePlayer2. Pushes 1 on success, 0 on miss /
// nil-PlayerLookup. Errors on invalid intOperand. Does NOT check
// CanAccess; does NOT set PtrProtectedActivePlayer{,2} — that's
// P_FINDUID's job. Mirrors TS PlayerOps.ts:60-72 with goscape's
// collapsed pointer model. NAI-133.
func handleFindUID(s *ScriptState) error {
	operand := s.Script.IntOperands[s.PC]
	if operand != 0 && operand != 1 {
		return fmt.Errorf("FINDUID: invalid intOperand %d", operand)
	}
	uid := s.PopInt()
	if s.PlayerLookup == nil {
		s.PushInt(0)
		return nil
	}
	target := s.PlayerLookup.LookupPlayerByUID(uid)
	if target == nil {
		s.PushInt(0)
		return nil
	}
	if operand == 0 {
		s.Self = target
		s.Pointers |= PtrActivePlayer
	} else {
		s.Self2 = target
		s.Pointers |= PtrActivePlayer2
	}
	s.PushInt(1)
	return nil
}

// handlePFindUID is P_FINDUID — the protected variant of FINDUID. Pops
// a uid, tries to rebind the slot selected by intOperand with protected
// access. Three outcomes per slot:
//   - Self-reacquire fast-path: script already runs protected on a
//     player whose UID matches → push 1, no state change, no lookup.
//   - Lookup miss OR target.CanAccess()==false → push 0.
//   - Success → slot rebinds, both PtrActivePlayer{,2} and
//     PtrProtectedActivePlayer{,2} flags set, push 1.
//
// Mirrors TS PlayerOps.ts:75-94. NAI-133 added intOperand-based slot
// routing (closes latent `.p_finduid` clobber bug).
func handlePFindUID(s *ScriptState) error {
	operand := s.Script.IntOperands[s.PC]
	if operand != 0 && operand != 1 {
		return fmt.Errorf("P_FINDUID: invalid intOperand %d", operand)
	}
	uid := s.PopInt()

	// Self-reacquire fast-path: already protected on this slot's player.
	// Compare via int32-cast so the script-side stack representation
	// (int32-normalised by PushInt per TS toInt32 parity, Numbers.ts:7)
	// matches against ActivePlayer.UID() which returns the
	// composeUID-derived uint32-bit-pattern as a positive Go int. Both
	// sides agree on the bottom 32 bits; sign-extension reconciles them.
	if operand == 0 {
		if s.Pointers&PtrProtectedActivePlayer != 0 && s.Self != nil && int32(s.activePlayer().UID()) == int32(uid) {
			s.PushInt(1)
			return nil
		}
	} else {
		if s.Pointers&PtrProtectedActivePlayer2 != 0 && s.Self2 != nil && int32(s.Self2.UID()) == int32(uid) {
			s.PushInt(1)
			return nil
		}
	}

	if s.PlayerLookup == nil {
		s.PushInt(0)
		return nil
	}
	target := s.PlayerLookup.LookupPlayerByUID(uid)
	if target == nil || !target.CanAccess() {
		s.PushInt(0)
		return nil
	}

	if operand == 0 {
		s.Self = target
		s.Pointers |= PtrActivePlayer
	} else {
		s.Self2 = target
		s.Pointers |= PtrActivePlayer2
	}
	s.GrantProtected(operand != 0)
	s.PushInt(1)
	return nil
}

// handleMidiSong (MIDI_SONG) plays a MIDI song by TRACK ID to the
// active player. Silent no-op if the player has lowMemory set. Mirrors
// TS PlayerOps.ts:807-816 @2e3bcf43:
//
//	[ScriptOpcode.MIDI_SONG]: state => {
//	    const id = state.popInt();
//	    const player = state.activePlayer;
//	    if (player.lowMemory) { return; }
//	    player.playSong(id);
//	}
//
// A10: id-based — the 244-era name pop + StringNotNull check are gone
// (names resolve at compile time via ScriptVarType MIDI). The TS handler
// is a bare function (no checkedHandler), but `state.activePlayer` is a
// throwing getter — requireActivePlayer mirrors that throw. No id
// validation (TS pops bare).
func handleMidiSong(s *ScriptState) error {
	id := s.PopInt()
	if err := requireActivePlayer(s, "MIDI_SONG"); err != nil {
		return err
	}
	if s.activePlayer().LowMemory() {
		return nil
	}
	s.activePlayer().PlaySong(id)
	return nil
}

// handleMidiJingle (MIDI_JINGLE) plays a short MIDI jingle by TRACK ID
// to the active player. Silent no-op if the player has lowMemory set.
// Mirrors TS PlayerOps.ts:818-827 @2e3bcf43:
//
//	[ScriptOpcode.MIDI_JINGLE]: state => {
//	    const id = state.popInt();
//	    const player = state.activePlayer;
//	    if (player.lowMemory) { return; }
//	    player.playJingle(id);
//	}
//
// A10: id-based — the 244-era delay+name pops (NumberNotNull /
// StringNotNull) are gone; the wire delay now derives server-side from
// the Midi length cache inside Player.playJingle (Player.ts:1989-1991).
func handleMidiJingle(s *ScriptState) error {
	id := s.PopInt()
	if err := requireActivePlayer(s, "MIDI_JINGLE"); err != nil {
		return err
	}
	if s.activePlayer().LowMemory() {
		return nil
	}
	s.activePlayer().PlayJingle(id)
	return nil
}

// handleSoundSynth (SOUND_SYNTH, opcode 2098) plays a synthesized
// sound effect to the active player. Silent no-op if the player has
// lowMemory set. Mirrors TS PlayerOps.ts:466-474.
//
// Pointer gate: require active_player (TS ScriptOpcodePointers.ts:434
// require: ['active_player']).
//
// Pop order (top-of-stack first per ScriptState.ts:325-331):
// delay, loops, synth. TS uses popInts(3) which fills the result
// slice from index amount-1 down to 0, so the destructured
// `[synth, loops, delay]` gets `synth = bottom-most pop`,
// `delay = first pop`. No check() validation — TS has none.
func handleSoundSynth(s *ScriptState) error {
	delay := s.PopInt()
	loops := s.PopInt()
	synth := s.PopInt()
	// `check(synth, NumberNotNull)` comes before `const player = state.activePlayer`.
	if err := checkNotNull(synth, "SOUND_SYNTH"); err != nil {
		return err
	}
	if err := requireActivePlayer(s, "SOUND_SYNTH"); err != nil {
		return err
	}
	if s.activePlayer().LowMemory() {
		return nil
	}
	s.activePlayer().PlaySynth(synth, loops, delay)
	return nil
}

// handleHuntAll (HUNTALL, opcode 2031) pops [coord, distance, huntvis]
// and stores a HuntAll-mode PlayerIterator in s.playerIterator
// (consumed by HUNTNEXT). Mirrors TS PlayerOps.ts @2e3bcf43 (HUNTALL
// moved from ServerOps to PlayerOps at the pin-advance; the body is
// unchanged apart from storing into the typed state.playerIterator):
//
//	state.playerIterator = new PlayerHuntAllCommandIterator(World.currentTick, ...);
//
// Pop order (top-of-stack first): huntvis, distance, coord.
// Validation: checkCoord, checkNotNull(distance), checkHuntVis.
// Nil-PlayerLookup degrades silently (matches NPC_HUNTALL convention).
//
// PlayerIterator is equivalent to TS's PlayerHuntAllCommandIterator
// (ScriptIterators.ts:174-230 @2e3bcf43, identical scan to the 244
// HuntIterator PLAYER branch): same descending zone scan, same
// getAllPlayersSafe, same player-as-src LoS argument order.
func handleHuntAll(s *ScriptState) error {
	checkVis := s.PopInt()
	distance := s.PopInt()
	coord := s.PopInt()

	level, x, z, err := checkCoord(coord, "HUNTALL")
	if err != nil {
		return err
	}
	if err := checkNotNull(distance, "HUNTALL"); err != nil {
		return err
	}
	if err := checkHuntVis(checkVis, "HUNTALL"); err != nil {
		return err
	}

	if s.PlayerLookup == nil {
		return nil
	}
	s.playerIterator.Close() // release the walk being replaced
	s.playerIterator = NewHuntAllPlayerIterator(
		s.PlayerLookup, s.LineValidator, s.World.CurrentTick(),
		level, x, z, distance, checkVis,
	)
	return nil
}

// handleHuntNext (HUNTNEXT, opcode 2032) advances the active player
// iterator and either sets active_player + pushes 1 on hit, or pushes 0
// on miss / nil-iterator. Mirrors TS PlayerOps.ts @2e3bcf43 (HUNTNEXT
// consumes the typed state.playerIterator; the instanceof-Player throw
// is statically unreachable with the typed field, so goscape drops the
// 244-era NpcIterator arm).
//
// Active-player slot is selected by intOperand: 0 → Self + PtrActivePlayer,
// 1 → Self2 + PtrActivePlayer2.
//
// Exhaustion does NOT clear s.playerIterator (iterator_state_pattern.md
// element 7). NAI-35-T5.
func handleHuntNext(s *ScriptState) error {
	operand := s.Script.IntOperands[s.PC]
	if operand != 0 && operand != 1 {
		return fmt.Errorf("HUNTNEXT: invalid intOperand %d", operand)
	}
	it := s.playerIterator
	if it == nil {
		// TS: nil iterator → !result → push 0.
		s.PushInt(0)
		return nil
	}
	// The stale error comes from inside the scan, only in a later tick with a
	// valid player still to offer (ScriptIterators.ts:208-210; ErrOldIterator).
	p, ok, err := it.Next(s.World.CurrentTick())
	if err != nil {
		return fmt.Errorf("HUNTNEXT: %w", err)
	}
	if !ok {
		s.PushInt(0)
		return nil
	}
	if operand == 0 {
		s.Self = p
		s.Pointers |= PtrActivePlayer
	} else {
		s.Self2 = p
		s.Pointers |= PtrActivePlayer2
	}
	s.PushInt(1)
	return nil
}

// handleHintNpc (HINT_NPC, opcode 2028) sends a HintArrow type=1 wire
// packet to the active player, pointing at the active NPC. Mirrors TS
// PlayerOps.ts @2e3bcf43:
//
//	[ScriptOpcode.HINT_NPC]: state => {
//	    state.activePlayer.hintNpc(state.activeNpc.nid);
//	}
//
// 2e3bcf43 (254 pin-advance) reverts the 244-era pop-an-nid form back to
// the 225 shape: nothing is popped, the nid is read from the active NPC
// (the pointer row requires active_player + active_npc). Full
// HintArrowEncoder coverage: HINT_NPC (type=1, NAI-37 T6), HINT_COORD
// (type=2..6, NAI-39), HINT_PL (type=10, NAI-39), HINT_STOP (type=-1,
// NAI-39).
func handleHintNpc(s *ScriptState) error {
	if err := requireActivePlayer(s, "HINT_NPC"); err != nil {
		return err
	}
	if err := requireActiveNpc(s, "HINT_NPC"); err != nil {
		return err
	}
	s.activePlayer().HintNpc(s.activeNpc().Nid())
	return nil
}

// handleHintCoord (HINT_COORD, opcode 2031) sends a HintArrow type=2..6
// (TILE) wire packet to the active player at the unpacked coord. Pop
// order: [offset, coord, height] (per TS popInts(3) destructuring at
// PlayerOps.ts:867); goscape's PopInt order is height, coord, offset.
// Mirrors TS PlayerOps.ts:866-871. NAI-39.
func handleHintCoord(s *ScriptState) error {
	height := s.PopInt()
	coord := s.PopInt()
	offset := s.PopInt()
	_, x, z, err := checkCoord(coord, "HINT_COORD")
	if err != nil {
		return err
	}
	if err := requireActivePlayer(s, "HINT_COORD"); err != nil {
		return err
	}
	s.activePlayer().HintCoord(offset, x, z, height)
	return nil
}

// handleHintPl (HINT_PL, opcode 2029; was HINT_PLAYER at 43e02957) sends a
// HintArrow type=10 (PL) wire packet to the active player, pointing at the
// SECONDARY active player. Mirrors TS PlayerOps.ts @2e3bcf43:
//
//	[ScriptOpcode.HINT_PL]: state => {
//	    state.activePlayer.hintPlayer(state.activePlayer2.slot);
//	}
//
// 2e3bcf43 (254 pin-advance): the 244-era pop-a-uid + World.getPlayerByUid
// form is gone — the target comes from the restored ScriptState
// activePlayer2 getter (ScriptState.ts:223-229 @2e3bcf43), which throws on
// null; goscape mirrors via requireActivePlayer2 + the operand-inverted
// activePlayer2() accessor. TS passes player.slot; goscape's Slot() is the
// same wire identity (pid→slot rename is Task A2). NAI-39.
func handleHintPl(s *ScriptState) error {
	// `state.activePlayer.hintPlayer(state.activePlayer2.slot)`: the
	// operand's player, then the other one; both getters throw the same
	// 'Attempt to access null active_player'.
	if err := requireActivePlayer(s, "HINT_PL"); err != nil {
		return err
	}
	if s.activePlayer2() == nil {
		return fmt.Errorf("HINT_PL: %w", ErrNoActivePlayer)
	}
	s.activePlayer().HintPlayer(s.activePlayer2().Slot())
	return nil
}

// handleHintStop (HINT_STOP, opcode 2034) sends a HintArrow type=-1
// (STOP) wire packet to the active player, clearing any active hint.
// Mirrors TS PlayerOps.ts:873-875. NAI-39.
func handleHintStop(s *ScriptState) error {
	if err := requireActivePlayer(s, "HINT_STOP"); err != nil {
		return err
	}
	s.activePlayer().HintStop()
	return nil
}

// handleTextGender implements TEXT_GENDER (opcode 4504). Mirrors TS
// PlayerOps.ts:787-794 — pops two strings (popStrings(2) destructures
// [male, female]; per ScriptState.ts:341-347 index 1 is popped first,
// so female is popped first off the stack, male second), then pushes
// male if gender==0 else female. No null-check on either string (TS
// does not call check(..., StringNotNull)). Pure stack op — no wire
// packet, no side effect.
func handleTextGender(s *ScriptState) error {
	female := s.PopString()
	male := s.PopString()
	if err := requireActivePlayer(s, "TEXT_GENDER"); err != nil {
		return err
	}
	if s.activePlayer().Gender() == 0 {
		s.PushString(male)
	} else {
		s.PushString(female)
	}
	return nil
}

// handleP_OpObj (P_OPOBJ, opcode 2083) re-anchors the active player on
// the active obj with AP trigger APOBJ<op>. Pops 1-based op, validates
// [1,5], looks up ObjType.Op[op-1] and silently returns if empty.
// Else: StopAction → QueueWaypoint to obj tile → SetInteractionScriptObj.
//
// Mirrors TS PlayerOps.ts:984-1000 (244 verified). TS renamed locals
// op→type and type→objType; Go keeps its own names. Guard semantics
// identical: !objType.op || !objType.op[type] ≡ nil-slice or out-of-bounds
// or empty-string. NO-OP: guard already aligned with 244.
func handleP_OpObj(s *ScriptState) error {
	op := s.PopInt()
	if err := checkNotNull(op, "P_OPOBJ"); err != nil {
		return err
	}
	if op < 1 || op > 5 {
		return fmt.Errorf("P_OPOBJ: invalid op %d (must be 1..5)", op)
	}
	// L17: TS ObjType.get never returns null — it yields a default type (all
	// ops null) for an unregistered id, so an unknown obj falls through to the
	// `type.op[op] === null → return` silent skip, never an error. Match that:
	// a missing registry or unregistered type is treated as an empty-op type.
	var objType *objtype.ObjType
	if s.Configs != nil {
		if err := requireActiveObj(s, "P_OPOBJ"); err != nil {
			return err
		}
		objType = s.Configs.ObjType(s.activeObj().ObjType())
	}
	if objType == nil || op-1 >= len(objType.Op) || objType.Op[op-1] == "" {
		return nil // TS: type.op[op-1] === null → silent skip
	}
	x, z, _ := s.activeObj().Coords()
	if err := requireProtectedActivePlayer(s, "P_OPOBJ"); err != nil {
		return err
	}
	s.activePlayer().StopAction()
	s.activePlayer().QueueWaypoint(x, z)
	s.activePlayer().SetInteractionScriptObj(s.activeObj(), op)
	return nil
}

// handleLowMem (LOWMEM, opcode 2062; the LOWMEMORY name reverted at
// 2e3bcf43) pushes 1 if the active
// player's client requested low-memory mode at login, else 0. Mirrors TS
// PlayerOps.ts:1062-1064: pushes state.activePlayer.lowMemory ? 1 : 0.
func handleLowMem(s *ScriptState) error {
	if err := requireActivePlayer(s, "LOWMEM"); err != nil {
		return err
	}
	if s.activePlayer().LowMemory() {
		s.PushInt(1)
	} else {
		s.PushInt(0)
	}
	return nil
}

// handleBusy (BUSY, opcode 2011) pushes 1 if the active player is busy
// (delayed/main-or-chat-modal-open) OR is in the logout-in-progress state,
// else 0. Mirrors TS PlayerOps.ts:893-895:
//
//	state.pushInt(state.activePlayer.busy() || state.activePlayer.loggingOut ? 1 : 0);
//
// Gate: ActivePlayer (no Protected requirement). Distinct from BUSY2
// (opcode 2119) which uses HasInteraction()||HasWaypoints(). The
// loggingOut arm is the conspicuous TS-asymmetry vs BUSY2. NAI-163 B0.
func handleBusy(s *ScriptState) error {
	if err := requireActivePlayer(s, "BUSY"); err != nil {
		return err
	}
	if s.activePlayer().Busy() || s.activePlayer().LoggingOut() {
		s.PushInt(1)
	} else {
		s.PushInt(0)
	}
	return nil
}

// handleBusy2 (BUSY2, opcode 2119) pushes 1 if the active player has either
// an interaction target OR queued waypoints, else 0. Mirrors TS
// PlayerOps.ts:898-900 (https://x.com/JagexAsh/status/1791053667228856563):
//
//	state.pushInt(state.activePlayer.hasInteraction() ||
//	              state.activePlayer.hasWaypoints() ? 1 : 0);
//
// Gate: ActivePlayer (no Protected requirement). NAI-120 Bundle 2B.
func handleBusy2(s *ScriptState) error {
	if err := requireActivePlayer(s, "BUSY2"); err != nil {
		return err
	}
	if s.activePlayer().HasInteraction() || s.activePlayer().HasWaypoints() {
		s.PushInt(1)
	} else {
		s.PushInt(0)
	}
	return nil
}

// handlePOpNpcT (P_OPNPCT, opcode 2082) anchors the active player on the
// active NPC with the APNPCT/OPNPCT trigger family and stores spellCom as
// the targetSubject.com. Mirrors TS PlayerOps.ts:417-421
// (https://x.com/JagexAsh/status/1791472651623370843):
//
//	const spellId: number = check(state.popInt(), NumberNotNull);
//	state.activePlayer.stopAction();
//	state.activePlayer.setInteraction(Interaction.SCRIPT, state.activeNpc,
//	    ServerTriggerType.APNPCT, spellId);
//
// Gate: ProtectedActivePlayer + ActiveNpc (goscape defensive; TS skips this
// check — TS checkedHandler(ProtectedActivePlayer) does not gate ActiveNpc).
// NAI-120 Bundle 2B.
func handlePOpNpcT(s *ScriptState) error {
	// TS (PlayerOps.ts P_OPNPCT @1d25566c):
	//
	//	const spellId = check(state.popInt(), NumberNotNull);
	//	state.activePlayer.stopAction();
	//	state.activePlayer.setInteraction(Interaction.SCRIPT, state.activeNpc, ServerTriggerType.APNPCT, spellId);
	//
	// The player's action is stopped before the npc is read, so a script
	// with a player and no npc stops the action and then aborts.
	spellCom := s.PopInt()
	if err := checkNotNull(spellCom, "P_OPNPCT"); err != nil {
		return err
	}
	if err := requireProtectedActivePlayer(s, "P_OPNPCT"); err != nil {
		return err
	}
	s.activePlayer().StopAction()
	if s.activeNpc() == nil {
		return fmt.Errorf("P_OPNPCT: %w", ErrNoActiveNpc)
	}
	s.activePlayer().SetInteractionScriptNpcT(s.activeNpc(), spellCom)
	return nil
}

// handlePOpPlayer (P_OPPLAYER, opcode 2084) anchors the active player on the
// secondary active player (Self2) with the APPLAYER<op>/OPPLAYER<op> trigger
// family. Mirrors TS PlayerOps.ts:1009-1020
// (https://x.com/JagexAsh/status/1791472651623370843):
//
//	const type = check(state.popInt(), NumberNotNull) - 1;
//	if (type < 0 || type >= 5) {
//	    throw new Error(`Invalid opplayer: ${type + 1}`);
//	}
//	const target = state._activePlayer2;
//	if (!target) { return; }
//	state.activePlayer.stopAction();
//	state.activePlayer.setInteraction(Interaction.SCRIPT, target,
//	    ServerTriggerType.APPLAYER1 + type);
//
// Gate: ProtectedActivePlayer. The popped op is 1-indexed (1..5); after
// subtracting 1 it must be in [0,4]. Self2-nil is a silent return (TS-faithful).
// NAI-120 Bundle 2B.
func handlePOpPlayer(s *ScriptState) error {
	op := s.PopInt()
	if err := checkNotNull(op, "P_OPPLAYER"); err != nil {
		return err
	}
	idx := op - 1
	if idx < 0 || idx >= 5 {
		return fmt.Errorf("P_OPPLAYER: invalid op %d", op)
	}
	// `const target = state._activePlayer2; if (!target) return;` — slot 2
	// whatever the operand, and before the acting player is read.
	if s.Self2 == nil {
		return nil
	}
	if err := requireProtectedActivePlayer(s, "P_OPPLAYER"); err != nil {
		return err
	}
	s.activePlayer().StopAction()
	s.activePlayer().SetInteractionScriptPlayer(s.Self2, op)
	return nil
}

// handleFindHero (FINDHERO, opcode 2120) returns the player with the
// largest HeroPoints credit on the OPERAND-RESOLVED active player's ledger,
// binding the result to the raw SECONDARY active-player slot. Pushes 1 on
// success, 0 if the ledger is empty, the resolved player has logged out, or
// s.World is nil. Mirrors TS PlayerOps.ts:1138-1154
// (`state.activePlayer.heroPoints.findHero()` then `state._activePlayer2 =
// player`).
//
// DEVIATION-NAI-127-D1: defensive nil-s.World guard (goscape defensive;
// TS skips this check). Retire per the same condition as NPC_FINDHERO.
func handleFindHero(s *ScriptState) error {
	if s.World == nil {
		s.PushInt(0)
		return nil
	}
	// M12: the hero ledger is read from the operand-resolved active player
	// (TS state.activePlayer, ScriptState.ts:214 — intOperand 0→Self, 1→Self2),
	// NOT unconditionally the primary. The write below targets the RAW
	// secondary slot (s.Self2), matching TS's direct `state._activePlayer2 =`.
	//
	// The ledger is keyed by hash64 — TS `heroPoints.findHero()` returns a
	// hash64 and `World.getPlayerByHash64` resolves it (PlayerOps.ts:
	// 1204-1210 @1d25566c). goscape keyed it by the session UID, which
	// contains the slot: a contributor who relogged into another slot lost
	// their credit, and the kill went to nobody.
	if err := requireActivePlayer(s, "FINDHERO"); err != nil {
		return err
	}
	hash := s.activePlayer().TopContributor()
	if hash == 0 {
		s.PushInt(0)
		return nil
	}
	player := s.World.LookupPlayerByHash64(hash)
	if player == nil {
		s.PushInt(0)
		return nil
	}
	s.Self2 = player
	s.Pointers |= PtrActivePlayer2
	s.PushInt(1)
	return nil
}

// handleBothHeroPoints (BOTH_HEROPOINTS, opcode 2121) credits `damage`
// to the receiving player's HeroPoints ledger, attributed to the
// sending player's UID. IntOperand selects the swap direction:
//
//	IntOperand=0 → from=Self (primary),    to=Self2 (secondary)
//	IntOperand=1 → from=Self2 (secondary), to=Self (primary)
//
// Mirrors TS PlayerOps.ts:1156-1167. Returns an error if either slot
// is nil (TS throws).
func handleBothHeroPoints(s *ScriptState) error {
	damage := s.PopInt()
	// TS PlayerOps.ts:1222: `check(state.popInt(), NumberNotNull)`.
	if err := checkNotNull(damage, "BOTH_HEROPOINTS"); err != nil {
		return err
	}
	secondary := s.Script.IntOperands[s.PC] == 1
	var from, to ActivePlayer
	if secondary {
		if err := requireActivePlayer(s, "BOTH_HEROPOINTS"); err != nil {
			return err
		}
		from, to = s.Self2, s.Self
	} else {
		from, to = s.Self, s.Self2
	}
	if from == nil || to == nil {
		return fmt.Errorf("BOTH_HEROPOINTS: player is null")
	}
	to.AddHeroPoints(from.Hash64(), damage) // TS: addHero(fromPlayer.hash64, damage)
	return nil
}

// handleDamage (DAMAGE, opcode 2021) applies damage to the player
// resolved from a UID popped from the stack. Pop order (TS): amount,
// hitType, uid (LIFO via popInt). Each slot is validated as TS pops it
// — amount via NumberNotNull, hitType via HitTypeValid, uid via
// NumberNotNull — mirroring PlayerOps.ts:768-779. Silent no-op if the
// UID does not resolve to a logged-in player.
//
// DEVIATION-NAI-127-D1: defensive nil-s.World guard. Without s.World
// there is no way to resolve the UID.
//
// Note: no PtrActivePlayer gate — TS uses raw `state =>`, not
// checkedHandler. This is intentional and not a deviation; the
// handler is UID-driven and never reads s.activePlayer(). Pinned by
// TestDamage_NoPointerGate.
func handleDamage(s *ScriptState) error {
	amount := s.PopInt()
	if err := checkNotNull(amount, "DAMAGE"); err != nil {
		return err
	}
	hitType := s.PopInt()
	if err := checkHitType(hitType, "DAMAGE"); err != nil {
		return err
	}
	uid := s.PopInt()
	if err := checkNotNull(uid, "DAMAGE"); err != nil {
		return err
	}
	if s.World == nil {
		return nil
	}
	player := s.World.LookupPlayerByUID(uid)
	if player == nil {
		return nil
	}
	player.ApplyDamage(amount, hitType)
	return nil
}

// handleGender (GENDER, opcode 2025) pushes the active player's
// gender (0=male, 1=female). Mirrors TS PlayerOps.ts:968-970.
//
// DEVIATION-NAI-127-D2: TS uses raw `state =>` — there is no pointer
// gate (no requireActivePlayer). state.activePlayer access is
// nil-unsafe. Goscape preserves this quirk per ts_asymmetry_dual_pin.
// Pinned by TestGender_Male/Female (no PtrActivePlayer in fixture).
// Retire only if upstream TS adds a checkedHandler wrapping.
func handleGender(s *ScriptState) error {
	if err := requireActivePlayer(s, "GENDER"); err != nil {
		return err
	}
	s.PushInt(s.activePlayer().Gender())
	return nil
}

// handlePlayerMember (PLAYERMEMBER, opcode 2131) pushes 1 if the active
// player has a members account, else 0. Mirrors TS
// LostCityRS/Engine-TS/.../PlayerOps.ts:1211-1213 — checkedHandler(ActivePlayer).
func handlePlayerMember(s *ScriptState) error {
	if err := requireActivePlayer(s, "PLAYERMEMBER"); err != nil {
		return err
	}
	if s.activePlayer().Members() {
		s.PushInt(1)
	} else {
		s.PushInt(0)
	}
	return nil
}

// handleSetPlayerOp (SET_PLAYER_OP, new in 254) sets right-click
// player-menu entry `index` to `text` with primary state `primary`.
// Mirrors TS PlayerOps.ts:1230-1239 @43e02957 —
// checkedHandler(ActivePlayer):
//
//	const text = state.popString();
//	const [index, primary] = state.popInts(2);  // index pushed first
//	check(index, PlayerOpIndexValid);            // [1, 8]
//	check(primary, PlayerOpStateValid);          // [0, 7]
//	state.activePlayer.write(new SetPlayerOp(index, text, primary));
//
// Goscape's int and string stacks are independent, so only the int pop
// order matters: primary is on top, index below it.
func handleSetPlayerOp(s *ScriptState) error {
	text := s.PopString()
	primary := s.PopInt()
	index := s.PopInt()
	if err := checkPlayerOpIndex(index, "SET_PLAYER_OP"); err != nil {
		return err
	}
	if err := checkPlayerOpState(primary, "SET_PLAYER_OP"); err != nil {
		return err
	}
	if err := requireActivePlayer(s, "SET_PLAYER_OP"); err != nil {
		return err
	}
	s.activePlayer().SetPlayerOp(index, text, primary)
	return nil
}

// handlePPreventLogout (P_PREVENTLOGOUT, opcode 2078) sets the
// player's anti-log message and absolute tick deadline. Pop order
// (TS): popString first (message), then popInt (additional ticks
// from current tick). Goscape's int and string stacks are
// independent so the in-handler order between PopInt and PopString
// does not affect runtime. Mirrors TS PlayerOps.ts:626-630.
//
// DEVIATION-NAI-127-D1: defensive nil-s.World guard (currentTick read
// requires World).
func handlePPreventLogout(s *ScriptState) error {
	if s.World == nil {
		return nil
	}
	// `state.activePlayer.preventLogoutMessage = check(state.popString(), StringNotNull)`:
	// the assignment reads the player before the pop.
	if err := requireProtectedActivePlayer(s, "P_PREVENTLOGOUT"); err != nil {
		return err
	}
	msg := s.PopString()
	if err := checkStringNotNull(msg, "P_PREVENTLOGOUT"); err != nil {
		return err
	}
	ticks := s.PopInt()
	if err := checkNotNull(ticks, "P_PREVENTLOGOUT"); err != nil {
		return err
	}
	s.activePlayer().SetPreventLogout(msg, s.World.CurrentTick()+ticks)
	return nil
}

// handleAfkEvent (AFK_EVENT, opcode 2114) pushes 1 when the player is
// eligible to receive an AFK-event prompt and clears the eligibility
// flag. Mirrors TS LostCityRS/Engine-TS/.../PlayerOps.ts:1057-1062:
//
//	state.pushInt(
//	  (Environment.NODE_DEBUG || state.activePlayer.staffModLevel < 2)
//	    && state.activePlayer.afkEventReady ? 1 : 0
//	);
//	state.activePlayer.afkEventReady = false;
//
// The active-player guard is goscape defensive (TS skips this check;
// see defensive_gate_doc_comment_label).
func handleAfkEvent(s *ScriptState) error {
	if err := requireActivePlayer(s, "AFK_EVENT"); err != nil {
		return err
	}
	eligible := (s.NodeDebug || s.activePlayer().StaffModLevel() < 2) && s.activePlayer().AfkEventReady()
	if eligible {
		s.PushInt(1)
	} else {
		s.PushInt(0)
	}
	s.activePlayer().SetAfkEventReady(false)
	return nil
}

// handleWeight (WEIGHT) pushes the player's tracked carry weight.
// Mirrors TS LostCityRS/Engine-TS/.../PlayerOps.ts:1180-1182 —
// checkedHandler(ProtectedActivePlayer).
func handleWeight(s *ScriptState) error {
	if err := requireProtectedActivePlayer(s, "WEIGHT"); err != nil {
		return err
	}
	s.PushInt(s.activePlayer().RunWeight())
	return nil
}

// handleHealEnergy (HEAL_ENERGY) adds the popped amount to the player's
// run-energy and clamps the result to [0, 10000]. Mirrors TS
// LostCityRS/Engine-TS/.../PlayerOps.ts:1050-1054:
//
//	const amount = check(state.popInt(), NumberNotNull) // 100=1%, 10000=100%
//	player.runenergy = Math.min(Math.max(player.runenergy + amount, 0), 10000)
//
// The active-player guard is goscape defensive (TS skips this check;
// see defensive_gate_doc_comment_label).
func handleHealEnergy(s *ScriptState) error {
	amount := s.PopInt()
	if err := checkNotNull(amount, "HEAL_ENERGY"); err != nil {
		return err
	}
	if err := requireActivePlayer(s, "HEAL_ENERGY"); err != nil {
		return err
	}
	next := s.activePlayer().RunEnergy() + amount
	if next < 0 {
		next = 0
	} else if next > 10000 {
		next = 10000
	}
	s.activePlayer().SetRunEnergy(next)
	return nil
}

// playerColorsLength is the fixed length of the player appearance colors
// array (TS Player.colors = number[5]; goscape Player.colors [5]int).
// Consumed by the SETIDKCOLOUR slot bound.
const playerColorsLength = 5

// playerBodyLength is the fixed length of the player appearance body (the
// seven identity-kit slots of one gender; TS Player.body).
const playerBodyLength = 7

// handleSetIdkColour (SETIDKCOLOUR) writes the player's appearance
// colour slot. dee467c8 (274 pin-advance): replaces SETSKINCOLOUR (which
// popped a single [0,7]-validated skin value into colors[4]; its
// SkinColourValid validator was deleted upstream). Mirrors TS
// PlayerOps.ts:1173-1179 @dee467c8:
//
//	const [slot, color] = state.popInts(2);
//	if (slot > state.activePlayer.colors.length || slot < 0) {
//	    throw new Error(`Invalid idk slot: ${slot}`);
//	}
//	state.activePlayer.colors[slot] = color;
//
// TS quirk preserved: the bound is `slot > length` (not >=), so slot ==
// 5 passes — TS then appends colors[5], which nothing reads
// (buildAppearance serializes colors[0..4] only, Player.ts:1395-1397).
// goscape's colors is a fixed [5]int, so the observably-identical port
// of slot == 5 is a silent no-op. No colour-value validation (TS pops
// bare).
//
// The active-player guard is goscape defensive (TS handler is bare, but
// state.activePlayer is a throwing getter; see
// defensive_gate_doc_comment_label).
func handleSetIdkColour(s *ScriptState) error {
	colour := s.PopInt()
	slot := s.PopInt()
	// `if (slot > state.activePlayer.colors.length || slot < 0)`: the
	// player is read by the range test itself.
	if err := requireActivePlayer(s, "SETIDKCOLOUR"); err != nil {
		return err
	}
	if slot > playerColorsLength || slot < 0 {
		return fmt.Errorf("SETIDKCOLOUR: invalid idk slot: %d", slot)
	}
	// DELIBERATE DIFFERENCE (idk-past-array): the test is `>`, so TS lets
	// slot == colors.length through and `colors[5] = color` grows the array
	// by an element nothing reads. goscape's colors are a fixed [5]; the
	// write is dropped.
	if slot == playerColorsLength {
		return nil
	}
	s.activePlayer().SetColorPart(slot, colour)
	return nil
}

// handleSetSkillLevel (SET_SKILL_LEVEL) writes the popped level into the
// player's skillLevel appearance field. New in 274 — mirrors TS
// PlayerOps.ts:1168-1171 @dee467c8:
//
//	[ScriptOpcode.SET_SKILL_LEVEL]: checkedHandler(ActivePlayer, state => {
//	    const level = check(state.popInt(), NumberNotNull);
//	    state.activePlayer.skillLevel = level;
//	})
//
// The world-side wire effect (appearance-stream p2 + rebuild) is T7;
// this handler only dispatches the setter.
func handleSetSkillLevel(s *ScriptState) error {
	level := s.PopInt()
	if err := checkNotNull(level, "SET_SKILL_LEVEL"); err != nil {
		return err
	}
	if err := requireActivePlayer(s, "SET_SKILL_LEVEL"); err != nil {
		return err
	}
	s.activePlayer().SetSkillLevel(level)
	return nil
}

// handleMinimapToggle (MINIMAP_TOGGLE) emits the MINIMAP_TOGGLE wire op
// with the popped state (0 normal, 1 click-disabled, 2 blacked out).
// New in 274 — mirrors TS PlayerOps.ts:859-862 @dee467c8:
//
//	[ScriptOpcode.MINIMAP_TOGGLE]: checkedHandler(ActivePlayer, state => {
//	    const type = check(state.popInt(), NumberNotNull);
//	    state.activePlayer.write(new MinimapToggle(type));
//	})
func handleMinimapToggle(s *ScriptState) error {
	minimapType := s.PopInt()
	if err := checkNotNull(minimapType, "MINIMAP_TOGGLE"); err != nil {
		return err
	}
	if err := requireActivePlayer(s, "MINIMAP_TOGGLE"); err != nil {
		return err
	}
	s.activePlayer().MinimapToggle(minimapType)
	return nil
}

// handleSetGender (SETGENDER, opcode 2122) rewrites the player's body[]
// idkit array via gender lookup maps and writes the gender field.
// Mirrors TS PlayerOps.ts:1104-1118:
//
//	const gender = check(state.popInt(), GenderValid)
//	for (let i = 0; i < 7; i++) { ... }
//	state.activePlayer.gender = gender
//
// Validated via checkGender (TS GenderValid, inclusive [0, 1]). The
// body-rewrite loop + lookup maps + slot-1 special case live on
// (*Player).SetGender in modules/world/player_gender.go alongside the
// TS-mirror class-level constants (TS Player.MALE_FEMALE_MAP /
// FEMALE_MALE_MAP).
//
// Does NOT flip MaskAppearance — callers must invoke BUILDAPPEARANCE
// for the change to reach the client (TS-faithful deferred-rebuild;
// see modules/world/player_gender.go::SetGender doc comment for the
// content-evidence cite at makeover_mage.rs2:58-64).
//
// The active-player guard is goscape defensive (TS skips this check;
// see defensive_gate_doc_comment_label).
func handleSetGender(s *ScriptState) error {
	gender := s.PopInt()
	if err := checkGender(gender, "SETGENDER"); err != nil {
		return err
	}
	if err := requireActivePlayer(s, "SETGENDER"); err != nil {
		return err
	}
	s.activePlayer().SetGender(gender)
	return nil
}

// handleSay implements OpSay (TS SAY at PlayerOps.ts:462-464).
// Mirrors `state.activePlayer.say(state.popString())` —
// checkedHandler(ActivePlayer, ...). NAI-160 T1.
func handleSay(s *ScriptState) error {
	// `state.activePlayer.say(state.popString())`: the player is read before the pop.
	if err := requireActivePlayer(s, "SAY"); err != nil {
		return err
	}
	text := s.PopString()
	s.activePlayer().Say([]byte(text))
	return nil
}

// handleHeadIconsGet implements OpHeadIconsGet (TS HEADICONS_GET at
// PlayerOps.ts:980-982). Pushes the player's headicons bitmask.
//
// goscape defensive: requireActivePlayer guard fronts the dereference;
// TS deref-panics on a nil activePlayer (no checkedHandler wrap).
// NAI-160 T2.
func handleHeadIconsGet(s *ScriptState) error {
	if err := requireActivePlayer(s, "HEADICONS_GET"); err != nil {
		return err
	}
	s.PushInt(s.activePlayer().HeadIcons())
	return nil
}

// handleHeadIconsSet implements OpHeadIconsSet (TS HEADICONS_SET at
// PlayerOps.ts:984-986). Pops an int, checks NumberNotNull, writes into
// the player's headicons bitmask.
//
// goscape defensive: requireActivePlayer guard (TS deref-panics).
// Order is pop → check → set so a failed gate leaves headicons untouched
// (covered by TestHeadIconsSetRejectsNull). NAI-160 T3.
func handleHeadIconsSet(s *ScriptState) error {
	// `state.activePlayer.headicons = check(state.popInt(), NumberNotNull)`: the assignment reads the player first.
	if err := requireActivePlayer(s, "HEADICONS_SET"); err != nil {
		return err
	}
	v := s.PopInt()
	if err := checkNotNull(v, "HEADICONS_SET"); err != nil {
		return err
	}
	s.activePlayer().SetHeadIcons(v)
	return nil
}

// handleClearQueue implements OpClearQueue (TS CLEARQUEUE at
// PlayerOps.ts:1060-1063 at pin 9aadcec4). Pops a scriptID, delegates to
// ActivePlayer.UnlinkQueuedScript — which (per NAI-161 T1) walks the
// player's p.queue and drops every entry whose Script resolves to that
// scriptID. NAI-161 T4.
func handleClearQueue(s *ScriptState) error {
	// `const scriptId = state.popInt(); state.activePlayer.unlinkQueuedScript(scriptId)`
	scriptID := s.PopInt()
	if err := requireActivePlayer(s, "CLEARQUEUE"); err != nil {
		return err
	}
	s.activePlayer().UnlinkQueuedScript(scriptID)
	return nil
}

// handleGetQueue implements OpGetQueue (TS GETQUEUE at
// PlayerOps.ts:915-930 at pin 9aadcec4). Pops a scriptID, pushes
// ActivePlayer.QueueCount(scriptID) — the count of queued entries whose
// Script matches. TS 244 walks BOTH queue and weakQueue (PlayerOps.ts:
// 919-928); goscape's unified p.queue holds both, so the single loop in
// QueueCount covers them per NAI-161 T2. NAI-161 T5.
func handleGetQueue(s *ScriptState) error {
	// the script id is popped before the player's queues are read
	scriptID := s.PopInt()
	if err := requireActivePlayer(s, "GETQUEUE"); err != nil {
		return err
	}
	s.PushInt(s.activePlayer().QueueCount(scriptID))
	return nil
}

// handlePOpHeld implements OpPOpHeld (TS P_OPHELD at PlayerOps.ts:381-383).
// TS-PARITY STUB (final): TS literally `throw new Error('unimplemented')`;
// goscape returns `fmt.Errorf("P_OPHELD: unimplemented")` — both raise at
// the same point behind the ProtectedActivePlayer gate. No goscape
// follow-up: the OPHELD1..5/U/T trigger family fires from inv-click
// PACKET handlers (which set lastItem/lastSlot then dispatch the trigger),
// NOT from this script opcode — TS confirms by stubbing it. Re-port only
// if upstream TS lands a real body. NAI-161 T6 — deviation
// NAI-161-D-POPHELD-STUB. See memory `nai164_declined_cohort.md`.
func handlePOpHeld(s *ScriptState) error {
	// `[ScriptOpcode.P_OPHELD]: () => { throw new Error('unimplemented'); }`:
	// nothing is read, so nothing else can be reported.
	return fmt.Errorf("P_OPHELD: unimplemented")
}

// handlePOpPlayerT (P_OPPLAYERT). Protected gate. Pops spellId; validates
// via NumberNotNull. If Self2 absent, silently returns (TS
// PlayerOps.ts:1194-1197). Otherwise StopAction +
// SetInteractionScriptPlayerT(Self2, spellId). Mirrors TS
// PlayerOps.ts:1192-1200:
//
//	state.activePlayer.setInteraction(Interaction.SCRIPT, target,
//	    ServerTriggerType.APPLAYERT, spellId);
//
// The spell is the interaction's COMPONENT (targetSubject.com); the op is
// the fixed APPLAYERT trigger. This used to call SetInteractionScriptPlayer
// (Self2, spellId), which stores spellId as the op and -1 as the component:
// no APPLAYER<n> trigger matches a component id, so the interaction was
// cleared instead of running [applayert,<spell>] / [opplayert,<spell>].
func handlePOpPlayerT(s *ScriptState) error {
	spellID := s.PopInt()
	if err := checkNotNull(spellID, "P_OPPLAYERT"); err != nil {
		return err
	}
	// `const target = state._activePlayer2; if (!target) return;` — before
	// the acting player is read.
	if s.Self2 == nil {
		return nil
	}
	if err := requireProtectedActivePlayer(s, "P_OPPLAYERT"); err != nil {
		return err
	}
	s.activePlayer().StopAction()
	s.activePlayer().SetInteractionScriptPlayerT(s.Self2, spellID)
	return nil
}

// handlePLocMerge (P_LOCMERGE, opcode 2076). Protected gate. Pops
// [northWest, southEast, endCycle, startCycle] (LIFO; TS popInts(4) →
// [startCycle, endCycle, southEast, northWest]). Validates both coords;
// delegates to World.MergeLoc with (se.z=south, se.x=east, nw.z=north,
// nw.x=west). Mirrors TS PlayerOps.ts:922-929.
//
// Note: goscape defensively requires an active loc before proceeding. TS
// PlayerOps.ts:921 has a "// TODO: check active loc too" comment, meaning TS
// skips this check for now. The requireActiveLoc call here is a goscape-only
// safety guard (NAI-162 B2.6.fixup review).
func handlePLocMerge(s *ScriptState) error {
	if s.World == nil {
		return fmt.Errorf("P_LOCMERGE: no world surface")
	}
	northWest := s.PopInt()
	southEast := s.PopInt()
	endCycle := s.PopInt()
	startCycle := s.PopInt()

	_, seX, seZ, err := checkCoord(southEast, "P_LOCMERGE")
	if err != nil {
		return err
	}
	_, nwX, nwZ, err := checkCoord(northWest, "P_LOCMERGE")
	if err != nil {
		return err
	}

	// `World.mergeLoc(state.activeLoc, state.activePlayer, ...)`: the loc
	// is read before the player.
	if err := requireActiveLoc(s, "P_LOCMERGE"); err != nil {
		return err
	}
	if err := requireProtectedActivePlayer(s, "P_LOCMERGE"); err != nil {
		return err
	}
	s.World.MergeLoc(s.activeLoc(), s.activePlayer(), startCycle, endCycle, seZ, seX, nwZ, nwX)
	return nil
}

// handleWealthEvent (WEALTH_EVENT, opcode 2129). Pops a string name from
// the string stack, then 3 ints (LIFO: value, count, eventType — matching
// TS popInts(3) → [eventType, count, value]). Resolves the obj via
// Configs.ObjByName; missing name → id=-1 (mirrors TS `objType?.id`
// undefined). Calls Self.AddWealthEvent. Mirrors TS PlayerOps.ts:1191-1202.
func handleWealthEvent(s *ScriptState) error {
	value := s.PopInt()
	count := s.PopInt()
	eventType := s.PopInt()
	name := s.PopString()

	objID := -1
	if s.Configs != nil {
		if t := s.Configs.ObjByName(name); t != nil {
			objID = t.ID
		}
	}
	if err := requireActivePlayer(s, "WEALTH_EVENT"); err != nil {
		return err
	}
	s.activePlayer().AddWealthEvent(WealthEvent{
		EventType:    eventType,
		AccountItems: []WealthItem{{ID: objID, Name: name, Count: count}},
		AccountValue: value,
	})
	return nil
}

// handleLastLoginInfo (LAST_LOGIN_INFO, opcode 2057). Single delegation
// to Self.LastLoginInfo. Mirrors TS PlayerOps.ts:931-933.
func handleLastLoginInfo(s *ScriptState) error {
	if err := requireActivePlayer(s, "LAST_LOGIN_INFO"); err != nil {
		return err
	}
	s.activePlayer().LastLoginInfo()
	return nil
}
