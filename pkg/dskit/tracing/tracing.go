// Provenance-includes-location: https://github.com/weaveworks/common/blob/main/tracing/tracing.go
// Provenance-includes-license: Apache-2.0
// Provenance-includes-copyright: Weaveworks Ltd.

package tracing

import (
	"context"

	"go.opentelemetry.io/otel/trace"
)

// ExtractSampledTraceID extracts the trace id from the context. The returned
// bool is only true if there is one and it is sampled.
func ExtractSampledTraceID(ctx context.Context) (string, bool) {
	if tid, ok := extractSampledOTelTraceID(ctx); ok {
		return tid.String(), true
	}
	return "", false
}

func extractSampledOTelTraceID(ctx context.Context) (traceID trace.TraceID, sampled bool) {
	sp := trace.SpanFromContext(ctx)
	sc := sp.SpanContext()
	return sc.TraceID(), sc.IsValid() && sc.IsSampled()
}
