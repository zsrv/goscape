package world

import (
	"testing"

	io2 "github.com/zsrv/goscape/pkg/io/isaac"
	gameserver "github.com/zsrv/goscape/pkg/io/protocol/game/server"
)

// TS Player.openMainModal / openChatModal / openSideModal /
// openMainSideModal (Player.ts:1995-2105 @1d25566c) write `new IfClose()`
// on the spot, once for every modal slot the new modal displaces, and do not
// touch refreshModalClose (only closeModal sets it, Player.ts:813).
//
// goscape raised refreshModalClose instead, so a single IF_CLOSE left at the
// end of the tick from encodeOut. The stream differed in two ways: where the
// IF_CLOSE sits relative to the packets the script sends after if_open*, and
// how many there are when two slots are displaced.
//
// From RUNNING both servers (scenario "trade", the tick both players accept
// the first screen and [if_openmain tradeconfirm] displaces the side
// inventory): Engine-TS sent … IF_SETTEXT 0de50a, IF_CLOSE, IF_SETTEXT 0dcf…,
// PLAYER_INFO, NPC_INFO, UPDATE_INV_FULL ×2, UPDATE_RUNWEIGHT,
// IF_OPENMAIN 0d73; goscape sent the IF_CLOSE after UPDATE_RUNWEIGHT.
//
// The table is the output of RUNNING the four TS methods, lifted verbatim
// from Player.ts onto a stub that counts write() calls
// (tools/serverdiff/ts/lift/modalopen.ts): for each set of modals already
// open and each open call, the number of IF_CLOSE packets written inline.
// refreshModalClose was false after every one of them.
func TestModalOpen_WritesIfCloseInlinePerDisplacedSlot(t *testing.T) {
	setups := []struct {
		name string
		do   func(p *Player)
	}{
		{"nothing", func(*Player) {}},
		{"main", func(p *Player) { p.OpenMain(10) }},
		{"chat", func(p *Player) { p.OpenChat(20) }},
		{"side", func(p *Player) { p.OpenSide(30) }},
		{"main+side", func(p *Player) { p.OpenMainModalSide(10, 30) }},
		{"chat then side", func(p *Player) { p.OpenChat(20); p.OpenSide(30) }},
	}
	opens := []struct {
		name string
		do   func(p *Player)
	}{
		{"openMain", func(p *Player) { p.OpenMain(11) }},
		{"openChat", func(p *Player) { p.OpenChat(21) }},
		{"openSide", func(p *Player) { p.OpenSide(31) }},
		{"openMainSide", func(p *Player) { p.OpenMainModalSide(11, 31) }},
	}
	// rows: setups; columns: opens
	want := [][]int{
		{0, 0, 0, 0}, // nothing
		{0, 1, 1, 0}, // main
		{1, 0, 1, 1}, // chat
		{1, 1, 0, 0}, // side
		{1, 2, 1, 0}, // main+side
		{1, 1, 0, 0}, // chat then side
	}
	for si, setup := range setups {
		for oi, open := range opens {
			t.Run(setup.name+"/"+open.name, func(t *testing.T) {
				p, cc := newTestPlayer(t)
				setup.do(p) // no encryptor yet: nothing is written
				p.refreshModalClose = false
				seed := [4]uint32{1, 2, 3, 4}
				p.client.encryptor = io2.New(seed)

				received := drainConn(t, cc)
				open.do(p)
				_ = p.client.flushWrite()
				got := <-received

				dec := io2.New(seed)
				for i, b := range got {
					if op := byte(int(b) - int(dec.GetNext())); op != gameserver.OpIfClose.Opcode {
						t.Fatalf("byte %d on the wire is opcode %d, want only IF_CLOSE (%d)", i, op, gameserver.OpIfClose.Opcode)
					}
				}
				if len(got) != want[si][oi] {
					t.Errorf("IF_CLOSE packets written inline: got %d, want %d", len(got), want[si][oi])
				}
				if p.refreshModalClose {
					t.Error("refreshModalClose set; TS leaves it alone in open*Modal")
				}
			})
		}
	}
}

// TestModalOpen_DisplacementMatchesTS walks TS's four open*Modal methods
// (Player.ts:1995-2104 @1d25566c) through every displacement, asserting the
// slot values TS leaves behind — including the two methods that clear the
// wrong slot:
//
//	openChatModal: MAIN open → modalChat = -1 (sic);  SIDE open → modalChat = -1 (sic)
//	openSideModal: MAIN open → modalChat = -1 (sic);  CHAT open → modalSide = -1 (sic)
//
// Slots start at -1, as in TS. Every expected row was produced by running
// the four TS methods, extracted verbatim, through the same sequence under
// bun.
func TestModalOpen_DisplacementMatchesTS(t *testing.T) {
	type slots struct{ main, chat, side int }
	const M, C, S = modalStateMain, modalStateChat, modalStateSide
	cases := []struct {
		name      string
		setup     func(p *Player)
		open      func(p *Player)
		want      slots
		wantState int
	}{
		{"fresh player: slots are -1", func(*Player) {}, func(*Player) {}, slots{-1, -1, -1}, modalStateNone},
		{"chat over main: main id stays", func(p *Player) { p.OpenMain(10) },
			func(p *Player) { p.OpenChat(20) }, slots{10, 20, -1}, C},
		{"chat over side: side id stays", func(p *Player) { p.OpenSide(30) },
			func(p *Player) { p.OpenChat(20) }, slots{-1, 20, 30}, C},
		{"chat over main+side: both ids stay", func(p *Player) { p.OpenMainModalSide(10, 30) },
			func(p *Player) { p.OpenChat(20) }, slots{10, 20, 30}, C},
		{"side over main: main id stays", func(p *Player) { p.OpenMain(10) },
			func(p *Player) { p.OpenSide(30) }, slots{10, -1, 30}, S},
		{"side over chat: chat id stays", func(p *Player) { p.OpenChat(20) },
			func(p *Player) { p.OpenSide(30) }, slots{-1, 20, 30}, S},
		{"main over chat: chat cleared", func(p *Player) { p.OpenChat(20) },
			func(p *Player) { p.OpenMain(10) }, slots{10, -1, -1}, M},
		{"main over side: side cleared", func(p *Player) { p.OpenSide(30) },
			func(p *Player) { p.OpenMain(10) }, slots{10, -1, -1}, M},
		{"main over a stale chat id (bit already clear): left alone",
			func(p *Player) { p.OpenChat(20); p.OpenSide(30) }, // chat id 20 is stale now
			func(p *Player) { p.OpenMain(10) }, slots{10, 20, -1}, M},
		{"main+side over chat: chat cleared", func(p *Player) { p.OpenChat(20) },
			func(p *Player) { p.OpenMainModalSide(10, 30) }, slots{10, -1, 30}, M | S},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p, _ := newTestPlayer(t)
			tc.setup(p)
			tc.open(p)
			if got := (slots{p.modalMain, p.modalChat, p.modalSide}); got != tc.want {
				t.Errorf("slots (main, chat, side): got %v, want %v", got, tc.want)
			}
			if got := p.modalState &^ modalStateTut; got != tc.wantState {
				t.Errorf("modalState: got %#x, want %#x", got, tc.wantState)
			}
		})
	}
}
