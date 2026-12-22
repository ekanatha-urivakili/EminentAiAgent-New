# syntax=docker/dockerfile:1.7
FROM golang:1.27-alpine AS builder

WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download

COPY cmd/mcp-runner ./cmd/mcp-runner
COPY internal/connectors ./internal/connectors

RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /out/mcp-runner ./cmd/mcp-runner

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=builder /out/mcp-runner /mcp-runner
EXPOSE 8090
ENTRYPOINT ["/mcp-runner"]
