# How goscape is built, packed, checked and released. `make help` lists what
# there is; CI (.github/workflows) runs the same targets.

SHELL := /usr/bin/env bash -o pipefail
.DEFAULT_GOAL := all
.DELETE_ON_ERROR:

help: ## list the targets
	@awk 'BEGIN { FS = ":.*## " } \
		/^##@ / { printf "\n%s\n", substr($$0, 5) } \
		/^[a-z-]+:.*## / { printf "  %-26s %s\n", $$1, $$2 }' $(MAKEFILE_LIST)
.PHONY: help

##@ Building

# The Go that builds the images. What builds here is the one on the PATH, or
# the one that go.mod asks for if that is newer.
GO_VERSION := 1.27.5

# What the binaries say they are (goscape --version).
IMAGE_TAG    ?= $(shell tools/version.sh)
GIT_REVISION ?= $(shell git rev-parse --short=7 HEAD)

BUILD_PACKAGE := github.com/zsrv/goscape/pkg/util/build
GO_LDFLAGS    := -X $(BUILD_PACKAGE).Version=$(IMAGE_TAG) -X $(BUILD_PACKAGE).Revision=$(GIT_REVISION)
GO_BUILD      := CGO_ENABLED=0 go build -trimpath

# Where the binaries go. GOOS and GOARCH choose the system they are for; it has
# to be one of 64 bits, because the collision flags take more than 32.
BIN_DIR ?= bin
EXE     := $(if $(filter windows,$(GOOS)),.exe)

all: goscape goscape-cli ## build the server and the command line tool into bin/

goscape: ## build the server
	$(GO_BUILD) -ldflags "-s -w $(GO_LDFLAGS)" -o $(BIN_DIR)/goscape$(EXE) ./cmd/goscape

goscape-cli: ## build the command line tool
	$(GO_BUILD) -ldflags "-s -w $(GO_LDFLAGS)" -o $(BIN_DIR)/goscape-cli$(EXE) ./cmd/goscape-cli

debug: ## build both for a debugger: bin/goscape-debug, bin/goscape-cli-debug
	$(GO_BUILD) -gcflags "all=-N -l" -ldflags "$(GO_LDFLAGS)" -o $(BIN_DIR)/goscape-debug$(EXE) ./cmd/goscape
	$(GO_BUILD) -gcflags "all=-N -l" -ldflags "$(GO_LDFLAGS)" -o $(BIN_DIR)/goscape-cli-debug$(EXE) ./cmd/goscape-cli

dist: ## build the archives of a release into dist/, for every system
	IMAGE_TAG=$(IMAGE_TAG) tools/dist.sh

clean: ## delete what was built (not the content, nor the packed game)
	rm -rf bin dist
.PHONY: all goscape goscape-cli debug dist clean

##@ The game

# The content has a repository of its own; content.lock names the commit that
# this branch is made for. What is there already is left alone: it may be
# somebody's own.
CACHE_SRC_DIR ?= data/src
CACHE_RAW_DIR ?= data/raw
CACHE_OUT_DIR ?= data/pack
# More flags for `goscape-cli pack`. Without any, the checksums of the content
# are verified, as Engine-TS does, and only the content of content.lock passes.
# To pack any other: make pack PACK_FLAGS=--verify=false
PACK_FLAGS ?=

content: ## fetch the game content this branch is made for into data/src
	tools/fetch-lock.sh content.lock $(CACHE_SRC_DIR)

pack: goscape-cli ## pack the game from data/src into data/pack
	$(BIN_DIR)/goscape-cli$(EXE) pack --src-dir $(CACHE_SRC_DIR) --raw-dir $(CACHE_RAW_DIR) --out-dir $(CACHE_OUT_DIR) $(PACK_FLAGS)
.PHONY: content pack

##@ Images

# With podman, or with docker: make goscape-image OCI=docker
OCI ?= podman
# More flags for the build, such as --platform=linux/arm64 (this machine's is
# the default) or --build-arg GOPROXY=https://proxy.example.com.
OCI_FLAGS    ?=
IMAGE_PREFIX ?= goscape
OCI_BUILD     = $(OCI) build \
	--build-arg GO_VERSION=$(GO_VERSION) \
	--build-arg IMAGE_TAG=$(IMAGE_TAG) \
	--build-arg GIT_REVISION=$(GIT_REVISION) \
	$(OCI_FLAGS)

images: goscape-image goscape-cli-image ## build both images

goscape-image: ## build the server's image, the game included (needs `make content`)
	$(OCI_BUILD) --build-arg PACK_FLAGS="$(PACK_FLAGS)" -t $(IMAGE_PREFIX)/goscape:$(IMAGE_TAG) -f cmd/goscape/Dockerfile .

goscape-cli-image: ## build the command line tool's image
	$(OCI_BUILD) -t $(IMAGE_PREFIX)/goscape-cli:$(IMAGE_TAG) -f cmd/goscape-cli/Dockerfile .

image-check: ## start the server's image and see that it serves the game
	OCI=$(OCI) tools/image-check.sh $(IMAGE_PREFIX)/goscape:$(IMAGE_TAG)
.PHONY: images goscape-image goscape-cli-image image-check

##@ Checking

# Every program these run is in tools/tools.lock, with its version.
TOOL := tools/tool.sh

test: ## run the tests
	go test ./...

test-race: ## run the tests of what works concurrently with the race detector
	CGO_ENABLED=1 go test -race ./modules/... ./pkg/dskit/... ./pkg/io/...

# How long each target gets: make fuzz FUZZTIME=10m
FUZZTIME ?= 1m
fuzz: ## run each fuzz target for a while
	tools/fuzz.sh $(FUZZTIME)

reference: ## compare with Engine-TS: pack with it, run the tests that need it
	tools/reference.sh

lint: lint-go lint-scripts lint-workflows ## run all linters

lint-go: ## look for mistakes in the Go code (.golangci.yml)
	$(TOOL) golangci-lint run

lint-scripts: ## look for mistakes in the shell scripts
	git ls-files -z '*.sh' | xargs -0 $(TOOL) shellcheck -x

lint-workflows: ## look for mistakes in the workflows
	SHELLCHECK_OPTS=--severity=warning $(TOOL) actionlint -shellcheck "$(CURDIR)/tools/shellcheck"
	$(TOOL) zizmor --offline --no-progress .github/workflows

format: ## format the Go code
	gofmt -w $$(git ls-files '*.go' ':!*.pb.go')

check-format: ## fail if `make format` would change something
	@unformatted=$$(gofmt -l $$(git ls-files '*.go' ':!*.pb.go')); \
	if [ -n "$$unformatted" ]; then echo "not formatted; run 'make format':"; echo "$$unformatted"; exit 1; fi

check-notices: ## fail if a module we build with has no licence text to pass on
	go run ./tools/notices -check ./cmd/goscape ./cmd/goscape-cli

# The server reads each with the decoder it starts with: a key it does not
# know is an error.
validate-example-configs: goscape ## have the server read every example configuration
	@for f in $$(git ls-files 'examples/*.yaml'); do \
		echo "$$f"; $(BIN_DIR)/goscape$(EXE) --config.file="$$f" --config.verify || exit 1; \
	done

# Known vulnerabilities, from the Go vulnerability database, in the modules
# this code requires and in the Go release that runs the scan. Only what the
# code can reach is reported, so each finding is one to act on: raise the
# module it names, or build with a newer Go. The default branch also runs this
# once a day for every revision, because a new advisory can make an unchanged
# commit vulnerable.
vulncheck: ## look for known vulnerabilities that the code can reach
	$(TOOL) govulncheck ./...
.PHONY: test test-race fuzz reference lint lint-go lint-scripts lint-workflows format check-format check-notices validate-example-configs vulncheck

##@ APIs

# What to compare with: by default this revision's branch as GitHub has it.
REVISION := $(shell sed -n 's/^const Expected = //p' pkg/io/protocol/revision/revision.go)
API_BASE ?= $(shell git for-each-ref --count=1 --format='%(refname:short)' 'refs/remotes/origin/rev-$(REVISION)*')

protos: ## generate the Go code of the gRPC services and the events
	find pkg -type f -name '*.pb.go' -delete
	$(TOOL) buf generate

proto-format: ## format the protobuf files
	$(TOOL) buf format -w

proto-lint: ## hold the protobuf files to buf.yaml, and to their format
	$(TOOL) buf lint
	$(TOOL) buf format --diff --exit-code

check-generated-files: protos ## fail if the generated code is not what the protobuf files say
	@if [ -n "$$(git status --porcelain -- 'pkg/**/*.pb.go')" ]; then \
		git --no-pager diff --stat -- 'pkg/**/*.pb.go'; git status --short -- 'pkg/**/*.pb.go'; \
		echo "the generated code was not up to date; commit what changed"; exit 1; \
	fi

proto-breaking: ## fail on a change to the services or the events that breaks their users
	tools/apicheck/breaking.sh proto "$(API_BASE)" $(TOOL) buf

# That an API's document says what the code does is for the openapi_test.go
# beside it. These two are about the document itself: that it is written the
# way all of ours are, and that it does not take away what software relies on.
api-lint: ## hold the API documents to tools/apicheck/ruleset.yaml
	tools/apicheck/lint.sh $(TOOL) vacuum

api-breaking: ## fail on a change to an API that breaks its users
	tools/apicheck/breaking.sh openapi "$(API_BASE)" $(TOOL) oasdiff
.PHONY: protos proto-format proto-lint check-generated-files proto-breaking api-lint api-breaking
