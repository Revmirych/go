# syntax=docker/dockerfile:1.7

# ---------- build stage ----------
FROM golang:1.27-alpine AS builder

WORKDIR /src

# Dependencies first: this layer is cached until go.mod/go.sum change.
COPY go.mod go.sum ./
RUN go mod download

COPY . .

ENV CGO_ENABLED=0 GOOS=linux
RUN go build -trimpath -ldflags "-s -w" -o /out/gateway ./cmd/gateway \
 && go build -trimpath -ldflags "-s -w" -o /out/ledger ./cmd/ledger \
 && go build -trimpath -ldflags "-s -w" -o /out/auth ./cmd/auth \
 && go build -trimpath -ldflags "-s -w" -o /out/migrate ./cmd/migrate

# ---------- runtime stage ----------
FROM alpine:3.21

RUN apk add --no-cache ca-certificates tzdata

WORKDIR /app

COPY --from=builder /out/ /app/
# The gateway serves /openapi.yaml and /docs from this file.
COPY api /app/api

ENV TZ=UTC \
    HTTP_ADDR=:8080 \
    GRPC_ADDR=:50051 \
    OPENAPI_SPEC_PATH=/app/api/openapi.yaml

RUN addgroup -S spendwise && adduser -S -G spendwise -u 10001 spendwise \
 && chown -R spendwise:spendwise /app
USER spendwise

EXPOSE 8080 50051 50052

CMD ["/app/gateway"]
