package world

import "sync/atomic"

// linkSeq hands out the identities linkListWalk uses to recognise a queue
// entry after the slice holding it has been appended to, compacted or
// reallocated. 0 means "not yet assigned".
var linkSeq atomic.Uint64

func nextLinkSeq() uint64 { return linkSeq.Add(1) }

// linkListWalk visits the entries of *q selected by match, in slice order,
// with the cursor semantics of TS LinkList iteration (util/LinkList.ts,
// `head()` / `next()` / `all()`), which the queue timing of the game depends
// on. goscape keeps its queues in slices; a plain index loop over a live slice
// is NOT equivalent.
//
// The TS iterator caches the successor at the moment a node is handed out,
// BEFORE the loop body runs on it:
//
//	head(): node = sentinel.next; cursor = node.next;  return node
//	next(): node = cursor;        cursor = node.next || null; return node
//	        (returns null when node is the sentinel or null)
//
// and all() restores that cached cursor after the body, so nested iteration
// inside the body cannot disturb it. At this pin only the NPC queue is walked
// with all(); the player queues use explicit head()/next() loops, of which
// processQueue saves and restores the cursor around the script itself
// (Player.ts:894-900 @9aadcec4) — equivalent to all() — and the others do
// not (see cursorLost). Three consequences, all reproduced here:
//
//  1. An entry appended while the LAST entry is being visited is not visited
//     in this pass — the cached cursor was already the sentinel. This is the
//     normal case of a queue script re-queueing itself: it must wait for the
//     next tick. (A live-slice index loop visits it immediately, which fires
//     self-requeueing scripts one tick early.)
//  2. An entry appended while an EARLIER entry is being visited IS reached in
//     this pass: the successor of each later node is read when that node is
//     handed out, by which time the append has happened. This is the
//     "queue speedup" quirk the TS comment calls authentic (Player.ts:877-881).
//  3. If the body unlinks the node the cursor is parked on (clearqueue, a
//     weak-queue clear), that node is STILL handed out once — it is no longer
//     in the list, but the cursor holds it — and because an unlinked node's
//     next is null, iteration ends right after it. Entries behind it are not
//     visited in this pass.
//
// visit is called with a pointer to the live slice element (linked == true)
// or, for case 3, to a detached copy of the entry as it was when the cursor
// captured it (linked == false). A live pointer is only valid until visit
// mutates *q; use linkListRemove to delete by identity.
//
// seq returns a pointer to the entry's identity field; entries with identity
// 0 (constructed directly rather than through an enqueue helper) are assigned
// one on first sight.
//
// cursorLost is nil for a list whose cursor is protected across the body
// (all(), or processQueue's own save/restore). For a list walked with a bare
// head()/next() loop it reports whether the body just run iterated the same
// list again: a LinkList has ONE cursor, a nested head()/next() loop leaves it
// null, and the outer loop's next() then returns null — the walk ends there,
// whatever was still ahead of it.
func linkListWalk[T any](q *[]T, seq func(*T) *uint64, match func(*T) bool, cursorLost func() bool, visit func(e *T, linked bool)) {
	id := func(e *T) uint64 {
		p := seq(e)
		if *p == 0 {
			*p = nextLinkSeq()
		}
		return *p
	}
	find := func(want uint64) int {
		for i := range *q {
			if id(&(*q)[i]) == want {
				return i
			}
		}
		return -1
	}
	nextMatch := func(from int) int {
		for i := from; i < len(*q); i++ {
			if match(&(*q)[i]) {
				return i
			}
		}
		return -1
	}

	first := nextMatch(0)
	if first < 0 {
		return
	}
	id(&(*q)[first])
	cur := (*q)[first] // the node being handed out, by value
	for {
		var next T
		hasNext := false
		if idx := find(*seq(&cur)); idx >= 0 {
			// Still linked: cache its successor now, then run the body.
			if j := nextMatch(idx + 1); j >= 0 {
				id(&(*q)[j])
				next = (*q)[j]
				hasNext = true
			}
			visit(&(*q)[idx], true)
		} else {
			// Unlinked while the cursor was parked on it: handed out once
			// more, and its (null) next ends the walk.
			visit(&cur, false)
		}
		if !hasNext || (cursorLost != nil && cursorLost()) {
			return
		}
		cur = next
	}
}

// linkListRemove deletes the entry with the given identity from *q, keeping
// the order of the rest. A missing identity is a no-op — TS Linkable.unlink
// on an already-unlinked node does nothing.
func linkListRemove[T any](q *[]T, seq func(*T) *uint64, want uint64) {
	for i := range *q {
		if *seq(&(*q)[i]) == want {
			*q = append((*q)[:i], (*q)[i+1:]...)
			return
		}
	}
}
