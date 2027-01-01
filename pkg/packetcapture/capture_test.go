package packetcapture

import (
	"context"
	"maps"
	"slices"
	"testing"
	"time"

	"go.opentelemetry.io/otel/metric/noop"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
	"google.golang.org/protobuf/proto"

	"github.com/zsrv/goscape/pkg/eventspb"
	"github.com/zsrv/goscape/pkg/shipper"
	"github.com/zsrv/goscape/pkg/tapper"
)

// TestRealCaptureSatisfiesTapper is a compile-time assertion that the concrete
// *Capture satisfies the tapper.Tapper seam the world module taps. It lives
// here rather than in pkg/tapper because that package must keep compiling
// without any concrete implementation.
func TestRealCaptureSatisfiesTapper(t *testing.T) {
	var _ tapper.Tapper = (*Capture)(nil)
}

func newTestCapture(enabled bool, capacity int) *Capture {
	m, _ := NewMetrics(noop.NewMeterProvider().Meter("test"))
	return &Capture{
		enabled:  enabled,
		ring:     shipper.NewBuffer(capacity),
		metrics:  m,
		worldID:  1,
		revision: 225,
	}
}

func TestCapture_TapPushesToRing(t *testing.T) {
	c := newTestCapture(true, 8)
	c.SessionStarted(42, "11111111-2222-3333-4444-555555555555", time.Now())
	c.Tap(42, "11111111-2222-3333-4444-555555555555", tapper.DirOut, 181, []byte{1, 2, 3}, time.Now())

	if got := c.ring.Len(); got != 2 { // STARTED + 1 packet
		t.Fatalf("ring.Len=%d, want 2", got)
	}
}

func TestCapture_TapDisabledIsShortCircuit(t *testing.T) {
	c := newTestCapture(false, 8)
	c.SessionStarted(42, "11111111-2222-3333-4444-555555555555", time.Now())
	c.Tap(42, "11111111-2222-3333-4444-555555555555", tapper.DirOut, 181, []byte{1, 2, 3}, time.Now())
	c.SessionEnded(42, "11111111-2222-3333-4444-555555555555", time.Now(), tapper.CloseReasonLogout)

	if got := c.ring.Len(); got != 0 {
		t.Fatalf("ring.Len=%d, want 0 (disabled path must not enqueue)", got)
	}
}

// TestCapture_EvictedSessionMarkersAreCounted pins that a session marker
// pushed into a full ring is accounted for. The packet path has always checked
// Push's dropped result; the SESSION STARTED / SESSION ENDED pushes ignored it,
// so a burst that evicted a marker left a consumer with a session that never
// opens or never closes, and nothing said so.
func TestCapture_EvictedSessionMarkersAreCounted(t *testing.T) {
	reader := sdkmetric.NewManualReader()
	mp := sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader))
	t.Cleanup(func() { _ = mp.Shutdown(context.Background()) })
	m, err := NewMetrics(mp.Meter("test"))
	if err != nil {
		t.Fatalf("NewMetrics: %v", err)
	}

	// Capacity 1: the STARTED marker fills the ring, so the ENDED marker's
	// push is the one that finds it full.
	c := &Capture{
		enabled:  true,
		ring:     shipper.NewBuffer(1),
		metrics:  m,
		worldID:  1,
		revision: 225,
		sessions: make(map[string]*sessionStats),
	}
	sid := "11111111-2222-3333-4444-555555555555"
	c.SessionStarted(42, sid, time.Now())
	c.SessionEnded(42, sid, time.Now(), tapper.CloseReasonLogout)

	var rm metricdata.ResourceMetrics
	if err := reader.Collect(context.Background(), &rm); err != nil {
		t.Fatalf("Collect: %v", err)
	}
	if got := sumInt64ForReason(t, &rm, "goscape.replay.packet.dropped", DropReasonSessionMarkerRingbufFull); got != 1 {
		t.Fatalf("dropped[%s] = %d, want 1", DropReasonSessionMarkerRingbufFull, got)
	}
	if got := sumInt64ForReason(t, &rm, "goscape.replay.packet.dropped", DropReasonRingbufFull); got != 0 {
		t.Fatalf("dropped[%s] = %d, want 0: a session marker must not be charged to the packet path",
			DropReasonRingbufFull, got)
	}
}

func TestCapture_SessionEndedCarriesCounters(t *testing.T) {
	c := newTestCapture(true, 8)
	sid := "11111111-2222-3333-4444-555555555555"
	c.SessionStarted(42, sid, time.Now())
	c.Tap(42, sid, tapper.DirIn, 181, []byte{1, 2, 3, 4}, time.Now())
	c.Tap(42, sid, tapper.DirIn, 181, []byte{5, 6}, time.Now())
	c.Tap(42, sid, tapper.DirOut, 90, []byte{7}, time.Now())
	c.SessionEnded(42, sid, time.Now(), tapper.CloseReasonLogout)

	recs := c.ring.PopBatch(16)
	var env eventspb.ReplayEnvelope
	if err := proto.Unmarshal(recs[len(recs)-1].Value, &env); err != nil {
		t.Fatal(err)
	}
	got := env.GetSession()
	if got.GetKind() != eventspb.SessionEvent_KIND_ENDED {
		t.Fatalf("the last record is %v, want the session's end", got.GetKind())
	}
	if got.GetPacketCountIn() != 2 || got.GetPacketCountOut() != 1 || got.GetByteCountIn() != 6 || got.GetByteCountOut() != 1 {
		t.Fatalf("counters wrong: %v", got)
	}
	if n := len(c.sessions); n != 0 {
		t.Errorf("%d sessions kept after their end", n)
	}
}

// The packets of a session are numbered in the order in which they were
// captured, whatever their direction: what the server sends in one tick has
// next to the same time, and a client that is shown it in another order
// misunderstands it.
func TestCapture_PacketsOfASessionAreNumbered(t *testing.T) {
	c := newTestCapture(true, 64)
	const a, b = "11111111-2222-3333-4444-555555555555", "66666666-7777-8888-9999-000000000000"
	now := time.Now()
	c.SessionStarted(42, a, now)
	c.SessionStarted(43, b, now)
	for i := range 6 {
		dir := tapper.DirOut
		if i%3 == 0 {
			dir = tapper.DirIn
		}
		c.Tap(42, a, dir, uint8(200-i), nil, now)
		if i%2 == 0 {
			c.Tap(43, b, dir, uint8(i), nil, now)
		}
	}
	c.Tap(44, "a session nobody started", tapper.DirIn, 1, nil, now)
	c.SessionEnded(42, a, now, tapper.CloseReasonLogout)
	c.Tap(42, a, tapper.DirIn, 1, nil, now) // after its end

	got := map[string][]uint64{}
	opcodes := map[string][]uint32{}
	for _, rec := range c.ring.PopBatch(64) {
		var env eventspb.ReplayEnvelope
		if err := proto.Unmarshal(rec.Value, &env); err != nil {
			t.Fatal(err)
		}
		if p := env.GetPacket(); p != nil {
			got[p.SessionId] = append(got[p.SessionId], p.Seq)
			opcodes[p.SessionId] = append(opcodes[p.SessionId], p.Opcode)
		}
		if s := env.GetSession(); s.GetKind() == eventspb.SessionEvent_KIND_ENDED && s.PacketCountIn+s.PacketCountOut != 6 {
			t.Errorf("the end counts %d in and %d out, want 6 together", s.PacketCountIn, s.PacketCountOut)
		}
	}
	want := map[string][]uint64{a: {1, 2, 3, 4, 5, 6}, b: {1, 2, 3}}
	if !maps.EqualFunc(got, want, slices.Equal) {
		t.Errorf("numbers = %v, want %v", got, want)
	}
	if want := []uint32{200, 199, 198, 197, 196, 195}; !slices.Equal(opcodes[a], want) {
		t.Errorf("opcodes = %v, want %v", opcodes[a], want)
	}
}
