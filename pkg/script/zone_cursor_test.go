package script

import (
	"fmt"
	"iter"
	"runtime"
	"slices"
	"testing"
	"time"
)

// lazySliceCursor is the mock lookups' ZoneCursor: it reads list() on the
// first Next and then drains that copy. It is deliberately NOT a live walk —
// the handler and filter tests that use it do not mutate the zone. The live
// contract is tested with liveZone (script_iterator_live_test.go).
func lazySliceCursor[T any](list func() []T) ZoneCursor[T] {
	return &sliceCursor[T]{list: list}
}

type sliceCursor[T any] struct {
	list func() []T
	rest []T
}

func (c *sliceCursor[T]) Next() (T, bool) {
	if c.list != nil {
		c.rest = slices.Clone(c.list())
		c.list = nil
	}
	if len(c.rest) == 0 {
		var zero T
		return zero, false
	}
	v := c.rest[0]
	c.rest = c.rest[1:]
	return v, true
}

func (c *sliceCursor[T]) Close() { c.list, c.rest = nil, nil }

// node is a list entity for the LinkListReverse tests.
type node struct{ name string }

// sliceList is a slice kept in TS LinkList order: addTail appends, unlink
// deletes in place.
type sliceList struct{ items []*node }

func (l *sliceList) addTail(n *node) { l.unlink(n); l.items = append(l.items, n) }
func (l *sliceList) unlink(n *node) {
	if i := slices.Index(l.items, n); i >= 0 {
		l.items = slices.Delete(l.items, i, i+1)
	}
}
func (l *sliceList) get() []*node { return l.items }

// TestLinkListReverse_TSVectors pins LinkListReverse to TS LinkList.all(true)
// (LinkList.ts:97-103). Each expectation is the sequence the real LinkList
// (datastruct/LinkList.ts and Linkable.ts, taken verbatim from the pin)
// yields under bun when the same mutation is applied while the first yielded
// node is "out with the script": unlink is Linkable.unlink, a move to the
// tail is LinkList.addTail of a node already in the list.
func TestLinkListReverse_TSVectors(t *testing.T) {
	cases := []struct {
		name   string
		build  []string
		mutate func(l *sliceList, n map[string]*node)
		want   []string
	}{
		{"untouched", []string{"a", "b", "c"}, func(*sliceList, map[string]*node) {}, []string{"c", "b", "a"}},
		{"empty", nil, func(*sliceList, map[string]*node) {}, nil},
		{"current unlinked", []string{"a", "b", "c"}, func(l *sliceList, n map[string]*node) { l.unlink(n["c"]) }, []string{"c", "b", "a"}},
		// The saved cursor node is unlinked: it is still returned (its prev is
		// null), and the walk ends there — "a" is never reached.
		{"next unlinked", []string{"a", "b", "c"}, func(l *sliceList, n map[string]*node) { l.unlink(n["b"]) }, []string{"c", "b"}},
		{"further unlinked", []string{"a", "b", "c"}, func(l *sliceList, n map[string]*node) { l.unlink(n["a"]) }, []string{"c", "b"}},
		{"added at tail", []string{"a", "b"}, func(l *sliceList, n map[string]*node) { l.addTail(&node{"z"}) }, []string{"b", "a"}},
		// Zone.changeLoc / static removeLoc: unlink + addTail.
		{"current moved to tail", []string{"a", "b", "c"}, func(l *sliceList, n map[string]*node) { l.addTail(n["c"]) }, []string{"c", "b", "a"}},
		// The saved cursor node moves to the tail: the walk follows it there
		// and comes back down over "c", which it has already returned.
		{"next moved to tail", []string{"a", "b", "c"}, func(l *sliceList, n map[string]*node) { l.addTail(n["b"]) }, []string{"c", "b", "c", "a"}},
		{"further moved to tail", []string{"a", "b", "c", "d"}, func(l *sliceList, n map[string]*node) { l.addTail(n["a"]) }, []string{"d", "c", "b"}},
		{"head is the cursor and is unlinked", []string{"a", "b"}, func(l *sliceList, n map[string]*node) { l.unlink(n["a"]) }, []string{"b", "a"}},
		{"single", []string{"a"}, func(l *sliceList, n map[string]*node) { l.addTail(&node{"z"}) }, []string{"a"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			l := &sliceList{}
			nodes := map[string]*node{}
			for _, name := range c.build {
				nodes[name] = &node{name}
				l.addTail(nodes[name])
			}
			var got []string
			first := true
			for n := range LinkListReverse(l.get) {
				got = append(got, n.name)
				if first {
					first = false
					c.mutate(l, nodes)
				}
				if len(got) > 20 {
					t.Fatalf("walk does not terminate: %v", got)
				}
			}
			if !slices.Equal(got, c.want) {
				t.Errorf("got %v, want %v", got, c.want)
			}
		})
	}
}

// TestPullCursor_LazyAndResumable: nothing runs until the first Next, each
// Next resumes the sequence where it stopped, and the end is sticky.
func TestPullCursor_LazyAndResumable(t *testing.T) {
	started := false
	list := []int{1, 2, 3}
	c := PullCursor(func(yield func(int) bool) {
		started = true
		for i := 0; i < len(list); i++ { // re-reads len: sees a later append
			if !yield(list[i]) {
				return
			}
		}
	})
	if started {
		t.Fatal("sequence started before the first Next")
	}
	if v, ok := c.Next(); !ok || v != 1 {
		t.Fatalf("first Next: got (%d,%v), want (1,true)", v, ok)
	}
	list = append(list, 4) // visible to the suspended sequence
	var rest []int
	for {
		v, ok := c.Next()
		if !ok {
			break
		}
		rest = append(rest, v)
	}
	if !slices.Equal(rest, []int{2, 3, 4}) {
		t.Errorf("rest: got %v, want [2 3 4]", rest)
	}
	if _, ok := c.Next(); ok {
		t.Error("Next after the end returned an element")
	}
}

// TestPullCursorUnlessEmpty: the probe is asked once, on the first Next and
// not before; an empty list ends the walk without starting the sequence, and
// a non-empty one is walked as PullCursor walks it.
func TestPullCursorUnlessEmpty(t *testing.T) {
	list := []int{}
	probes, started := 0, false
	mk := func() ZoneCursor[int] {
		return PullCursorUnlessEmpty(func() bool { probes++; return len(list) == 0 },
			func(yield func(int) bool) {
				started = true
				for _, v := range list {
					if !yield(v) {
						return
					}
				}
			})
	}

	c := mk()
	if probes != 0 {
		t.Fatal("probe asked before the first Next")
	}
	if _, ok := c.Next(); ok || started {
		t.Errorf("empty list: Next ok=%v started=%v, want false, false", ok, started)
	}
	list = append(list, 1) // too late: the walk is over
	if _, ok := c.Next(); ok || probes != 1 {
		t.Errorf("after the end: Next ok=%v probes=%d, want false, 1", ok, probes)
	}

	c = mk() // built now, list non-empty by the first Next
	if v, ok := c.Next(); !ok || v != 1 || !started {
		t.Errorf("non-empty list: Next = (%d, %v) started=%v, want (1, true) true", v, ok, started)
	}
	if _, ok := c.Next(); ok {
		t.Error("walk did not end")
	}
}

// TestPullCursor_CloseStopsSequence: Close makes the suspended sequence
// return (its yield reports false) and ends the cursor.
func TestPullCursor_CloseStopsSequence(t *testing.T) {
	returned := false
	c := PullCursor(func(yield func(int) bool) {
		defer func() { returned = true }()
		for i := 0; ; i++ {
			if !yield(i) {
				return
			}
		}
	})
	c.Next()
	c.Close()
	if !returned {
		t.Error("Close did not unwind the suspended sequence")
	}
	if _, ok := c.Next(); ok {
		t.Error("Next after Close returned an element")
	}
	c.Close() // idempotent

	// Close before the first Next never starts the sequence at all.
	started := false
	c = PullCursor(func(yield func(int) bool) { started = true; yield(1) })
	c.Close()
	if _, ok := c.Next(); ok || started {
		t.Errorf("Close before start: Next ok=%v, started=%v; want false, false", ok, started)
	}
}

// TestPullCursor_AbandonedCursorIsReleased: a script that stops calling
// findnext leaves its cursor suspended mid-walk. Nothing closes it; the
// coroutine it is parked on must still go away once the cursor is
// unreachable, or every such script would leak one.
func TestPullCursor_AbandonedCursorIsReleased(t *testing.T) {
	const n = 200
	unwound := make(chan struct{}, n)
	infinite := func() iter.Seq[int] {
		return func(yield func(int) bool) {
			defer func() { unwound <- struct{}{} }()
			for i := 0; ; i++ {
				if !yield(i) {
					return
				}
			}
		}
	}
	func() {
		for range n {
			c := PullCursor(infinite())
			c.Next() // suspended mid-walk, then dropped
		}
	}()

	deadline := time.Now().Add(10 * time.Second)
	got := 0
	for got < n && time.Now().Before(deadline) {
		runtime.GC()
		for drained := false; !drained; {
			select {
			case <-unwound:
				got++
			case <-time.After(10 * time.Millisecond):
				drained = true
			}
		}
	}
	if got != n {
		t.Fatalf("%s", fmt.Sprintf("only %d of %d abandoned cursors were released", got, n))
	}
}

// noTick is a "now" for iterator tests that are not about staleness: it is
// never later than the tick any of them creates an iterator in, so
// Next(noTick) never reports ErrOldIterator.
const noTick = 0
