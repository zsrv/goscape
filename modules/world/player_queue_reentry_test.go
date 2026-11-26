package world

import (
	"slices"
	"testing"

	"github.com/zsrv/goscape/pkg/script"
)

// The queue tests in this file pin goscape's slice-backed queues to the
// iteration behaviour of the TS LinkList they stand in for.
//
// The expected visit orders in TestLinkListWalk_MatchesTSLinkList are
// OBSERVATIONS: they were produced by running the real
// Engine-TS src/datastruct/LinkList.ts + Linkable.ts under a JS runtime (the
// two files are byte-identical at this pin, e1dea19f, and at the later pin
// the run was made on), iterating with `for (const node of list.all())` and — like
// Player.processQueue — unlinking the current node before running its
// "script". Each scenario's script appends and/or unlinks other nodes.
//
// An earlier version of this file asserted that a plain index loop over the
// live slice was equivalent ("TS 244 cursor save/restore is a NO-OP for
// goscape"). It is not: see scenarios 1, 2 and 6-9.

type llEntry struct {
	name string
	seq  uint64
}

func llSeq(e *llEntry) *uint64 { return &e.seq }

func TestLinkListWalk_MatchesTSLinkList(t *testing.T) {
	type action func(q *[]llEntry)
	add := func(name string) action {
		return func(q *[]llEntry) { *q = append(*q, llEntry{name: name}) }
	}
	rm := func(name string) action {
		return func(q *[]llEntry) {
			for i := range *q {
				if (*q)[i].name == name {
					*q = append((*q)[:i], (*q)[i+1:]...)
					return
				}
			}
		}
	}
	both := func(as ...action) action {
		return func(q *[]llEntry) {
			for _, a := range as {
				a(q)
			}
		}
	}
	clear := func(q *[]llEntry) { *q = (*q)[:0] }
	nested := func(q *[]llEntry) {
		// e.g. getqueue: a nested read-only iteration inside the body.
		linkListWalk(q, llSeq, func(*llEntry) bool { return true }, func(*llEntry, bool) {})
	}

	cases := []struct {
		label       string
		initial     []string
		acts        map[string]action
		wantVisited []string
		wantLeft    []string
	}{
		// --- generated from the TS LinkList; do not hand-edit ---
		{"last appends", []string{"A"}, map[string]action{"A": add("C")}, []string{"A"}, []string{"C"}},
		{"self requeue chain", []string{"A"}, map[string]action{"A": add("B"), "B": add("C")}, []string{"A"}, []string{"B"}},
		{"earlier appends", []string{"A", "B"}, map[string]action{"A": add("C")}, []string{"A", "B", "C"}, nil},
		{"last of two appends", []string{"A", "B"}, map[string]action{"B": add("C")}, []string{"A", "B"}, []string{"C"}},
		{"earlier appends, appended appends", []string{"A", "B"}, map[string]action{"A": add("C"), "C": add("D")}, []string{"A", "B", "C"}, []string{"D"}},
		{"unlink cursor node", []string{"A", "B"}, map[string]action{"A": rm("B")}, []string{"A", "B"}, nil},
		{"unlink cursor node, more behind", []string{"A", "B", "D"}, map[string]action{"A": rm("B")}, []string{"A", "B"}, []string{"D"}},
		{"unlink non-cursor node", []string{"A", "B", "D"}, map[string]action{"A": rm("D")}, []string{"A", "B"}, nil},
		{"unlink cursor then append", []string{"A", "B"}, map[string]action{"A": both(rm("B"), add("C"))}, []string{"A", "B"}, []string{"C"}},
		{"nested iteration in body", []string{"A", "B", "D"}, map[string]action{"A": nested}, []string{"A", "B", "D"}, nil},
		{"clear in body", []string{"A", "B", "D"}, map[string]action{"A": clear}, []string{"A", "B"}, nil},
	}
	for _, tc := range cases {
		t.Run(tc.label, func(t *testing.T) {
			var q []llEntry
			for _, n := range tc.initial {
				q = append(q, llEntry{name: n})
			}
			var visited []string
			linkListWalk(&q, llSeq, func(*llEntry) bool { return true }, func(e *llEntry, _ bool) {
				name, id := e.name, e.seq
				visited = append(visited, name)
				linkListRemove(&q, llSeq, id) // request.unlink() before the script
				if act := tc.acts[name]; act != nil {
					act(&q)
				}
			})
			var left []string
			for _, e := range q {
				left = append(left, e.name)
			}
			if !slices.Equal(visited, tc.wantVisited) {
				t.Errorf("visited: got %v, want %v (TS LinkList)", visited, tc.wantVisited)
			}
			if !slices.Equal(left, tc.wantLeft) {
				t.Errorf("left in queue: got %v, want %v (TS LinkList)", left, tc.wantLeft)
			}
		})
	}
}

// TestLinkListWalk_FiltersByKind: with a match filter the walk behaves as if
// each kind were its own list (TS keeps `queue` and `weakQueue` separately).
func TestLinkListWalk_FiltersByKind(t *testing.T) {
	q := []llEntry{{name: "n1"}, {name: "w1"}, {name: "n2"}}
	isN := func(e *llEntry) bool { return e.name[0] == 'n' }
	var visited []string
	linkListWalk(&q, llSeq, isN, func(e *llEntry, _ bool) {
		name, id := e.name, e.seq
		visited = append(visited, name)
		linkListRemove(&q, llSeq, id)
		if name == "n2" {
			// n2 is the last n-entry: an n-entry it appends waits; the
			// interleaved w-entry does not make n2 "not last".
			q = append(q, llEntry{name: "n3"})
		}
	})
	if want := []string{"n1", "n2"}; !slices.Equal(visited, want) {
		t.Errorf("visited: got %v, want %v", visited, want)
	}
}

// queueTestPlayer returns a registered player whose queue scripts are routed
// to run, which records the firing order.
func queueTestPlayer(t *testing.T, run func(s *Server, p *Player, f *script.ScriptFile)) (*Server, *Player, *[]string) {
	t.Helper()
	s := newTestServer(t)
	s.scriptProvider = script.NewProvider()
	p, _ := newTestPlayer(t)
	p.client.server = s
	p.slot = 1
	s.players[1] = p
	s.addToLoop(p)
	fired := &[]string{}
	s.runScriptFn = func(f *script.ScriptFile, _ script.ActivePlayer, _ any, _ script.ServerTriggerType, _ bool, _ []int, _ []string) {
		*fired = append(*fired, f.Name)
		if run != nil {
			run(s, p, f)
		}
	}
	return s, p, fired
}

// TestProcessPlayerQueue_SelfRequeueWaitsForNextTick is the common case the
// cursor semantics decide: a queue script that is the only (hence last) entry
// and queues a follow-up. TS does not visit the follow-up in the same pass, so
// with delay 0 it runs NEXT tick. A live-slice index loop ran it immediately.
func TestProcessPlayerQueue_SelfRequeueWaitsForNextTick(t *testing.T) {
	sfA := &script.ScriptFile{Name: "A"}
	sfC := &script.ScriptFile{Name: "C"}
	s, p, fired := queueTestPlayer(t, func(_ *Server, p *Player, f *script.ScriptFile) {
		if f == sfA {
			p.EnqueueScriptFile(sfC, 0, nil, nil, script.QueueNormal)
		}
	})
	p.EnqueueScriptFile(sfA, 0, nil, nil, script.QueueNormal)

	s.processPlayerQueue(p)
	if want := []string{"A"}; !slices.Equal(*fired, want) {
		t.Fatalf("tick 1: fired %v, want %v (the follow-up queued by the last entry waits)", *fired, want)
	}
	if len(p.queue) != 1 {
		t.Fatalf("tick 1: queue len %d, want 1 (C pending)", len(p.queue))
	}

	s.processPlayerQueue(p)
	if want := []string{"A", "C"}; !slices.Equal(*fired, want) {
		t.Fatalf("tick 2: fired %v, want %v", *fired, want)
	}
}

// TestProcessPlayerQueue_SelfRequeueWithDelay: with delay N the follow-up's
// countdown starts on the tick AFTER it was queued, so it fires N+1 ticks
// after its parent (the index loop decremented it on the enqueue tick too).
func TestProcessPlayerQueue_SelfRequeueWithDelay(t *testing.T) {
	sfA := &script.ScriptFile{Name: "A"}
	sfC := &script.ScriptFile{Name: "C"}
	s, p, fired := queueTestPlayer(t, func(_ *Server, p *Player, f *script.ScriptFile) {
		if f == sfA {
			p.EnqueueScriptFile(sfC, 2, nil, nil, script.QueueNormal)
		}
	})
	p.EnqueueScriptFile(sfA, 0, nil, nil, script.QueueNormal)

	firedAt := map[string]int{}
	for tick := 1; tick <= 5; tick++ {
		before := len(*fired)
		s.processPlayerQueue(p)
		for _, name := range (*fired)[before:] {
			firedAt[name] = tick
		}
	}
	// A fires on tick 1. C (delay 2) is first visited on tick 2 (delay 2→1),
	// then tick 3 (1→0), and fires on tick 4 when the pre-decrement value is 0.
	if firedAt["A"] != 1 || firedAt["C"] != 4 {
		t.Errorf("fired at: A=%d C=%d, want A=1 C=4", firedAt["A"], firedAt["C"])
	}
}

// TestProcessPlayerQueue_AppendWhileEarlierEntryFires is the "queue speedup"
// the TS comment calls authentic (Player.ts:872-876): queued while a
// NON-last entry runs, the new entry is reached in the same pass.
func TestProcessPlayerQueue_AppendWhileEarlierEntryFires(t *testing.T) {
	sfA := &script.ScriptFile{Name: "A"}
	sfB := &script.ScriptFile{Name: "B"}
	sfC := &script.ScriptFile{Name: "C"}
	s, p, fired := queueTestPlayer(t, func(_ *Server, p *Player, f *script.ScriptFile) {
		if f == sfA {
			p.EnqueueScriptFile(sfC, 0, nil, nil, script.QueueNormal)
		}
	})
	p.EnqueueScriptFile(sfA, 0, nil, nil, script.QueueNormal)
	p.EnqueueScriptFile(sfB, 0, nil, nil, script.QueueNormal)

	s.processPlayerQueue(p)

	if want := []string{"A", "B", "C"}; !slices.Equal(*fired, want) {
		t.Fatalf("fired %v, want %v (C queued while A — not the last entry — ran)", *fired, want)
	}
	if len(p.queue) != 0 {
		t.Errorf("queue len %d, want 0", len(p.queue))
	}
}

// TestProcessPlayerQueue_ClearDuringExecute: A runs clearqueue(B) while the
// iterator's cursor is parked on B. In the TS LinkList an unlinked node the
// cursor holds is still handed out once ("unlink cursor node" above), so B
// fires this tick even though it has been cleared — and the entry behind it
// is not reached until the next tick.
func TestProcessPlayerQueue_ClearDuringExecute(t *testing.T) {
	sfA := &script.ScriptFile{Name: "A", LookupKey: 0xA}
	sfB := &script.ScriptFile{Name: "B", LookupKey: 0xB}
	sfD := &script.ScriptFile{Name: "D", LookupKey: 0xD}
	var s *Server
	var p *Player
	var fired *[]string
	s, p, fired = queueTestPlayer(t, func(_ *Server, p *Player, f *script.ScriptFile) {
		if f == sfA {
			// CLEARQUEUE(B) via the real production path: UnlinkQueuedScript
			// resolves script id 1 (sfB's Register slot).
			p.UnlinkQueuedScript(1)
		}
	})
	s.scriptProvider.Register(sfA) // id 0
	s.scriptProvider.Register(sfB) // id 1
	s.scriptProvider.Register(sfD) // id 2
	p.EnqueueScriptFile(sfA, 0, nil, nil, script.QueueNormal)
	p.EnqueueScriptFile(sfB, 0, nil, nil, script.QueueNormal)
	p.EnqueueScriptFile(sfD, 0, nil, nil, script.QueueNormal)

	s.processPlayerQueue(p)

	if want := []string{"A", "B"}; !slices.Equal(*fired, want) {
		t.Fatalf("tick 1: fired %v, want %v (TS: the cleared cursor node is still handed out once, then the pass ends)", *fired, want)
	}
	if len(p.queue) != 1 || p.queue[0].Script != sfD {
		t.Fatalf("tick 1: queue %v, want only D left", p.queue)
	}

	s.processPlayerQueue(p)
	if want := []string{"A", "B", "D"}; !slices.Equal(*fired, want) {
		t.Fatalf("tick 2: fired %v, want %v", *fired, want)
	}
}

// TestProcessPlayerQueue_WeakQueuedDuringNonWeakPassFiresSameTick: the weak
// pass (TS processWeakQueue) starts after the non-weak pass has finished, so
// it sees a weak entry the non-weak pass queued. The reverse waits a tick.
func TestProcessPlayerQueue_WeakQueuedDuringNonWeakPassFiresSameTick(t *testing.T) {
	sfN := &script.ScriptFile{Name: "N"}
	sfW := &script.ScriptFile{Name: "W"}
	sfN2 := &script.ScriptFile{Name: "N2"}
	s, p, fired := queueTestPlayer(t, func(_ *Server, p *Player, f *script.ScriptFile) {
		switch f {
		case sfN:
			p.EnqueueScriptFile(sfW, 0, nil, nil, script.QueueWeak)
		case sfW:
			p.EnqueueScriptFile(sfN2, 0, nil, nil, script.QueueNormal)
		}
	})
	p.EnqueueScriptFile(sfN, 0, nil, nil, script.QueueNormal)

	s.processPlayerQueue(p)
	if want := []string{"N", "W"}; !slices.Equal(*fired, want) {
		t.Fatalf("tick 1: fired %v, want %v", *fired, want)
	}
	s.processPlayerQueue(p)
	if want := []string{"N", "W", "N2"}; !slices.Equal(*fired, want) {
		t.Fatalf("tick 2: fired %v, want %v", *fired, want)
	}
}
