# Echo VR dedicated server image: evr-supervisor and Echo-RS. Nothing of the
# game is in it or needed. A newer Echo-RS than the image's can be mounted at
# /opt/echovr/echo-rs (evr-docker and evr-ptero do).
FROM --platform=$BUILDPLATFORM golang:1.27-trixie AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
ARG VERSION=dev
ARG TARGETARCH
RUN CGO_ENABLED=0 GOARCH=${TARGETARCH} go build -trimpath -ldflags "-s -w -X main.version=${VERSION}" -o /out/evr-supervisor ./cmd/evr-supervisor

# The Echo-RS release in the image, by the checksum GitHub reports for it.
FROM --platform=$BUILDPLATFORM debian:trixie-slim AS echors
RUN apt-get update && apt-get install -y --no-install-recommends ca-certificates curl unzip
ARG ECHO_RS_VERSION=v0.8.4
ARG ECHO_RS_SHA256_AMD64=b2f2e363e6887a215c6fc7b45c3d1c224c31ef779209d58ae375595e6d6c544c
ARG ECHO_RS_SHA256_ARM64=80f432d98ab1d942c8eafe9327a6f75d951885b75f86ff6de99596d39ab77f94
ARG TARGETARCH
RUN set -eu; \
    case "$TARGETARCH" in \
      amd64) zip=echo-rust-server-linux.zip; sum=$ECHO_RS_SHA256_AMD64 ;; \
      arm64) zip=echo-rust-server-linux-arm64.zip; sum=$ECHO_RS_SHA256_ARM64 ;; \
      *) echo "Echo-RS has no server for $TARGETARCH" >&2; exit 1 ;; \
    esac; \
    curl -fsSL -o /tmp/s.zip "https://github.com/echo-vrce/Echo-RS/releases/download/$ECHO_RS_VERSION/$zip"; \
    echo "$sum  /tmp/s.zip" | sha256sum -c -; \
    d="/out/$ECHO_RS_VERSION"; mkdir -p "$d" /tmp/s; unzip -q /tmp/s.zip -d /tmp/s; \
    install -m 755 "$(find /tmp/s -type f -name echo-rust-server | head -1)" "$d/echo-rust-server"; \
    find /tmp/s -type f \( -name 'LICENSE*' -o -name NOTICE \) -exec install -m 644 {} "$d/" \; ; \
    ln -s "$ECHO_RS_VERSION" /out/current

FROM debian:trixie-slim
RUN apt-get update && apt-get install -y --no-install-recommends ca-certificates tini && rm -rf /var/lib/apt/lists/* \
 && useradd -u 999 -m -d /home/container container && install -d /opt/echovr/echo-rs
COPY --from=echors /out /usr/local/lib/echo-rs
COPY --from=build /out/evr-supervisor /usr/local/bin/evr-supervisor
COPY LICENSE /usr/share/doc/evr/LICENSE
ENV USER=container HOME=/home/container
USER container
WORKDIR /home/container
ENTRYPOINT ["/usr/bin/tini", "--", "/usr/local/bin/evr-supervisor"]
