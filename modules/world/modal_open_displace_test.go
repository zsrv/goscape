package world

import "testing"

// h-interface-1: TS Player.openMainModal (Player.ts:1928-1950 at 225),
// openChatModal (Player.ts:1952-1972 at 225), openSideModal (Player.ts
// :1975-1995 at 225), and openMainSideModal→openMainModalSide
// (Player.ts:2004-2018 at 225 / :2009-2021 at 244) write `new IfClose()`
// eagerly per displaced slot BEFORE refreshModal triggers the new-modal
// open packet. The "close-then-open" wire sequence is what makes any
// client-side IF_CLOSE listener fire before the new modal's open packet
// repaints the screen — without it, the client never sees the close
// signal for the displaced slot.
//
// Goscape's pre-fix OpenMain/OpenChat/OpenSide/OpenMainModalSide cleared
// the displaced slot's bits but did NOT set refreshModalClose, so
// encodeOut sent only the new IF_OPEN packet — TS-faithful clients
// missed the close-listener wire event.
//
// Post-fix: each method sets p.refreshModalClose = true when
// displacing a slot. encodeOut (player.go:466-477) writes IF_CLOSE
// first, then the new IF_OPEN — matching the TS order.
//
// TS's per-slot IfClose writes (potentially two: one each for the
// two displaced slots) coalesce into goscape's single IF_CLOSE flag,
// because the wire packet is a close-all-modals signal on the client
// — 1 and 2 are functionally identical from the client's perspective.
//
// Self-displacement (e.g. OpenMain with main already open and no
// other slot open) does NOT set the close flag — TS uses |= MAIN
// without a prior-state check, and the new IF_OPEN repaints the slot
// directly.
//
// TUT bit is intentionally ignored by the displacement check — TS
// gates IfClose only on CHAT/MAIN/SIDE, not on TUT (the tutorial
// overlay is independent).
//
// Toggle-revert RED proof: remove the `if displaced {
// p.refreshModalClose = true }` guard in each open method. The
// displacement tests then read p.refreshModalClose=false and fail
// with the cited TS reference.

func TestOpenMain_DisplacesChat_SetsRefreshModalClose(t *testing.T) {
	p, _ := newTestPlayer(t)
	p.modalState = modalStateChat
	p.modalChat = 100
	p.refreshModalClose = false

	p.OpenMain(200)

	if !p.refreshModalClose {
		t.Errorf("refreshModalClose: got false, want true (TS Player.openMainModal:1929-1934 writes IfClose when chat was open — h-interface-1)")
	}
	if p.modalMain != 200 {
		t.Errorf("modalMain: got %d, want 200", p.modalMain)
	}
	if p.modalChat != -1 {
		t.Errorf("modalChat: got %d, want -1 (cleared by main open)", p.modalChat)
	}
}

func TestOpenMain_DisplacesSide_SetsRefreshModalClose(t *testing.T) {
	p, _ := newTestPlayer(t)
	p.modalState = modalStateSide
	p.modalSide = 101
	p.refreshModalClose = false

	p.OpenMain(201)

	if !p.refreshModalClose {
		t.Errorf("refreshModalClose: got false, want true (TS Player.openMainModal:1936-1940 writes IfClose when side was open — h-interface-1)")
	}
	if p.modalMain != 201 {
		t.Errorf("modalMain: got %d, want 201", p.modalMain)
	}
	if p.modalSide != -1 {
		t.Errorf("modalSide: got %d, want -1 (cleared by main open)", p.modalSide)
	}
}

func TestOpenMain_NoDisplacement_DoesNotSetRefreshModalClose(t *testing.T) {
	p, _ := newTestPlayer(t)
	p.modalState = modalStateNone
	p.refreshModalClose = false

	p.OpenMain(202)

	if p.refreshModalClose {
		t.Errorf("refreshModalClose: got true, want false (no slot displaced — TS gates IfClose on prior CHAT/SIDE bit; h-interface-1)")
	}
}

func TestOpenMain_SelfDisplacement_DoesNotSetRefreshModalClose(t *testing.T) {
	// Pre-existing main is replaced by a new main com. TS does not
	// write IfClose for self-displacement (Player.ts:1929-1941 only
	// checks CHAT/SIDE bits).
	p, _ := newTestPlayer(t)
	p.modalState = modalStateMain
	p.modalMain = 300
	p.refreshModalClose = false

	p.OpenMain(301)

	if p.refreshModalClose {
		t.Errorf("refreshModalClose: got true, want false (self-displacement of main is not a close in TS — h-interface-1)")
	}
	if p.modalMain != 301 {
		t.Errorf("modalMain: got %d, want 301 (replaced)", p.modalMain)
	}
}

func TestOpenMain_TutOnly_DoesNotSetRefreshModalClose(t *testing.T) {
	// TUT is independent of CHAT/MAIN/SIDE; TS does not write IfClose
	// when only TUT is open.
	p, _ := newTestPlayer(t)
	p.modalState = modalStateTut
	p.refreshModalClose = false

	p.OpenMain(400)

	if p.refreshModalClose {
		t.Errorf("refreshModalClose: got true, want false (TUT is not a chat/side slot — TS gates IfClose on CHAT/SIDE only; h-interface-1)")
	}
	if p.modalState&modalStateTut == modalStateNone {
		t.Errorf("modalState: TUT bit cleared (modalState=%#x); TUT must survive a main open — M8 invariant", p.modalState)
	}
}

func TestOpenChat_DisplacesMain_SetsRefreshModalClose(t *testing.T) {
	p, _ := newTestPlayer(t)
	p.modalState = modalStateMain
	p.modalMain = 500
	p.refreshModalClose = false

	p.OpenChat(501)

	if !p.refreshModalClose {
		t.Errorf("refreshModalClose: got false, want true (TS Player.openChatModal:1955-1960 writes IfClose when main was open — h-interface-1)")
	}
	if p.modalChat != 501 {
		t.Errorf("modalChat: got %d, want 501", p.modalChat)
	}
	// TS openChatModal's MAIN arm writes `this.modalChat = -1` — not
	// modalMain (Player.ts:1968-1972 @3c16994c). The displaced main keeps
	// its id; only its state bit goes.
	if p.modalMain != 500 {
		t.Errorf("modalMain: got %d, want 500 (TS leaves the displaced main's id in its slot)", p.modalMain)
	}
	if p.modalState&modalStateMain != modalStateNone {
		t.Error("modalState: MAIN bit must be cleared")
	}
}

func TestOpenChat_DisplacesSide_SetsRefreshModalClose(t *testing.T) {
	p, _ := newTestPlayer(t)
	p.modalState = modalStateSide
	p.modalSide = 600
	p.refreshModalClose = false

	p.OpenChat(601)

	if !p.refreshModalClose {
		t.Errorf("refreshModalClose: got false, want true (TS Player.openChatModal:1962-1966 writes IfClose when side was open — h-interface-1)")
	}
}

func TestOpenChat_NoDisplacement_DoesNotSetRefreshModalClose(t *testing.T) {
	p, _ := newTestPlayer(t)
	p.modalState = modalStateNone
	p.refreshModalClose = false

	p.OpenChat(602)

	if p.refreshModalClose {
		t.Errorf("refreshModalClose: got true, want false (no slot displaced; h-interface-1)")
	}
}

func TestOpenSide_DisplacesMain_SetsRefreshModalClose(t *testing.T) {
	p, _ := newTestPlayer(t)
	p.modalState = modalStateMain
	p.modalMain = 700
	p.refreshModalClose = false

	p.OpenSide(701)

	if !p.refreshModalClose {
		t.Errorf("refreshModalClose: got false, want true (TS Player.openSideModal:1981-1985 writes IfClose when main was open — h-interface-1)")
	}
}

func TestOpenSide_DisplacesChat_SetsRefreshModalClose(t *testing.T) {
	p, _ := newTestPlayer(t)
	p.modalState = modalStateChat
	p.modalChat = 800
	p.refreshModalClose = false

	p.OpenSide(801)

	if !p.refreshModalClose {
		t.Errorf("refreshModalClose: got false, want true (TS Player.openSideModal:1987-1991 writes IfClose when chat was open — h-interface-1)")
	}
}

func TestOpenSide_NoDisplacement_DoesNotSetRefreshModalClose(t *testing.T) {
	p, _ := newTestPlayer(t)
	p.modalState = modalStateNone
	p.refreshModalClose = false

	p.OpenSide(802)

	if p.refreshModalClose {
		t.Errorf("refreshModalClose: got true, want false (no slot displaced; h-interface-1)")
	}
}

func TestOpenMainModalSide_DisplacesChat_SetsRefreshModalClose(t *testing.T) {
	// TS openMainModalSide (Player.ts:2010-2014 at 244 9aadcec4; was
	// openMainSideModal at 225) writes IfClose only when CHAT was open.
	// MAIN and SIDE are about to be set to new coms — TS uses |= for
	// them with no prior-state IfClose.
	p, _ := newTestPlayer(t)
	p.modalState = modalStateChat
	p.modalChat = 900
	p.refreshModalClose = false

	p.OpenMainModalSide(901, 902)

	if !p.refreshModalClose {
		t.Errorf("refreshModalClose: got false, want true (TS Player.openMainModalSide:2010-2014 writes IfClose when chat was open — h-interface-1)")
	}
	if p.modalMain != 901 || p.modalSide != 902 {
		t.Errorf("modal slots: main=%d (want 901), side=%d (want 902)", p.modalMain, p.modalSide)
	}
	if p.modalChat != -1 {
		t.Errorf("modalChat: got %d, want -1 (cleared by main/side open)", p.modalChat)
	}
}

func TestOpenMainModalSide_MainSidePriorOnly_DoesNotSetRefreshModalClose(t *testing.T) {
	// Pre-existing main+side replaced silently; TS gates IfClose on
	// CHAT only — replacing main/side themselves is not a close.
	p, _ := newTestPlayer(t)
	p.modalState = modalStateMain | modalStateSide
	p.modalMain = 950
	p.modalSide = 951
	p.refreshModalClose = false

	p.OpenMainModalSide(960, 961)

	if p.refreshModalClose {
		t.Errorf("refreshModalClose: got true, want false (TS gates IfClose on prior CHAT bit only; replacing main/side themselves is silent — h-interface-1)")
	}
	if p.modalMain != 960 || p.modalSide != 961 {
		t.Errorf("modal slots: main=%d (want 960), side=%d (want 961)", p.modalMain, p.modalSide)
	}
}

// TestModalOpen_DisplacementMatchesTS walks TS's four open*Modal methods
// (Player.ts:1935-2021 @3c16994c; openChat and openMainModalSide are this pin's names for openChatModal and openMainSideModal) through every displacement, asserting the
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
