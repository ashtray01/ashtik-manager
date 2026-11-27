# syntax=docker/dockerfile:1

# AshTik Manager. Single runtime container: the SPA is compiled to static files
# and embedded into the Go binary, so production ships one process and no
# separate web server. Build with:
#   docker build --build-arg VERSION=0.1.0-beta.1 -t ashtik-manager .

ARG NODE_IMAGE=node:24-alpine
ARG GO_IMAGE=golang:1.27-alpine
ARG RUNTIME_IMAGE=alpine:3.22

# ---------------------------------------------------------------- frontend ---
FROM ${NODE_IMAGE} AS frontend

WORKDIR /src
# The Vite config writes to ../webassets/dist, so the layout must match.
COPY web/package.json web/package-lock.json ./web/
COPY webassets ./webassets
RUN cd web && npm ci --no-audit --no-fund

COPY web ./web
RUN cd web && npm run build

# ------------------------------------------------------------------- build ---
FROM ${GO_IMAGE} AS build

WORKDIR /src
ENV CGO_ENABLED=0

COPY go.mod go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod go mod download

COPY cmd ./cmd
COPY internal ./internal
COPY migrations ./migrations
COPY webassets/embed.go ./webassets/embed.go
COPY --from=frontend /src/webassets/dist ./webassets/dist

ARG VERSION=0.1.0-beta.1
ARG COMMIT=unknown
ARG BUILD_DATE=unknown
ENV GOFLAGS=-trimpath

RUN --mount=type=cache,target=/go/pkg/mod \
    --mount=type=cache,target=/root/.cache/go-build \
    go build -buildvcs=false -trimpath \
      -ldflags "-s -w \
        -X github.com/ashtik/ashtik-manager/internal/version.Version=${VERSION} \
        -X github.com/ashtik/ashtik-manager/internal/version.Commit=${COMMIT} \
        -X github.com/ashtik/ashtik-manager/internal/version.BuildDate=${BUILD_DATE}" \
      -o /out/ashtik ./cmd/ashtik

# ----------------------------------------------------------------- runtime ---
FROM ${RUNTIME_IMAGE} AS runtime

LABEL org.opencontainers.image.title="AshTik Manager" \
      org.opencontainers.image.description="Self-hosted management for MikroTik RouterOS 7" \
      org.opencontainers.image.licenses="MIT" \
      org.opencontainers.image.source="https://github.com/ashtik/ashtik-manager"

RUN apk add --no-cache net-snmp-tools ca-certificates \
 && addgroup -g 10001 -S ashtik \
 && adduser -u 10001 -S -D -H -G ashtik -s /sbin/nologin ashtik \
 && mkdir -p /data /backups /secrets \
 && chown -R 10001:10001 /data /backups /secrets

COPY --from=build /out/ashtik /usr/local/bin/ashtik

# The IANA time zone database is embedded in the binary, so no tzdata package is
# required; ca-certificates is kept for HTTPS webhooks and SMTP over TLS.
ENV ASHTIK_DATA_DIR=/data \
    ASHTIK_SECRETS_DIR=/secrets \
    ASHTIK_BACKUPS_DIR=/backups \
    ASHTIK_ADDR=:8080 \
    ASHTIK_DB_PATH=/data/ashtik.db \
    ASHTIK_MASTER_KEY_FILE=/secrets/master.key \
    ASHTIK_SETUP_TOKEN_FILE=/data/setup.token

USER 10001:10001
EXPOSE 8080
VOLUME ["/data", "/backups", "/secrets"]

HEALTHCHECK --interval=30s --timeout=5s --start-period=20s --retries=3 \
  CMD ["/usr/local/bin/ashtik", "healthcheck"]

ENTRYPOINT ["/usr/local/bin/ashtik"]
CMD ["serve"]
