package shipper

import (
	"sync"
	"sync/atomic"

	"github.com/twmb/franz-go/pkg/kgo"
)

// Buffer is a bounded MPSC queue with drop-oldest semantics.
// Push is safe from many goroutines; PopBatch is for a single drainer.
type Buffer struct {
	mu      sync.Mutex
	buf     []*kgo.Record
	head    int // next read index
	tail    int // next write index
	count   int
	cap     int
	dropped atomic.Uint64
}

func NewBuffer(capacity int) *Buffer {
	if capacity < 1 {
		capacity = 1
	}
	return &Buffer{buf: make([]*kgo.Record, capacity), cap: capacity}
}

// Push always succeeds. Returns true if it had to drop the oldest record.
func (r *Buffer) Push(rec *kgo.Record) (dropped bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.count == r.cap {
		r.head = (r.head + 1) % r.cap
		r.count--
		r.dropped.Add(1)
		dropped = true
	}
	r.buf[r.tail] = rec
	r.tail = (r.tail + 1) % r.cap
	r.count++
	return dropped
}

// PopBatch removes up to max records, preserving FIFO order.
func (r *Buffer) PopBatch(max int) []*kgo.Record {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.count == 0 || max < 1 {
		return nil
	}
	n := min(r.count, max)
	out := make([]*kgo.Record, n)
	for i := range n {
		out[i] = r.buf[r.head]
		r.buf[r.head] = nil
		r.head = (r.head + 1) % r.cap
	}
	r.count -= n
	return out
}

func (r *Buffer) DroppedTotal() uint64 {
	return r.dropped.Load()
}

func (r *Buffer) Len() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.count
}
