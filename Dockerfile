# The Go version is the one of go.mod: with another one the build fails.
FROM --platform=$BUILDPLATFORM golang:1.27.4 AS build

ARG TARGETOS
ARG TARGETARCH

WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH \
    go build -trimpath -ldflags "-s -w" -o /out/install-pings . \
 && mkdir /out/data

FROM gcr.io/distroless/static-debian12:nonroot

COPY --from=build /out/install-pings /install-pings
# 65532 is the nonroot user of the distroless image.
COPY --from=build --chown=65532:65532 /out/data /data

ENV PINGS_DB_PATH=/data/install-pings.db
VOLUME /data
EXPOSE 8080
USER 65532:65532

ENTRYPOINT ["/install-pings"]
