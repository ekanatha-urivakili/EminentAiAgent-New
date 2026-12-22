# syntax=docker/dockerfile:1.7
FROM golang:1.27-alpine AS builder

WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download

COPY cmd/workspace-runner ./cmd/workspace-runner
COPY internal/workspace ./internal/workspace

RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /out/workspace-runner ./cmd/workspace-runner
# Empty volumes inherit this ownership, so the non-root user can create the socket.
RUN mkdir -p /out/eai-ipc

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=builder /out/workspace-runner /workspace-runner
COPY --from=builder --chown=65532:65532 /out/eai-ipc /run/eai-ipc
ENTRYPOINT ["/workspace-runner"]
