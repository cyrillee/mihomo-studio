# syntax=docker/dockerfile:1

# Single-container Mihomo Studio (NAS Local Editor + Real Mihomo Kernel Validation)
# Target hardware: Synology DS224+ (Intel Celeron J4125, linux/amd64 without AVX2)
#
# - No PostgreSQL, no GitHub OAuth, no running proxy service, no TUN device.
# - Serves original Mihomo Studio UI (Chinese default, browser local drafts)
#   plus same-origin password gate, hardened `mihomo -t` validation, and an
#   isolated subscription-only download port.
# - Runtime image is distroless non-root with no shell.
# - Licensing: Mihomo Studio code is MIT, while bundled upstream mihomo v1.19.35
#   and meta-rules-dat are GPL-3.0 (plus MaxMind GeoLite2 CC BY-SA 4.0). See
#   /usr/local/share/licenses/THIRD_PARTY_NOTICES.md inside the image.

ARG MIHOMO_VERSION=v1.19.35
ARG MIHOMO_FLAVOR=linux-amd64-compatible
ARG MIHOMO_GZ_SHA256=798912cbd19709af3851cfa774870c60750f6475d78dbf3379b56c68cd81ed6f
ARG GEODATA_TAG=latest

# ---- Stage 1: Build Frontend SPA in NAS Local Mode -------------------------
FROM --platform=$BUILDPLATFORM node:22-alpine AS web-build

WORKDIR /app

COPY package.json package-lock.json ./
RUN npm ci

COPY index.html tsconfig.json tsconfig.node.json vite.config.ts tailwind.config.js postcss.config.js ./
COPY public ./public
COPY src ./src

# Empty VITE_API_BASE_URL ensures all API requests use same-origin relative paths (/api/...).
# VITE_LOCAL_MODE=true hides GitHub OAuth sign-in, cloud library, and share links.
ENV VITE_API_BASE_URL="" \
    VITE_LOCAL_MODE="true" \
    VITE_GITHUB_CLIENT_ID="" \
    VITE_OAUTH_REDIRECT_URI=""

RUN npm run build

# ---- Stage 2: Build Zero-Dependency Static Go NAS Server -------------------
FROM --platform=$BUILDPLATFORM golang:1.24-alpine AS server-build

WORKDIR /src/nas-server

COPY nas-server/ ./

RUN CGO_ENABLED=0 GOOS=linux GOARCH=amd64 \
    go build -trimpath -ldflags="-s -w" -o /out/nas-server .

# ---- Stage 3: Fetch Pinned Mihomo v1.19.35 (amd64-compatible) + Geodata ----
FROM --platform=$BUILDPLATFORM alpine:3.21 AS mihomo-assets

ARG MIHOMO_VERSION
ARG MIHOMO_FLAVOR
ARG MIHOMO_GZ_SHA256
ARG GEODATA_TAG

RUN apk add --no-cache ca-certificates curl gzip coreutils \
 && mkdir -p /out/bin /out/geodata /out/data /out/licenses \
 && chmod 0700 /out/data \
 && curl -fsSL --retry 5 --retry-delay 5 --retry-all-errors \
      "https://github.com/MetaCubeX/mihomo/releases/download/${MIHOMO_VERSION}/mihomo-${MIHOMO_FLAVOR}-${MIHOMO_VERSION}.gz" \
      -o /tmp/mihomo.gz \
 && echo "${MIHOMO_GZ_SHA256}  /tmp/mihomo.gz" | sha256sum -c - \
 && gzip -t /tmp/mihomo.gz \
 && gzip -d /tmp/mihomo.gz \
 && chmod 0755 /tmp/mihomo \
 && mv /tmp/mihomo /out/bin/mihomo \
 && curl -fsSL --retry 5 --retry-delay 5 --retry-all-errors \
      "https://raw.githubusercontent.com/MetaCubeX/mihomo/${MIHOMO_VERSION}/LICENSE" \
      -o /out/licenses/mihomo-GPL-3.0.txt \
 && curl -fsSL --retry 5 --retry-delay 5 --retry-all-errors \
      "https://raw.githubusercontent.com/MetaCubeX/meta-rules-dat/master/LICENSE" \
      -o /out/licenses/meta-rules-dat-GPL-3.0.txt

# Download required geodata so `mihomo -t` validates GEOIP / GEOSITE / IP-ASN
# rules completely offline without trying to download assets during validation.
RUN set -eu; \
    base="https://github.com/MetaCubeX/meta-rules-dat/releases/download/${GEODATA_TAG}"; \
    fetch_verified() { \
      remote="$1"; \
      local_name="$2"; \
      curl -fsSL --retry 5 --retry-delay 5 --retry-all-errors "${base}/${remote}" -o "/tmp/${remote}"; \
      curl -fsSL --retry 5 --retry-delay 5 --retry-all-errors "${base}/${remote}.sha256sum" -o "/tmp/${remote}.sha256sum"; \
      (cd /tmp && sha256sum -c "${remote}.sha256sum"); \
      mv "/tmp/${remote}" "/out/geodata/${local_name}"; \
      rm -f "/tmp/${remote}.sha256sum"; \
    }; \
    fetch_verified "country.mmdb" "country.mmdb"; \
    fetch_verified "geoip.dat" "geoip.dat"; \
    fetch_verified "geosite.dat" "geosite.dat"; \
    fetch_verified "GeoLite2-ASN.mmdb" "ASN.mmdb"

# ---- Stage 4: Minimal Distroless Non-Root Runtime --------------------------
FROM --platform=linux/amd64 gcr.io/distroless/static-debian12:nonroot

ARG MIHOMO_VERSION

LABEL org.opencontainers.image.title="Mihomo Studio (NAS Local Editor)" \
      org.opencontainers.image.description="Single-container Mihomo visual config editor with real mihomo -t validation and isolated subscription publishing for linux/amd64 NAS" \
      org.opencontainers.image.licenses="MIT AND GPL-3.0-only AND CC-BY-SA-4.0" \
      org.opencontainers.image.source="https://github.com/cyrillee/mihomo-studio" \
      org.opencontainers.image.mihomo_version="${MIHOMO_VERSION}"

COPY --from=server-build /out/nas-server /usr/local/bin/nas-server
COPY --from=mihomo-assets /out/bin/mihomo /usr/local/bin/mihomo
COPY --from=mihomo-assets /out/geodata/ /usr/local/share/mihomo/
COPY --from=mihomo-assets /out/licenses/ /usr/local/share/licenses/
COPY LICENSE /usr/local/share/licenses/mihomo-studio-MIT.txt
COPY deploy/THIRD_PARTY_NOTICES.md /usr/local/share/licenses/THIRD_PARTY_NOTICES.md
COPY --from=mihomo-assets --chown=65532:65532 /out/data/ /data/
COPY --from=web-build /app/dist/ /srv/www/

# Non-secret defaults only. NAS_AUTH_PASSWORD MUST be supplied at runtime via env.
ENV PORT="8080" \
    SUB_PORT="8081" \
    NAS_STATIC_DIR="/srv/www" \
    NAS_DATA_DIR="/data" \
    NAS_SUB_BASE_URL="" \
    MIHOMO_BINARY_PATH="/usr/local/bin/mihomo" \
    MIHOMO_GEODATA_DIR="/usr/local/share/mihomo" \
    MIHOMO_VALIDATE_TIMEOUT="10s" \
    NAS_VALIDATE_MAX_BYTES="2097152" \
    NAS_VALIDATE_MAX_CONCURRENCY="2" \
    SUB_RATE_LIMIT="60"

USER nonroot:nonroot

VOLUME ["/data"]

# 8080: Admin UI & authenticated API
# 8081: Isolated subscription-only download listener (/sub/<token> only)
EXPOSE 8080 8081

HEALTHCHECK --interval=30s --timeout=3s --start-period=5s --retries=3 \
  CMD ["/usr/local/bin/nas-server", "-healthcheck"]

ENTRYPOINT ["/usr/local/bin/nas-server"]
