# Build on the native platform and cross-compile, which is much faster than emulating
FROM --platform=$BUILDPLATFORM golang:1.27 AS build

WORKDIR /src

# Download dependencies first so they are cached between builds
COPY go.mod go.sum ./
RUN go mod download

COPY *.go ./

ARG TARGETOS TARGETARCH
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath -ldflags="-s -w" -o /go-update-records

# Minimal image with only CA certificates and time zone data, runs as non-root
FROM gcr.io/distroless/static-debian13:nonroot

WORKDIR /app

# Default configuration, overridden by environment variables
COPY config.yml ./
COPY --from=build /go-update-records /go-update-records

CMD ["/go-update-records"]
