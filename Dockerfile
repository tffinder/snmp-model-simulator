# syntax=docker/dockerfile:1
FROM --platform=$BUILDPLATFORM golang:1.27.5-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod go mod download
COPY . .
ARG TARGETOS
ARG TARGETARCH
ARG VERSION=dev
ARG COMMIT=unknown
ARG BUILD_DATE=unknown
RUN --mount=type=cache,target=/go/pkg/mod --mount=type=cache,target=/root/.cache/go-build \
    CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath \
    -ldflags="-s -w -X main.version=$VERSION -X main.commit=$COMMIT -X main.date=$BUILD_DATE" \
    -o /out/snmpsim ./cmd/snmpsim \
    && mkdir -p /data && cp examples/lab.json /data/lab.json && chown -R 65532:65532 /data

FROM scratch
ARG VERSION=dev
LABEL org.opencontainers.image.title="SNMP Model Simulator" \
      org.opencontainers.image.description="SNMP laboratory for network devices, Linux and Windows hosts" \
      org.opencontainers.image.source="https://github.com/tffinder/snmp-model-simulator" \
      org.opencontainers.image.licenses="MIT" \
      org.opencontainers.image.version=$VERSION
COPY --from=build /out/snmpsim /snmpsim
COPY --from=build --chown=65532:65532 /data /data
USER 65532:65532
WORKDIR /data
EXPOSE 8080/tcp 1161/udp 1162/udp 1163/udp 1164/udp 1165/udp 1166/udp 1167/udp
ENTRYPOINT ["/snmpsim"]
CMD ["serve", "-config", "/data/lab.json", "-http", "0.0.0.0:8080"]
