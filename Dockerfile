FROM golang:1.27.3-bookworm AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod go mod download
COPY cmd ./cmd
COPY internal ./internal
ARG VERSION=dev
RUN --mount=type=cache,target=/go/pkg/mod --mount=type=cache,target=/root/.cache/go-build \
    CGO_ENABLED=0 go build -mod=readonly -trimpath \
    -ldflags="-s -w -X github.com/tideecho/tideecho/internal/buildinfo.Version=${VERSION}" -o /out/shione ./cmd/tideecho

FROM debian:bookworm-slim
COPY --from=build /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/ca-certificates.crt
RUN sed -i 's|http://deb.debian.org|https://deb.debian.org|g' /etc/apt/sources.list.d/debian.sources \
    && apt-get -o Acquire::Retries=3 update \
    && apt-get -o Acquire::Retries=3 install -y --no-install-recommends ca-certificates chromium chromium-sandbox \
    && rm -rf /var/lib/apt/lists/* \
    && useradd --create-home --uid 10001 shione \
    && install -d -o shione -g shione /var/lib/shione
WORKDIR /var/lib/shione
USER shione
EXPOSE 8080
ENV SHIONE_LISTEN=0.0.0.0:8080 \
    SHIONE_DATA_DIR=/var/lib/shione
COPY deploy/config.docker.example.yaml /etc/shione/config.yaml
COPY internal/report/assets/NOTICE.txt internal/regionflags/LICENSE-flag-icons /usr/share/doc/shione/
COPY --from=build /out/shione /usr/local/bin/shione
ENTRYPOINT ["shione"]
CMD []
