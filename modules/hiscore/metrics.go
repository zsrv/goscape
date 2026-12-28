package hiscore

import (
	"context"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"

	"github.com/zsrv/goscape/pkg/apiaccess"
)

// metrics counts requests for the operator's own dashboards. What one app
// asks for is in developer_usage and not here: there is no bound on how many
// apps there are.
type metrics struct {
	requests metric.Int64Counter
}

func newMetrics(m metric.Meter) (*metrics, error) {
	if m == nil {
		return nil, nil
	}
	c, err := m.Int64Counter("goscape.api.requests", metric.WithUnit("{request}"),
		metric.WithDescription("Requests to goscape's APIs, by whether they came from registered software and whether they were let through."))
	if err != nil {
		return nil, err
	}
	return &metrics{c}, nil
}

func (m *metrics) request(ctx context.Context, env apiaccess.Environment, app, admitted bool) {
	if m == nil {
		return
	}
	caller, result := "anonymous", "refused"
	if app {
		caller = "app"
	}
	if admitted {
		result = "admitted"
	}
	m.requests.Add(ctx, 1, metric.WithAttributes(
		attribute.String("goscape.api.name", "hiscores"),
		attribute.String("goscape.api.environment", string(env)),
		attribute.String("goscape.api.caller", caller),
		attribute.String("goscape.api.result", result),
	))
}
