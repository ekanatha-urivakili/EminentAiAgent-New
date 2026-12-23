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

# The diagram viewer of draw.io (Apache 2.0), release v32.8.8 of https://github.com/jgraph/drawio. To update it, change
# the commit and the checksums together, then run web/e2e/run.sh.
FROM alpine:3.22 AS drawio
ARG DRAWIO=https://raw.githubusercontent.com/jgraph/drawio/2b09b3e228467cb4b74c2318ad364d5542ec76fb
WORKDIR /drawio
ADD --checksum=sha256:fa771ed674e879aaea50a9fe3fb5133c1be084c3943e8186313d28734b84ddce ${DRAWIO}/src/main/webapp/js/viewer-static.min.js ./
ADD --checksum=sha256:c09eab395c20a5b39b40012fd38de4ffd3ea5408226cc16d7452c51246156fc5 ${DRAWIO}/src/main/webapp/js/mermaid/drawio-mermaid.min.js ./
ADD --checksum=sha256:d90bbcb1105d4fe528dd7633f8f49889d155b8dd95e3d96b051041ec7cc15a96 ${DRAWIO}/src/main/webapp/js/elk/drawio-elk.min.js ./
ADD --checksum=sha256:43070e2d4e532684de521b885f385d0841030efa2b1a20bafb76133a5e1379c1 ${DRAWIO}/LICENSE ./LICENSE
RUN gzip -9 *.js

FROM golang:1.27-alpine AS builder

WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download

COPY cmd ./cmd
COPY internal ./internal
COPY migrations ./migrations
COPY --from=web /web/dist ./internal/webui/dist
COPY --from=drawio /drawio ./internal/diagrams/drawio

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
