# gotwamp Makefile. Run `make help` for the list of targets.

GO      ?= go
GOBIN   ?= $(shell $(GO) env GOPATH)/bin
BIN_DIR ?= bin
# RACE is the race detector flag of the test targets. Empty it (make test
# RACE=) on a platform without the race detector; CI never tests without it.
RACE    ?= -race
export PATH := $(GOBIN):$(PATH)

VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
COMMIT  ?= $(shell git rev-parse --short HEAD 2>/dev/null || echo unknown)
LDFLAGS := -s -w -X main.version=$(VERSION) -X main.commit=$(COMMIT)

COMMANDS := gotwampd gotwamp
# Build tags of the test suites that a plain build does not compile.
TEST_TAGS := integration,interop,soak,load,compat
GEN_DIR  := internal/api/gen
# Go sources checked by gofumpt (generated code is excluded).
# The worktrees of coding agents hold copies of both.
GO_FILES = $(shell find . -name '*.go' -not -path './.git/*' -not -path './.claude/worktrees/*' -not -path './$(GEN_DIR)/*')

# Tool versions installed by `make tools`.
BUF_VERSION                ?= v1.73.0
PROTOC_GEN_GO_VERSION      ?= v1.36.12
PROTOC_GEN_GO_GRPC_VERSION ?= v1.6.2
GOFUMPT_VERSION            ?= v0.12.0
GOLANGCI_LINT_VERSION      ?= v2.14.0
GOVULNCHECK_VERSION        ?= v1.8.0
DECLSCOPE_VERSION          ?= v0.28.0
# benchstat has no releases: the commit of golang.org/x/perf.
BENCHSTAT_VERSION          ?= v0.0.0-20261209194708-331cfee220ce

# The docker compose staging (deploy/staging, docs/ops/staging.md).
STAGING      := docker compose -f deploy/staging/docker-compose.yml
STAGING_PING := $(STAGING) exec -T sender gotwamp ping -q -c 50 -i 20ms

.DEFAULT_GOAL := build

.PHONY: help
help: ## Show this help
	@awk 'BEGIN {FS = ":.*## "} /^[a-zA-Z_-]+:.*## / {printf "  %-18s %s\n", $$1, $$2}' $(MAKEFILE_LIST)

.PHONY: build
build: ## Build all packages and the binaries into bin/
	CGO_ENABLED=0 $(GO) build ./...
	@mkdir -p $(BIN_DIR)
	$(foreach c,$(COMMANDS),CGO_ENABLED=0 $(GO) build -trimpath -ldflags '$(LDFLAGS)' -o $(BIN_DIR)/$(c) ./cmd/$(c) &&) true

.PHONY: demo
demo: build ## Compare DSCP classes and check for loss on loopback (no root, needs jq)
	deploy/demo.sh "$(BIN_DIR)"

.PHONY: test
test: ## Run the tests with the race detector
	CGO_ENABLED=1 $(GO) test $(RACE) ./...

# The tests that -short leaves out are those whose cost is the size of their
# data or a wait in real time; CI runs them for every pull request.
.PHONY: test-quick
test-quick: ## Run the tests without the slow ones (go test -short): what to run while you work
	CGO_ENABLED=1 $(GO) test $(RACE) -short ./...

# Soak test (test/soak): SOAK_SESSIONS sessions at SOAK_PPS packets per second
# for SOAK_DURATION. The 24-hour run and the flags for SOAK_ARGS are in
# docs/ops/performance.md.
SOAK_SESSIONS ?= 20
SOAK_PPS      ?= 10
SOAK_DURATION ?= 60s
SOAK_ARGS     ?=

.PHONY: soak
soak: ## Run the soak test: sessions, exporters and a loopback reflector in one process, checked for leaks
	CGO_ENABLED=0 $(GO) test -tags soak -count=1 -timeout 0 -v ./test/soak/ \
		-args -soak.sessions=$(SOAK_SESSIONS) -soak.pps=$(SOAK_PPS) -soak.duration=$(SOAK_DURATION) $(SOAK_ARGS)

# Load test of the reflector (test/load, SPEC NFR-03): TWAMP Light by default,
# TWAMP Full with LOAD_RUN=TestLoadFull, whose sessions LOAD_SECURITY makes
# unauthenticated, authenticated or encrypted. LOAD_READ_BUFFER is the SO_RCVBUF
# it asks for in octets, 0 what gotwampd uses; raise
# net.core.rmem_max first (docs/ops/performance.md).
LOAD_RUN         ?= TestLoadLight
LOAD_SECURITY    ?= unauthenticated
LOAD_PPS         ?= 10000
LOAD_DURATION    ?= 60s
LOAD_FLOWS       ?= 10
LOAD_READ_BUFFER ?= 0
LOAD_ARGS        ?=

.PHONY: load
load: ## Run the reflector load test: 10,000 pps over loopback for 60 seconds, every loss accounted for
	CGO_ENABLED=0 $(GO) test -tags load -count=1 -timeout 0 -v -run '^$(LOAD_RUN)$$' ./test/load/ \
		-args -load.security=$(LOAD_SECURITY) -load.pps=$(LOAD_PPS) -load.duration=$(LOAD_DURATION) -load.flows=$(LOAD_FLOWS) \
		-load.read-buffer=$(LOAD_READ_BUFFER) $(LOAD_ARGS)

.PHONY: test-component
test-component: ## Run the netns + netem component tests (needs sudo)
	CGO_ENABLED=1 $(GO) test $(RACE) -tags integration -exec sudo -count=1 ./test/component/...

.PHONY: test-component-ci
test-component-ci: ## Run the component tests as CI does: verbose, a missing tool or privilege fails, without the accuracy measurement
	CGO_ENABLED=1 $(GO) test $(RACE) -tags integration -exec sudo -count=1 -v -skip '^TestAccuracy' ./test/component/... \
		-args -component.strict

# Accuracy measurement (docs/ops/accuracy.md). The report goes to
# ACCURACY_OUT.json and ACCURACY_OUT.md. Without the race detector, which
# slows the user-space timestamps.
ACCURACY_OUT   ?= $(BIN_DIR)/accuracy
ACCURACY_COUNT ?= 1000

.PHONY: accuracy
accuracy: ## Measure the RTT error over veth and veth + netem (needs sudo); report in ACCURACY_OUT.json and .md
	@mkdir -p $(dir $(ACCURACY_OUT))
	CGO_ENABLED=0 $(GO) test -tags integration -exec sudo -count=1 -v -run '^TestAccuracy' ./test/component/... \
		-args -component.strict -component.accuracy-count=$(ACCURACY_COUNT) -component.accuracy-out=$(abspath $(ACCURACY_OUT))

# How long make fuzz fuzzes each target.
FUZZTIME ?= 1m

.PHONY: fuzz
fuzz: ## Fuzz every Fuzz* target in turn for FUZZTIME each (nightly in CI: 10m)
	GO="$(GO)" .github/scripts/fuzz.sh all $(FUZZTIME)

# perfSONAR testpoint for make interop (test/interop/perfsonar/compose.yaml).
INTEROP_COMPOSE := docker compose -f test/interop/perfsonar/compose.yaml

.PHONY: interop
interop: ## Run the perfSONAR interop tests in Docker (INTEROP_CLI=1: also the CLI script; INTEROP_KEEP=1: keep the container)
	$(INTEROP_COMPOSE) up -d --wait
	@rc=0; \
	CGO_ENABLED=1 $(GO) test $(RACE) -tags interop -count=1 -v ./test/interop/perfsonar/... || rc=$$?; \
	if [ -n "$(INTEROP_CLI)" ]; then test/interop/perfsonar/run.sh || rc=$$?; fi; \
	if [ -z "$(INTEROP_KEEP)" ]; then $(INTEROP_COMPOSE) down; fi; \
	exit $$rc

# INTEROP_SKIP_BUILD=1: the images of the peers exist already, as in CI, which
# keeps them between runs (.github/workflows/interop.yml).

# Image of getCUJO/twamp-light that make interop-twamplight builds.
TWAMPLIGHT_IMAGE ?= gotwamp-interop-twamplight

.PHONY: interop-twamplight
interop-twamplight: ## Run the getCUJO/twamp-light interop tests in Docker (TWAMPLIGHT_BIN=DIR: without Docker, its binaries are in DIR)
ifeq ($(TWAMPLIGHT_BIN)$(INTEROP_SKIP_BUILD),)
	docker build -t $(TWAMPLIGHT_IMAGE) test/interop/twamplight
endif
	TWAMPLIGHT_BIN='$(abspath $(TWAMPLIGHT_BIN))' TWAMPLIGHT_IMAGE='$(TWAMPLIGHT_IMAGE)' \
		CGO_ENABLED=1 $(GO) test $(RACE) -tags interop -count=1 -v ./test/interop/twamplight/...

# Image of nokia/twampy that make interop-twampy builds.
TWAMPY_IMAGE ?= gotwamp-interop-twampy

.PHONY: interop-twampy
interop-twampy: ## Run the nokia/twampy interop tests in Docker (TWAMPY_DIR=DIR: without Docker, fetch.sh put its source into DIR)
ifeq ($(TWAMPY_DIR)$(INTEROP_SKIP_BUILD),)
	docker build -t $(TWAMPY_IMAGE) test/interop/twampy
endif
	TWAMPY_DIR='$(abspath $(TWAMPY_DIR))' TWAMPY_IMAGE='$(TWAMPY_IMAGE)' \
		CGO_ENABLED=1 $(GO) test $(RACE) -tags interop -count=1 -v ./test/interop/twampy/...

# Image of emirica/twamp-protocol that make interop-emirica builds.
EMIRICA_IMAGE ?= gotwamp-interop-emirica

.PHONY: interop-emirica
interop-emirica: ## Run the emirica/twamp-protocol interop tests in Docker (EMIRICA_BIN=DIR: without Docker, its binaries are in DIR)
ifeq ($(EMIRICA_BIN)$(INTEROP_SKIP_BUILD),)
	docker build -t $(EMIRICA_IMAGE) test/interop/emirica
endif
	EMIRICA_BIN='$(abspath $(EMIRICA_BIN))' EMIRICA_IMAGE='$(EMIRICA_IMAGE)' \
		CGO_ENABLED=1 $(GO) test $(RACE) -tags interop -count=1 -v ./test/interop/emirica/...

# Images of the STAMP peers that make interop-stamp builds.
STAMP_SUITE_IMAGE ?= gotwamp-interop-stamp-suite
TEAPARTY_IMAGE ?= gotwamp-interop-teaparty

.PHONY: interop-stamp
interop-stamp: ## Run the STAMP interop tests with stamp-suite and teaparty in Docker (STAMP_BIN=DIR: without Docker, their binaries are in DIR)
ifeq ($(STAMP_BIN)$(INTEROP_SKIP_BUILD),)
	docker build -t $(STAMP_SUITE_IMAGE) test/interop/stamp/stampsuite
	docker build -t $(TEAPARTY_IMAGE) test/interop/stamp/teaparty
endif
	STAMP_BIN='$(abspath $(STAMP_BIN))' STAMP_SUITE_IMAGE='$(STAMP_SUITE_IMAGE)' TEAPARTY_IMAGE='$(TEAPARTY_IMAGE)' \
		CGO_ENABLED=1 $(GO) test $(RACE) -tags interop -count=1 -v ./test/interop/stamp/...

.PHONY: cover
cover: ## Run the tests with coverage, print it and fail below the limits of PLAN §9
	CGO_ENABLED=1 $(GO) test $(RACE) -coverprofile=coverage.out ./...
	.github/scripts/coverage.sh coverage.out

# -count=1: some tests build and run the binaries, and go test does not see
# that a change of those outdates a cached result.
.PHONY: cover-json
cover-json: ## Run make cover as CI does: uncached, with the events of go test -json, for .github/scripts/go-test-json.sh
	CGO_ENABLED=1 $(GO) test $(RACE) -count=1 -json -coverprofile=coverage.out ./...
	.github/scripts/coverage.sh coverage.out

# Kernels that make test-kernels boots, by the version of an Ubuntu kernel;
# empty for those that test/kernels/run.sh names.
KERNELS ?=

# BASE is the commit, branch or tag that make test-compat and make
# bench-compare compare this tree with; empty: where the branch left
# origin/main.
BASE ?=

# The binaries of BASE with and against those of this tree: an older CLI with
# this gotwampd and the reverse, an older sender against this reflector and the
# reverse, and the configurations, outputs and metrics of BASE
# (test/compat/README.md). No root, no Docker; a few seconds after the builds.
.PHONY: test-compat
test-compat: ## Run the binaries of BASE with and against those of this tree (compatibility of the API, the wire, the configuration and the outputs)
	test/compat/build-base.sh $(BIN_DIR)/compat-base $(BASE)
	CGO_ENABLED=0 $(GO) test -tags compat -count=1 -v ./test/compat/ -args -compat.base=$(abspath $(BIN_DIR)/compat-base)

# Benchmarks of this tree against those of BASE, run in turns on this machine.
# The variables of .github/scripts/bench-compare.sh choose the packages, the
# benchmarks and how long they run. The results are in bench/.

.PHONY: bench-compare
bench-compare: ## Compare the benchmarks with those of BASE; fails when one allocates more often (needs benchstat: make tools-bench)
	GO="$(GO)" .github/scripts/bench-compare.sh $(BASE)

.PHONY: test-kernels
test-kernels: ## Run the socket tests on older and newer kernels in QEMU (test/kernels/README.md; no root)
	test/kernels/run.sh $(KERNELS)

.PHONY: lint
lint: lint-fmt lint-vet lint-golangci lint-declscope lint-proto lint-actions lint-licenses ## Run every linter

.PHONY: lint-fmt
lint-fmt: ## Check gofumpt formatting
	@out="$$(gofumpt -l $(GO_FILES))"; \
	if [ -n "$$out" ]; then echo "gofumpt: files need formatting:"; echo "$$out"; exit 1; fi

.PHONY: lint-vet
lint-vet: ## Run go vet, also on the files behind the test build tags
	$(GO) vet ./...
	$(GO) vet -tags $(TEST_TAGS) ./...

.PHONY: lint-golangci
lint-golangci: ## Run golangci-lint, also on the files behind the test build tags
	golangci-lint run ./...
	golangci-lint run --build-tags $(TEST_TAGS) ./...

.PHONY: lint-declscope
lint-declscope: ## Run declscope shrink, then the declscope analyzer
	declscope shrink ./...
	declscope ./...
	GOFLAGS=-tags=$(TEST_TAGS) declscope ./...

.PHONY: lint-proto
lint-proto: ## Run buf lint and check buf formatting
	buf lint
	buf format --diff --exit-code

.PHONY: lint-actions
lint-actions: ## Check that the workflows pin every action by the SHA of a commit and keep no token after a checkout
	.github/scripts/actions-pinned.sh
	.github/scripts/checkout-credentials.sh

.PHONY: lint-licenses
lint-licenses: ## Check that THIRD_PARTY_LICENSES has the licenses of what is linked (make licenses writes it)
	@GO="$(GO)" .github/scripts/third-party-licenses.sh | diff -q THIRD_PARTY_LICENSES - >/dev/null || \
		{ echo "THIRD_PARTY_LICENSES is not up to date: run make licenses"; exit 1; }

.PHONY: licenses
licenses: ## Write the licenses of the linked modules to THIRD_PARTY_LICENSES
	GO="$(GO)" .github/scripts/third-party-licenses.sh >THIRD_PARTY_LICENSES.new
	mv THIRD_PARTY_LICENSES.new THIRD_PARTY_LICENSES

.PHONY: test-scripts
test-scripts: ## Test the scripts that guard CI and the release (.github/scripts/test.sh; needs jq)
	.github/scripts/test.sh

.PHONY: proto
proto: ## Generate Go code from api/proto into internal/api/gen
	buf generate

.PHONY: proto-breaking
proto-breaking: ## Check the API for breaking changes against main (AGAINST=<buf input>)
	buf breaking --against '$(or $(AGAINST),.git#branch=main)'

.PHONY: vuln
vuln: ## Run govulncheck
	govulncheck ./...

.PHONY: fmt
fmt: ## Format Go and proto sources
	gofumpt -w $(GO_FILES)
	buf format --write

.PHONY: docker
docker: ## Build the container image from deploy/docker/Dockerfile (IMAGE=name:tag)
	docker build -f deploy/docker/Dockerfile --build-arg VERSION=$(VERSION) --build-arg COMMIT=$(COMMIT) \
		-t $(or $(IMAGE),gotwamp:$(VERSION)) .

.PHONY: staging-up
staging-up: ## Start the docker compose staging (sender + 3 reflectors; PROFILES="observability perfsonar" adds those)
	$(STAGING) build --pull
	$(STAGING) $(foreach p,$(PROFILES),--profile $(p)) up -d --wait

.PHONY: staging-down
staging-down: ## Stop the staging and remove its containers, network and volumes
	$(STAGING) --profile observability --profile perfsonar down -v --remove-orphans

.PHONY: staging-status
staging-status: ## Show the staging containers and the sender's gotwampd status and sessions
	$(STAGING) ps
	$(STAGING) exec -T sender gotwamp status
	$(STAGING) exec -T sender gotwamp session list

.PHONY: staging-ping
staging-ping: ## Ping every staging reflector from the sender: Full and Light, IPv4 and IPv6, encrypted, STAMP
	$(STAGING_PING) reflector1 -4
	$(STAGING_PING) reflector1 -6 --light
	$(STAGING_PING) reflector2 -4 --security encrypted --key-id staging
	$(STAGING_PING) reflector2 -6 --light
	$(STAGING_PING) reflector3 -6 --isc --symmetrical --reflect-octets 0xbeef --padding-to-reflect 16 -s 64
	$(STAGING_PING) reflector3 -4 --light --stamp --ssid 7

.PHONY: staging-netem
staging-netem: ## Impair a staging container: make staging-netem ARGS="reflector2 delay 10ms 2ms" (see deploy/staging/netem.sh)
	deploy/staging/netem.sh $(or $(ARGS),all show)

.PHONY: staging-scenarios
staging-scenarios: ## Run the netem scenarios against the running staging (needs jq)
	deploy/staging/scenarios/all.sh

.PHONY: release-snapshot
release-snapshot: ## Build the release artifacts into dist/ with goreleaser, without publishing (skipped without goreleaser)
	@if command -v goreleaser >/dev/null 2>&1; then \
		goreleaser release --snapshot --clean; \
	else \
		echo "goreleaser not found: skipping release-snapshot (https://goreleaser.com/install/)"; \
	fi

.PHONY: clean
clean: ## Remove build and coverage artifacts
	rm -rf $(BIN_DIR) dist bench coverage.out coverage.html

.PHONY: tools
tools: tools-vuln ## Install the development tools into GOBIN
	$(GO) install github.com/bufbuild/buf/cmd/buf@$(BUF_VERSION)
	$(GO) install google.golang.org/protobuf/cmd/protoc-gen-go@$(PROTOC_GEN_GO_VERSION)
	$(GO) install google.golang.org/grpc/cmd/protoc-gen-go-grpc@$(PROTOC_GEN_GO_GRPC_VERSION)
	$(GO) install mvdan.cc/gofumpt@$(GOFUMPT_VERSION)
	$(GO) install github.com/golangci/golangci-lint/v2/cmd/golangci-lint@$(GOLANGCI_LINT_VERSION)
	$(GO) install github.com/mpyw/declscope/cmd/declscope@$(DECLSCOPE_VERSION)

.PHONY: tools-bench
tools-bench: ## Install benchstat alone into GOBIN
	$(GO) install golang.org/x/perf/cmd/benchstat@$(BENCHSTAT_VERSION)

.PHONY: tools-vuln
tools-vuln: ## Install govulncheck alone into GOBIN
	$(GO) install golang.org/x/vuln/cmd/govulncheck@$(GOVULNCHECK_VERSION)
