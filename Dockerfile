# The Go version is the one of go.mod: with another one the build fails.
FROM --platform=$BUILDPLATFORM golang:1.27.5 AS build

ARG TARGETOS
ARG TARGETARCH

WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH \
    go build -trimpath -ldflags "-s -w" -o /out/install-pings .

FROM gcr.io/distroless/static-debian12:nonroot

COPY --from=build /out/install-pings /install-pings

EXPOSE 8080
# The nonroot user of the distroless image.
USER 65532:65532

ENTRYPOINT ["/install-pings"]
