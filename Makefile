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
.PHONY: helm-test helm-lint helm-test-account helm-test-networkpolicy helm-test-internal-grpc helm-test-admin-pprof helm-test-production helm-test-website helm-test-developer helm-test-routes helm-test-feed helm-test-playerdata helm-test-stopping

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

########
# Helm #
########

HELM_CHART_DIR := production/helm/goscape

helm-lint: ## lint the helm chart against each example values file
	helm lint $(HELM_CHART_DIR) -f $(HELM_CHART_DIR)/single-binary-values.yaml
	helm lint $(HELM_CHART_DIR) -f $(HELM_CHART_DIR)/management-values.yaml
	helm lint $(HELM_CHART_DIR) -f $(HELM_CHART_DIR)/world-values.yaml \
		--set goscape.loginServerAddress=mgmt:2004 \
		--set goscape.friendsServerAddress=mgmt:2005
	helm lint $(HELM_CHART_DIR) -f $(HELM_CHART_DIR)/management-values.yaml \
		--set goscape.account.enabled=true \
		--set goscape.account.publicUrl=https://portal.example.test \
		--set goscape.account.existingSecret=goscape-account

helm-test: ## render the chart for each example values file (cluster-free smoke)
	helm template goscape-test $(HELM_CHART_DIR) -f $(HELM_CHART_DIR)/single-binary-values.yaml >/dev/null
	helm template goscape-test $(HELM_CHART_DIR) -f $(HELM_CHART_DIR)/management-values.yaml >/dev/null
	helm template goscape-test $(HELM_CHART_DIR) -f $(HELM_CHART_DIR)/world-values.yaml \
		--set goscape.loginServerAddress=mgmt:2004 \
		--set goscape.friendsServerAddress=mgmt:2005 >/dev/null
	$(MAKE) helm-test-account
	$(MAKE) helm-test-networkpolicy
	$(MAKE) helm-test-internal-grpc
	$(MAKE) helm-test-admin-pprof
	$(MAKE) helm-test-production
	$(MAKE) helm-test-website
	$(MAKE) helm-test-developer
	$(MAKE) helm-test-routes
	$(MAKE) helm-test-feed
	$(MAKE) helm-test-playerdata
	$(MAKE) helm-test-stopping

# The profiler shows what the process holds in memory, so it is opt-in: a
# default render must not turn it on, the value must reach the config when it
# is set, and it must not be accepted with the admin listener off (the server
# would refuse to start).
helm-test-admin-pprof: ## the profiler is off unless asked for, in every deployment mode
	@set -e; \
	for mode in single-binary management world; do \
		case $$mode in \
		world) addr="--set goscape.loginServerAddress=mgmt:2004 --set goscape.friendsServerAddress=mgmt:2005";; \
		*) addr="";; \
		esac; \
		echo "  $$mode: default render has no pprof"; \
		if helm template goscape-test $(HELM_CHART_DIR) -f $(HELM_CHART_DIR)/$$mode-values.yaml $$addr \
			| grep -q 'pprof'; then \
			echo "    FAIL: $$mode default render mentions pprof"; \
			exit 1; \
		fi; \
		echo "  $$mode: admin.pprof=true reaches the config"; \
		helm template goscape-test $(HELM_CHART_DIR) -f $(HELM_CHART_DIR)/$$mode-values.yaml \
			$$addr --set admin.pprof=true | grep -A2 '^ *admin:$$' | grep -q '^ *pprof: true$$'; \
		echo "  $$mode: admin.pprof=true with the listener off is refused"; \
		if helm template goscape-test $(HELM_CHART_DIR) -f $(HELM_CHART_DIR)/$$mode-values.yaml \
			$$addr --set admin.pprof=true --set admin.enabled=false >/dev/null 2>&1; then \
			echo "    FAIL: $$mode renders with pprof on and the admin listener off"; \
			exit 1; \
		fi; \
	done

# With production mode off every player who logs in is a developer, and off is
# the engine's own default: a chart that forgets to say so hands that to
# whoever can reach the world.
helm-test-production: ## production mode is on unless switched off, wherever a world runs
	@set -e; \
	for mode in single-binary world; do \
		case $$mode in \
		world) addr="--set goscape.loginServerAddress=mgmt:2004 --set goscape.friendsServerAddress=mgmt:2005";; \
		*) addr="";; \
		esac; \
		echo "  $$mode: default render runs in production mode"; \
		helm template goscape-test $(HELM_CHART_DIR) -f $(HELM_CHART_DIR)/$$mode-values.yaml $$addr \
			| grep -A12 '^ *world:$$' | grep -q '^ *node_production: true$$'; \
		echo "  $$mode: goscape.node.production=false reaches the config"; \
		helm template goscape-test $(HELM_CHART_DIR) -f $(HELM_CHART_DIR)/$$mode-values.yaml \
			$$addr --set goscape.node.production=false | grep -A12 '^ *world:$$' | grep -q '^ *node_production: false$$'; \
	done

# The probes hit the admin container port, which the NetworkPolicy deliberately
# leaves closed: kubelet probes come from the node the pod runs on, and
# Kubernetes documents that "traffic to and from the node where a Pod is
# running is always allowed, regardless of the IP address of the Pod or the
# node" — so a rule would buy nothing and would expose /readyz, which names
# this pod's modules and their states, to every other pod. Pinned here so the
# port cannot drift into the policy unnoticed, and so the probes cannot quietly
# move off it.
helm-test-networkpolicy: ADMIN_PORT := 8083
helm-test-networkpolicy: ## the admin port stays out of the NetworkPolicy in every deployment mode
	@set -e; \
	for mode in single-binary management world; do \
		case $$mode in \
		world) addr="--set goscape.loginServerAddress=mgmt:2004 --set goscape.friendsServerAddress=mgmt:2005";; \
		*) addr="";; \
		esac; \
		echo "  $$mode: no admin-port ingress rule"; \
		np=$$(helm template goscape-test $(HELM_CHART_DIR) -f $(HELM_CHART_DIR)/$$mode-values.yaml \
			$$addr --set networkPolicy.enabled=true -s templates/networkpolicy.yaml); \
		echo "$$np" | grep -q 'kind: NetworkPolicy'; \
		if echo "$$np" | grep -q 'port: $(ADMIN_PORT)'; then \
			echo "    FAIL: $$mode NetworkPolicy has an ingress rule for admin port $(ADMIN_PORT)"; \
			exit 1; \
		fi; \
		echo "  $$mode: workload still probes the admin port"; \
		wl=$$(helm template goscape-test $(HELM_CHART_DIR) -f $(HELM_CHART_DIR)/$$mode-values.yaml \
			$$addr --set networkPolicy.enabled=true); \
		echo "$$wl" | grep -q 'containerPort: $(ADMIN_PORT)'; \
		echo "$$wl" | grep -A1 'path: /readyz' | grep -q 'port: admin'; \
		echo "$$wl" | grep -A1 'path: /healthz' | grep -q 'port: admin'; \
	done

# The shared secret between the services (internal_grpc.token) only works when
# every pod of every release gets it: a mode that rendered the config key
# without the environment variable would boot with an empty token and the check
# off, and one that rendered neither would be locked out by the others.
helm-test-internal-grpc: ## the shared secret reaches the config and the environment in every deployment mode
	@set -e; \
	for mode in single-binary management world; do \
		case $$mode in \
		world) addr="--set goscape.loginServerAddress=mgmt:2004 --set goscape.friendsServerAddress=mgmt:2005";; \
		*) addr="";; \
		esac; \
		echo "  $$mode: token in the config and in the environment"; \
		out=$$(helm template goscape-test $(HELM_CHART_DIR) -f $(HELM_CHART_DIR)/$$mode-values.yaml \
			$$addr --set goscape.internalGrpc.existingSecret=goscape-internal); \
		echo "$$out" | grep -A1 '^ *internal_grpc:$$' | grep -q 'token: $${GOSCAPE_INTERNAL_GRPC_TOKEN}'; \
		echo "$$out" | grep -A3 'name: GOSCAPE_INTERNAL_GRPC_TOKEN' | grep -q 'name: goscape-internal'; \
		if echo "$$out" | grep -A5 'name: GOSCAPE_INTERNAL_GRPC_TOKEN' | grep -q 'optional: true'; then \
			echo "    FAIL: $$mode marks the token optional, so a missing key would start the pod unprotected"; \
			exit 1; \
		fi; \
		echo "  $$mode: default render has neither"; \
		if helm template goscape-test $(HELM_CHART_DIR) -f $(HELM_CHART_DIR)/$$mode-values.yaml $$addr \
			| grep -qi 'internal_grpc'; then \
			echo "    FAIL: $$mode default render mentions internal_grpc"; \
			exit 1; \
		fi; \
	done

# The account module is opt-in and has guard rails the other modules do not
# (a required public_url, a database it can only reach in the stateful modes,
# and a game-login switch that must not be set without it), so each branch is
# rendered here rather than left to a reviewer's eye.
helm-test-account: ACCOUNT_ON := --set goscape.account.enabled=true \
		--set goscape.account.publicUrl=https://portal.example.test \
		--set goscape.account.existingSecret=goscape-account
helm-test-account: ## render the account-enabled chart variants, including the guard rails
	@set -e; \
	echo "  portal on SingleBinary"; \
	helm template goscape-test $(HELM_CHART_DIR) -f $(HELM_CHART_DIR)/single-binary-values.yaml \
		$(ACCOUNT_ON) | grep -q 'public_url: https://portal.example.test'; \
	echo "  portal reaches the pod's own friends service, to log characters out"; \
	helm template goscape-test $(HELM_CHART_DIR) -f $(HELM_CHART_DIR)/single-binary-values.yaml \
		$(ACCOUNT_ON) | grep -A1 'friends_server_addresses:' | grep -q '127.0.0.1:'; \
	echo "  portal on Management, with portal-password game login"; \
	helm template goscape-test $(HELM_CHART_DIR) -f $(HELM_CHART_DIR)/management-values.yaml \
		$(ACCOUNT_ON) --set goscape.account.gameLogin=true | grep -q 'auth_mode: account'; \
	echo "  OpenID Connect clients, their secrets by reference and the signing key as a file"; \
	OIDC="--set goscape.account.oidc.clients[0].id=forum --set goscape.account.oidc.clients[0].name=Forum \
		--set goscape.account.oidc.clients[0].redirectUris[0]=https://forum.example.test/cb"; \
	out=$$(helm template goscape-test $(HELM_CHART_DIR) -f $(HELM_CHART_DIR)/single-binary-values.yaml \
		$(ACCOUNT_ON) $$OIDC --set goscape.account.oidc.existingSecret=goscape-oidc); \
	for want in 'secret: $${GOSCAPE_ACCOUNT_OIDC_CLIENT_0}' '/etc/goscape-oidc/signing-key.pem' 'key: client-forum' 'secretName: "goscape-oidc"'; do \
		echo "$$out" | grep -qF "$$want" || { echo "    FAIL: no $$want"; exit 1; }; \
	done; \
	echo "  guard: OpenID Connect needs its Secret"; \
	if helm template goscape-test $(HELM_CHART_DIR) -f $(HELM_CHART_DIR)/single-binary-values.yaml \
		$(ACCOUNT_ON) $$OIDC >/dev/null 2>&1; then \
		echo "    FAIL: clients rendered without goscape.account.oidc.existingSecret"; \
		exit 1; \
	fi; \
	echo "  default render still has no account block"; \
	if helm template goscape-test $(HELM_CHART_DIR) -f $(HELM_CHART_DIR)/single-binary-values.yaml \
		| grep -qE '^ +account:$$'; then \
		echo "    FAIL: the default render carries an account: config block"; \
		exit 1; \
	fi; \
	echo "  guard: World mode cannot run the portal"; \
	if helm template goscape-test $(HELM_CHART_DIR) -f $(HELM_CHART_DIR)/world-values.yaml \
		--set goscape.loginServerAddress=mgmt:2004 --set goscape.friendsServerAddress=mgmt:2005 \
		$(ACCOUNT_ON) >/dev/null 2>&1; then \
		echo "    FAIL: World mode rendered with goscape.account.enabled=true"; \
		exit 1; \
	fi; \
	echo "  guard: public_url is required"; \
	if helm template goscape-test $(HELM_CHART_DIR) -f $(HELM_CHART_DIR)/single-binary-values.yaml \
		--set goscape.account.enabled=true >/dev/null 2>&1; then \
		echo "    FAIL: the portal rendered without goscape.account.publicUrl"; \
		exit 1; \
	fi; \
	echo "  guard: gameLogin needs the portal"; \
	if helm template goscape-test $(HELM_CHART_DIR) -f $(HELM_CHART_DIR)/single-binary-values.yaml \
		--set goscape.account.gameLogin=true >/dev/null 2>&1; then \
		echo "    FAIL: goscape.account.gameLogin rendered without the portal enabled"; \
		exit 1; \
	fi

# The website shares the portal's login through two settings of the portal's
# that nobody misses until people complain they are always logged out, so the
# chart sets one and insists on the other. The news must stay out of the pod
# template: an item that restarts the pod logs every player out.
helm-test-website: WEBSITE_ON := --set goscape.website.enabled=true \
		--set goscape.website.publicUrl=https://www.example.test
helm-test-website: PORTAL_ON := --set goscape.account.enabled=true \
		--set goscape.account.publicUrl=https://account.example.test \
		--set goscape.account.cookieDomain=example.test
helm-test-website: ## render the website variants, including the guard rails
	@set -e; \
	T="helm template goscape-test $(HELM_CHART_DIR) -f $(HELM_CHART_DIR)/single-binary-values.yaml"; \
	echo "  website alone"; \
	$$T $(WEBSITE_ON) | grep -q 'public_url: https://www.example.test'; \
	echo "  with the portal: it sends people back, and the cookie covers both"; \
	$$T $(WEBSITE_ON) $(PORTAL_ON) | grep -A1 'origins:' | grep -q 'https://www.example.test'; \
	$$T $(WEBSITE_ON) $(PORTAL_ON) | grep -q 'cookie_domain: example.test'; \
	$$T $(WEBSITE_ON) $(PORTAL_ON) | grep -q 'internal_url: http://127.0.0.1:8081'; \
	echo "  on Management, with a route and a NetworkPolicy rule"; \
	helm template goscape-test $(HELM_CHART_DIR) -f $(HELM_CHART_DIR)/management-values.yaml \
		$(WEBSITE_ON) --set networkPolicy.enabled=true \
		--set gateway.parentRefs[0].name=public --set gateway.routes.website.enabled=true \
		| grep -c '^ *\(- port\|number\|port\|containerPort\): 8084$$' | grep -qx 4; \
	echo "  news are mounted, and a new item does not restart the pod"; \
	one="$$($$T $(WEBSITE_ON) -s templates/statefulset.yaml)"; \
	two="$$($$T $(WEBSITE_ON) --set 'goscape.website.news.2026-12-27-a\.md=# A' -s templates/statefulset.yaml)"; \
	echo "$$one" | grep -q 'mountPath: /etc/goscape-news'; \
	[ "$$one" = "$$two" ] || { echo "    FAIL: a news item changes the pod template"; exit 1; }; \
	$$T $(WEBSITE_ON) --set 'goscape.website.news.2026-12-27-a\.md=# A' -s templates/configmap.yaml | grep -q '2026-12-27-a.md: .# A'; \
	echo "  default render has no website"; \
	if $$T | grep -q 'website'; then echo "    FAIL: the default render mentions the website"; exit 1; fi; \
	echo "  guards: public URL, cookie domain, World mode"; \
	if $$T --set goscape.website.enabled=true >/dev/null 2>&1; then echo "    FAIL: no publicUrl"; exit 1; fi; \
	if $$T $(WEBSITE_ON) $(PORTAL_ON) --set goscape.account.cookieDomain= >/dev/null 2>&1; then echo "    FAIL: no cookieDomain"; exit 1; fi; \
	if helm template goscape-test $(HELM_CHART_DIR) -f $(HELM_CHART_DIR)/world-values.yaml \
		--set goscape.loginServerAddress=mgmt:2004 --set goscape.friendsServerAddress=mgmt:2005 \
		$(WEBSITE_ON) >/dev/null 2>&1; then echo "    FAIL: World mode"; exit 1; fi

# The developer portal is no use without the account portal's login, so the
# chart insists on everything that takes.
helm-test-developer: DEVELOPER_ON := --set goscape.developer.enabled=true \
		--set goscape.developer.publicUrl=https://developers.example.test
helm-test-developer: PORTAL_ON := --set goscape.account.enabled=true \
		--set goscape.account.publicUrl=https://account.example.test \
		--set goscape.account.cookieDomain=example.test
helm-test-developer: ## render the developer portal variants, including the guard rails
	@set -e; \
	T="helm template goscape-test $(HELM_CHART_DIR) -f $(HELM_CHART_DIR)/single-binary-values.yaml"; \
	echo "  alone beside the portal, and with the website: both are named to it"; \
	$$T $(DEVELOPER_ON) $(PORTAL_ON) | grep -A1 'origins:' | grep -q 'https://developers.example.test'; \
	$$T $(DEVELOPER_ON) $(PORTAL_ON) | grep -q 'cookie_domain: example.test'; \
	$$T $(DEVELOPER_ON) $(PORTAL_ON) | grep -q 'public_url: https://developers.example.test'; \
	$$T $(DEVELOPER_ON) $(PORTAL_ON) --set goscape.website.enabled=true --set goscape.website.publicUrl=https://www.example.test \
		| grep -A2 'origins:' | grep -c 'https://\(www\|developers\).example.test' | grep -qx 2; \
	echo "  the hiscores API is offered when its address is given, and not otherwise"; \
	$$T $(DEVELOPER_ON) $(PORTAL_ON) --set goscape.developer.apis.hiscores.url=https://api.example.test \
		| grep -A4 ' apis:' | grep -c 'url: https://api.example.test\|approval: automatic\|per_minute: 600' | grep -qx 3; \
	if $$T $(DEVELOPER_ON) $(PORTAL_ON) | grep -q ' apis:'; then echo "    FAIL: an API without an address"; exit 1; fi; \
	echo "  on Management, with a route and a NetworkPolicy rule"; \
	helm template goscape-test $(HELM_CHART_DIR) -f $(HELM_CHART_DIR)/management-values.yaml \
		$(DEVELOPER_ON) $(PORTAL_ON) --set networkPolicy.enabled=true \
		--set gateway.parentRefs[0].name=public --set gateway.routes.developer.enabled=true \
		| grep -c '^ *\(- port\|number\|port\|containerPort\): 8085$$' | grep -qx 4; \
	echo "  default render has no developer portal"; \
	if $$T | grep -q 'developer'; then echo "    FAIL: the default render mentions the developer portal"; exit 1; fi; \
	echo "  guards: public URL, account portal, cookie domain, World mode"; \
	if $$T $(PORTAL_ON) --set goscape.developer.enabled=true >/dev/null 2>&1; then echo "    FAIL: no publicUrl"; exit 1; fi; \
	if $$T $(DEVELOPER_ON) >/dev/null 2>&1; then echo "    FAIL: no account portal"; exit 1; fi; \
	if $$T $(DEVELOPER_ON) $(PORTAL_ON) --set goscape.account.cookieDomain= >/dev/null 2>&1; then echo "    FAIL: no cookieDomain"; exit 1; fi; \
	if helm template goscape-test $(HELM_CHART_DIR) -f $(HELM_CHART_DIR)/world-values.yaml \
		--set goscape.loginServerAddress=mgmt:2004 --set goscape.friendsServerAddress=mgmt:2005 \
		$(DEVELOPER_ON) >/dev/null 2>&1; then echo "    FAIL: World mode"; exit 1; fi

# What reaches the cluster's gateway: one route for each site and API that runs,
# on the host name it goes by. A route that is refused, or that points at nothing,
# shows only once it is in a cluster, so each way to get one wrong is tried here.
helm-test-routes: EVERYTHING_ON := --set goscape.account.enabled=true \
		--set goscape.account.publicUrl=https://account.example.test --set goscape.account.cookieDomain=example.test \
		--set goscape.website.enabled=true --set goscape.website.publicUrl=https://www.example.test:8443 \
		--set goscape.developer.enabled=true --set goscape.developer.publicUrl=https://developers.example.test/ \
		--set goscape.feed.enabled=true --set goscape.developer.apis.feed.url=https://feed.example.test \
		--set goscape.playerdata.enabled=true --set goscape.developer.apis.playerdata.url=https://players.example.test \
		--set goscape.developer.apis.hiscores.url=https://hiscores.example.test
helm-test-routes: PARENT := --set gateway.parentRefs[0].name=public --set gateway.parentRefs[0].namespace=gateways
helm-test-routes: ## render the Gateway API routes and the game's own Service, including the guard rails
	@set -e; \
	T="helm template goscape-test $(HELM_CHART_DIR) -f $(HELM_CHART_DIR)"; \
	WORLD="$$T/world-values.yaml --set goscape.loginServerAddress=mgmt:2004 --set goscape.friendsServerAddress=mgmt:2005"; \
	ALL="--set gateway.routes.ondemand.hostnames[0]=play.example.test"; \
	for m in ondemand account website developer hiscore feed playerdata; do ALL="$$ALL --set gateway.routes.$$m.enabled=true"; done; \
	echo "  a route for each, on the host name of its address"; \
	routes="$$($$T/single-binary-values.yaml $(EVERYTHING_ON) $(PARENT) $$ALL -s templates/httproutes.yaml)"; \
	echo "$$routes" | grep -c '^kind: HTTPRoute$$' | grep -qx 7; \
	for want in play:8080 account:8081 hiscores:8082 www:8084 developers:8085 feed:8086 players:8087; do \
		echo "$$routes" | grep -A6 "^    - $${want%:*}.example.test$$" | grep -q "port: $${want#*:}$$" || { echo "    FAIL: no route for $$want"; exit 1; }; \
	done; \
	echo "  no limit on how long an answer takes, for the two that need it"; \
	echo "$$routes" | grep -c 'request: 0s' | grep -qx 2; \
	echo "$$routes" | grep -A25 'name: goscape-test-feed$$' | grep -q 'request: 0s'; \
	echo "  a route's own Gateway, host names and filters come before the shared ones"; \
	own="$$($$T/single-binary-values.yaml $(PARENT) --set gateway.routes.hiscore.enabled=true \
		--set 'gateway.routes.hiscore.hostnames={a.example.test,b.example.test}' --set gateway.routes.hiscore.parentRefs[0].name=inside \
		--set gateway.routes.hiscore.filters[0].type=ExtensionRef -s templates/httproutes.yaml)"; \
	echo "$$own" | grep -c 'name: inside\|[ab].example.test\|type: ExtensionRef' | grep -qx 4; \
	if echo "$$own" | grep -q 'name: public'; then echo "    FAIL: the shared Gateway as well"; exit 1; fi; \
	echo "  the gateway's network reaches every module that goes by addresses"; \
	$$T/single-binary-values.yaml $(EVERYTHING_ON) --set 'gateway.trustedProxies={10.42.0.0/16}' -s templates/configmap.yaml \
		| grep -A1 'trusted_proxies:' | grep -c '10.42.0.0/16' | grep -qx 7; \
	echo "  on World, the client alone, with the game's own Service"; \
	$$WORLD $(PARENT) --set gateway.routes.ondemand.enabled=true --set gateway.routes.ondemand.hostnames[0]=w1.example.test \
		--set gameService.enabled=true --set gameService.port=443 \
		| grep -c '^kind: HTTPRoute$$\|type: LoadBalancer\|externalTrafficPolicy: Local\|^      port: 443$$' | grep -qx 4; \
	echo "  default render has none of it"; \
	if $$T/single-binary-values.yaml | grep -q 'HTTPRoute\|trusted_proxies\|LoadBalancer'; then echo "    FAIL: the default render has a route"; exit 1; fi; \
	refused() { why="$$1"; want="$$2"; shift 2; \
		if out="$$("$$@" 2>&1)"; then echo "    FAIL: rendered with $$why"; exit 1; fi; \
		echo "$$out" | grep -q -- "$$want" || { echo "    FAIL: $$why is refused with: $$out"; exit 1; }; }; \
	echo "  guards: no Gateway, no host name, an address with a path, a module that does not run, an unknown one"; \
	refused "no Gateway" "gateway.parentRefs is required" $$T/single-binary-values.yaml --set gateway.routes.hiscore.enabled=true --set gateway.routes.hiscore.hostnames[0]=a.example.test; \
	refused "no host name" "ondemand.hostnames is required" $$T/single-binary-values.yaml $(PARENT) --set gateway.routes.ondemand.enabled=true; \
	refused "a path" "has a path" $$T/single-binary-values.yaml $(PARENT) --set gateway.routes.hiscore.enabled=true --set goscape.developer.apis.hiscores.url=https://example.test/api; \
	for m in account website developer feed playerdata; do \
		refused "a route to $$m, which is off" "does not run $$m" $$T/single-binary-values.yaml $(PARENT) --set gateway.routes.$$m.enabled=true; \
	done; \
	refused "a route to the hiscores of a world" "does not run hiscore" $$WORLD $(PARENT) --set gateway.routes.hiscore.enabled=true; \
	refused "a route to the client on Management" "does not run ondemand" $$T/management-values.yaml $(PARENT) --set gateway.routes.ondemand.enabled=true; \
	refused "the game's Service on Management" "has no world" $$T/management-values.yaml --set gameService.enabled=true; \
	refused "a route to nobody knows what" "hiscores" $$T/single-binary-values.yaml $(PARENT) --set gateway.routes.hiscores.enabled=true; \
	echo "  the origins of web pages reach the hiscores"; \
	$$T/single-binary-values.yaml --set 'goscape.hiscore.corsOrigins={*}' | grep -A8 '^    hiscore:' | grep -A1 'cors_origins:' | grep -q "'\*'"

# The event feed is no use without the developer portal, where software gets the
# right to read it.
helm-test-feed: FEED_ON := --set goscape.feed.enabled=true \
		--set goscape.developer.enabled=true \
		--set goscape.developer.publicUrl=https://developers.example.test \
		--set goscape.account.enabled=true \
		--set goscape.account.publicUrl=https://account.example.test \
		--set goscape.account.cookieDomain=example.test
helm-test-feed: ## render the event feed variants, including the guard rails
	@set -e; \
	T="helm template goscape-test $(HELM_CHART_DIR) -f $(HELM_CHART_DIR)/single-binary-values.yaml"; \
	echo "  the module runs, and is offered beside the hiscores or alone"; \
	$$T $(FEED_ON) | grep -A4 '^    feed:' | grep -c 'enable: true\|http_listen_address: 0.0.0.0\|http_listen_port: 8086' | grep -qx 3; \
	$$T $(FEED_ON) --set goscape.developer.apis.feed.url=https://feed.example.test \
		| grep -A4 ' apis:' | grep -c 'url: https://feed.example.test\|approval: review\|per_minute: 60$$' | grep -qx 3; \
	$$T $(FEED_ON) --set goscape.developer.apis.feed.url=https://feed.example.test --set goscape.developer.apis.hiscores.url=https://api.example.test \
		| grep -A9 ' apis:' | grep -c 'url: https://\(feed\|api\).example.test' | grep -qx 2; \
	echo "  on Management, with a route and a NetworkPolicy rule"; \
	helm template goscape-test $(HELM_CHART_DIR) -f $(HELM_CHART_DIR)/management-values.yaml \
		$(FEED_ON) --set networkPolicy.enabled=true \
		--set gateway.parentRefs[0].name=public --set gateway.routes.feed.enabled=true --set gateway.routes.feed.hostnames[0]=feed.example.test \
		| grep -c '^ *\(- port\|number\|port\|containerPort\): 8086$$' | grep -qx 4; \
	echo "  webhooks only when asked for"; \
	$$T $(FEED_ON) --set goscape.feed.webhooks=true | grep -A7 '^    feed:' | grep -A1 '^      webhooks:' | grep -q '^        enable: true$$'; \
	if $$T $(FEED_ON) | grep -q 'webhooks:'; then echo "    FAIL: webhooks without being asked for"; exit 1; fi; \
	echo "  default render has no feed"; \
	if $$T | grep -q 'feed'; then echo "    FAIL: the default render mentions the event feed"; exit 1; fi; \
	echo "  guard: developer portal"; \
	if $$T --set goscape.feed.enabled=true >/dev/null 2>&1; then echo "    FAIL: no developer portal"; exit 1; fi

# The player data API takes the developer portal too, and the account portal is
# where players say yes.
helm-test-playerdata: PLAYERDATA_ON := --set goscape.playerdata.enabled=true \
		--set goscape.developer.enabled=true \
		--set goscape.developer.publicUrl=https://developers.example.test \
		--set goscape.account.enabled=true \
		--set goscape.account.publicUrl=https://account.example.test \
		--set goscape.account.cookieDomain=example.test
helm-test-playerdata: ## render the player data API variants, including the guard rails
	@set -e; \
	T="helm template goscape-test $(HELM_CHART_DIR) -f $(HELM_CHART_DIR)/single-binary-values.yaml"; \
	echo "  the module runs, and is offered beside the others or alone"; \
	$$T $(PLAYERDATA_ON) --set goscape.node.profile=beta | grep -A5 '^    playerdata:' \
		| grep -c 'enable: true\|http_listen_address: 0.0.0.0\|http_listen_port: 8087\|profile: beta' | grep -qx 4; \
	$$T $(PLAYERDATA_ON) --set goscape.developer.apis.playerdata.url=https://players.example.test \
		| grep -A3 ' apis:' | grep -c 'playerdata:\|url: https://players.example.test\|per_minute: 120$$' | grep -qx 3; \
	$$T $(PLAYERDATA_ON) --set goscape.developer.apis.playerdata.url=https://players.example.test --set goscape.developer.apis.hiscores.url=https://api.example.test \
		| grep -A9 ' apis:' | grep -c 'url: https://\(players\|api\).example.test' | grep -qx 2; \
	echo "  on Management, with a route and a NetworkPolicy rule"; \
	helm template goscape-test $(HELM_CHART_DIR) -f $(HELM_CHART_DIR)/management-values.yaml \
		$(PLAYERDATA_ON) --set networkPolicy.enabled=true \
		--set gateway.parentRefs[0].name=public --set gateway.routes.playerdata.enabled=true --set gateway.routes.playerdata.hostnames[0]=players.example.test \
		| grep -c '^ *\(- port\|number\|port\|containerPort\): 8087$$' | grep -qx 4; \
	echo "  default render has no player data API"; \
	if $$T | grep -q 'playerdata'; then echo "    FAIL: the default render mentions the player data API"; exit 1; fi; \
	echo "  guard: developer portal"; \
	if $$T --set goscape.playerdata.enabled=true >/dev/null 2>&1; then echo "    FAIL: no developer portal"; exit 1; fi

helm-test-stopping: ## a pod gets the time its players' saves may take, and two worlds never overlap
	@set -e; \
	for mode in single-binary management world; do \
		out=$$(helm template goscape-test $(HELM_CHART_DIR) -f $(HELM_CHART_DIR)/$$mode-values.yaml \
			$$([ $$mode = world ] && echo "--set goscape.loginServerAddress=mgmt:2004 --set goscape.friendsServerAddress=mgmt:2005") \
			--set goscape.shutdownSaveTimeout=2m --set goscape.terminationGracePeriodSeconds=150); \
		echo "$$out" | grep -q '^      terminationGracePeriodSeconds: 150$$' || { echo "$$mode: no grace period"; exit 1; }; \
		echo "$$out" | grep -q 'shutdown_save_timeout: 2m$$' || { echo "$$mode: no save timeout"; exit 1; }; \
		if [ $$mode = world ]; then echo "$$out" | grep -q '^    type: Recreate$$' || { echo "a new world may start beside the old one"; exit 1; }; fi; \
	done
	@echo "ok: stopping"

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
	lychee --verbose --config .lychee.toml ./*.md  ./docs/**/*.md  ./production/**/*.md ./cmd/**/*.md ./clients/**/*.md ./tools/**/*.md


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
