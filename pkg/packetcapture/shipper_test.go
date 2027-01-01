package packetcapture

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/twmb/franz-go/pkg/kgo"
	"go.opentelemetry.io/otel/attribute"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"

	"github.com/zsrv/goscape/pkg/shipper"
)

// sumInt64ForAttr totals the data points of the named int64 counter whose
// attribute key carries want.
func sumInt64ForAttr(t *testing.T, rm *metricdata.ResourceMetrics, name, key, want string) int64 {
	t.Helper()
	var total int64
	for _, sm := range rm.ScopeMetrics {
		for _, m := range sm.Metrics {
			if m.Name != name {
				continue
			}
			sum, ok := m.Data.(metricdata.Sum[int64])
			if !ok {
				t.Fatalf("%s: unexpected data type %T", name, m.Data)
			}
			for _, dp := range sum.DataPoints {
				if v, ok := dp.Attributes.Value(attribute.Key(key)); ok && v.AsString() == want {
					total += dp.Value
				}
			}
		}
	}
	return total
}

// sumInt64ForReason totals the named counter's points for one drop reason.
func sumInt64ForReason(t *testing.T, rm *metricdata.ResourceMetrics, name, reason string) int64 {
	t.Helper()
	return sumInt64ForAttr(t, rm, name, AttrDropReason, reason)
}

// sumInt64ForTopic totals the named counter's points for one topic.
func sumInt64ForTopic(t *testing.T, rm *metricdata.ResourceMetrics, name, topic string) int64 {
	t.Helper()
	return sumInt64ForAttr(t, rm, name, AttrTopic, topic)
}

// refusingClient takes the first records and fails them, and has no room for
// more.
type refusingClient struct{ room int }

func (c *refusingClient) Produce(ctx context.Context, rec *kgo.Record, promise func(*kgo.Record, error)) {
	if c.room--; c.room < 0 {
		<-ctx.Done()
	}
	promise(rec, errors.New("no"))
}

func (*refusingClient) Flush(ctx context.Context) error { return ctx.Err() }
func (*refusingClient) BufferedProduceRecords() int64   { return 4 }

// What the shipper reports is counted under the capture's own names.
func TestMetrics_Shipper(t *testing.T) {
	reader := sdkmetric.NewManualReader()
	mp := sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader))
	t.Cleanup(func() { _ = mp.Shutdown(context.Background()) })
	m, err := NewMetrics(mp.Meter("test"))
	if err != nil {
		t.Fatal(err)
	}
	client, buf := &refusingClient{room: 2}, shipper.NewBuffer(64)
	for range 25 {
		buf.Push(&kgo.Record{Topic: KafkaTopic})
	}
	stop, err := m.ObserveWaiting(client, buf)
	if err != nil {
		t.Fatal(err)
	}
	waiting := func() int64 {
		var rm metricdata.ResourceMetrics
		if err := reader.Collect(t.Context(), &rm); err != nil {
			t.Fatal(err)
		}
		for _, sm := range rm.ScopeMetrics {
			for _, mm := range sm.Metrics {
				if g, ok := mm.Data.(metricdata.Gauge[int64]); ok && mm.Name == "goscape.replay.waiting" && len(g.DataPoints) == 1 {
					return g.DataPoints[0].Value
				}
			}
		}
		return -1
	}
	if got := waiting(); got != 29 {
		t.Errorf("%d are waiting, want 29", got)
	}

	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	shipper.New(client, buf, m.ShipperOptions(shipper.Options{Every: time.Hour, Batch: 10, StopTimeout: 50 * time.Millisecond})).Run(ctx)
	var rm metricdata.ResourceMetrics
	if err := reader.Collect(t.Context(), &rm); err != nil {
		t.Fatal(err)
	}
	if got := sumInt64ForTopic(t, &rm, "goscape.replay.produce.errors", KafkaTopic); got != 10 {
		t.Errorf("%d failed, want a batch of 10", got)
	}
	if got := sumInt64ForReason(t, &rm, "goscape.replay.packet.dropped", DropReasonShutdownAbandoned); got != 15 {
		t.Errorf("%d were abandoned, want the 15 after it", got)
	}
	if err := stop(); err != nil || waiting() != -1 {
		t.Errorf("still observed after the stop: %v", err)
	}
}
