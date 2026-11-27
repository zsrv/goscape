package world

import (
	"bufio"
	"bytes"
	"slices"
	"strings"
	"testing"

	io2 "github.com/zsrv/goscape/pkg/io/isaac"
	"github.com/zsrv/goscape/pkg/objtype"
	"github.com/zsrv/goscape/pkg/script"
)

// captureMessages points p's output at a buffer and returns a function that
// reads back the MESSAGE_GAME lines written since.
func captureMessages(t *testing.T, p *Player) func() []string {
	t.Helper()
	seed := [4]uint32{1, 2, 3, 4}
	var out bytes.Buffer
	p.client.encryptor = io2.New(seed)
	p.client.bufw = bufio.NewWriter(&out)
	return func() []string {
		t.Helper()
		_ = p.client.bufw.Flush()
		var lines []string
		for _, pk := range decodeGameStream(t, out.Bytes(), seed) {
			if pk.name == "MESSAGE_GAME" {
				lines = append(lines, strings.TrimSuffix(string(pk.payload), "\n"))
			}
		}
		return lines
	}
}

// TestHandlers_DebugNoTriggerMessage pins the `else if
// (Environment.NODE_DEBUG)` arm of six TS packet handlers: when no script
// answers the input, a debug world tells the player which trigger is
// missing —
//
//	player.messageGame(`No trigger for [if_button,${com.comName}]`);                           IfButtonHandler.ts:33
//	player.messageGame(`No trigger for [${ServerTriggerType.toString(trigger)},${com.comName}]`);   InvButtonHandler.ts:60
//	player.messageGame(`No trigger for [inv_buttond,${com.comName}]`);                         InvButtonDHandler.ts:46
//	player.messageGame(`No trigger for [${ServerTriggerType.toString(trigger)},${type.debugname}]`); OpHeldHandler.ts:77
//	player.messageGame(`No trigger for [opheldt,${spellCom.comName}]`);                        OpHeldTHandler.ts:58
//	player.messageGame(`No trigger for [opheldu,${objType.debugname}]`);                       OpHeldUHandler.ts:106
//
// (@9aadcec4) — and any other world says nothing. OPHELDT and OPHELDU follow
// it with their unconditional "Nothing interesting happens.". goscape had
// the default-op one (Player.ts:1105) and none of these six.
func TestHandlers_DebugNoTriggerMessage(t *testing.T) {
	cases := []struct {
		name string
		// run sets up a world with no matching script and sends the packet.
		run func(t *testing.T, debug bool) []string
		// want is what a debug world sends; offDebug what any other sends.
		want, offDebug []string
	}{
		{
			name: "IF_BUTTON",
			run: func(t *testing.T, debug bool) []string {
				s := newTestServer(t)
				s.cfg.NodeDebug = debug
				s.scriptProvider = script.NewProvider()
				p, _ := newTestPlayer(t)
				p.client.server = s
				seedComponentTypes(t, s, map[int]*objtype.ComponentType{
					7: {RootLayer: 7, ButtonType: objtype.Button, ComName: "bank:deposit"},
				})
				p.tabs[0] = 7
				read := captureMessages(t, p)
				_, _ = s.handleIfButton(p, []byte{0, 7})
				return read()
			},
			want: []string{"No trigger for [if_button,bank:deposit]"},
		},
		{
			name: "INV_BUTTON2",
			run: func(t *testing.T, debug bool) []string {
				s, p := setupInvButtonServer(t)
				s.cfg.NodeDebug = debug
				seedComponentTypes(t, s, map[int]*objtype.ComponentType{
					149: {RootLayer: 149, ComName: "inventory:inv", InventoryOptions: []string{"a", "b", "", "", ""}},
				})
				p.tabs[0] = 149
				read := captureMessages(t, p)
				_, _ = s.handleInvButton(p, invButtonPayload(555, 3, 149), 2)
				return read()
			},
			want: []string{"No trigger for [inv_button2,inventory:inv]"},
		},
		{
			name: "INV_BUTTOND",
			run: func(t *testing.T, debug bool) []string {
				s, p := setupInvButtonServer(t)
				s.cfg.NodeDebug = debug
				seedComponentTypes(t, s, map[int]*objtype.ComponentType{
					149: {RootLayer: 149, ComName: "inventory:inv", Draggable: true},
				})
				p.tabs[0] = 149
				read := captureMessages(t, p)
				_, _ = s.handleInvButtonD(p, invButtonDPayload(149, 3, 5))
				return read()
			},
			want: []string{"No trigger for [inv_buttond,inventory:inv]"},
		},
		{
			name: "OPHELD1",
			run: func(t *testing.T, debug bool) []string {
				s, p := setupOpHeldServer(t)
				s.cfg.NodeDebug = debug
				read := captureMessages(t, p)
				_, _ = handleOpHeld1(p, opHeldPayload(555, 3, 149))
				return read()
			},
			want: []string{"No trigger for [opheld1,test_held]"},
		},
		{
			name: "OPHELDT",
			run: func(t *testing.T, debug bool) []string {
				s, p := setupOpHeldServer(t)
				s.cfg.NodeDebug = debug
				seedComponentTypes(t, s, map[int]*objtype.ComponentType{
					149: {RootLayer: 149, Interactable: true, Usable: true},
					200: {RootLayer: 200, ComName: "magic:wind_strike", ActionTarget: objtype.ComActionTargetHeld},
				})
				p.tabs[1] = 200
				read := captureMessages(t, p)
				_, _ = handleOpHeldT(p, opHeldTPayload(555, 3, 149, 200))
				return read()
			},
			want:     []string{"No trigger for [opheldt,magic:wind_strike]", "Nothing interesting happens."},
			offDebug: []string{"Nothing interesting happens."},
		},
		{
			name: "OPHELDU",
			run: func(t *testing.T, debug bool) []string {
				s, p := setupOpHeldUServer(t)
				s.cfg.NodeDebug = debug
				read := captureMessages(t, p)
				// 777 (slot 5) used on 555 (slot 3): the line names 555.
				_, _ = handleOpHeldU(p, opHeldUPayload(555, 3, 149, 777, 5, 149))
				return read()
			},
			want:     []string{"No trigger for [opheldu,test_held]", "Nothing interesting happens."},
			offDebug: []string{"Nothing interesting happens."},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.run(t, true); !slices.Equal(got, tc.want) {
				t.Errorf("debug world: got %q, want %q", got, tc.want)
			}
			if got := tc.run(t, false); !slices.Equal(got, tc.offDebug) {
				t.Errorf("non-debug world: got %q, want %q", got, tc.offDebug)
			}
		})
	}
}
