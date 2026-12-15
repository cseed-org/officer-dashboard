# syntax=docker/dockerfile:1
FROM node:26-bookworm-slim@sha256:c54438ba7af5c051f986abcbd084d07111a0c442343f3c27941806a4dddcb57c AS web
WORKDIR /app/web
COPY web/package.json web/package-lock.json ./
RUN npm ci
COPY web/ ./
COPY src/core /app/src/core

FROM web AS web-build
RUN npm run build -- --mode development

FROM golang:1.27.5-bookworm@sha256:d4287285014a0f2664e06158c254c19ac707abbdc2120e66cf6a5b6b6d29ed8f AS go-build
WORKDIR /src/server
COPY server/go.mod server/go.sum ./
RUN go mod download
COPY server/ ./
RUN CGO_ENABLED=1 go build -tags dev -o /out/dashboard ./cmd/dashboard

FROM debian:bookworm-slim@sha256:e67eeead736ff7bbe258ef088bff683635c561b1fcfefad0806c1df4ab49ce0e AS app
RUN apt-get update && apt-get install -y --no-install-recommends ca-certificates && rm -rf /var/lib/apt/lists/*
WORKDIR /app
COPY --from=go-build /out/dashboard ./dashboard
COPY --from=web-build /app/web/dist ./web/dist
RUN mkdir /data
# Inline shell avoids CRLF-sensitive entrypoint scripts on Windows.
CMD ["sh", "-c", "./dashboard seed -reset && exec ./dashboard serve"]
