# Based on ~/Code/github.com/grafana/loki/Makefile
# TODO: Switch docker to ??? for CI

SHELL = /usr/bin/env bash -o pipefail

.DEFAULT_GOAL := all

CI ?= false

# Ensure you run `make release-workflows` after changing this
GO_VERSION         := 1.27.5

# The scanner `make vulncheck` runs. A fixed version, so that a scan result
# changes only when the code or the vulnerability database does.
GOVULNCHECK_VERSION := v1.11.0

# What `make api-lint` and `make api-breaking` run. CI has the same versions,
# as released binaries (.github/workflows/api.yml); set VACUUM or OASDIFF to a
# binary to save the first run from building them.
VACUUM_VERSION     := v0.44.0
OASDIFF_VERSION    := v1.46.0
VACUUM             ?= go run github.com/daveshanley/vacuum@$(VACUUM_VERSION)
OASDIFF            ?= go run github.com/oasdiff/oasdiff@$(OASDIFF_VERSION)

IMAGE_TAG          ?= $(shell ./tools/image-tag)
GIT_REVISION       := $(shell git rev-parse --short HEAD)
GIT_BRANCH         := $(shell git rev-parse --abbrev-ref HEAD)

# Golang environment
GOOS               ?= $(shell go env GOOS)
GOHOSTOS           ?= $(shell go env GOHOSTOS)
GOARCH             ?= $(shell go env GOARCH)
GOARM              ?= $(shell go env GOARM)
GOEXPERIMENT       ?= $(shell go env GOEXPERIMENT)

# Build flags
VPREFIX            := github.com/zsrv/goscape/pkg/util/build
GO_LDFLAGS         := -X $(VPREFIX).Branch=$(GIT_BRANCH) \
                      -X $(VPREFIX).Version=$(IMAGE_TAG) \
                      -X $(VPREFIX).Revision=$(GIT_REVISION) \
                      -X $(VPREFIX).BuildUser=$(shell whoami)@$(shell hostname) \
                      -X $(VPREFIX).BuildDate=$(shell date -u +"%Y-%m-%dT%H:%M:%SZ")

GO_FLAGS := -trimpath -ldflags "-s -w $(GO_LDFLAGS)"

# Per some websites I've seen to add `-gcflags "all=-N -l"`, the gcflags seem poorly if at all documented
# the best I could dig up is -N disables optimizations and -l disables inlining which should make debugging match source better.
# Also remove the -s and -w flags present in the normal build which strip the symbol table and the DWARF symbol table.
DEBUG_GO_FLAGS := -gcflags "all=-N -l" -trimpath -ldflags "$(GO_LDFLAGS)"

# Cache packing (baked into the goscape image)
CACHE_SRC_DIR ?= data/src
CACHE_RAW_DIR ?= data/raw
CACHE_OUT_DIR ?= data/pack
# Extra `goscape-cli pack` flags. Empty means Engine-TS's defaults: build
# verification on, which only the pinned Content tree passes. To pack any
# other content:  make pack PACK_FLAGS=--verify=false
# (see `goscape-cli pack -h` for --verify, --verify-folder and --verify-pack).
PACK_FLAGS ?=

# Image names
IMAGE_PREFIX      ?= goscape
GOSCAPE_IMAGE     := $(IMAGE_PREFIX)/goscape:$(IMAGE_TAG)
GOSCAPE_CLI_IMAGE := $(IMAGE_PREFIX)/goscape-cli:$(IMAGE_TAG)

# Images are built with podman, or with docker: `make images OCI=docker`.
OCI            ?= podman
# Further flags for the build, such as --platform=linux/arm64 (this machine's
# architecture is the default) or --build-arg GOPROXY=https://proxy.example.com.
OCI_FLAGS      ?=
OCI_BUILD       = $(OCI) build \
                  --build-arg GO_VERSION=$(GO_VERSION) \
                  --build-arg IMAGE_TAG=$(IMAGE_TAG) \
                  --build-arg GIT_REVISION=$(GIT_REVISION) \
                  --build-arg GIT_BRANCH=$(GIT_BRANCH) \
                  $(OCI_FLAGS)

# Adapted from https://www.thapaliya.com/en/writings/well-documented-makefiles/
help: ## Display this help
	@awk 'BEGIN {FS = ":.*##"; printf "\nUsage:\n  make \033[36m<target>\033[0m\n"} /^[a-zA-Z_-]+:.*?##/ { printf "  \033[36m%-45s\033[0m %s\n", $$1, $$2 } /^##@/ { printf "\n\033[1m%s\033[0m\n", substr($$0, 5) } ' $(MAKEFILE_LIST)

.PHONY: all images check-generated-files goscape goscape-debug goscape-cli pack pack-incremental lint test clean protos proto
.PHONY: format check-format
.PHONY: content goscape-image goscape-cli-image image-check
.PHONY: check-mod
.PHONY: migrate migrate-image lint-markdown
.PHONY: validate-example-configs
.PHONY: clean clean-protos
.PHONY: dev-k3d-goscape dev-k3d-down

#############
# Variables #
#############

# We don't want find to scan inside a bunch of directories, to accelerate the
# 'make: Entering directory '/src/loki' phase.
DONT_FIND := -name tools -prune -o -name vendor -prune -o -name operator -prune -o -name .git -prune -o -name .cache -prune -o -name .pkg -prune -o

# Protobuf files
PROTO_DEFS := $(shell find . $(DONT_FIND) -type f -name '*.proto' -print)

################
# Main Targets #
################

all: goscape goscape-cli ## build all executables (goscape, goscape-cli)

# This is really a check for the CI to make sure generated files are built and checked in manually
check-generated-files: fmt-proto protos
	@if ! (git diff --exit-code -- $(PROTO_DEFS) $$(find . $(DONT_FIND) -type f -name '*.pb.go' -print)); then \
		echo "\nChanges found in generated files"; \
		echo "Run 'make check-generated-files' and commit the changes to fix this error."; \
		echo "If you are actively developing these files you can ignore this error"; \
		echo "(Don't forget to check in the generated files when finished)\n"; \
		exit 1; \
	fi

###########
# goscape #
###########

.PHONY: cmd/goscape/goscape cmd/goscape/goscape-debug
goscape: cmd/goscape/goscape ## build goscape executable
goscape-debug: cmd/goscape/goscape-debug ## build goscape debug executable

cmd/goscape/goscape:
	CGO_ENABLED=0 go build $(GO_FLAGS) -o $@ ./$(@D)

cmd/goscape/goscape-debug:
	CGO_ENABLED=0 go build $(DEBUG_GO_FLAGS) -o $@ ./$(@D)

###############
# goscape-cli #
###############

.PHONY: cmd/goscape-cli/goscape-cli
goscape-cli: cmd/goscape-cli/goscape-cli ## build goscape-cli executable
goscape-cli-debug: cmd/goscape-cli/goscape-cli-debug ## build debug goscape-cli executable

cmd/goscape-cli/goscape-cli:
	CGO_ENABLED=0 go build $(GO_FLAGS) -o $@ ./cmd/goscape-cli

cmd/goscape-cli/goscape-cli-debug:
	CGO_ENABLED=0 go build $(DEBUG_GO_FLAGS) -o ./cmd/goscape-cli/goscape-cli-debug ./cmd/goscape-cli

# The content has a repository of its own; content.lock names the commit that
# this branch is made for. What is there already is left alone: it may be
# somebody's own.
CONTENT_REPO   := $(shell sed -n 's/^repo[[:space:]]*=[[:space:]]*//p' content.lock)
CONTENT_COMMIT := $(shell sed -n 's/^commit[[:space:]]*=[[:space:]]*//p' content.lock)
content: ## fetch the game content this branch is made for into $(CACHE_SRC_DIR)
	@set -e; dir=$(CACHE_SRC_DIR); \
	if [ -e "$$dir" ]; then \
		if [ -e "$$dir/.git" ] && [ "$$(git -C "$$dir" rev-parse HEAD)" = "$(CONTENT_COMMIT)" ]; then \
			echo "$$dir is at $(CONTENT_COMMIT) already"; exit 0; \
		fi; \
		echo "$$dir is there already and is not the content of content.lock; move it away first" >&2; exit 1; \
	fi; \
	rm -rf "$$dir.part"; mkdir -p "$$dir.part"; \
	git -C "$$dir.part" init -q; \
	git -C "$$dir.part" fetch -q --depth 1 https://github.com/$(CONTENT_REPO).git $(CONTENT_COMMIT); \
	git -C "$$dir.part" -c advice.detachedHead=false checkout -q FETCH_HEAD; \
	mv "$$dir.part" "$$dir"; \
	echo "$$dir is at $(CONTENT_COMMIT)"

# `pack` wipes $(CACHE_OUT_DIR) first so a full rebuild is the default. The
# packer's own format stamp (pkg/pack.FormatVersion) already forces a rebuild
# when the byte layout changes, but that only helps someone running THIS
# binary; a clean default also covers the cases the stamp cannot see, such as
# a half-finished pack from an interrupted run. Use `pack-incremental` for the
# fast inner loop when you know only content changed.
.PHONY: pack
pack: goscape-cli ## pack the game cache from $(CACHE_SRC_DIR) into $(CACHE_OUT_DIR) (full rebuild)
	rm -rf $(CACHE_OUT_DIR)
	CGO_ENABLED=0 ./cmd/goscape-cli/goscape-cli pack \
		--src-dir $(CACHE_SRC_DIR) \
		--raw-dir $(CACHE_RAW_DIR) \
		--out-dir $(CACHE_OUT_DIR) \
		$(PACK_FLAGS)

.PHONY: pack-incremental
pack-incremental: goscape-cli ## pack incrementally, reusing up-to-date artifacts in $(CACHE_OUT_DIR)
	CGO_ENABLED=0 ./cmd/goscape-cli/goscape-cli pack \
		--src-dir $(CACHE_SRC_DIR) \
		--raw-dir $(CACHE_RAW_DIR) \
		--out-dir $(CACHE_OUT_DIR) \
		$(PACK_FLAGS)

#############
# Releasing #
#############

GOX = gox $(GO_FLAGS) -output="dist/{{.Dir}}-{{.OS}}-{{.Arch}}"

SKIP_ARM ?= false
dist: clean
ifeq ($(SKIP_ARM),true)
	CGO_ENABLED=0 $(GOX) -osarch="linux/amd64 darwin/amd64 windows/amd64 freebsd/amd64" ./cmd/goscape
	CGO_ENABLED=0 $(GOX) -osarch="linux/amd64 darwin/amd64 windows/amd64 freebsd/amd64" ./cmd/goscape-cli
else
	# 64-bit only: the collision flag set runs past bit 31, so
	# pkg/pathfinder/collision does not compile for GOARCH=arm or 386.
	CGO_ENABLED=0 $(GOX) -osarch="linux/amd64 linux/arm64 darwin/amd64 darwin/arm64 windows/amd64 freebsd/amd64" ./cmd/goscape
	CGO_ENABLED=0 $(GOX) -osarch="linux/amd64 linux/arm64 darwin/amd64 darwin/arm64 windows/amd64 freebsd/amd64" ./cmd/goscape-cli
endif
	for i in dist/*; do zip -j -m $$i.zip $$i; done
	pushd dist && sha256sum * > SHA256SUMS && popd

packages: dist
	@tools/packaging/nfpm.sh

publish: packages
	./tools/release

# Included file contains dynamically created make targets for cross-compiling
include crosscompile.mk

########
# Lint #
########

ifeq ($(UNAME_S),Linux)
LINT_FLAGS=--timeout=15m --build-tags=linux
else
LINT_FLAGS=--timeout=15m
endif
lint: ## run linters
	go version
	golangci-lint version
	golangci-lint run -v $(LINT_FLAGS)

########
# Test #
########

test: all ## run the unit tests
	go test $(GO_FLAGS) -covermode=atomic -coverprofile=coverage.txt -p=4 ./... | tee test_results.txt

compare-coverage:
	./tools/diff_coverage.sh $(old) $(new) $(packages)

#########
# Clean #
#########

clean-protos:
	find . $(DONT_FIND) -type f -name '*.pb.go' -print0 | xargs -0 -r rm -f

clean: ## clean the generated files
	#rm -rf .cache
	rm -rf cmd/goscape/goscape
	rm -rf cmd/goscape-cli/goscape-cli
	rm -rf dist/
	go clean ./...

#############
# Protobufs #
#############

protos: clean-protos
	buf generate

##########
# Images #
##########

images: goscape-image goscape-cli-image

goscape-image: ## build the goscape image (needs the content: `make content`)
	$(OCI_BUILD) --build-arg PACK_FLAGS="$(PACK_FLAGS)" -t $(GOSCAPE_IMAGE) -f cmd/goscape/Dockerfile .

goscape-cli-image: ## build the goscape-cli image
	$(OCI_BUILD) -t $(GOSCAPE_CLI_IMAGE) -f cmd/goscape-cli/Dockerfile .

image-check: ## start the goscape image and see that it serves the game
	OCI=$(OCI) tools/image-check.sh $(GOSCAPE_IMAGE)

########
# Misc #
########

# Targets can depend on ALWAYS_BUILD to run regardless of whether the target is
# up-to-date or not because PHONY targets are always rebuilt.
.PHONY: ALWAYS_BUILD
ALWAYS_BUILD:

# support go modules
check-mod:
	GO111MODULE=on GOPROXY=https://proxy.golang.org go mod download
	GO111MODULE=on GOPROXY=https://proxy.golang.org go mod verify
	GO111MODULE=on GOPROXY=https://proxy.golang.org go mod tidy
	GO111MODULE=on GOPROXY=https://proxy.golang.org go mod vendor
	@git diff --exit-code -- go.sum go.mod vendor/ || \
	    (echo "Run 'go mod download && go mod verify && go mod tidy && go mod vendor' and check in changes to vendor/ to fix failed check-mod."; exit 1)

lint-jsonnet:
	@RESULT=0; \
	for f in $$(find . -name 'vendor' -prune -o -name '*.libsonnet' -print -o -name '*.jsonnet' -print); do \
		jsonnetfmt -- "$$f" | diff -u "$$f" -; \
		RESULT=$$(($$RESULT + $$?)); \
	done; \
	for d in $$(find . -name '*-mixin' -a -type d -print); do \
		if [ -e "$$d/jsonnetfile.json" ]; then \
			echo "Installing dependencies for $$d"; \
			pushd "$$d" >/dev/null && jb install && popd >/dev/null; \
		fi; \
	done; \
	for m in $$(find . -name 'mixin.libsonnet' -not -path '*/vendor/*' -print); do \
			echo "Linting $$m"; \
			mixtool lint -J $$(dirname "$$m")/vendor "$$m"; \
			if [ $$? -ne 0 ]; then \
				RESULT=1; \
			fi; \
	done; \
	exit $$RESULT

fmt-jsonnet:
	@find . -name 'vendor' -prune -o -name '*.libsonnet' -print -o -name '*.jsonnet' -print | \
		xargs -n 1 -- jsonnetfmt -i


fmt-proto:
	echo '$(PROTO_DEFS)' | \
		xargs -n 1 -- buf format -w


lint-scripts:
    # Ignore https://github.com/koalaman/shellcheck/wiki/SC2312
	@find . -name '*.sh' -not -path '*/vendor/*' -print0 | \
		xargs -0 -n1 shellcheck -e SC2312 -x -o all


# search for dead link in our documentation.
# To avoid being rate limited by Github you can use an env variable GITHUB_TOKEN to pass a github token API.
# see https://github.com/settings/tokens
lint-markdown:
	lychee --verbose --config .lychee.toml ./*.md  ./docs/**/*.md ./cmd/**/*.md ./clients/**/*.md ./tools/**/*.md


format:
	find . $(DONT_FIND) -name '*.pb.go' -prune -o \
		-type f -name '*.go' -exec gofmt -w -s {} \;
	find . $(DONT_FIND) -name '*.pb.go' -prune -o \
		-type f -name '*.go' -exec goimports -w -local github.com/zsrv/goscape {} \;


# Diff base for check-format, derived from the current branch. Known failure
# modes: an unpushed local branch makes origin/<branch> unresolvable (check-format
# hard-fails), and a detached HEAD resolves to the literal "HEAD" and thus
# origin/HEAD. Acceptable while check-format is not wired into CI.
GIT_TARGET_BRANCH ?= $(shell git rev-parse --abbrev-ref HEAD)
check-format: format
	git diff --name-only HEAD origin/$(GIT_TARGET_BRANCH) -- "*.go" | xargs --no-run-if-empty git diff --exit-code -- \
	|| (echo "Please format code by running 'make format' and committing the changes" && false)

###################
# Example Configs #
###################
EXAMPLES_CONFIG_PATH := examples
EXAMPLES_SKIP_VALIDATION_FLAG := "example:skip-validation=true"

# Validate every example config under ./examples by loading it through the
# server's strict config decoder (an unknown key is a fatal boot error). A
# file may opt out by containing the EXAMPLES_SKIP_VALIDATION_FLAG marker
# (for partial snippets that are not complete configs).
validate-example-configs: goscape
	@for f in $$(grep -L $(EXAMPLES_SKIP_VALIDATION_FLAG) $$(find $(EXAMPLES_CONFIG_PATH) -name '*.yaml')); do \
		echo "Validating provided example config: $$f"; \
		./cmd/goscape/goscape --config.file=$$f --config.verify=true || exit 1; \
	done

dev-k3d-goscape:
	$(MAKE) -C $(CURDIR)/tools/dev/k3d goscape

dev-k3d-down:
	$(MAKE) -C $(CURDIR)/tools/dev/k3d down

# Known vulnerabilities, from the Go vulnerability database, in the modules
# this code requires and in the Go release that runs the scan. govulncheck
# follows the call graph and reports only what the code can reach, so every
# finding is one to act on: raise the module it names, or build with a newer
# Go. CI runs this on each push to a revision branch and, from the default
# branch, once a day for all of them (a new advisory can make an unchanged
# commit vulnerable).
.PHONY: vulncheck
vulncheck: ## scan for known vulnerabilities the code can reach
	go run golang.org/x/vuln/cmd/govulncheck@$(GOVULNCHECK_VERSION) ./...

# The OpenAPI documents (modules/*/openapi.yaml). That a document says what the
# code does is for each module's openapi_test.go; these two are about the
# document itself: that it is written the way all of ours are, and that it does
# not take away what software already relies on. API_BASE is what to compare
# with: by default this revision's branch as GitHub has it.
API_REVISION := $(shell sed -n 's/^const Expected = //p' pkg/io/protocol/revision/revision.go)
API_BASE     ?= $(shell git for-each-ref --count=1 --format='%(refname:short)' 'refs/remotes/origin/rev-$(API_REVISION)*')

.PHONY: api-lint
api-lint: ## hold the API documents to tools/apicheck/ruleset.yaml
	tools/apicheck/lint.sh $(VACUUM)

.PHONY: api-breaking
api-breaking: ## fail on a change to an API that breaks its users
	tools/apicheck/breaking.sh $(API_BASE) $(OASDIFF)

# Snyk is used to scan for vulnerabilities
.PHONY: snyk
snyk: goscape-image goscape-cli-image
	snyk container test $(IMAGE_PREFIX)/goscape:$(IMAGE_TAG) --file=cmd/goscape/Dockerfile
	snyk container test $(IMAGE_PREFIX)/goscape-cli:$(IMAGE_TAG) --file=cmd/goscape-cli/Dockerfile
	snyk code test

.PHONY: scan-vulnerabilities
scan-vulnerabilities: snyk

.PHONY: release-workflows
release-workflows:
	pushd $(CURDIR)/.github && jb update && popd
	jsonnet -SJ .github/vendor -m .github/workflows -V GO_VERSION=$(GO_VERSION) .github/release-workflows.jsonnet

.PHONY: release-workflows-check
release-workflows-check:
	@$(MAKE) release-workflows
	@echo "Checking diff"
	@git diff --exit-code --ignore-space-at-eol -- ".github/workflows/*release*" || (echo "Please build release workflows by running 'make release-workflows'" && false)

.PHONY: update-goscape-release-sha
update-goscape-release-sha:
	@echo "Updating loki-release SHA in .github/jsonnetfile.json"
	@NEW_SHA=$$(curl -s https://api.github.com/repos/zsrv/goscape-release/commits/main | jq -r .sha); \
	jq --arg new_sha "$$NEW_SHA" '.dependencies[] |= if .source.git.remote == "https://github.com/zsrv/goscape-release.git" then .version = $$new_sha else . end' .github/jsonnetfile.json > .github/jsonnetfile.json.tmp && \
	mv .github/jsonnetfile.json.tmp .github/jsonnetfile.json
	@echo "Updated successfully"
	@$(MAKE) release-workflows

.PHONY: flake-update
flake-update:
	@docker run -v $(CURDIR):/goscape \
		--workdir /goscape \
		nixos/nix \
		nix \
		--extra-experimental-features nix-command \
		--extra-experimental-features flakes \
		flake update
