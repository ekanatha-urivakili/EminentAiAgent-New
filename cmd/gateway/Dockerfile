# syntax=docker/dockerfile:1.7
FROM golang:1.27-alpine AS builder

WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download

COPY cmd ./cmd
COPY internal ./internal
COPY migrations ./migrations

RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /out/gateway ./cmd/gateway
# Empty volumes inherit this ownership, so the non-root user can use them.
RUN mkdir -p /out/eai-ipc /out/eai-docs /out/files

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=builder /out/gateway /gateway
COPY --from=builder --chown=65532:65532 /out/eai-ipc /run/eai-ipc
COPY --from=builder --chown=65532:65532 /out/eai-docs /run/eai-docs
COPY --from=builder --chown=65532:65532 /out/files /data/files
EXPOSE 8080
ENTRYPOINT ["/gateway"]
