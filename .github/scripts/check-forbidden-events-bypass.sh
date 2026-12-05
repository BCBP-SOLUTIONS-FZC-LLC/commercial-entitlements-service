#!/usr/bin/env bash
# Rejects raw aws-sdk-go-v2 SNS/SQS imports anywhere in production code:
# platform-events builds every SNS and SQS client itself (events.NewSNSPublisher,
# events.NewSQSConsumer, events.NewSQSDLQPublisher) from AWS_REGION /
# AWS_ENDPOINT_URL. A direct SDK call bypasses the outbox, schema validation,
# DLQ and tracing. The Glue SDK is allowed only for the registry lookup
# platform-events delegates to the service (events.GlueClient, in
# eventbus/glue_codec.go) and for building that client (cmd/server).
set -euo pipefail

cd "$(dirname "$0")/../.."

fail=0
ALLOWED="none"
GLUE_ALLOWED_RE='^(internal/adapter/outbound/eventbus/glue_codec\.go|cmd/server/(main|wiring)\.go)$'

# SNS SDK import.
while IFS= read -r f; do
  [[ "$f" == "$ALLOWED" ]] && continue
  [[ "$f" == *"_test.go" ]] && continue
  echo "::error file=$f::aws-sdk-go-v2/service/sns imported. Publish via port.EventPublisher through the outbox; platform-events builds the SNS client."
  fail=1
done < <(grep -rlE '"github\.com/aws/aws-sdk-go-v2/service/sns(/[a-z0-9]+)?"' --include='*.go' cmd/ internal/ 2>/dev/null || true)

# SQS SDK import.
while IFS= read -r f; do
  [[ "$f" == "$ALLOWED" ]] && continue
  [[ "$f" == *"_test.go" ]] && continue
  echo "::error file=$f::aws-sdk-go-v2/service/sqs imported. Consume with sqspipeline.NewConsumer (events.NewSQSConsumer); platform-events builds the SQS client."
  fail=1
done < <(grep -rlE '"github\.com/aws/aws-sdk-go-v2/service/sqs(/[a-z0-9]+)?"' --include='*.go' cmd/ internal/ 2>/dev/null || true)

# Glue SDK import outside the registry-lookup adapter and its client wiring.
while IFS= read -r f; do
  [[ "$f" == *"_test.go" ]] && continue
  [[ "$f" =~ $GLUE_ALLOWED_RE ]] && continue
  echo "::error file=$f::aws-sdk-go-v2/service/glue imported outside the events.GlueClient adapter. Use eventbus.NewGlueCodec (platform-events events.GlueCodec)."
  fail=1
done < <(grep -rlE '"github\.com/aws/aws-sdk-go-v2/service/glue(/[a-z0-9]+)?"' --include='*.go' cmd/ internal/ 2>/dev/null || true)

# Hand-built events.Envelope (including the generic Envelope[T]{...} form) —
# envelopes are built by platform-events (events.NewEnvelope). One allowed
# use: the inbox repository keys its dedup claim (inbox.Store.Process takes an
# envelope) with an envelope carrying only the event id and type.
hits=$(grep -rEn '\bevents\.Envelope(\[[^]]*\])?\{' --include='*.go' cmd/ internal/ 2>/dev/null | grep -v '_test.go' \
       | grep -v '^internal/adapter/outbound/postgres/idempotency_repository\.go:' || true)
if [ -n "$hits" ]; then
  echo "::error::Hand-built events.Envelope{} detected. Events are wrapped by platform-events automatically."
  echo "$hits"
  fail=1
fi

if [ "$fail" -ne 0 ]; then
  exit 1
fi
echo "  ✔  events bypass check passed"
