package script

import (
	"iter"
	"runtime"
	"slices"
)

// ZoneCursor is a resumable walk over one zone's entities of one kind. It is
// what a script iterator holds between two `*_findnext` instructions, so it
// stands in for the suspended inner generator of a TS ScriptIterator
// (ScriptIterators.ts:16-34), i.e. for a paused
// `Zone.getAll{Npcs,Players,Locs,Objs}Safe(true)` (Zone.ts:387-465).
//
// The contract is the TS one, and all of it is observable from a script,
// because script code runs between two pulls and can change the zone:
//
//   - The walk is over the zone's LIVE list, last-added first. Nothing is
//     copied when the walk starts; the zone is not even looked at until the
//     first Next.
//   - Validity (isValid) is tested when an entity is REACHED, not up front: an
//     entity that stops being valid before the walk gets to it is skipped, one
//     that becomes valid in time is returned.
//   - The cursor is the TS LinkList / DoublyLinkList `all(reverse)` cursor
//     (LinkList.ts:97-111): while entity E is out with the script, the walk
//     has already saved E's predecessor P. Removing E changes nothing. Adding
//     an entity (it goes to the tail) is never seen. Removing P ENDS the walk
//     after P — P is still offered to the validity test, and its own
//     predecessor link is gone — so entities before P are never reached.
//
// Next returns (zero, false) once the walk is over, and keeps returning that.
// Close ends the walk early and releases whatever it holds; it is idempotent
// and Next after Close reports the walk over.
type ZoneCursor[T any] interface {
	Next() (T, bool)
	Close()
}

// PullCursor adapts a live sequence to a ZoneCursor. The sequence is not
// started until the first Next, so building a cursor costs nothing and reads
// nothing — like calling a JS generator function.
//
// It is built on iter.Pull, which parks the sequence on a coroutine between
// pulls. A script is free to stop calling findnext before the walk is over
// (`if (npc_findnext = true)` is a common shape), so the cursor is routinely
// abandoned mid-walk. Three things release the coroutine: running the walk to
// its end, Close, and — for a cursor that is simply dropped — a cleanup that
// runs when the cursor becomes unreachable.
//
// For that last one to work, seq must not keep the cursor reachable: it must
// not capture the ScriptState (which holds the iterator, which holds this
// cursor) nor anything else that leads back here. Capture the zone, the
// world, a lookup — never the script state.
func PullCursor[T any](seq iter.Seq[T]) ZoneCursor[T] {
	return &pullCursor[T]{seq: seq}
}

// PullCursorUnlessEmpty is PullCursor for a walk that is usually over
// nothing — a distance scan opens every zone in its square, and most hold no
// entity of the kind. empty is asked once, on the first Next, in place of
// starting the sequence: if the list is empty at that moment the walk is over
// (TS `tail()` returns null and the generator falls out of its loop) and no
// coroutine is ever created for it. empty must look at the RAW list — every
// linked entity, valid or not — and, like seq, must not capture the script
// state.
func PullCursorUnlessEmpty[T any](empty func() bool, seq iter.Seq[T]) ZoneCursor[T] {
	return &pullCursor[T]{seq: seq, empty: empty}
}

type pullCursor[T any] struct {
	seq     iter.Seq[T] // nil once started or closed
	empty   func() bool // optional; asked once, before starting seq
	next    func() (T, bool)
	stop    func()
	cleanup runtime.Cleanup
}

func (c *pullCursor[T]) Next() (T, bool) {
	if c.next == nil {
		if c.seq == nil {
			var zero T
			return zero, false
		}
		if c.empty != nil && c.empty() {
			c.seq, c.empty = nil, nil
			var zero T
			return zero, false
		}
		c.next, c.stop = iter.Pull(c.seq)
		c.seq, c.empty = nil, nil
		c.cleanup = runtime.AddCleanup(c, func(stop func()) { stop() }, c.stop)
	}
	v, ok := c.next()
	if !ok {
		c.Close()
	}
	return v, ok
}

func (c *pullCursor[T]) Close() {
	c.seq, c.empty = nil, nil
	if c.stop != nil {
		c.cleanup.Stop()
		c.stop()
		c.next, c.stop = nil, nil
	}
}

// LinkListReverse walks a slice-backed entity list the way TS
// LinkList.all(true) walks its linked list (LinkList.ts:97-103):
//
//	for (let link = this.tail(); link !== null; link = this.prev()) {
//	    const save = this.cursor;
//	    yield link;
//	    this.cursor = save;
//	}
//
// goscape keeps a zone's locs and objs in a slice in list order (addTail is an
// append, unlink is an order-preserving delete). A TS list node IS the entity,
// so the cursor is an entity, and following it across a mutation is a matter
// of identity — which a slice of pointers can answer just as well:
//
//   - tail() / prev() return the node the cursor points at and move the cursor
//     to THAT node's predecessor, read at that moment. So `save`, the node
//     that will be returned next, is fixed before the yield; its own
//     predecessor is looked up only after the yield, in the list as it then is.
//   - A node that was unlinked has a null prev: it is still returned once (the
//     caller's validity filter decides what to do with it), and then the walk
//     ends.
//   - A node that was moved to the tail (TS Zone.changeLoc, and removeLoc for
//     a static loc) is followed there: the walk continues from the tail down,
//     over entities it has already returned. That is what TS does.
//
// list is called again after every yield; it must return the list as it is
// now, not a copy taken earlier. Entities are compared with ==.
func LinkListReverse[T comparable](list func() []T) iter.Seq[T] {
	return func(yield func(T) bool) {
		// A cursor is one of: a node, the sentinel (the walk has passed the
		// head), or null (the node it was read from is no longer linked).
		const (
			atNode = iota
			atSentinel
			atNull
		)
		// prevOf is `node.prev` for the node at index i of the current list.
		prevOf := func(l []T, i int) (T, int) {
			var zero T
			switch {
			case i < 0:
				return zero, atNull
			case i == 0:
				return zero, atSentinel
			default:
				return l[i-1], atNode
			}
		}

		// tail()
		l := list()
		if len(l) == 0 {
			return
		}
		at := len(l) - 1
		link := l[at]
		cursor, kind := prevOf(l, at)

		for {
			save, saveKind := cursor, kind
			if !yield(link) {
				return
			}
			// this.cursor = save; link = this.prev()
			if saveKind != atNode {
				return // sentinel: past the head. null: `prev()` returns null.
			}
			link = save
			l = list()
			// The common case is that nothing moved and the node sits one
			// slot down; otherwise find it.
			at--
			if at < 0 || at >= len(l) || l[at] != link {
				at = slices.Index(l, link)
			}
			cursor, kind = prevOf(l, at)
		}
	}
}
