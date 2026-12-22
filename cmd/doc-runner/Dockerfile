# syntax=docker/dockerfile:1.7
FROM golang:1.27-alpine AS builder

WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download

COPY cmd/doc-runner ./cmd/doc-runner
COPY internal/docs ./internal/docs

RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /out/doc-runner ./cmd/doc-runner
# Empty volumes inherit this ownership, so the non-root user can create the socket.
RUN mkdir -p /out/eai-docs

FROM alpine:3.22
RUN apk add --no-cache poppler-utils
COPY --from=builder /out/doc-runner /doc-runner
COPY --from=builder --chown=65532:65532 /out/eai-docs /run/eai-docs
USER 65532:65532
ENTRYPOINT ["/doc-runner"]
