# syntax=docker/dockerfile:1.7
# The web app. Its files go into the Go binary; Node is not part of the final image.
FROM node:22-alpine AS web
WORKDIR /web
COPY web/package.json web/package-lock.json ./
# No package may run code of its own while it is installed.
RUN npm ci --ignore-scripts --no-audit --no-fund
COPY web/index.html web/tsconfig.json web/vite.config.ts ./
COPY web/public ./public
COPY web/src ./src
RUN npm run build

FROM golang:1.27-alpine AS builder

WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download

COPY cmd ./cmd
COPY internal ./internal
COPY migrations ./migrations
COPY --from=web /web/dist ./internal/webui/dist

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
