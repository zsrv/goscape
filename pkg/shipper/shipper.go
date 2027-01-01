// Package shipper takes records to Kafka that whoever made them must not wait
// for: they go into a Buffer, which drops the oldest when it is full, and a
// Shipper hands them to the Kafka client from a goroutine of its own. The
// events (pkg/telemetry) and the packet capture (pkg/packetcapture) each have
// one.
package shipper

import (
	"context"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	"github.com/twmb/franz-go/pkg/kgo"
)

// Client is what a Shipper needs of a *kgo.Client.
type Client interface {
	Produce(ctx context.Context, rec *kgo.Record, promise func(*kgo.Record, error))
	Flush(ctx context.Context) error
	BufferedProduceRecords() int64
}

const (
	// DefaultStopTimeout is how long a stop may take when Options say nothing.
	DefaultStopTimeout = 5 * time.Second
	// failureWarnInterval is the least time between two warnings about records
	// that Kafka did not take: an outage fails all of them.
	failureWarnInterval = 10 * time.Second
	// silence is how long Kafka may acknowledge nothing while records wait
	// before it is said in the log. The client tries again by itself and for
	// as long as it takes, and no record fails meanwhile, so that an address
	// where nobody answers would go unnoticed otherwise.
	silence = 30 * time.Second
)

// Options are what a Shipper is made with.
type Options struct {
	// Name begins every line in the log.
	Name string
	Log  *slog.Logger
	// Every is how often the buffer is emptied, by Batch records at a time.
	Every time.Duration
	Batch int
	// StopTimeout bounds what Run does once its context has ended: the rest of
	// the buffer, and waiting for Kafka to acknowledge all of it. Nothing or
	// less is DefaultStopTimeout.
	StopTimeout time.Duration

	// These are called for what there are metrics of, where they are set.
	Shipped   func(topic string)       // Kafka has acknowledged a record
	Failed    func(topic string)       // or has not, for good
	Abandoned func(n int)              // so many were still in the buffer at the end
	Emptied   func(took time.Duration) // a batch was handed over
}

// Shipper empties a Buffer into Kafka.
type Shipper struct {
	client Client
	buf    *Buffer
	opts   Options
	warn   *warnSampler

	// How many records were taken out of the buffer, and what came of them
	// while the shipper had not given up.
	taken, acknowledged, refused atomic.Int64
	gaveUp                       atomic.Bool
}

// New makes a Shipper, which does nothing before Run.
func New(client Client, buf *Buffer, opts Options) *Shipper {
	if opts.StopTimeout <= 0 {
		opts.StopTimeout = DefaultStopTimeout
	}
	if opts.Log == nil {
		opts.Log = slog.New(slog.DiscardHandler)
	}
	return &Shipper{client: client, buf: buf, opts: opts, warn: &warnSampler{interval: failureWarnInterval, now: time.Now}}
}

// Waiting is how many records Kafka has not acknowledged yet: those in the
// buffer and those that the client holds.
func Waiting(client Client, buf *Buffer) int64 {
	return int64(buf.Len()) + client.BufferedProduceRecords()
}

// Run ships until ctx ends. Then it empties the buffer and waits for Kafka to
// acknowledge what is on its way, for no longer than the stop timeout, and says
// what was left behind.
func (s *Shipper) Run(ctx context.Context) {
	// The client gives a record up when the context ends that it was handed
	// over with, so this is not ctx: the last records before a stop would be
	// lost. It is one for all because Produce waits while the client is full,
	// in the middle of a batch, and has to be let go in time then, too.
	sending, giveUp := context.WithCancel(context.Background())
	defer giveUp()
	defer context.AfterFunc(ctx, func() {
		time.AfterFunc(s.opts.StopTimeout, func() {
			s.gaveUp.Store(true)
			giveUp()
		})
	})()

	watching, done := context.WithCancel(ctx)
	defer done()
	go s.watch(watching)

	t := time.NewTicker(s.opts.Every)
	defer t.Stop()
	for ctx.Err() == nil {
		select {
		case <-ctx.Done():
		case <-t.C:
			s.empty(sending)
		}
	}
	for sending.Err() == nil && s.empty(sending) > 0 {
	}
	_ = s.client.Flush(sending)
	s.reportLost()
}

// empty hands one batch to the client, and returns how many records it was.
func (s *Shipper) empty(ctx context.Context) int {
	begun := time.Now()
	recs := s.buf.PopBatch(s.opts.Batch)
	s.taken.Add(int64(len(recs)))
	for _, rec := range recs {
		s.client.Produce(ctx, rec, s.produced)
	}
	if s.opts.Emptied != nil {
		s.opts.Emptied(time.Since(begun))
	}
	return len(recs)
}

// reportLost says what was lost with the stop: what is still in the buffer, and
// what was handed over and has not been answered.
func (s *Shipper) reportLost() {
	left := s.buf.Len()
	if s.opts.Abandoned != nil && left > 0 {
		s.opts.Abandoned(left)
	}
	if lost := int64(left) + s.taken.Load() - s.acknowledged.Load() - s.refused.Load(); lost > 0 {
		s.opts.Log.Warn(s.opts.Name+": records were lost at the stop, Kafka did not have them in time",
			"records", lost, "stop_timeout", s.opts.StopTimeout)
	}
}

// produced is what the client calls when a record's fate is decided, on a
// goroutine of its own.
func (s *Shipper) produced(rec *kgo.Record, err error) {
	topic := ""
	if rec != nil {
		topic = rec.Topic
	}
	if err == nil {
		s.acknowledged.Add(1)
		if s.opts.Shipped != nil {
			s.opts.Shipped(topic)
		}
		return
	}
	if !s.gaveUp.Load() {
		s.refused.Add(1)
	}
	if s.opts.Failed != nil {
		s.opts.Failed(topic)
	}
	if s.warn.allow() {
		s.opts.Log.Warn(s.opts.Name+": Kafka did not take a record", "topic", topic, "err", err)
	}
}

// watch says so once when Kafka has acknowledged nothing for a while although
// records wait, and once when it does again.
func (s *Shipper) watch(ctx context.Context) {
	t := time.NewTicker(time.Second)
	defer t.Stop()
	var (
		seen   int64
		since  = time.Now() // the last time that all was well
		silent bool
	)
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		n, waiting := s.acknowledged.Load(), Waiting(s.client, s.buf)
		if n != seen || waiting == 0 {
			seen, since = n, time.Now()
			if silent {
				silent = false
				s.opts.Log.Info(s.opts.Name + ": Kafka acknowledges records again")
			}
			continue
		}
		if !silent && time.Since(since) >= silence {
			silent = true
			s.opts.Log.Warn(s.opts.Name+": Kafka acknowledges nothing. Records wait, and once there is no room for more the oldest are dropped",
				"for", silence, "waiting", waiting)
		}
	}
}

// warnSampler admits at most one event in an interval.
type warnSampler struct {
	interval time.Duration
	now      func() time.Time

	mu   sync.Mutex
	last time.Time
}

func (s *warnSampler) allow() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	if !s.last.IsZero() && now.Sub(s.last) < s.interval {
		return false
	}
	s.last = now
	return true
}
