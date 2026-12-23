# Define the Go binary and output directory
GO ?= go
OUTPUT_DIR ?= ./bin
PROJECT_NAME ?= gitlab-sync
MAIN_FILE ?= .
DOCKERFILE ?= Containerfile
DOCKER_ENGINE ?= podman
GO_BUILD_FLAGS ?= -buildvcs=true

# Default target
.DEFAULT_GOAL := build

# Versions of the Go tools installed on demand by the targets below.
# Kept as annotated variables so Renovate bumps them (see renovate.json customManagers).
# renovate: datasource=go depName=gotest.tools/gotestsum
gotestsum_version := v1.13.0
# renovate: datasource=go depName=github.com/golangci/golangci-lint/v2
golangci_lint_version := v2.16.0
# renovate: datasource=go depName=golang.org/x/vuln
govulncheck_version := v1.11.0

# Download dependencies
deps:
	@echo "Downloading dependencies..."
	$(GO) mod download

# Build target
build: deps
	@echo "Building the binary..."
	$(GO) build $(GO_BUILD_FLAGS) -o $(OUTPUT_DIR)/$(PROJECT_NAME) $(MAIN_FILE)

# Lint target
lint: deps
	@command -v golangci-lint >/dev/null 2>&1 || { echo "Installing golangci-lint..."; go install github.com/golangci/golangci-lint/v2/cmd/golangci-lint@$(golangci_lint_version); }
	@echo "Running golangci-lint..."
	golangci-lint run ./...

dependency-check:
	@echo "Running dependency-check..."
	dependency-check --nvdApiKey $(NVD_API_KEY) --scan ./ --format ALL --out dependency-check/ --enableExperimental

# Test target
test: deps
	@command -v gotestsum >/dev/null 2>&1 || { echo "Installing gotestsum..."; go install gotest.tools/gotestsum@$(gotestsum_version); }
	@mkdir -p codequality
	gotestsum --junitfile codequality/unit-tests.xml --format-icons octicons -- -coverprofile=codequality/coverage.out -covermode=atomic ./...
	@echo "Running the git tests again with the native git engine..."
	GITLAB_SYNC_TEST_GIT_ENGINE=native $(GO) test -count=1 ./pkg/helpers/
	@echo "Coverage report generated: codequality/coverage.html"

# End-to-end tests: the real binary (built with coverage) against a real GitLab CE, started for
# the run from test/e2e/gitlab/compose.yaml and removed afterwards (cold boot: 2-5 minutes, ~9 GB
# of RAM). Set GITLAB_E2E_URL and GITLAB_E2E_TOKEN to use a throwaway instance you already have.
# The coverage of the binary lands in codequality/e2e-coverage.out.
# E2E_TAGS selects the scenarios by tag (default "~@bug", the scenarios that expose a known bug are
# left out).
COMPOSE ?= docker compose
E2E_COMPOSE := $(COMPOSE) -f test/e2e/gitlab/compose.yaml

e2e: deps
	@command -v gotestsum >/dev/null 2>&1 || { echo "Installing gotestsum..."; go install gotest.tools/gotestsum@$(gotestsum_version); }
	@rm -rf codequality/e2e-cover
	@mkdir -p codequality/e2e-cover
	@set -e; \
	if [ -z "$$GITLAB_E2E_URL" ]; then \
		trap '$(E2E_COMPOSE) down -v >/dev/null 2>&1' EXIT; \
		$(E2E_COMPOSE) up -d --wait --wait-timeout 900 || { $(E2E_COMPOSE) logs --tail=100 gitlab; exit 1; }; \
		export GITLAB_E2E_URL=http://localhost:8181; \
		token=$$(COMPOSE='$(COMPOSE)' test/e2e/gitlab/bootstrap.sh); \
		export GITLAB_E2E_TOKEN="$$token"; \
	fi; \
	: "$${GITLAB_E2E_TOKEN:?must be set, the scenarios would be skipped}"; \
	E2E_COVERDIR=$(CURDIR)/codequality/e2e-cover gotestsum --junitfile codequality/e2e-tests.xml --format testname -- -tags e2e -count=1 -timeout 30m ./test/e2e/...
	$(GO) tool covdata textfmt -i=codequality/e2e-cover -o codequality/e2e-coverage.out
	@echo "End-to-end report: codequality/e2e-tests.xml, coverage: codequality/e2e-coverage.out"

# Git engine benchmarks (test/bench): needs git and git http-backend. BENCH selects the
# benchmarks (default: all), BENCHTIME how long each one runs.
BENCH ?= .
BENCHTIME ?= 3x

bench: deps
	$(GO) test -tags bench -run '^$$' -bench '$(BENCH)' -benchtime $(BENCHTIME) -benchmem ./test/bench/

# Check the invariant proofs, see _proofs/README.md.
proofs: proofs/lean proofs/go

# Check the references to the proofs and the Lean proofs, downloading Lean on first use (Linux x86_64).
proofs/lean:
	_proofs/check.sh refs
	_proofs/tools.sh
	_proofs/check.sh lean

# Run the Go checks of the proofs.
proofs/go: deps
	GO="$(GO)" _proofs/run.sh

# Scan dependencies and stdlib for known vulnerabilities (govulncheck).
vuln: deps
	@command -v govulncheck >/dev/null 2>&1 || { echo "Installing govulncheck..."; go install golang.org/x/vuln/cmd/govulncheck@$(govulncheck_version); }
	govulncheck ./...

# Regenerate the documentation pages derived from the CLI definition (docs/content/docs/cli-reference.md).
# `make test` fails when the committed page is stale.
docs-generate:
	@echo "Regenerating the generated documentation pages..."
	UPDATE_DOCS=1 $(GO) test ./cmd -run '^TestCLIReference$$' -count=1

# Build the documentation site into docs/public (needs the extended Hugo, see CONTRIBUTING.md).
docs: docs-generate
	@command -v hugo >/dev/null 2>&1 || { echo "hugo (extended) is required, see https://gohugo.io/installation/"; exit 1; }
	hugo --source docs --gc --minify

# Serve the documentation site with live reload.
docs-serve:
	@command -v hugo >/dev/null 2>&1 || { echo "hugo (extended) is required, see https://gohugo.io/installation/"; exit 1; }
	hugo server --source docs

# Docker target
package:
	@echo "Building Docker image..."
	$(DOCKER_ENGINE) build -t $(PROJECT_NAME):dev -f $(DOCKERFILE) .

# Local observability stack (Grafana, Prometheus and an OTLP receiver) to try the
# OpenTelemetry metrics, see docs/content/docs/metrics.md.
OTEL_COMPOSE ?= $(DOCKER_ENGINE) compose -f dev/otel/compose.yaml

otel-up:
	$(OTEL_COMPOSE) up -d
	@echo "Grafana: http://localhost:$${GRAFANA_PORT:-3030} | Prometheus: http://localhost:$${PROMETHEUS_PORT:-9091} | OTLP HTTP: http://localhost:$${OTLP_HTTP_PORT:-4318}"
	@echo "export OTEL_EXPORTER_OTLP_ENDPOINT=http://localhost:$${OTLP_HTTP_PORT:-4318}"

otel-down:
	$(OTEL_COMPOSE) down

otel-logs:
	$(OTEL_COMPOSE) logs -f

# Phony targets
.PHONY: deps build lint dependency-check test bench e2e proofs proofs/lean proofs/go vuln docs-generate docs docs-serve package otel-up otel-down otel-logs
