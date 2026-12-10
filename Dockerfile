# Pin base images to SHA digests for reproducible, supply-chain-safe builds.
# Update with: make pin-base-images  (requires docker and network access)
# CI (validate-quality.yml, "Dockerfile base image digest check") fails when
# a FROM line uses a floating tag without a digest.
FROM golang:1.27.5-alpine@sha256:373193bcdbf03ded14f4fce730caddd5fd877bebf719d7829c50a75589e45c8d AS builder

WORKDIR /build

# hadolint ignore=DL3064
ENV GOPRIVATE="github.com/BCBP-SOLUTIONS-FZC-LLC/*"
# hadolint ignore=DL3064
ENV GONOSUMDB="github.com/BCBP-SOLUTIONS-FZC-LLC/*"

# hadolint ignore=DL3018
RUN apk add --no-cache git

ARG BUILD_VERSION=dev
ARG SOURCE_DATE_EPOCH=0

COPY go.mod go.sum ./

RUN --mount=type=secret,id=go_private_token \
    TOKEN=$(cat /run/secrets/go_private_token 2>/dev/null || true) && \
    if [ -z "$TOKEN" ]; then echo "ERROR: go_private_token secret is missing or empty — pass --secret id=go_private_token,src=<token-file>"; exit 1; fi && \
    git config --global url."https://x-access-token:${TOKEN}@github.com/".insteadOf "https://github.com/" && \
    go mod download && \
    git config --global --unset url."https://x-access-token:${TOKEN}@github.com/".insteadOf

COPY --link . .

RUN CGO_ENABLED=0 GOOS=linux \
    SOURCE_DATE_EPOCH=${SOURCE_DATE_EPOCH} \
    go build -trimpath \
      -ldflags="-s -w -X main.buildVersion=${BUILD_VERSION}" \
      -o bin/server           ./cmd/server && \
    go build -trimpath \
      -ldflags="-s -w -X main.buildVersion=${BUILD_VERSION}" \
      -o bin/reconciler       ./cmd/reconciler && \
    go build -trimpath \
      -ldflags="-s -w" \
      -o bin/migrate          ./cmd/migrate && \
    go build -trimpath \
      -ldflags="-s -w" \
      -o bin/worker           ./cmd/worker && \
    go build -trimpath \
      -ldflags="-s -w" \
      -o bin/expiry           ./cmd/expiry && \
    go build -trimpath \
      -ldflags="-s -w" \
      -o bin/catalog-refresh  ./cmd/catalog-refresh

# Debian trixie's current CA bundle for the runtime image. A pinned distroless
# digest keeps the ca-certificates of the day it was built; this stage takes
# the bundle from the freshest Debian stable at build time, so a distrusted
# root removed by a Debian security update (as DLA-4845-1 did for bookworm) is
# gone from the image without waiting for a distroless rebuild. The Alpine
# builder's bundle is not used.
FROM debian:trixie-slim@sha256:8aa5a7bf5a1955bddbe7d74fcdd0b91ab30e74362a8b73af672b0481b35b44a0 AS certs
# hadolint ignore=DL3008
RUN apt-get update && \
    apt-get install -y --no-install-recommends ca-certificates && \
    rm -rf /var/lib/apt/lists/*

FROM gcr.io/distroless/static-debian13:nonroot@sha256:8ce6dd87e9823c5b48dcfb2c8604714ccb351ce59607327bcc4957448da279b5

ARG BUILD_VERSION=dev
ENV BUILD_VERSION=${BUILD_VERSION}

LABEL org.opencontainers.image.title="commercial-entitlements" \
      org.opencontainers.image.source="https://github.com/BCBP-SOLUTIONS-FZC-LLC/commercial-entitlements" \
      org.opencontainers.image.vendor="BCBP Solutions FZC LLC" \
      org.opencontainers.image.revision="${BUILD_VERSION}"

COPY --from=builder /build/bin/server           /server
COPY --from=builder /build/bin/reconciler       /reconciler
COPY --from=builder /build/bin/migrate          /migrate
COPY --from=builder /build/bin/worker           /worker
COPY --from=builder /build/bin/expiry           /expiry
COPY --from=builder /build/bin/catalog-refresh  /catalog-refresh
# Current Debian CA bundle over distroless's own — see the certs stage.
COPY --from=certs /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/ca-certificates.crt

EXPOSE 8080 9090

ENTRYPOINT ["/server"]
