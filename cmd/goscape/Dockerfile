# The server, with everything it needs to run except a config file.
#
# The game content has to be in the build context: `make content` fetches it to
# data/src. `make goscape-image` builds the image.

ARG GO_VERSION=1.27

# Building and packing happen on the machine's own architecture, whatever the
# image is for: Go builds for another one, and a pack is the same for all.
#
# https://hub.docker.com/_/golang
FROM --platform=$BUILDPLATFORM docker.io/golang:${GO_VERSION} AS source
# Only for those who cannot reach Go's own module proxy.
ARG GOPROXY
WORKDIR /go/src
# First, so that changing the code does not download the modules again.
COPY go.mod go.sum ./
RUN go mod download
COPY . .

# Packs the content, as Engine-TS does by default: with build verification on,
# so the build fails unless data/src is the pinned Content tree. For any other
# content pass --build-arg PACK_FLAGS=--verify=false (see `goscape-cli pack -h`).
FROM source AS pack
ARG CACHE_SRC_DIR=data/src
ARG CACHE_RAW_DIR=data/raw
ARG PACK_FLAGS=""
RUN test -d "${CACHE_SRC_DIR}/scripts" || { echo "no game content at ${CACHE_SRC_DIR}: run 'make content' first" >&2; exit 1; }
RUN CGO_ENABLED=0 go run -trimpath ./cmd/goscape-cli pack \
      --src-dir "${CACHE_SRC_DIR}" \
      --raw-dir "${CACHE_RAW_DIR}" \
      --out-dir /pack \
      ${PACK_FLAGS}
# What the image has beside the pack: the words of the chat filter, the
# instruments the browser client plays its music with, and the licenses.
RUN mkdir -p /files/data/raw /files/public /licenses/content /state && \
    cp "${CACHE_RAW_DIR}/wordenc" /files/data/raw/ && \
    cp public/SCC1_Florestan.sf2 /files/public/ && \
    cp LICENSE NOTICE /licenses/ && \
    if [ -f "${CACHE_SRC_DIR}/LICENSE" ]; then cp "${CACHE_SRC_DIR}/LICENSE" /licenses/content/; fi
RUN go run ./tools/notices -targets linux/amd64,linux/arm64 -o /licenses/THIRD_PARTY_NOTICES ./cmd/goscape ./cmd/goscape-cli

FROM source AS binaries
ARG TARGETOS
ARG TARGETARCH
ARG IMAGE_TAG=unknown
ARG GIT_REVISION=unknown
RUN GOOS=${TARGETOS} GOARCH=${TARGETARCH} make goscape goscape-cli \
      IMAGE_TAG="${IMAGE_TAG}" GIT_REVISION="${GIT_REVISION}"

# https://github.com/googlecontainertools/distroless
#
# There is no shell in it and no other program. A health check can ask the
# server itself: goscape --config.file=... --health (it needs admin.listen).
FROM gcr.io/distroless/static-debian13:nonroot

ARG IMAGE_TAG=unknown
LABEL org.opencontainers.image.title="goscape" \
      org.opencontainers.image.description="RuneScape game server in Go, with its game files" \
      org.opencontainers.image.source="https://github.com/goscape/goscape" \
      org.opencontainers.image.documentation="https://goscape.github.io/goscape/" \
      org.opencontainers.image.licenses="MIT" \
      org.opencontainers.image.version="${IMAGE_TAG}"

COPY --from=binaries /go/src/bin/goscape /usr/bin/goscape
COPY --from=binaries /go/src/bin/goscape-cli /usr/bin/goscape-cli
COPY --from=pack /licenses /usr/share/doc/goscape
# Where the Helm chart expects it (goscape.cachePath).
COPY --from=pack /pack /usr/share/goscape/pack
# Relative to where the server runs, which is where its defaults look:
# world.wordenc_path and ondemand.public_dir.
WORKDIR /home/nonroot
COPY --from=pack /files/data/raw/wordenc data/raw/wordenc
COPY --from=pack /files/public public

# For what has to stay: the players' saves, and the database if it is SQLite. A
# new volume that is mounted here gets the folder's owner with it.
COPY --from=pack --chown=65532:65532 /state /var/lib/goscape

# In numbers, for runAsNonRoot in Kubernetes.
USER 65532:65532

# What the game needs from outside; the sites, the APIs and the services
# between goscape's own processes have ports of their own (see the docs).
EXPOSE 8080 43594

ENTRYPOINT ["/usr/bin/goscape"]
