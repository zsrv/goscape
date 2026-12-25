package script

import (
	"math"
	"math/bits"
	"time"

	"github.com/zsrv/goscape/pkg/util/random"
)

// The bit ops below reproduce JavaScript's 32-bit integer semantics, because
// TS NumberOps.ts computes them with JS operators on int32-valued numbers:
// shift counts are taken mod 32 (`1 << 33 === 2`, `1 << -1 === -2147483648`)
// and operands are narrowed to int32 first. Go shifts on a 64-bit int do
// neither (a negative count panics), so every shift goes through these.

// jsShl mirrors JS `a << n`: int32 operand, count masked to 5 bits.
func jsShl(a, n int) int {
	return int(int32(uint32(int32(a)) << (uint(n) & 31)))
}

// jsUshr mirrors JS `a >>> n`: uint32 operand, count masked to 5 bits. The
// result is in [0, 2^32); PushInt narrows it the way pushInt's toInt32 does.
func jsUshr(a, n int) int {
	return int(uint32(int32(a)) >> (uint(n) & 31))
}

// jsBitRangeMask mirrors TS Numbers.ts MASK[width] (Numbers.ts:1, 46-54):
// MASK[i] = toInt32(2^i - 1) for i in 0..32, so MASK[31] is 0x7fffffff and
// MASK[32] is -1. ok=false stands for JS `undefined` — an index outside
// 0..32 — which the callers treat exactly as the TS expression would
// (`undefined << n` is 0; `value > undefined` is false).
func jsBitRangeMask(width int) (mask int, ok bool) {
	if width < 0 || width > 32 {
		return 0, false
	}
	if width == 32 {
		return -1, true
	}
	return (1 << width) - 1, true
}

// jsSetBitRange mirrors TS Numbers.ts setBitRange: `num | (mask << startBit)`.
func jsSetBitRange(num, startBit, endBit int) int {
	mask, _ := jsBitRangeMask(endBit - startBit + 1)
	return num | jsShl(mask, startBit)
}

// jsClearBitRange mirrors TS Numbers.ts clearBitRange: `num & ~(mask << startBit)`.
func jsClearBitRange(num, startBit, endBit int) int {
	mask, _ := jsBitRangeMask(endBit - startBit + 1)
	return num &^ jsShl(mask, startBit)
}

// -- Comparison branches --

func handleBranchLessThan(s *ScriptState) error {
	rhs := s.PopInt()
	lhs := s.PopInt()
	if lhs < rhs {
		s.PC += int(s.Script.IntOperands[s.PC])
	}
	return nil
}

func handleBranchGreaterThan(s *ScriptState) error {
	rhs := s.PopInt()
	lhs := s.PopInt()
	if lhs > rhs {
		s.PC += int(s.Script.IntOperands[s.PC])
	}
	return nil
}

func handleBranchLessThanOrEquals(s *ScriptState) error {
	rhs := s.PopInt()
	lhs := s.PopInt()
	if lhs <= rhs {
		s.PC += int(s.Script.IntOperands[s.PC])
	}
	return nil
}

func handleBranchGreaterThanOrEquals(s *ScriptState) error {
	rhs := s.PopInt()
	lhs := s.PopInt()
	if lhs >= rhs {
		s.PC += int(s.Script.IntOperands[s.PC])
	}
	return nil
}

// -- Arithmetic --

func handleMultiply(s *ScriptState) error {
	rhs := s.PopInt()
	lhs := s.PopInt()
	// L25: TS MULTIPLY (NumberOps.ts:20-24) is `pushInt(a * b)` — the product is
	// formed in float64 and only then narrowed by toInt32 (`| 0`). Computing
	// int32(lhs)*int32(rhs) wraps mod 2^32 exactly, which diverges from TS once
	// the true product exceeds 2^53 (float64 loses precision before the mask).
	// Mirror TS: float64 product → floatToInt32 (JS ToInt32).
	s.PushInt(floatToInt32(float64(lhs) * float64(rhs)))
	return nil
}

func handleDivide(s *ScriptState) error {
	rhs := s.PopInt()
	lhs := s.PopInt()
	// M15: TS DIVIDE (NumberOps.ts:26-30) is `pushInt(a / b)` — a float64
	// quotient narrowed by toInt32, i.e. truncated toward zero (-7/2 = -3).
	// A zero divisor is NOT an error in TS: a/0 is ±Infinity (NaN for 0/0) and
	// toInt32 maps all three to 0, so the script carries on with 0. goscape
	// used to abort the script here, which in production logs the player out.
	// The float path also covers -2^31 / -1 (2^31 → toInt32 → -2^31).
	s.PushInt(floatToInt32(float64(lhs) / float64(rhs)))
	return nil
}

func handleModulo(s *ScriptState) error {
	rhs := s.PopInt()
	lhs := s.PopInt()
	// M16: TS MODULO (NumberOps.ts:69-72) is `pushInt(n1 % n2)` — JS `%` is
	// the truncated remainder (sign follows the dividend, e.g. -7 % 3 = -1),
	// which Go's `%` matches. A zero divisor yields NaN in JS, which toInt32
	// maps to 0 — TS does not abort, so neither does goscape.
	if rhs == 0 {
		s.PushInt(0)
		return nil
	}
	s.PushInt(lhs % rhs)
	return nil
}

func handleAbs(s *ScriptState) error {
	x := s.PopInt()
	if x < 0 {
		x = -x
	}
	s.PushInt(x)
	return nil
}

func handleAddPercent(s *ScriptState) error {
	percent := s.PopInt()
	num := s.PopInt()
	// TS ADDPERCENT (NumberOps.ts:49-52) is `((num * percent) / 100 + num) | 0`:
	// the fractional quotient is added to num BEFORE the truncation, so the
	// SUM is truncated toward zero. Truncating the quotient first (the old
	// `num + (num*percent)/100`) is off by one whenever the two terms have
	// opposite signs and the quotient is fractional: addpercent(5, -10) is
	// 4 in TS (trunc(4.5)), not 5.
	s.PushInt(floatToInt32(float64(num)*float64(percent)/100 + float64(num)))
	return nil
}

func handleScale(s *ScriptState) error {
	// SCALE: TS NumberOps.ts:124-127 — pushInt((a*c)/b).
	// Runescript scale(value, max, newMax) → value*newMax/max.
	c := s.PopInt()
	b := s.PopInt()
	a := s.PopInt()
	// M17: TS SCALE (NumberOps.ts:124-127) is `pushInt((a * c) / b)` — float64
	// product and quotient, narrowed by toInt32 (truncation toward zero). As
	// with DIVIDE, b == 0 is not an error in TS: the quotient is ±Infinity or
	// NaN and toInt32 turns it into 0.
	s.PushInt(floatToInt32(float64(a) * float64(c) / float64(b)))
	return nil
}

func handleMin(s *ScriptState) error {
	rhs := s.PopInt()
	lhs := s.PopInt()
	s.PushInt(min(lhs, rhs))
	return nil
}

func handleMax(s *ScriptState) error {
	rhs := s.PopInt()
	lhs := s.PopInt()
	s.PushInt(max(lhs, rhs))
	return nil
}

func handlePow(s *ScriptState) error {
	exp := s.PopInt()
	base := s.PopInt()
	// L25: TS POW (NumberOps.ts:74-77) is `pushInt(Math.pow(base, exponent))` —
	// computed in float64 then narrowed by toInt32. The old int32 multiply loop
	// diverged two ways: (1) results above 2^53 wrap mod 2^32 exactly instead of
	// tracking float64's rounded value, and (2) the `exp < 0 → 0` shortcut is
	// wrong for base ±1 (Math.pow(1,-5)=1, Math.pow(-1,-2)=1 → toInt32 keeps 1).
	// Mirror TS directly: math.Pow → floatToInt32 (JS ToInt32).
	s.PushInt(floatToInt32(math.Pow(float64(base), float64(exp))))
	return nil
}

// handleInvPow computes invpow(n1, n2) = the n2-th root of n1, truncated
// toward zero. Mirrors TS NumberOps.ts:79-100 exactly: sqrt for n2==2,
// cbrt for n2==3, sqrt(sqrt) for n2==4, and pow(n1, 1/n2) otherwise.
// invpow is the inverse of pow (base^exp), NOT a logarithm.
func handleInvPow(s *ScriptState) error {
	n2 := s.PopInt()
	n1 := s.PopInt()
	if n1 == 0 || n2 == 0 {
		s.PushInt(0)
		return nil
	}
	switch n2 {
	case 1:
		s.PushInt(n1)
	case 2:
		s.PushInt(floatToInt32(math.Sqrt(float64(n1))))
	case 3:
		s.PushInt(floatToInt32(math.Cbrt(float64(n1))))
	case 4:
		s.PushInt(floatToInt32(math.Sqrt(math.Sqrt(float64(n1)))))
	default:
		s.PushInt(invPowRoot(n1, n2))
		return nil
	}
	return nil
}

// invPowRoot is INVPOW's general branch: toInt32(Math.pow(n1, 1.0 / n2)) for
// an n2 that is neither 0 nor 1..4 (NumberOps.ts:96-98 @1d25566c).
//
// The truncated result is the same whichever pow computes it — the integer
// part of the true root — except when n1 is a perfect n2-th power, k**n2.
// Then the true value of k**(n2 * fl(1/n2)) sits within an ulp of k, above or
// below according to how 1/n2 rounded, and what TS answers is that value
// correctly rounded, truncated: Math.pow(64, 1/6) is 2, but
// Math.pow(15625, 1/6) is 4.999999999999999 and the command answers 4.
// math.Pow is not correctly rounded here (math.Pow(64, 1.0/6) is
// 1.9999999999999998, and 15625's sixth root comes out as 5), so for a perfect
// power the rounding is decided directly; perfectPowerRoot explains how. All
// 194 perfect powers an int holds for n2 = 5..30, and their neighbours, are
// in the reference vectors.
func invPowRoot(n1, n2 int) int {
	root := floatToInt32(math.Pow(float64(n1), 1.0/float64(n2)))
	if n1 < 2 || n2 < 5 {
		return root
	}
	for _, k := range [2]int{root, root + 1} {
		if intPowEquals(k, n2, n1) {
			return perfectPowerRoot(k, n2)
		}
	}
	return root
}

// perfectPowerRoot is trunc(RN(k**(n2*y))) for y = fl(1/n2), where RN rounds
// to the nearest double: k, or k-1 when the power rounds to a double below k.
//
// n2*y = 1 + d with d the (exactly representable) error of the division, so
// the power is k*exp(d*ln k). For d >= 0 it is at least k. For d < 0 it is
// below k, and rounds to k only if it is not below the midpoint of k and the
// double before it: k*exp(d*ln k) >= k - h, i.e. -d*ln k <= -log1p(-h/k).
func perfectPowerRoot(k, n2 int) int {
	d := math.FMA(float64(n2), 1.0/float64(n2), -1)
	if d >= 0 {
		return k
	}
	fk := float64(k)
	h := (fk - math.Nextafter(fk, 0)) / 2
	if -d*math.Log(fk) <= -math.Log1p(-h/fk) {
		return k
	}
	return k - 1
}

// intPowEquals reports whether base**exp == want, for base >= 2, without
// overflowing.
func intPowEquals(base, exp, want int) bool {
	if base < 2 {
		return false
	}
	v := 1
	for range exp {
		if v > want/base {
			return false
		}
		v *= base
	}
	return v == want
}

// floatToInt32 truncates f toward zero and wraps to int32, mirroring JS's
// ToInt32 (`x | 0`). NaN and ±Inf map to 0, matching `NaN | 0 === 0` —
// e.g. Math.sqrt of a negative in TS yields NaN, then 0.
func floatToInt32(f float64) int {
	if math.IsNaN(f) || math.IsInf(f, 0) {
		return 0
	}
	// ToInt32 is truncation followed by reduction mod 2^32. Reduce in float64
	// first: a value at or beyond 2^63 does not fit an int64, and converting
	// it directly is implementation-defined in Go (amd64 and arm64 disagree).
	// math.Mod is exact, so the remainder is an integer in (-2^32, 2^32).
	return int(int32(int64(math.Mod(math.Trunc(f), 1<<32))))
}

// statDelta is the amount the STAT_* and NPC_STAT* ops add or remove:
//
//	(constant + (base * percent) / 100) | 0
//
// (TS PlayerOps.ts STAT_ADD/SUB/BOOST/DRAIN/HEAL, NpcOps.ts NPC_STATADD/SUB/
// HEAL). The division is a float division and the truncation toward zero is
// applied to the SUM. Truncating the quotient first — `constant +
// (base*percent)/100` in integer arithmetic — differs by one whenever the
// quotient is fractional and the two terms have opposite signs: constant -3,
// base 50, percent 5 is trunc(-0.5) = 0 in TS, not -3 + 2 = -1.
func statDelta(constant, base, percent int) int {
	return floatToInt32(float64(constant) + float64(base)*float64(percent)/100)
}

// -- Bitwise --

func handleAnd(s *ScriptState) error {
	rhs := s.PopInt()
	lhs := s.PopInt()
	s.PushInt(lhs & rhs)
	return nil
}

func handleOr(s *ScriptState) error {
	rhs := s.PopInt()
	lhs := s.PopInt()
	s.PushInt(lhs | rhs)
	return nil
}

func handleBitCount(s *ScriptState) error {
	x := uint32(s.PopInt())
	s.PushInt(bits.OnesCount32(x))
	return nil
}

// TS TESTBIT (NumberOps.ts:64-67): `value & (1 << bit) ? 1 : 0`.
func handleTestBit(s *ScriptState) error {
	bit := s.PopInt()
	value := s.PopInt()
	if value&jsShl(1, bit) != 0 {
		s.PushInt(1)
	} else {
		s.PushInt(0)
	}
	return nil
}

// TS SETBIT (NumberOps.ts:54-57): `value | (1 << bit)`.
func handleSetBit(s *ScriptState) error {
	bit := s.PopInt()
	value := s.PopInt()
	s.PushInt(value | jsShl(1, bit))
	return nil
}

// TS CLEARBIT (NumberOps.ts:59-62): `value & ~(1 << bit)`.
func handleClearBit(s *ScriptState) error {
	bit := s.PopInt()
	value := s.PopInt()
	s.PushInt(value &^ jsShl(1, bit))
	return nil
}

// TS TOGGLEBIT (NumberOps.ts:133-136): `value ^ (1 << bit)`.
func handleToggleBit(s *ScriptState) error {
	bit := s.PopInt()
	value := s.PopInt()
	s.PushInt(value ^ jsShl(1, bit))
	return nil
}

// TS GETBIT_RANGE (NumberOps.ts:148-152):
//
//	const a = 31 - endBit;
//	state.pushInt((num << a) >>> (startBit + a));
//
// The left shift discards the bits above endBit, the unsigned right shift
// drops those below startBit. Both counts are mod 32 in JS, so an inverted
// or out-of-range span yields whatever those shifts yield rather than 0.
func handleGetBitRange(s *ScriptState) error {
	end := s.PopInt()
	start := s.PopInt()
	num := s.PopInt()
	a := 31 - end
	s.PushInt(jsUshr(jsShl(num, a), start+a))
	return nil
}

// TS SETBIT_RANGE (NumberOps.ts:138-141) → Numbers.ts setBitRange.
func handleSetBitRange(s *ScriptState) error {
	end := s.PopInt()
	start := s.PopInt()
	num := s.PopInt()
	s.PushInt(jsSetBitRange(num, start, end))
	return nil
}

// TS CLEARBIT_RANGE (NumberOps.ts:143-146) → Numbers.ts clearBitRange.
func handleClearBitRange(s *ScriptState) error {
	end := s.PopInt()
	start := s.PopInt()
	num := s.PopInt()
	s.PushInt(jsClearBitRange(num, start, end))
	return nil
}

// TS SETBIT_RANGE_TOINT (NumberOps.ts:154-163):
//
//	const clearedBitRange = clearBitRange(num, startBit, endBit);
//	const maxValue = MASK[endBit - startBit + 1];
//	let assignValue = value;
//	if (value > maxValue) {
//	    assignValue = maxValue;
//	}
//	state.pushInt(clearedBitRange | (assignValue << startBit));
//
// A value too large for the field is CLAMPED to the field's maximum, not
// truncated to its low bits: setbit_range_toint(0, 5, 0, 1) is 3, where
// masking gave 1. A negative value is below maxValue, so it is not clamped
// and its sign bits spill into the bits above the field, exactly as in TS.
// (For a 32-bit-wide field MASK[32] is -1, so any non-negative value clamps
// to -1 — also what TS does.)
func handleSetBitRangeToInt(s *ScriptState) error {
	end := s.PopInt()
	start := s.PopInt()
	value := s.PopInt()
	num := s.PopInt()
	cleared := jsClearBitRange(num, start, end)
	assign := value
	if maxValue, ok := jsBitRangeMask(end - start + 1); ok && value > maxValue {
		assign = maxValue
	}
	s.PushInt(cleared | jsShl(assign, start))
	return nil
}

// -- Random --
//
// TS uses the shared JavaRandom PRNG (java.util.Random port); goscape uses
// math/rand/v2 — sequences differ but the distribution contract is the same.
// At the 254 pin (TS NumberOps.ts:31-39 @2e3bcf43) RANDOM/RANDOMINC moved
// off nextInt onto nextDouble:
//
//	[ScriptOpcode.RANDOM]:    state.pushInt(JavaRandom.nextDouble() * n);
//	[ScriptOpcode.RANDOMINC]: state.pushInt(JavaRandom.nextDouble() * (n + 1));
//
// pushInt coerces via toInt32 (truncation toward zero), so:
//   - bound > 0: uniform over [0, bound) — same as rand.IntN(bound).
//   - bound == 0: always 0.
//   - bound < 0: nextDouble()*bound ∈ (bound, 0], truncated toward zero —
//     uniform over {bound+1, ..., 0}, i.e. -rand.IntN(-bound). The 43e02957
//     RangeError on negative bounds is GONE (nextDouble has no bound guard).

// randTruncDouble mirrors TS `toInt32(nextDouble() * bound)` for any sign
// of bound (see the block comment above).
func randTruncDouble(bound int) int {
	return random.TruncN(bound)
}

func handleRandom(s *ScriptState) error {
	n := s.PopInt()
	s.PushInt(randTruncDouble(n))
	return nil
}

func handleRandomInc(s *ScriptState) error {
	n := s.PopInt()
	s.PushInt(randTruncDouble(n + 1))
	return nil
}

// -- Trig + INTERPOLATE (S5j) --
//
// Trig uses 16384-step "RuneScript degrees" (a full circle = 16384).
// Sin/cos return values are scaled by 16384 to give integer fixed-point
// output. Atan2 returns the same 16384-step degree representation.

const trigScale = 16384.0

// trigStep is the per-step angle in radians, copied verbatim from TS Trig
// (src/util/Trig.ts:6 — `const size = 3.834951969714103e-4`). TS uses this
// exact float literal (NOT a recomputed 2π/16384) to build its sin/cos table,
// so reproducing the literal keeps the argument bit-identical.
const trigStep = 3.834951969714103e-4

// atan2Scale converts radians to RuneScript degrees (16384 / 2π), copied
// verbatim from TS Trig.atan2 (src/util/Trig.ts:18) so the product is
// bit-identical rather than depending on how Go folds 16384/(2*math.Pi).
const atan2Scale = 2607.5945876176133

// handleSinDeg pops a 16384-step angle and pushes trunc(sin(angle) * 16384).
// M18: TS Trig._sin (Trig.ts:8) is `(Math.sin(index * size) * 16384.0) | 0` —
// truncation toward zero, not rounding. goscape's table is computed on the fly
// with the same per-index formula, so int() (truncating) replaces math.Round.
func handleSinDeg(s *ScriptState) error {
	angle := s.PopInt() & 0x3fff
	s.PushInt(int(math.Sin(float64(angle)*trigStep) * trigScale))
	return nil
}

// handleCosDeg pops a 16384-step angle and pushes trunc(cos(angle) * 16384).
// M18: mirrors TS Trig._cos (Trig.ts:9) `(Math.cos(index * size) * 16384.0) | 0`.
func handleCosDeg(s *ScriptState) error {
	angle := s.PopInt() & 0x3fff
	s.PushInt(int(math.Cos(float64(angle)*trigStep) * trigScale))
	return nil
}

// handleAtan2Deg pushes the 16384-step representation of atan2(y, x), masked
// to [0, 16383].
//
// Operand order: TS NumberOps.ts:173-175 is
// `Trig.atan2(state.popInt(), state.popInt())` with `Trig.atan2(y, x)`
// (Trig.ts:17), and JS evaluates arguments left to right — so y is the FIRST
// pop (top of stack) and x the second. That matches the command signature in
// content, `[command,atan2_deg](int $x, int $y)`: x is pushed first, y last.
// goscape used to read the top of stack as x, i.e. computed atan2(x, y).
//
// Rounding: JS Math.round rounds halves toward +Infinity (Math.round(-2.5)
// is -2), unlike Go's math.Round (away from zero), hence Floor(v + 0.5).
func handleAtan2Deg(s *ScriptState) error {
	y := s.PopInt()
	x := s.PopInt()
	res := int(math.Floor(math.Atan2(float64(y), float64(x))*atan2Scale+0.5)) & 0x3fff
	s.PushInt(res)
	return nil
}

// handleInterpolate pops [y0, y1, x0, x1, x] (x on top) and pushes
// floor((y1-y0)/(x1-x0)) * (x-x0) + y0, matching TS NumberOps.ts:42-47
// INTERPOLATE (floor applies to the slope BEFORE multiplying by the run).
//
// L24: computed in float64 to mirror TS exactly. TS has no div-by-zero guard:
// when x1==x0 the slope is ±Infinity (or NaN when y1==y0), and the final
// pushInt's toInt32 maps Inf/NaN to 0 — so the de-facto TS result is 0, not the
// y0 the prior Go guard returned. The float64 path reproduces that naturally
// (floatToInt32 of ±Inf/NaN == 0) and also tracks TS's float rounding for the
// >2^53 product range, where an integer floor-div*run would wrap differently.
func handleInterpolate(s *ScriptState) error {
	x := s.PopInt()
	x1 := s.PopInt()
	x0 := s.PopInt()
	y1 := s.PopInt()
	y0 := s.PopInt()
	lerp := math.Floor(float64(y1-y0)/float64(x1-x0))*float64(x-x0) + float64(y0)
	s.PushInt(floatToInt32(lerp))
	return nil
}

// -- S5k: coord unpack + distance --
//
// Coords pack as (level << 28) | (x << 14) | z with 14-bit x/z and 4-bit
// level. TS calls the level "y" (so COORDY returns the level). All three
// COORD* handlers pop a packed coord and push one component.

// L18: COORD*/DISTANCE validate the packed coord with checkCoord (TS
// CoordValid) before unpacking — a negative (out-of-range, incl. the -1 null
// sentinel) aborts the script, where the prior raw bit-unpack silently masked.
func handleCoordX(s *ScriptState) error {
	_, x, _, err := checkCoord(s.PopInt(), "COORDX")
	if err != nil {
		return err
	}
	s.PushInt(x)
	return nil
}

// handleCoordY pushes the level. TS naming convention: "y" = vertical
// plane (level 0..3), not the world-space Y axis.
func handleCoordY(s *ScriptState) error {
	level, _, _, err := checkCoord(s.PopInt(), "COORDY")
	if err != nil {
		return err
	}
	s.PushInt(level)
	return nil
}

func handleCoordZ(s *ScriptState) error {
	_, _, z, err := checkCoord(s.PopInt(), "COORDZ")
	if err != nil {
		return err
	}
	s.PushInt(z)
	return nil
}

// handleDistance pops two packed coords and pushes the king-move
// (Chebyshev) distance — max(|dx|, |dz|). Matches TS CoordGrid.distanceToSW.
// Pop order: popInts(2) = [c1, c2] with c2 on top; TS validates c1 then c2.
func handleDistance(s *ScriptState) error {
	c2 := s.PopInt()
	c1 := s.PopInt()
	_, x1, z1, err := checkCoord(c1, "DISTANCE")
	if err != nil {
		return err
	}
	_, x2, z2, err := checkCoord(c2, "DISTANCE")
	if err != nil {
		return err
	}
	dx := x1 - x2
	if dx < 0 {
		dx = -dx
	}
	dz := z1 - z2
	if dz < 0 {
		dz = -dz
	}
	if dx > dz {
		s.PushInt(dx)
	} else {
		s.PushInt(dz)
	}
	return nil
}

// handleDateMinutes (DATE_MINUTES, opcode 4629) pushes whole minutes elapsed
// since the Unix epoch. Mirrors TS NumberOps.ts:181-184 @1d25566c:
//
//	const currentMs = performance.timeOrigin + performance.now();
//	state.pushInt(Math.floor(currentMs / 60000));
//
// `performance.timeOrigin + performance.now()` is wall-clock milliseconds
// since the epoch, so time.Now() is the direct equivalent. RuneScript
// signature `[command,date_minutes]()(int)` (Content engine.rs2 @2b62ae68d).
func handleDateMinutes(s *ScriptState) error {
	s.PushInt(int(time.Now().UnixMilli() / 60000))
	return nil
}

// handleDateRuneday (DATE_RUNEDAY, opcode 4630) pushes the "runeday": whole
// days since the epoch, minus the 11745-day offset that anchors day 0 to
// 2002-02-27 (RuneScape membership launch). Mirrors TS NumberOps.ts:186-189
// @1d25566c:
//
//	const currentMs = performance.timeOrigin + performance.now();
//	state.pushInt(Math.floor(currentMs / 86400000) - 11745);
//
// RuneScript signature `[command,date_runeday]()(int)`.
func handleDateRuneday(s *ScriptState) error {
	s.PushInt(int(time.Now().UnixMilli()/86400000) - 11745)
	return nil
}
