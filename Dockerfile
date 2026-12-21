# syntax=docker/dockerfile:1

ARG NODE_VERSION=22
ARG GO_VERSION=1.26.2

FROM node:${NODE_VERSION}-bookworm-slim AS web-build
WORKDIR /src/web
ARG SOURCE_URL=https://github.com/xiangnan0811/houfeng
ENV VITE_SOURCE_URL=${SOURCE_URL}

COPY web/package.json web/package-lock.json ./
RUN npm ci

COPY internal/center/http/csp-policy.txt /src/internal/center/http/csp-policy.txt
COPY web/ ./
RUN npm run build

FROM golang:${GO_VERSION}-bookworm AS go-build
WORKDIR /src

ENV CGO_ENABLED=0
# Keep the Go default unless a builder supplies its own module mirror.
ARG GOPROXY=https://proxy.golang.org,direct

COPY go.mod go.sum ./
RUN go mod download

COPY cmd/ ./cmd/
COPY agent/syncqueue/ ./agent/syncqueue/
COPY db/ ./db/
COPY internal/ ./internal/
# Declared after dependency download so a per-build VERSION does not
# invalidate the module download cache layer.
ARG VERSION=dev
RUN go build -trimpath -ldflags "-s -w -X main.version=${VERSION}" -o /out/houfeng-center ./cmd/houfeng-center
RUN go build -trimpath -ldflags "-s -w" -o /out/houfeng-content-processor ./cmd/houfeng-content-processor
RUN go build -trimpath -ldflags "-s -w" -o /out/houfeng-record-deletion-worker ./cmd/houfeng-record-deletion-worker
RUN go build -trimpath -ldflags "-s -w" -o /out/houfeng-record-platform-admin ./cmd/houfeng-record-platform-admin
RUN go build -trimpath -ldflags "-s -w" -o /out/houfeng-backup ./cmd/houfeng-backup
RUN go build -trimpath -ldflags "-s -w" -o /out/houfeng-restore ./cmd/houfeng-restore
RUN cd /out && sha256sum houfeng-center houfeng-content-processor houfeng-record-deletion-worker houfeng-record-platform-admin houfeng-backup houfeng-restore > ordinary-programs.sha256

FROM debian:bookworm-slim AS runtime

RUN set -eux; \
	apt-get update; \
	apt-get install -y --no-install-recommends ca-certificates curl poppler-utils; \
	rm -rf /var/lib/apt/lists/*; \
	groupadd --system --gid 10001 houfeng; \
	useradd --system --uid 10001 --gid houfeng --home-dir /app --shell /usr/sbin/nologin houfeng; \
	install -d -o houfeng -g houfeng -m 0700 /var/lib/houfeng/attachments /var/lib/houfeng/processor-workspace /var/lib/houfeng/agent-release-cache

RUN install -d -m 0755 /usr/share/houfeng/compose

WORKDIR /app
LABEL org.opencontainers.image.licenses="AGPL-3.0-only"

ENV HOUFENG_HTTP_ADDR=:16001
ENV HOUFENG_WEB_DIST_DIR=/app/web/dist

COPY --from=go-build --chmod=0755 /out/houfeng-center /out/houfeng-content-processor /out/houfeng-record-deletion-worker /out/houfeng-record-platform-admin /out/houfeng-backup /out/houfeng-restore /usr/local/bin/
COPY --from=go-build --chmod=0444 /out/ordinary-programs.sha256 /usr/share/houfeng/ordinary-programs.sha256
COPY --chmod=0644 compose.yaml compose.proxy-network.yaml compose.proxy-host.yaml /usr/share/houfeng/compose/
COPY --from=web-build --chown=houfeng:houfeng /src/web/dist/ /app/web/dist/
COPY scripts/docker-entrypoint.sh /usr/local/bin/houfeng-docker-entrypoint
COPY docs/deploy/systemd/houfeng-local-boot@.service /usr/share/houfeng/systemd/houfeng-local-boot@.service
COPY LICENSE /usr/share/licenses/houfeng/LICENSE
COPY web/public/licenses.txt /usr/share/licenses/houfeng/licenses.txt
RUN chmod 0755 /usr/local/bin/houfeng-docker-entrypoint

EXPOSE 16001
USER houfeng:houfeng
ENTRYPOINT ["/usr/local/bin/houfeng-docker-entrypoint"]
CMD ["/usr/local/bin/houfeng-center"]
