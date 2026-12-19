FROM node:22-alpine AS web-build
WORKDIR /src/web
COPY web/package.json web/package-lock.json ./
RUN npm ci
COPY web/ ./
RUN npm run typecheck && npm run build

FROM golang:1.27.3-bookworm AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod go mod download
COPY cmd ./cmd
COPY internal ./internal
COPY --from=web-build /src/internal/web/dist ./internal/web/dist
ARG VERSION=dev
RUN --mount=type=cache,target=/go/pkg/mod --mount=type=cache,target=/root/.cache/go-build \
    CGO_ENABLED=0 go build -mod=readonly -trimpath \
    -ldflags="-s -w -X github.com/tideecho/tideecho/internal/buildinfo.Version=${VERSION}" -o /out/shione ./cmd/tideecho

# Geo databases shipped in the image: MetaCubeX/meta-rules-dat country.mmdb
# (MaxMind layout) and GeoLite2-ASN.mmdb. The running service prefers
# SHIONE_COUNTRY_MMDB/SHIONE_ASN_MMDB, then copies refreshed every 30 days in
# <data dir>/geo, then these files. Override the URLs to use a mirror.
ARG GEO_COUNTRY_URL=https://github.com/MetaCubeX/meta-rules-dat/releases/download/latest/country.mmdb
ARG GEO_ASN_URL=https://github.com/MetaCubeX/meta-rules-dat/releases/download/latest/GeoLite2-ASN.mmdb
RUN install -d /out/geo \
    && curl -fsSL --retry 3 --connect-timeout 30 -o /out/geo/country.mmdb "${GEO_COUNTRY_URL}" \
    && curl -fsSL --retry 3 --connect-timeout 30 -o /out/geo/asn.mmdb "${GEO_ASN_URL}" \
    && test -s /out/geo/country.mmdb && test -s /out/geo/asn.mmdb \
    && /out/shione -check-geo /out/geo

FROM debian:bookworm-slim
COPY --from=build /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/ca-certificates.crt
RUN sed -i 's|http://deb.debian.org|https://deb.debian.org|g' /etc/apt/sources.list.d/debian.sources \
    && apt-get -o Acquire::Retries=3 update \
    && apt-get -o Acquire::Retries=3 install -y --no-install-recommends ca-certificates mtr-tiny libcap2-bin \
    && chmod u-s /usr/bin/mtr-packet \
    && setcap cap_net_raw+ep /usr/bin/mtr-packet \
    && mtr --help | grep -q -- --json \
    && rm -rf /var/lib/apt/lists/* \
    && useradd --create-home --uid 10001 shione \
    && install -d -o shione -g shione /var/lib/shione
WORKDIR /var/lib/shione
USER shione
EXPOSE 8080
# TZ selects the time zone of report timestamps and logs (for example
# Asia/Shanghai); zone data is built into the binary.
ENV SHIONE_LISTEN=0.0.0.0:8080 \
    SHIONE_DATA_DIR=/var/lib/shione \
    SHIONE_GEO_DIR=/usr/share/shione/geo \
    TZ=UTC
COPY deploy/config.docker.example.yaml /etc/shione/config.yaml
COPY internal/report/assets/NOTICE.txt internal/regionflags/LICENSE-flag-icons /usr/share/doc/shione/
COPY --from=build /out/geo /usr/share/shione/geo
COPY --from=build /out/shione /usr/local/bin/shione
ENTRYPOINT ["shione"]
CMD []
