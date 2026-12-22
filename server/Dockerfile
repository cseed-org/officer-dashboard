# syntax=docker/dockerfile:1.7
#
# The release image, linux/amd64 and linux/arm64. CI publishes it to
# ghcr.io/cseed-org/officer-dashboard (.github/workflows/ci.yml, jobs image and publish), so a
# deploy only pulls it. To build it yourself, from the repository root, with nothing built first:
#
#   docker build -f server/Dockerfile -t officer-dashboard .
#   docker buildx build --platform linux/amd64,linux/arm64 -f server/Dockerfile -t officer-dashboard .
#
# The front end and static Go/C cross compilation run on the build machine. The final
# musl BusyBox runtime has /bin/sh, CA certificates and static app/backup binaries only.

# The front end (web/dist): static files, embedded into the server binary below. The Node
# major in .node-version (scripts/node-lts.test.mjs checks it); a literal tag (no ARG) so
# Dependabot's docker updates see it.
FROM --platform=$BUILDPLATFORM node:26-bookworm-slim@sha256:c54438ba7af5c051f986abcbd084d07111a0c442343f3c27941806a4dddcb57c AS web
WORKDIR /src/web
COPY web/package.json web/package-lock.json ./
RUN --mount=type=cache,target=/root/.npm npm ci --no-audit --no-fund
COPY web/ ./
COPY src/core /src/src/core
COPY scripts/third-party-licenses.mjs scripts/third-party-licenses.astro.mjs /src/scripts/
RUN npm run build -- --config ../scripts/third-party-licenses.astro.mjs

# The backup Worker (server/deploy/backup-sink), bundled with the esbuild version its
# package-lock.json pins, so `dashboard setup` can deploy it without Node on the host. The
# bundle, the sources it came from and the migrations become the embedded
# internal/setup/sinkbundle/dist below. --ignore-scripts: only esbuild runs here, and its
# platform binary is an ordinary optional dependency.
FROM --platform=$BUILDPLATFORM node:26-bookworm-slim@sha256:c54438ba7af5c051f986abcbd084d07111a0c442343f3c27941806a4dddcb57c AS sink
WORKDIR /src/sink
COPY server/deploy/backup-sink/package.json server/deploy/backup-sink/package-lock.json ./
RUN --mount=type=cache,target=/root/.npm npm ci --no-audit --no-fund --ignore-scripts
COPY server/deploy/backup-sink/src ./src
COPY server/deploy/backup-sink/migrations ./migrations
COPY server/deploy/backup-sink/wrangler.toml ./
# Bundled as the Worker tests bundle it (test/sink.test.ts); node:* is the Workers
# runtime's own (nodejs_compat). It has no npm packages, so /licenses lists none for it.
RUN ./node_modules/.bin/esbuild src/index.ts --bundle --format=esm --platform=node --external:'node:*' --outfile=/out/worker.js --metafile=/tmp/worker.json \
 && ! grep node_modules/ /tmp/worker.json \
 && mkdir -p /out/src /out/migrations \
 && cp -r src/. /out/src/ && cp migrations/*.sql /out/migrations/ && cp wrangler.toml /out/

FROM --platform=$BUILDPLATFORM golang:1.27.5-bookworm@sha256:d4287285014a0f2664e06158c254c19ac707abbdc2120e66cf6a5b6b6d29ed8f AS toolchain
RUN apt-get update \
 && apt-get install -y --no-install-recommends gcc-aarch64-linux-gnu gcc-x86-64-linux-gnu libc6-dev-arm64-cross libc6-dev-amd64-cross \
 && rm -rf /var/lib/apt/lists/*

FROM toolchain AS build
ARG TARGETARCH
ARG VERSION=dev
WORKDIR /src/server
COPY server/go.mod server/go.sum ./
RUN go mod download
COPY server/ ./
# The front end built above becomes the embedded file system.
COPY --from=web /src/web/dist ./internal/web/dist
# The backup Worker bundle. The test is the staleness check: it fails the image build when
# the bundle was not built from the Worker source and revision this binary pins.
COPY --from=sink /out ./internal/setup/sinkbundle/dist
RUN go test -count=1 -tags embedsink ./internal/setup/sinkbundle/
RUN case "$TARGETARCH" in \
      arm64) export CC=aarch64-linux-gnu-gcc ;; \
      amd64) export CC=x86_64-linux-gnu-gcc ;; \
      *) echo "unsupported TARGETARCH $TARGETARCH" >&2; exit 1 ;; \
    esac \
 && CGO_ENABLED=1 GOOS=linux GOARCH=$TARGETARCH \
    go build -trimpath -tags embedweb,embedsink,release,osusergo,netgo,sqlite_omit_load_extension \
    -ldflags "-s -w -X main.version=${VERSION} -extldflags '-static'" -o /out/dashboard ./cmd/dashboard \
 && CGO_ENABLED=1 GOOS=linux GOARCH=$TARGETARCH \
    go build -trimpath -tags release,osusergo,netgo,sqlite_omit_load_extension \
    -ldflags "-s -w -extldflags '-static'" -o /out/dashboard-backup ./cmd/dashboard-backup
# The dashboard must carry the backup Worker bundle: fail the image if its build dropped
# the embedsink tag (the test above sets the tag itself, so it cannot tell).
RUN go version -m /out/dashboard | grep -q -- '-tags=.*embedsink' \
 || { echo "the dashboard binary was built without -tags embedsink" >&2; exit 1; }

# Test binary belongs only to the isolated rehearsal target, never the release image.
FROM build AS backup-test
RUN CGO_ENABLED=1 go test -c -tags osusergo,netgo,sqlite_omit_load_extension \
    -ldflags "-s -w -extldflags '-static'" -o /out/backup-test ./cmd/dashboard-backup

# The runtime's system files: CA certificates and the dashboard user (uid 10001, home /data).
# Both are the same on every architecture, so they are prepared on the build machine.
FROM --platform=$BUILDPLATFORM debian:bookworm-slim@sha256:e67eeead736ff7bbe258ef088bff683635c561b1fcfefad0806c1df4ab49ce0e AS rootfs
RUN apt-get update \
 && apt-get install -y --no-install-recommends ca-certificates \
 && rm -rf /var/lib/apt/lists/* \
 && useradd --system --uid 10001 --home-dir /data --shell /usr/sbin/nologin dashboard \
 && mkdir -p /data && chown dashboard:dashboard /data

# Minimal static musl BusyBox supports the entrypoint without Debian runtime
# packages or dynamic system libraries. Pin its multi-architecture manifest.
FROM busybox:stable-musl@sha256:3c6ae8008e2c2eedd141725c30b20d9c36b026eb796688f88205845ef17aa213 AS runtime
COPY --from=rootfs /etc/passwd /etc/group /etc/
COPY --from=rootfs /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/ca-certificates.crt
COPY --from=rootfs --chown=dashboard:dashboard /data /data
COPY --from=build /out/dashboard /app/dashboard
COPY --from=build /out/dashboard-backup /app/dashboard-backup
COPY server/deploy/entrypoint.sh /app/entrypoint.sh
# scripts/update reads this, then asks the binary itself (dashboard-backup checkpoint-version):
# it verifies a checkpoint before it publishes or restores it, and binds it to one update.
LABEL officerdashboard.checkpoint="1"
# The same for dashboard-backup update-tool-version: cleanup keeps a checkpoint that it cannot
# attribute to the update, and sink-check exists.
LABEL officerdashboard.update-tool="1"
# dashboard-backup loop says when it has started: scripts/update waits for that line in its log.
LABEL officerdashboard.backup-loop="1"
USER dashboard
# Listening on all interfaces, the server refuses to start without APP_URL (the public https
# origin). Behind a proxy on the Docker network, set TRUSTED_PROXIES (e.g. 172.16.0.0/12) so
# rate limits key each client by X-Forwarded-For instead of by the proxy's address.
ENV ADDR=:8090 DB_PATH=/data/dashboard.db
EXPOSE 8090
VOLUME ["/data"]
HEALTHCHECK --interval=30s --timeout=3s --start-period=10s CMD ["/app/dashboard", "healthcheck"]
ENTRYPOINT ["/app/entrypoint.sh"]

FROM runtime AS backup-test-image
COPY --from=backup-test /out/backup-test /app/backup-test

# The licence texts of the third-party software above. One that is missing fails the build.
FROM build AS licences
COPY LICENSE NOTICE scripts/third-party-licenses /licenses/
COPY web/public/fonts/LICENSES.txt /licenses/fonts/
COPY web/public/link-icons/LICENSES.txt /licenses/link-icons/
COPY --from=web /licenses/npm /licenses/npm
COPY --from=rootfs /usr/share/doc/ca-certificates/copyright /usr/share/common-licenses/MPL-2.0 /licenses/ca-certificates/
COPY --from=runtime /bin/busybox /tmp/busybox
RUN mkdir /licenses/go /licenses/glibc /licenses/libgcc \
 && cp /usr/share/common-licenses/CC0-1.0 /licenses/link-icons/ \
 && cp /usr/local/go/LICENSE /licenses/go/ \
 && go version -m /out/dashboard /out/dashboard-backup > /tmp/buildinfo \
 && awk '$1 == "dep" { print $2, $3 }' /tmp/buildinfo | sort -u > /tmp/modules \
 && test -s /tmp/modules \
 && while read -r path version; do \
      mkdir -p "/licenses/go/$path@$version" \
      && cp "$(go list -m -f '{{.Dir}}' "$path")/LICENSE" "/licenses/go/$path@$version/" \
      && test -s "/licenses/go/$path@$version/LICENSE" || exit 1; \
    done < /tmp/modules \
 && cp "/usr/share/doc/libc6-dev-$TARGETARCH-cross/copyright" /usr/share/common-licenses/LGPL-2.1 /licenses/glibc/ \
 && cp /usr/share/doc/gcc-12-base/copyright /usr/share/common-licenses/GPL-3 /licenses/libgcc/ \
 && glibc=$(dpkg-query -W -f '${Built-Using}' "libc6-dev-$TARGETARCH-cross" | grep -oP 'glibc \(= \K[^)]+') \
 && busybox=$(grep -aoPm1 'BusyBox v\K[0-9.]+' /tmp/busybox | head -1) \
 && test -n "$busybox" \
 && cd /licenses \
 && sed -i "s/@GLIBC@/$glibc/; s/@BUSYBOX@/$busybox/" README.txt \
 && for text in LICENSE NOTICE README.txt busybox/LICENSE musl/COPYRIGHT getconf/LICENSE \
      fonts/LICENSES.txt link-icons/LICENSES.txt link-icons/CC0-1.0 go/LICENSE glibc/copyright glibc/LGPL-2.1 \
      libgcc/copyright libgcc/GPL-3 ca-certificates/copyright ca-certificates/MPL-2.0; do \
      test -s "$text" || { echo "no licence text: $text" >&2; exit 1; }; \
    done

FROM runtime AS release
COPY --from=licences /licenses /licenses
