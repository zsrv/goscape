package script

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"testing"

	"github.com/zsrv/goscape/pkg/colorconv"
)

//go:embed testdata/ts225_playerops_vectors.txt
var playerOpsVectors string

// vecPlayers calls fn for every bound player.
func vecPlayers(fx *vecFixture, fn func(p *recPlayer)) {
	for _, p := range []*recPlayer{fx.p1, fx.p2} {
		if p != nil {
			fn(p)
		}
	}
}

// vecRun runs another opcode on the fixture's state, with the given ints
// pushed and the int operand forced to operand, and discards what it pushes.
func vecRun(fx *vecFixture, op Opcode, operand int32, ints ...int) {
	fx.t.Helper()
	saved := fx.s.Script.IntOperands[0]
	fx.s.Script.IntOperands[0] = operand
	for _, v := range ints {
		fx.s.PushInt(v)
	}
	if err := handlers[op](fx.s); err != nil {
		fx.t.Fatalf("%s: prep %s: %v", fx.row, op, err)
	}
	fx.s.ISP = 0
	fx.s.Script.IntOperands[0] = saved
}

func vecPlayerPreps(t *testing.T) map[string]func(*vecFixture, string) {
	atoi := func(s string) int {
		n, err := strconv.Atoi(s)
		if err != nil {
			t.Fatal(err)
		}
		return n
	}
	preps := vecCommonPreps(t)
	preps["trigger"] = func(fx *vecFixture, arg string) { fx.s.Trigger = ServerTriggerType(atoi(arg)) }
	preps["noaccess"] = func(fx *vecFixture, _ string) { vecPlayers(fx, func(p *recPlayer) { p.canAccessValue = false }) }
	preps["lowmem"] = func(fx *vecFixture, _ string) { vecPlayers(fx, func(p *recPlayer) { p.lowMemoryValue = true }) }
	preps["lastmove"] = func(fx *vecFixture, arg string) { vecPlayers(fx, func(p *recPlayer) { p.lastMovement = atoi(arg) }) }
	preps["gender"] = func(fx *vecFixture, arg string) { vecPlayers(fx, func(p *recPlayer) { p.genderValue = atoi(arg) }) }
	preps["energy"] = func(fx *vecFixture, arg string) { vecPlayers(fx, func(p *recPlayer) { p.runenergyValue = atoi(arg) }) }
	preps["afk"] = func(fx *vecFixture, _ string) { vecPlayers(fx, func(p *recPlayer) { p.afkEventReadyValue = true }) }
	preps["staff"] = func(fx *vecFixture, arg string) {
		vecPlayers(fx, func(p *recPlayer) { p.staffModLevelValue = atoi(arg) })
	}
	preps["delayed"] = func(fx *vecFixture, _ string) {
		vecPlayers(fx, func(p *recPlayer) { p.busyValue, p.canAccessValue = true, false })
	}
	preps["loggingout"] = func(fx *vecFixture, _ string) { vecPlayers(fx, func(p *recPlayer) { p.loggingOutValue = true }) }
	preps["stats"] = func(fx *vecFixture, arg string) {
		base, cur, _ := strings.Cut(arg, ":")
		vecPlayers(fx, func(p *recPlayer) {
			for i := range p.levels {
				p.baseLevels[i], p.levels[i] = atoi(base), atoi(cur)
			}
		})
	}
	preps["queued"] = func(fx *vecFixture, _ string) {
		proc, proc0 := fx.file.toks["PROC"], fx.file.toks["PROC0"]
		vecPlayers(fx, func(p *recPlayer) {
			p.queueCountByScript = map[int]int{proc: 3}
			p.getTimerFn = func(id uint32) int {
				if int(id) == proc0 {
					return 7
				}
				return -1
			}
		})
	}
	preps["hero"] = func(fx *vecFixture, _ string) {
		vecPlayers(fx, func(p *recPlayer) { fx.world.playersByUID[p.hash64Value] = p })
		if fx.p1 != nil {
			fx.p1.topContributor = 1
			if fx.p2 != nil {
				fx.p1.topContributor = 2
			}
		}
		if fx.p2 != nil {
			fx.p2.topContributor = 2
			if fx.p1 != nil {
				fx.p2.topContributor = 1
			}
		}
	}
	preps["nodebug"] = func(fx *vecFixture, _ string) { fx.s.NodeDebug = false }
	preps["heronobody"] = func(fx *vecFixture, _ string) { vecPlayers(fx, func(p *recPlayer) { p.topContributor = 77 }) }
	preps["hunted"] = func(fx *vecFixture, _ string) {
		vecRun(fx, OpHuntAll, 0, vecX<<14|vecZ, 5, 0)
	}
	preps["huntnext"] = func(fx *vecFixture, _ string) { vecRun(fx, OpHuntNext, 0) }
	return preps
}

// vecPlayerDefaults seeds a bound player's answers with what a freshly
// constructed TS Player answers (the file's "#cfg playerdefaults" line).
func vecPlayerDefaults(fx *vecFixture) {
	raws := fx.file.cfg.extra["playerdefaults"]
	if len(raws) == 0 {
		return
	}
	var d struct {
		LastCom, LastItem, LastSlot, LastUseItem, LastUseSlot, LastTargetSlot int
		Walktrigger, Runenergy, Runweight, Gender, StaffModLevel, Headicons   int
		Members, LowMemory, AfkEventReady                                     bool
		Levels, BaseLevels                                                    []int
		LastMovement, RunVarp                                                 int
	}
	if err := json.Unmarshal(raws[0], &d); err != nil {
		fx.t.Fatal(err)
	}
	vecPlayers(fx, func(p *recPlayer) {
		p.lastComValue, p.lastItemValue, p.lastSlotValue = d.LastCom, d.LastItem, d.LastSlot
		p.lastUseItemValue, p.lastUseSlotValue, p.lastTargetSlotValue = d.LastUseItem, d.LastUseSlot, d.LastTargetSlot
		p.walkTriggerValue, p.runenergyValue, p.runweightValue = d.Walktrigger, d.Runenergy, d.Runweight
		p.genderValue, p.staffModLevelValue, p.headiconsValue = d.Gender, d.StaffModLevel, d.Headicons
		p.membersValue, p.lowMemoryValue, p.afkEventReadyValue = d.Members, d.LowMemory, d.AfkEventReady
		copy(p.levels[:], d.Levels)
		copy(p.baseLevels[:], d.BaseLevels)
		p.lastMovement, p.runVarpID = d.LastMovement, d.RunVarp
		p.curLevelSticks = true
		p.canAccessValue = true
		p.getTimerFn = func(uint32) int { return -1 }
	})
}

// vecPlayerTranslate says, for the ActivePlayer calls that do not read like
// the TS they stand for, what the TS handler does in their place.
//
// Where the TS handler does something itself that goscape hands to the
// player in one call — assigning two fields, converting a colour, composing
// a packet — the translation spells the TS out, so the comparison still
// covers the values; what the player then does with the call is
// modules/world's business.
var vecPlayerTranslate = map[string]func(*vecFixture, vecCall) []string{
	// player.enqueueScript(script, type, delay, args): ints first, then strings
	"P.EnqueueScriptArgs": func(fx *vecFixture, c vecCall) []string {
		tsType := map[PlayerQueueType]int{QueueNormal: 0, QueueLong: 1, QueueEngine: 2, QueueWeak: 3, QueueStrong: 4}[c.args[4].(PlayerQueueType)]
		return []string{fmt.Sprintf("%s enqueueScript(S%d,%d,%d,%s)", c.recv, c.args[0], tsType, c.args[1], vecArgs(fx, c.args[2].([]int), c.args[3].([]string)))}
	},
	// player.setTimer(type, script, args, interval)
	"P.SetTimer": func(fx *vecFixture, c vecCall) []string {
		return []string{fmt.Sprintf("%s setTimer(%d,S%d,%s,%d)", c.recv, c.args[4], c.args[0], vecArgs(fx, c.args[2].([]int), c.args[3].([]string)), c.args[1])}
	},
	// the timer / queue id is an int in TS; -1 stays -1
	"P.ClearTimer": func(_ *vecFixture, c vecCall) []string {
		return []string{fmt.Sprintf("%s clearTimer(%d)", c.recv, int32(c.args[0].(uint32)))}
	},
	// player.cameraPackets.addTail(new CameraInfo(type, x, z, height, speed, multiplier)); a
	// fresh list node carries key 0 and no links
	"P.CamLookAt": func(fx *vecFixture, c vecCall) []string { return []string{vecCamera(fx, c, 1)} },
	"P.CamMoveTo": func(fx *vecFixture, c vecCall) []string { return []string{vecCamera(fx, c, 0)} },
	// closeModal() — its `flush = true` default made explicit
	"P.CloseModal": func(_ *vecFixture, c vecCall) []string {
		if c.args[0] == true {
			return []string{c.recv + " closeModal()"}
		}
		return []string{c.recv + " closeModal(false)"}
	},
	// player.requestLogout = true
	"P.RequestLogout": func(_ *vecFixture, c vecCall) []string { return []string{c.recv + " requestLogout=true"} },
	// player.apRange = n; player.apRangeCalled = true
	"P.SetApRange": func(_ *vecFixture, c vecCall) []string {
		return []string{fmt.Sprintf("%s apRange=%d", c.recv, c.args[0]), c.recv + " apRangeCalled=true"}
	},
	// player.delayed = true; player.delayedUntil = World.currentTick + 1 + n
	"P.SetDelayed": func(fx *vecFixture, c vecCall) []string {
		return []string{c.recv + " delayed=true", fmt.Sprintf("%s delayedUntil=%d", c.recv, fx.world.tick+1+c.args[0].(int))}
	},
	// player.setInteraction(Interaction.SCRIPT, target, ServerTriggerType.AP<X>1 + op - 1 [, spell])
	"P.SetInteractionScriptLoc":     func(fx *vecFixture, c vecCall) []string { return vecInteract(fx, c, int(TriggerApLoc1)-1, false) },
	"P.SetInteractionScriptNpc":     func(fx *vecFixture, c vecCall) []string { return vecInteract(fx, c, int(TriggerApNpc1)-1, false) },
	"P.SetInteractionScriptObj":     func(fx *vecFixture, c vecCall) []string { return vecInteract(fx, c, int(TriggerApObj1)-1, false) },
	"P.SetInteractionScriptPlayer":  func(fx *vecFixture, c vecCall) []string { return vecInteract(fx, c, int(TriggerApPlayer1)-1, false) },
	"P.SetInteractionScriptNpcT":    func(fx *vecFixture, c vecCall) []string { return vecInteract(fx, c, int(TriggerApNpcT), true) },
	"P.SetInteractionScriptPlayerT": func(fx *vecFixture, c vecCall) []string { return vecInteract(fx, c, int(TriggerApPlayerT), true) },
	// player.queueWaypoints(findPath(...)): the route itself is not compared
	"P.Walk": func(_ *vecFixture, c vecCall) []string { return []string{c.recv + " queueWaypoints(route)"} },
	// addXp(stat, xp) — its `allowMulti = true` default made explicit
	"P.AddXP": func(_ *vecFixture, c vecCall) []string {
		return []string{fmt.Sprintf("%s addXp(%d,%d)", c.recv, c.args[0], c.args[1])}
	},
	// player.preventLogoutMessage = text; player.preventLogoutUntil = tick
	"P.SetPreventLogout": func(fx *vecFixture, c vecCall) []string {
		return []string{c.recv + " preventLogoutMessage=" + fx.rec.render(c.args[0]), fmt.Sprintf("%s preventLogoutUntil=%d", c.recv, c.args[1])}
	},
	// new IfSetColour(com, ColorConversion.rgb24to15(colour)); goscape's player converts
	"P.IfSetColour": func(_ *vecFixture, c vecCall) []string {
		return []string{fmt.Sprintf("%s write(IfSetColour(%d,%d))", c.recv, c.args[0], colorconv.Rgb24to15(c.args[1].(int)))}
	},
	// { event_type, account_items: [{ id, name, count }], account_value }
	"P.AddWealthEvent": func(fx *vecFixture, c vecCall) []string {
		evt := c.args[0].(WealthEvent)
		var items []string
		for _, it := range evt.AccountItems {
			id := "null" // ObjType.getByName found nothing
			if it.ID >= 0 {
				id = strconv.Itoa(it.ID)
			}
			items = append(items, fmt.Sprintf("{%s,%s,%d}", id, fx.rec.render(it.Name), it.Count))
		}
		return []string{fmt.Sprintf("%s addWealthEvent({%d,[%s],%d})", c.recv, evt.EventType, strings.Join(items, ","), evt.AccountValue)}
	},
}

func vecArgs(fx *vecFixture, ints []int, strs []string) string {
	var parts []string
	for _, v := range ints {
		parts = append(parts, strconv.Itoa(v))
	}
	for _, v := range strs {
		parts = append(parts, fx.rec.render(v))
	}
	return "[" + strings.Join(parts, ",") + "]"
}

func vecCamera(_ *vecFixture, c vecCall, kind int) string {
	return fmt.Sprintf("%s cameraPackets.addTail(CameraInfo(0,null,null,%d,%d,%d,%d,%d,%d))", c.recv, kind, c.args[0], c.args[1], c.args[2], c.args[3], c.args[4])
}

func vecInteract(fx *vecFixture, c vecCall, base int, spell bool) []string {
	if spell {
		return []string{fmt.Sprintf("%s setInteraction(0,%s,%d,%d)", c.recv, fx.rec.render(c.args[0]), base, c.args[1])}
	}
	return []string{fmt.Sprintf("%s setInteraction(0,%s,%d)", c.recv, fx.rec.render(c.args[0]), base+c.args[1].(int))}
}

// vecProtectDeviation recognises the one kind of row where goscape differs
// from TS on purpose throughout the player commands (SYNC289-D5): the
// instruction's player is bound but the script holds no protected access to
// it, the command is one the compiler requires protected access for, and
// goscape — which keeps that requirement at run time, TS having dropped
// checkedHandler at this pin — reports "script not protected" at the point
// where TS, testing nothing, reads the player and carries on.
func vecProtectDeviation(fx *vecFixture, got, want string) string {
	if !strings.HasPrefix(got, "throw:protect") || strings.HasPrefix(want, "throw:protect") {
		return ""
	}
	bound, protected := "p", "P"
	if fx.row.operand == 1 {
		bound, protected = "q", "Q"
	}
	if strings.Contains(fx.row.setup, bound) && !strings.Contains(fx.row.setup, protected) {
		return "SYNC289-D5 protected access"
	}
	return ""
}

// DELIBERATE DIFFERENCES of the player commands, each pinned by its row count:
//
//   - SYNC289-D5 protected access: see vecProtectDeviation.
//   - SYNC289-D5 p_pausebutton: P_PAUSEBUTTON is `state.execution =
//     ScriptState.PAUSEBUTTON` and reads no pointer at all, so in TS it
//     "works" with no player bound and nobody to resume the script for.
//     goscape requires the protected player on entry.
//   - partial-before-throw: P_DELAY assigns `player.delayed = true` and
//     P_PREVENTLOGOUT `player.preventLogoutMessage` before the validator of
//     their int argument throws on -1, so in TS the aborted script leaves
//     that one field written. goscape makes both requests in one call after
//     the validation and leaves nothing.
//   - idk-past-array: SETIDKIT with a kit of the other gender and
//     SETIDKCOLOUR with slot 5 assign past the end of player.body / .colors
//     in TS, which JavaScript allows and nothing reads; goscape's arrays are
//     fixed and the write is dropped.
func TestPlayerOps_ReferenceVectors(t *testing.T) {
	replayVectors(t, playerOpsVectors, &vecOptions{
		deviation: func(fx *vecFixture, got, want string) string {
			switch fx.row.op {
			case "P_PAUSEBUTTON":
				return "SYNC289-D5 p_pausebutton"
			case "P_DELAY", "P_PREVENTLOGOUT":
				if strings.HasPrefix(got, "throw:null") && strings.HasPrefix(want, "throw:null") {
					return "partial-before-throw"
				}
			case "SETIDKIT", "SETIDKCOLOUR":
				if strings.HasPrefix(got, "ok") && strings.HasPrefix(want, "ok") {
					return "idk-past-array"
				}
			}
			return vecProtectDeviation(fx, got, want)
		},
		want: map[string]int{
			"SYNC289-D5 protected access": 113, "SYNC289-D5 p_pausebutton": 8,
			"partial-before-throw": 8, "idk-past-array": 45,
		},
		rows:      10178,
		preps:     vecPlayerPreps(t),
		translate: vecPlayerTranslate,
		setup: func(fx *vecFixture) {
			vecRegisterScripts(fx)
			vecUseFlags(fx, vecEmptyFlags())
			vecPlayerDefaults(fx)
			fx.s.NodeDebug = true // the generator's node is a debug one
		},
	})
}
