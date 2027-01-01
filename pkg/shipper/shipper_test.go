package shipper

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/twmb/franz-go/pkg/kgo"
)

// broker is a Kafka client as far as a Shipper can tell: it acknowledges a
// record after answers, never when that is 0, gives one up when the context
// ends that came with it, and keeps whoever brings more than room waiting.
type broker struct {
	answers time.Duration
	refuses error
	room    chan struct{} // nil: for as many as there are

	mu    sync.Mutex
	held  int
	has   []string
	empty chan struct{} // closed while nothing is held
}

func newBroker(answers time.Duration, room int) *broker {
	b := &broker{answers: answers, empty: make(chan struct{})}
	close(b.empty)
	if room > 0 {
		b.room = make(chan struct{}, room)
	}
	return b
}

func (b *broker) Produce(ctx context.Context, rec *kgo.Record, promise func(*kgo.Record, error)) {
	if b.room != nil {
		select {
		case b.room <- struct{}{}:
		case <-ctx.Done():
			promise(rec, ctx.Err())
			return
		}
	}
	b.mu.Lock()
	if b.held == 0 {
		b.empty = make(chan struct{})
	}
	b.held++
	answers := b.answers
	b.mu.Unlock()
	go func() {
		var ack <-chan time.Time
		if answers > 0 {
			ack = time.After(answers)
		}
		err := b.refuses
		select {
		case <-ack:
		case <-ctx.Done():
			err = ctx.Err()
		}
		b.mu.Lock()
		if err == nil {
			b.has = append(b.has, string(rec.Value))
		}
		b.mu.Unlock()
		promise(rec, err)
		b.mu.Lock()
		if b.held--; b.held == 0 {
			close(b.empty)
		}
		b.mu.Unlock()
		if b.room != nil {
			<-b.room
		}
	}()
}

func (b *broker) Flush(ctx context.Context) error {
	b.mu.Lock()
	empty := b.empty
	b.mu.Unlock()
	select {
	case <-empty:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (b *broker) BufferedProduceRecords() int64 {
	b.mu.Lock()
	defer b.mu.Unlock()
	return int64(b.held)
}

func (b *broker) count() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return len(b.has)
}

func push(buf *Buffer, n int) {
	for range n {
		buf.Push(&kgo.Record{Topic: "t"})
	}
}

// running starts a shipper, and returns what stops it and waits for it.
func running(t *testing.T, b *broker, buf *Buffer, o Options) (stop func() time.Duration) {
	t.Helper()
	if o.Every == 0 {
		o.Every = 100 * time.Millisecond
	}
	if o.Batch == 0 {
		o.Batch = 1024
	}
	o.Name = "test"
	s := New(b, buf, o)
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() { s.Run(ctx); close(done) }()
	return func() time.Duration {
		begun := time.Now()
		cancel()
		<-done
		return time.Since(begun)
	}
}

func logged(buf *bytes.Buffer) *slog.Logger { return slog.New(slog.NewTextHandler(buf, nil)) }

// A stop right after records were handed over loses none of them, nor any of
// those still in the buffer, however many batches they are.
func TestShipper_StopLosesNothing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var log bytes.Buffer
		b, buf := newBroker(50*time.Millisecond, 0), NewBuffer(1<<13)
		stop := running(t, b, buf, Options{Batch: 1024, Log: logged(&log)})
		push(buf, 500)
		time.Sleep(101 * time.Millisecond) // on their way, and not acknowledged
		if b.count() != 0 || b.BufferedProduceRecords() != 500 {
			t.Fatalf("%d arrived, %d on their way", b.count(), b.BufferedProduceRecords())
		}
		push(buf, 5000)
		took := stop()
		if got := b.count(); got != 5500 || took != 50*time.Millisecond {
			t.Errorf("%d of 5500 arrived, in %v", got, took)
		}
		if log.Len() != 0 {
			t.Errorf("said in the log: %s", &log)
		}
	})
}

// With a Kafka that does not answer a stop takes as long as it may, whether
// the client takes more records or not, and says how many were lost.
func TestShipper_StopWithoutKafka(t *testing.T) {
	for _, c := range []struct {
		name      string
		room      int
		abandoned int // in the buffer
	}{{"the client takes them", 0, 0}, {"the client is full", 300, 5000 - 1024}} {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var log bytes.Buffer
				var abandoned, failed int
				var mu sync.Mutex
				b, buf := newBroker(0, c.room), NewBuffer(1<<13)
				stop := running(t, b, buf, Options{StopTimeout: 2 * time.Second, Log: logged(&log),
					Abandoned: func(n int) { abandoned += n },
					Failed:    func(string) { mu.Lock(); failed++; mu.Unlock() }})
				push(buf, 5000)
				time.Sleep(time.Second)
				if took := stop(); took != 2*time.Second {
					t.Errorf("took %v, want the stop timeout", took)
				}
				synctest.Wait()
				if abandoned != c.abandoned || failed != 5000-c.abandoned {
					t.Errorf("%d abandoned, %d failed; want %d, %d", abandoned, failed, c.abandoned, 5000-c.abandoned)
				}
				if n := strings.Count(log.String(), "records were lost"); n != 1 || !strings.Contains(log.String(), "records=5000") {
					t.Errorf("told %d times: %s", n, &log)
				}
			})
		})
	}
}

// Nothing is acknowledged for a while although there is something: that is
// said once, and so is its end.
func TestShipper_TellsOfSilence(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var log syncBuffer
		b, buf := newBroker(0, 0), NewBuffer(1024)
		stop := running(t, b, buf, Options{StopTimeout: time.Second, Log: slog.New(slog.NewTextHandler(&log, nil))})
		said := func(what string) int { return strings.Count(log.String(), what) }
		time.Sleep(10 * time.Minute)
		if log.String() != "" {
			t.Errorf("with nothing to ship: %s", log.String())
		}
		push(buf, 3)
		time.Sleep(silence - 2*time.Second)
		if said("acknowledges nothing") != 0 {
			t.Error("told too soon")
		}
		time.Sleep(10 * time.Minute)
		if said("acknowledges nothing") != 1 || !strings.Contains(log.String(), "waiting=3") {
			t.Errorf("after ten minutes of silence: %s", log.String())
		}
		b.mu.Lock()
		b.answers = time.Millisecond
		b.mu.Unlock()
		for range 120 { // what comes now is acknowledged, one a second
			push(buf, 1)
			time.Sleep(time.Second)
		}
		if said("acknowledges nothing") != 1 || said("acknowledges records again") != 1 {
			t.Errorf("once it answers: %s", log.String())
		}
		stop()
	})
}

// Each record that Kafka refuses is counted; the log has one line in a while.
func TestShipper_Refused(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var log syncBuffer
		var mu sync.Mutex
		failed := map[string]int{}
		b, buf := newBroker(time.Millisecond, 0), NewBuffer(1024)
		b.refuses = errors.New("message too large")
		stop := running(t, b, buf, Options{Log: slog.New(slog.NewTextHandler(&log, nil)),
			Shipped: func(string) { t.Error("shipped") },
			Failed:  func(topic string) { mu.Lock(); failed[topic]++; mu.Unlock() }})
		for range 15 {
			push(buf, 10)
			time.Sleep(time.Second)
		}
		stop()
		if failed["t"] != 150 {
			t.Errorf("failed: %v", failed)
		}
		if n := strings.Count(log.String(), "message too large"); n != 2 {
			t.Errorf("told %d times in 15 seconds: %s", n, log.String())
		}
		if strings.Contains(log.String(), "were lost") {
			t.Error("what was refused long before the stop is told of again")
		}
	})
}

// The buffer is emptied as often as it says, and what is there then.
func TestShipper_Ticks(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		shipped, emptied := 0, 0
		var mu sync.Mutex
		b, buf := newBroker(time.Millisecond, 0), NewBuffer(1024)
		stop := running(t, b, buf, Options{Every: time.Second, Batch: 4,
			Shipped: func(string) { mu.Lock(); shipped++; mu.Unlock() },
			Emptied: func(time.Duration) { mu.Lock(); emptied++; mu.Unlock() }})
		push(buf, 10)
		for _, want := range []int{4, 8, 10} {
			time.Sleep(time.Second + 10*time.Millisecond)
			mu.Lock()
			if shipped != want || emptied == 0 {
				t.Errorf("%d shipped, want %d", shipped, want)
			}
			mu.Unlock()
		}
		if got := Waiting(b, buf); got != 0 {
			t.Errorf("%d are waiting", got)
		}
		stop()
	})
}

// syncBuffer is a log that is written and read at once.
type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.b.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.b.String()
}
