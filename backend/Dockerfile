# syntax=docker/dockerfile:1.7
# API server, node agent and operator CLI. Build context: repository root.
#
# Runtime images are FROM scratch: static Go binaries (CGO disabled, time zone
# database embedded with -tags timetzdata), the CA bundle for outbound TLS
# (SMTP, Stripe) and a non-root numeric user. No shell, no package manager, and
# no dependency on registries that are unreachable from some networks.
FROM golang:1.26-alpine AS build
WORKDIR /src
ENV CGO_ENABLED=0 GOFLAGS=-trimpath
COPY go.mod go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod go mod download
COPY backend ./backend
COPY networking ./networking
ARG VERSION=dev
RUN --mount=type=cache,target=/go/pkg/mod --mount=type=cache,target=/root/.cache/go-build \
    go build -tags timetzdata -ldflags "-s -w -X main.version=${VERSION}" -o /out/patrik-api ./backend/cmd/api && \
    go build -tags timetzdata -ldflags "-s -w" -o /out/patrikctl ./backend/cmd/patrikctl && \
    go build -tags timetzdata -ldflags "-s -w" -o /out/patrik-node-agent ./backend/cmd/node-agent

FROM scratch AS api
COPY --from=build /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/ca-certificates.crt
COPY --from=build /out/patrik-api /out/patrikctl /usr/local/bin/
USER 65532:65532
EXPOSE 8080 9091
ENTRYPOINT ["/usr/local/bin/patrik-api"]

FROM scratch AS node-agent
COPY --from=build /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/ca-certificates.crt
COPY --from=build /out/patrik-node-agent /usr/local/bin/
ENTRYPOINT ["/usr/local/bin/patrik-node-agent"]
