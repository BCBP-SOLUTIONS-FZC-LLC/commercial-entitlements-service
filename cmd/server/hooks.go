package main

// installOTelHooks wires the tracing hooks that sqspipeline and the outbox
// read through port (they may not import a tracing library). Called once after
// gincommon.InitTracingWithConfig. Everything goes through platform-gincommon
// (v2.9.0: StartSpan, SpanRefFromContext; PGC-1 closed): no OpenTelemetry
// import.
//
// Two hooks are installed here:
//   - SpanContextExtractor: the current span's trace and span ids, so the
//     outbox enqueues the upstream span reference alongside the event.
//   - ConsumerSpanFunc: wraps each SQS handler call in a consumer span named
//     for its queue and linked to the producer span read from the envelope.

import (
	"context"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/commercial-entitlements/internal/core/port"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/platform-gincommon/v2/pkg/gincommon"
)

func installOTelHooks(serviceName string) {
	port.SetSpanContextExtractor(func(ctx context.Context) port.SpanContext {
		ref, ok := gincommon.SpanRefFromContext(ctx)
		if !ok {
			return port.SpanContext{}
		}
		return port.SpanContext{TraceID: ref.TraceID, SpanID: ref.SpanID}
	})

	port.SetConsumerSpanFunc(func(ctx context.Context, name, queue string, link port.SpanContext) (context.Context, func(error)) {
		return gincommon.StartSpan(ctx, serviceName, name,
			gincommon.WithSpanKind(gincommon.SpanKindConsumer),
			gincommon.WithSpanAttribute("messaging.destination.name", queue),
			// An empty or invalid ref (no producer span in the envelope) is ignored.
			gincommon.WithSpanLink(gincommon.SpanRef{TraceID: link.TraceID, SpanID: link.SpanID}),
		)
	})
}
