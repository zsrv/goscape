package world

import (
	"io"
	"slices"
	"testing"

	"github.com/zsrv/goscape/pkg/objtype"
)

// TestClearComListenersFiltersByRootLayer pins TS Player.ts:733-737:
// only listeners whose Component.RootLayer matches the arg are removed.
func TestClearComListenersFiltersByRootLayer(t *testing.T) {
	s := newTestServer(t)
	p, cc := newInvListenerTestPlayer(t, s, 1)
	seedComponentTypes(t, s, map[int]*objtype.ComponentType{
		149: {RootLayer: 100},
		200: {RootLayer: 999},
	})
	p.invListenOnCom(93, 149, -1)
	p.invListenOnCom(94, 200, -1)

	received := drainConn(t, cc)
	p.clearComListeners(100)
	p.client.flushWrite()

	got := <-received
	// One UpdateInvStopTransmit packet = 1 opcode + 2 payload = 3 bytes.
	if len(got) != 3 {
		t.Errorf("packet bytes: got %d, want 3 (one StopTransmit)", len(got))
	}
	if _, ok := p.invListeners[149]; ok {
		t.Error("listener at 149 (RootLayer 100) should be removed")
	}
	if _, ok := p.invListeners[200]; !ok {
		t.Error("listener at 200 (RootLayer 999) should be retained")
	}
}

// TestClearComListenersRootMinusOneNoOp pins TS L729-731 early-return.
func TestClearComListenersRootMinusOneNoOp(t *testing.T) {
	s := newTestServer(t)
	p, cc := newInvListenerTestPlayer(t, s, 1)
	seedComponentTypes(t, s, map[int]*objtype.ComponentType{
		149: {RootLayer: 100},
	})
	p.invListenOnCom(93, 149, -1)

	received := drainConn(t, cc)
	p.clearComListeners(-1)
	p.client.flushWrite()

	got := <-received
	if len(got) != 0 {
		t.Errorf("rootCom=-1 should be a no-op; got %d bytes", len(got))
	}
	if _, ok := p.invListeners[149]; !ok {
		t.Error("listener at 149 should remain")
	}
}

// TestClearComListenersUnknownComponentSkipped pins the goscape-
// defensive nil-Component skip: a listener whose com is not in the
// registry must NOT be removed (defensive; TS assumes non-nil).
func TestClearComListenersUnknownComponentSkipped(t *testing.T) {
	s := newTestServer(t)
	p, cc := newInvListenerTestPlayer(t, s, 1)
	// Seed a different component to ensure registry is non-nil.
	seedComponentTypes(t, s, map[int]*objtype.ComponentType{
		1: {RootLayer: 1},
	})
	p.invListenOnCom(93, 9999, -1) // 9999 not in registry

	received := drainConn(t, cc)
	p.clearComListeners(9999)
	p.client.flushWrite()

	got := <-received
	if len(got) != 0 {
		t.Errorf("unknown com should be skipped; got %d bytes", len(got))
	}
	if _, ok := p.invListeners[9999]; !ok {
		t.Error("listener at 9999 (unknown com) should be retained")
	}
}

// TestClearComListeners_MatchesTSIndexLoop pins TS Player.clearComListeners
// (Player.ts:733-744 @9aadcec4), which indexes the invListeners array while
// invStopListenOnCom splices it: the listener that slides into the freed
// slot is skipped. Of adjacent listeners under one root only every other one
// is removed. Expected results were produced by running the TS loop under
// bun on each layout (coms 10-13 have root 50; 20, 21 have root 60).
func TestClearComListeners_MatchesTSIndexLoop(t *testing.T) {
	cases := []struct {
		name        string
		listeners   []int
		wantLeft    []int
		wantStopped int
	}{
		{"three adjacent then other", []int{10, 11, 12, 20}, []int{11, 20}, 2},
		{"interleaved", []int{10, 20, 11, 21, 12}, []int{20, 21}, 3},
		{"other first, two adjacent", []int{20, 10, 11}, []int{20, 11}, 1},
		{"four adjacent", []int{10, 11, 12, 13}, []int{11, 13}, 2},
		{"single", []int{10}, nil, 1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := newTestServer(t)
			p, cc := newInvListenerTestPlayer(t, s, 1)
			seedComponentTypes(t, s, map[int]*objtype.ComponentType{
				10: {RootLayer: 50}, 11: {RootLayer: 50}, 12: {RootLayer: 50}, 13: {RootLayer: 50},
				20: {RootLayer: 60}, 21: {RootLayer: 60},
			})
			for _, com := range tc.listeners {
				p.invListenOnCom(93, com, -1)
			}

			received := drainConn(t, cc)
			p.clearComListeners(50)
			p.client.flushWrite()
			got := <-received

			// One 3-byte UPDATE_INV_STOP_TRANSMIT per listener stopped.
			if len(got) != 3*tc.wantStopped {
				t.Errorf("packet bytes: got %d, want %d (%d× StopTransmit)", len(got), 3*tc.wantStopped, tc.wantStopped)
			}
			if left := p.invListenerComs(); !slices.Equal(left, tc.wantLeft) {
				t.Errorf("listeners left: got %v, want %v", left, tc.wantLeft)
			}
			if len(p.invListeners) != len(tc.wantLeft) {
				t.Errorf("map holds %d listeners, order holds %d", len(p.invListeners), len(tc.wantLeft))
			}
		})
	}
}

// TestInvListenOnCom_OrderIsInsertionOrder pins the array semantics of TS
// invListenOnCom (Player.ts:1452-1473): a new listener is pushed; listening
// on an existing com with a DIFFERENT inventory splices the old entry and
// pushes, moving the com to the end; the same inventory is a no-op.
func TestInvListenOnCom_OrderIsInsertionOrder(t *testing.T) {
	s := newTestServer(t)
	p, cc := newInvListenerTestPlayer(t, s, 1)
	go io.Copy(io.Discard, cc)

	p.invListenOnCom(93, 30, -1)
	p.invListenOnCom(93, 10, -1)
	p.invListenOnCom(93, 20, -1)
	if got, want := p.invListenerComs(), []int{30, 10, 20}; !slices.Equal(got, want) {
		t.Fatalf("after three listens: got %v, want %v", got, want)
	}
	p.invListenOnCom(93, 30, -1) // same type + com: no-op
	if got, want := p.invListenerComs(), []int{30, 10, 20}; !slices.Equal(got, want) {
		t.Errorf("same-type relisten: got %v, want %v (unchanged)", got, want)
	}
	p.invListenOnCom(94, 30, -1) // different type on the same com: moves to the end
	if got, want := p.invListenerComs(), []int{10, 20, 30}; !slices.Equal(got, want) {
		t.Errorf("retyped com: got %v, want %v", got, want)
	}
	p.invStopListenOnCom(20)
	if got, want := p.invListenerComs(), []int{10, 30}; !slices.Equal(got, want) {
		t.Errorf("after stop: got %v, want %v", got, want)
	}
}
