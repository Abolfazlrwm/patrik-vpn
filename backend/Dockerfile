# syntax=docker/dockerfile:1.7
# API server, node agent and operator CLI. Build context: repository root.
FROM golang:1.26-alpine AS build
WORKDIR /src
ENV CGO_ENABLED=0 GOFLAGS=-trimpath
COPY go.mod go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod go mod download
COPY backend ./backend
COPY networking ./networking
ARG VERSION=dev
RUN --mount=type=cache,target=/go/pkg/mod --mount=type=cache,target=/root/.cache/go-build \
    go build -ldflags "-s -w -X main.version=${VERSION}" -o /out/patrik-api ./backend/cmd/api && \
    go build -ldflags "-s -w" -o /out/patrikctl ./backend/cmd/patrikctl && \
    go build -ldflags "-s -w" -o /out/patrik-node-agent ./backend/cmd/node-agent

FROM gcr.io/distroless/static-debian12:nonroot AS api
COPY --from=build /out/patrik-api /out/patrikctl /usr/local/bin/
USER nonroot:nonroot
EXPOSE 8080 9091
ENTRYPOINT ["/usr/local/bin/patrik-api"]

FROM gcr.io/distroless/static-debian12:nonroot AS node-agent
COPY --from=build /out/patrik-node-agent /usr/local/bin/
ENTRYPOINT ["/usr/local/bin/patrik-node-agent"]
