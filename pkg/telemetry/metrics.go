package telemetry

import (
	"context"
	"fmt"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"

	"github.com/zsrv/goscape/pkg/shipper"
)

// AttrTopic is the semconv messaging.destination.name attribute key carried by
// the shipper instruments.
const AttrTopic = "messaging.destination.name"

// Metrics holds the instruments of the shipper that takes events to Kafka.
//
// Prometheus names after the OTLP translation:
//
//	goscape.telemetry.produce_errors        -> goscape_telemetry_produce_errors_total
//	goscape.telemetry.shipped_total         -> goscape_telemetry_shipped_total
//	goscape.telemetry.ringbuf_dropped_total -> goscape_telemetry_ringbuf_dropped_total
//	goscape.telemetry.waiting               -> goscape_telemetry_waiting
type Metrics struct {
	ProduceErrors metric.Int64Counter
	Shipped       metric.Int64Counter

	reg metric.Registration
}

// NewMetrics registers the shipper instruments on meter. The ring-buffer drop
// instrument is an observable *counter*, not a gauge: Buffer.DroppedTotal
// is cumulative and monotonic, and a counter is what makes rate()/increase()
// valid on the Prometheus side (the Prometheus name is identical either way).
func NewMetrics(meter metric.Meter, client shipper.Client, buf *shipper.Buffer) (*Metrics, error) {
	var m Metrics
	var err error

	m.ProduceErrors, err = meter.Int64Counter(
		"goscape.telemetry.produce_errors",
		metric.WithUnit("{error}"),
		metric.WithDescription("Telemetry records whose Kafka produce callback returned an error."),
	)
	if err != nil {
		return nil, fmt.Errorf("produce_errors: %w", err)
	}

	m.Shipped, err = meter.Int64Counter(
		"goscape.telemetry.shipped_total",
		metric.WithUnit("{record}"),
		metric.WithDescription("Telemetry records acknowledged by Kafka."),
	)
	if err != nil {
		return nil, fmt.Errorf("shipped_total: %w", err)
	}

	dropped, err := meter.Int64ObservableCounter(
		"goscape.telemetry.ringbuf_dropped_total",
		metric.WithUnit("{record}"),
		metric.WithDescription("Telemetry records discarded by the ring buffer's drop-oldest policy."),
	)
	if err != nil {
		return nil, fmt.Errorf("ringbuf_dropped_total: %w", err)
	}
	waiting, err := meter.Int64ObservableGauge(
		"goscape.telemetry.waiting",
		metric.WithUnit("{record}"),
		metric.WithDescription("Telemetry records that Kafka has not acknowledged yet, in the ring buffer and in the client."),
	)
	if err != nil {
		return nil, fmt.Errorf("waiting: %w", err)
	}
	m.reg, err = meter.RegisterCallback(func(_ context.Context, o metric.Observer) error {
		o.ObserveInt64(dropped, int64(buf.DroppedTotal()))
		o.ObserveInt64(waiting, shipper.Waiting(client, buf))
		return nil
	}, dropped, waiting)
	if err != nil {
		return nil, fmt.Errorf("metrics callback: %w", err)
	}

	return &m, nil
}

// ShipperOptions has a shipper count into m.
func (m *Metrics) ShipperOptions(o shipper.Options) shipper.Options {
	// A promise runs when whatever began it may be over already.
	o.Shipped = func(topic string) { m.Shipped.Add(context.Background(), 1, topicAttr(topic)) }
	o.Failed = func(topic string) { m.ProduceErrors.Add(context.Background(), 1, topicAttr(topic)) }
	return o
}

// Close unregisters the observable callback so the ring buffer can be
// collected. Safe on a nil receiver.
func (m *Metrics) Close() error {
	if m == nil || m.reg == nil {
		return nil
	}
	return m.reg.Unregister()
}

func topicAttr(topic string) metric.MeasurementOption {
	return metric.WithAttributes(attribute.String(AttrTopic, topic))
}
