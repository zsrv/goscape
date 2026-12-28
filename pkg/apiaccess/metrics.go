package apiaccess

import (
	"context"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
)

// Metrics counts an API's requests for the operator's own dashboards. What
// one app asks for is in developer_usage and not here: there is no bound on
// how many apps there are. A nil one counts nothing.
type Metrics struct {
	api      string
	requests metric.Int64Counter
}

// NewMetrics makes the counter for the API of that name; nil without a meter.
func NewMetrics(m metric.Meter, api string) (*Metrics, error) {
	if m == nil {
		return nil, nil
	}
	c, err := m.Int64Counter("goscape.api.requests", metric.WithUnit("{request}"),
		metric.WithDescription("Requests to goscape's APIs, by whether they came from registered software and whether they were let through."))
	if err != nil {
		return nil, err
	}
	return &Metrics{api, c}, nil
}

// Request counts one request. app is whether it carried a token.
func (m *Metrics) Request(ctx context.Context, env Environment, app, admitted bool) {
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
		attribute.String("goscape.api.name", m.api),
		attribute.String("goscape.api.environment", string(env)),
		attribute.String("goscape.api.caller", caller),
		attribute.String("goscape.api.result", result),
	))
}
