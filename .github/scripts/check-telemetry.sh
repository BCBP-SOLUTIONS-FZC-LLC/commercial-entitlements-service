#!/usr/bin/env bash
# Logs, metrics and traces go through platform-gincommon only. Rejects, in
# production Go source:
#   1. other loggers: the standard "log" and "log/slog" packages, zap, logrus,
#      zerolog;
#   2. direct writes to stdout/stderr (fmt.Print*, fmt.Fprint*(os.Stdout|Stderr),
#      os.Stdout/os.Stderr.Write*), except the "init logger" fallback a binary
#      prints when the platform-gincommon logger itself cannot be built;
#   3. the Prometheus client (use gincommon.New*/NewShared*, its type aliases,
#      MetricsRegisterer and MetricsGatherer);
#   4. OpenTelemetry (use gincommon.InitTracingWithConfig, NewTracer,
#      NewSpanTracer, InjectTraceContext, RecordSpanError, SpanTraceID).
# Allowed exceptions, each a platform-gincommon gap recorded in the LLD (§16):
#   - cmd/server/hooks.go: OTel span kind, links and span id for SQS consumer
#     spans (gincommon.Tracer is trace.Tracer, with no option helpers);
#   - cmd/reconciler/main.go: prometheus/push to send gincommon.MetricsGatherer()
#     to the Pushgateway (gincommon has no push helper).
set -euo pipefail

cd "$(dirname "$0")/../.."

fail=0
src() { find cmd internal -name '*.go' ! -name '*_test.go' -print0; }

report() {
  local msg=$1 hits=$2
  if [ -n "$hits" ]; then
    echo "::error::$msg"
    echo "$hits"
    fail=1
  fi
}

hits=$(src | xargs -0 grep -nE '^[[:space:]]*(_[[:space:]]+|[a-z]+[[:space:]]+)?"(log|log/slog|go\.uber\.org/zap[^"]*|github\.com/sirupsen/logrus|github\.com/rs/zerolog[^"]*)"' || true)
report "Logger other than platform-gincommon imported. Use the logger from platform-gincommon's logger.NewLogger (port.Logger)." "$hits"

hits=$(src | xargs -0 grep -nE 'fmt\.Print(ln|f)?\(|fmt\.Fprint(ln|f)?\(os\.(Stdout|Stderr)|os\.(Stdout|Stderr)\.Write' | grep -v '"init logger: "' || true)
report "Direct stdout/stderr output. Log through the platform-gincommon logger." "$hits"

hits=$(src | xargs -0 grep -nE '"github\.com/prometheus/client_golang[^"]*"' | grep -vE '^cmd/reconciler/main\.go:[0-9]+:[[:space:]]*"github\.com/prometheus/client_golang/prometheus/push"' || true)
report "Prometheus client imported. Use platform-gincommon's metrics API (gincommon.New*, NewShared*, type aliases, MetricsRegisterer, MetricsGatherer)." "$hits"

hits=$(src | xargs -0 grep -nE '"go\.opentelemetry\.io/[^"]*"' | grep -vE '^cmd/server/hooks\.go:' || true)
report "OpenTelemetry imported. Use platform-gincommon's tracing API (InitTracingWithConfig, NewTracer, NewSpanTracer, InjectTraceContext, RecordSpanError, SpanTraceID)." "$hits"

if [ "$fail" -ne 0 ]; then
  exit 1
fi
echo "  ✔  telemetry goes through platform-gincommon"
