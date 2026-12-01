# syntax=docker/dockerfile:1

FROM golang:1.27.4-alpine3.23 AS build

WORKDIR /src

COPY go.mod go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod \
    go mod download

COPY cmd ./cmd
COPY internal ./internal
COPY configs ./configs
COPY migrations ./migrations

RUN --mount=type=cache,target=/go/pkg/mod \
    --mount=type=cache,target=/root/.cache/go-build \
    CGO_ENABLED=0 GOOS=linux go build \
      -trimpath \
      -ldflags='-s -w' \
      -o /out/full_card ./cmd/api

FROM alpine:3.23.8 AS prod

RUN apk add --no-cache ca-certificates wget \
    && addgroup -S app \
    && adduser -S app -G app

WORKDIR /app

COPY --from=build /out/full_card /app/full_card
COPY --from=build /src/configs /app/configs
COPY --from=build /src/migrations /app/migrations

RUN chown -R app:app /app

USER app

ENV PORT=8080
EXPOSE 8080

HEALTHCHECK --interval=30s --timeout=3s --start-period=10s --retries=3 \
  CMD wget --no-verbose --tries=1 --spider "http://127.0.0.1:${PORT:-8080}/ready" || exit 1

ENTRYPOINT ["/app/full_card"]
