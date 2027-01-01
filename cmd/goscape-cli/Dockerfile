# The offline tool alone: packing, compiling RuneScript, login keys. The server's
# image has it, too.

ARG GO_VERSION=1.27

# https://hub.docker.com/_/golang
FROM --platform=$BUILDPLATFORM docker.io/golang:${GO_VERSION} AS build
# Only for those who cannot reach Go's own module proxy.
ARG GOPROXY
WORKDIR /go/src
# First, so that changing the code does not download the modules again.
COPY go.mod go.sum ./
RUN go mod download
COPY . .
ARG TARGETOS
ARG TARGETARCH
ARG IMAGE_TAG=unknown
ARG GIT_REVISION=unknown
RUN GOOS=${TARGETOS} GOARCH=${TARGETARCH} make goscape-cli \
      IMAGE_TAG="${IMAGE_TAG}" GIT_REVISION="${GIT_REVISION}"
RUN mkdir /licenses && cp LICENSE NOTICE /licenses/ && \
    go run ./tools/notices -targets linux/amd64,linux/arm64 -o /licenses/THIRD_PARTY_NOTICES ./cmd/goscape-cli

# https://github.com/googlecontainertools/distroless
FROM gcr.io/distroless/static-debian13:nonroot

COPY --from=build /go/src/bin/goscape-cli /usr/bin/goscape-cli
COPY --from=build /licenses /usr/share/doc/goscape

ENTRYPOINT ["/usr/bin/goscape-cli"]
