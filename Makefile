# Piko Makefile
#
# This Makefile provides a unified interface for common development tasks.
# Run `make help` to see available targets.

.DEFAULT_GOAL := help

# Directories
HACK_DIR := ./hack
BIN_DIR := ./bin

# FUZZ_PR_PACKAGES selects the packages checked by fuzz-pr.
FUZZ_PR_PACKAGES ?= internal/midend/midend_test internal/generator/generator_helpers \
	internal/registry/registry_dto internal/render/render_adapters internal/daemon/daemon_adapters \
	internal/generator/generator_adapters internal/premailer internal/render/render_domain \
	internal/search/search_domain

# Go settings
GO ?= go
GOFLAGS ?=

##@ General

.PHONY: help
help: ## Show this help
	@awk 'BEGIN {FS = ":.*##"; printf "\nUsage:\n  make \033[36m<target>\033[0m\n"} \
		/^[a-zA-Z_0-9-]+:.*?##/ { printf "  \033[36m%-25s\033[0m %s\n", $$1, $$2 } \
		/^##@/ { printf "\n\033[1m%s\033[0m\n", substr($$0, 5) }' $(MAKEFILE_LIST)

##@ Build

.PHONY: build-cli
build-cli: ## Build CLI binary for current platform
	@$(HACK_DIR)/cli/build.sh current $(BIN_DIR)/piko

.PHONY: build-cli-all
build-cli-all: ## Build CLI binaries for all platforms
	@$(HACK_DIR)/cli/build.sh all $(BIN_DIR)/cli

.PHONY: build-lsp
build-lsp: ## Build LSP binary for current platform
	@$(HACK_DIR)/lsp/build.sh current $(BIN_DIR)/lsp

.PHONY: build-lsp-all
build-lsp-all: ## Build LSP binaries for all platforms
	@$(HACK_DIR)/lsp/build.sh all $(BIN_DIR)/lsp

.PHONY: build-wasm
build-wasm: ## Build, optimise, and compress WASM binary
	@$(HACK_DIR)/wasm/build.sh build

.PHONY: build-wasm-clean
build-wasm-clean: ## Clean WASM build artefacts
	@$(HACK_DIR)/wasm/build.sh clean

.PHONY: install-cli
install-cli: ## Build and install CLI binary to PATH
	@$(HACK_DIR)/cli/install.sh

##@ Test

.PHONY: test
test: ## Run Go unit tests (quick, quiet output)
	@$(HACK_DIR)/test/test.sh quick

.PHONY: test-sum
test-sum: ## Run Go unit tests with gotestsum (better output)
	@$(HACK_DIR)/test/test.sh sum

.PHONY: test-go
test-go: ## Run all Go tests
	@$(HACK_DIR)/test/test.sh go

.PHONY: test-integration
test-integration: ## Run all Go tests including integration
	@$(HACK_DIR)/test/test.sh integration

.PHONY: linkguard
linkguard: ## Check what a web-only server links and costs at start-up (tests/linkguard)
	@cd tests/linkguard && GOWORK=off go test -count=1 ./...

.PHONY: linkguard-update
linkguard-update: ## Rewrite tests/linkguard/budget.json for the Go toolchain in use
	@cd tests/linkguard && GOWORK=off go test -count=1 -run TestWebOnly_StartupBudget ./... -update

.PHONY: test-frontend
test-frontend: ## Run frontend/core vitest tests
	@$(HACK_DIR)/test/test.sh frontend

.PHONY: test-vscode
test-vscode: ## Run VSCode plugin vitest tests
	@$(HACK_DIR)/test/test.sh vscode

.PHONY: test-idea
test-idea: ## Run IntelliJ plugin gradle tests
	@$(HACK_DIR)/test/test.sh idea

.PHONY: test-all
test-all: ## Run ALL tests - the "is everything OK" check
	@$(HACK_DIR)/test/test.sh all

.PHONY: test-coverage-total
test-coverage-total: ## Show whole-project coverage percentage (quick)
	@$(HACK_DIR)/test/test.sh coverage-total

.PHONY: test-coverage-total-full
test-coverage-total-full: ## Show coverage with integration tests (slow)
	@$(HACK_DIR)/test/test.sh coverage-total-full

.PHONY: test-coverage-internal-total
test-coverage-internal-total: ## Show internal/ packages coverage percentage (quick)
	@$(HACK_DIR)/test/test.sh coverage-internal-total

.PHONY: test-update-badges
test-update-badges: ## Update README.md coverage badges
	@$(HACK_DIR)/test/test.sh update-badges

.PHONY: test-coverage
test-coverage: ## Generate coverage for a package (PKG=internal/ast)
	@$(HACK_DIR)/test/coverage.sh $(PKG)

.PHONY: test-coverage-report
test-coverage-report: ## Generate full coverage report
	@$(HACK_DIR)/test/coverage-report.sh

.PHONY: bench-orchestrator
bench-orchestrator: ## Record an orchestrator benchmark baseline (BENCH_COUNT, BENCH_FILTER)
	@$(HACK_DIR)/bench/orchestrator.sh baseline

.PHONY: bench-orchestrator-compare
bench-orchestrator-compare: ## Compare orchestrator benchmarks (BASE=origin/master HEAD=.)
	@$(HACK_DIR)/bench/orchestrator.sh compare $(or $(BASE),origin/master) $(or $(HEAD),.)

.PHONY: bench-orchestrator-profile
bench-orchestrator-profile: ## Profile one orchestrator benchmark (BENCH=regex PKG=package)
	@$(HACK_DIR)/bench/orchestrator.sh profile '$(BENCH)' $(PKG)

.PHONY: bench-orchestrator-escape
bench-orchestrator-escape: ## Report heap escapes in the orchestrator hot path
	@$(HACK_DIR)/bench/orchestrator.sh escape

.PHONY: bench-orchestrator-gate
bench-orchestrator-gate: ## Fail on a regression in an orchestrator comparison (CSV=benchstat.csv, default: last compare)
	@$(HACK_DIR)/bench/orchestrator.sh gate $(CSV)

.PHONY: bench-lsp
bench-lsp: ## Record a pikopls benchmark (PIKOPLS selects a prebuilt binary)
	@$(HACK_DIR)/bench/lsp.sh baseline $(PIKOPLS)

.PHONY: bench-lsp-compare
bench-lsp-compare: ## Compare two result files or pikopls binaries (BASE and HEAD)
	@$(HACK_DIR)/bench/lsp.sh compare $(BASE) $(HEAD)

.PHONY: bench-lsp-smoke
bench-lsp-smoke: ## Run short editor sessions on the small and medium projects
	@$(HACK_DIR)/bench/lsp.sh smoke $(PIKOPLS)

.PHONY: bench-lsp-profile
bench-lsp-profile: ## Profile a session (SESSION=typing_burst, PROJECT=medium)
	@$(HACK_DIR)/bench/lsp.sh profile $(or $(SESSION),typing_burst) $(or $(PROJECT),medium) $(PIKOPLS)

.PHONY: bench-lsp-soak
bench-lsp-soak: ## Measure RSS growth during edits (LSP_BENCH_SOAK_DURATION=30m)
	@$(HACK_DIR)/bench/lsp.sh soak $(PIKOPLS)

.PHONY: bench-lsp-bounded
bench-lsp-bounded: ## Compare memory use with and without GOMEMLIMIT (LIMIT=256MiB)
	@$(HACK_DIR)/bench/lsp.sh bounded $(or $(LIMIT),256MiB) $(PIKOPLS)

.PHONY: soak-orchestrator
soak-orchestrator: ## Soak the orchestrator under steady load (SOAK_DURATION=5m per store)
	@PIKO_ORCHESTRATOR_SOAK=1 PIKO_ORCHESTRATOR_SOAK_DURATION=$(or $(SOAK_DURATION),5m) \
		$(HACK_DIR)/test/run-capped.sh $(or $(CAP),8G) go test -count=1 -run '^TestSoak$$' -timeout 60m -v ./internal/orchestrator/orchestrator_test_bench/

.PHONY: test-integration-suite
test-integration-suite: ## Run one integration suite under -race and a memory cap (SUITE=orchestrator_pipeline CAP=8G)
	@cd tests/integration/$(SUITE) && ../../../hack/test/run-capped.sh $(or $(CAP),8G) go test -race -count=1 -tags integration ./...

.PHONY: test-goldens
test-goldens: ## Check golden files. Set SUITES to select suites
	@$(HACK_DIR)/test/goldens.sh $(SUITES)

.PHONY: budget-generation
budget-generation: ## Check generator allocations and SVG reads against the baseline
	@$(HACK_DIR)/test/generation-budget.sh check

.PHONY: budget-generation-record
budget-generation-record: ## Record the generation budget baseline on this machine
	@$(HACK_DIR)/test/generation-budget.sh record

.PHONY: fuzz-list
fuzz-list: ## List every native Go fuzz target
	@$(HACK_DIR)/fuzz/native.sh list

.PHONY: fuzz-seeds
fuzz-seeds: ## Run fuzz seed corpora. Set PACKAGES to select packages
	@$(HACK_DIR)/fuzz/native.sh seeds $(PACKAGES)

.PHONY: fuzz-live
fuzz-live: ## Fuzz targets under a memory cap. Set PACKAGES and FUZZ_TIME
	@$(HACK_DIR)/fuzz/native.sh live $(PACKAGES)

.PHONY: fuzz-pr
fuzz-pr: ## Fuzz the pull-request targets for 30 seconds each by default
	@FUZZ_TIME=$(or $(FUZZ_TIME),30s) FUZZ_SKIP_SLOW=1 $(HACK_DIR)/fuzz/native.sh live $(FUZZ_PR_PACKAGES)

.PHONY: test-integration-lane
test-integration-lane: ## Run the integration lane. Filter with INTEGRATION_MODULES
	@$(HACK_DIR)/test/integration-lane.sh $(INTEGRATION_MODULES)

.PHONY: alloc-budgets
alloc-budgets: ## Check hot-path allocation budgets (no race detector)
	@go test -count=1 -run 'AllocBudget' ./internal/... ./wdk/...

.PHONY: test-profile
test-profile: ## Profile a package (PKG=internal/ast)
	@$(HACK_DIR)/test/profile.sh $(PKG)

##@ Lint

.PHONY: lint
lint: lint-go lint-scripts lint-licences ## Run all linters

.PHONY: lint-go
lint-go: ## Lint all Go code (all workspace modules)
	@$(HACK_DIR)/lint/go.sh

.PHONY: lint-go-all
lint-go-all: ## Lint all Go code including build-constrained modules
	@$(HACK_DIR)/lint/go.sh --all

.PHONY: lint-scripts
lint-scripts: ## Lint bash scripts with shellcheck
	@$(HACK_DIR)/lint/scripts.sh

.PHONY: lint-licences
lint-licences: ## Check dependency licences for Apache-2.0 compatibility
	@$(HACK_DIR)/lint/licences.sh

##@ Go

.PHONY: go-mod-tidy
go-mod-tidy: ## Tidy all go.mod files
	@$(HACK_DIR)/go/mod-tidy.sh

.PHONY: go-mod-tidy-all
go-mod-tidy-all: ## Tidy all go.mod files including testdata
	@$(HACK_DIR)/go/mod-tidy.sh --all

.PHONY: go-mod-upgrade
go-mod-upgrade: ## Upgrade all direct dependencies across all go.mod files
	@$(HACK_DIR)/go/mod-upgrade.sh

.PHONY: go-mod-upgrade-dry
go-mod-upgrade-dry: ## Report available dependency upgrades without applying them
	@$(HACK_DIR)/go/mod-upgrade.sh --dry-run

.PHONY: go-mod-major
go-mod-major: ## List available major version upgrades across all go.mod files
	@$(HACK_DIR)/go/mod-major.sh

.PHONY: go-mod-drop
go-mod-drop: ## Remove MODULE from every go.mod and go.sum (DRY_RUN=1 to preview)
	@test -n "$(MODULE)" || { echo "usage: make go-mod-drop MODULE=<module path> [DRY_RUN=1]"; exit 1; }
	@$(HACK_DIR)/go/drop-dependency.sh $(if $(DRY_RUN),--dry-run) $(MODULE)

.PHONY: go-mod-verify
go-mod-verify: ## Verify go.mod files are tidy
	@$(HACK_DIR)/go/mod-verify.sh

.PHONY: go-mod-verify-all
go-mod-verify-all: ## Verify go.mod files are tidy including testdata
	@$(HACK_DIR)/go/mod-verify.sh --all

.PHONY: go-packages-list
go-packages-list: ## List all Go packages (excludes generated/test-only)
	@$(HACK_DIR)/go/packages.sh

##@ Verify

.PHONY: verify-all
verify-all: ## Run all verification checks
	@$(HACK_DIR)/verify/all.sh

.PHONY: verify-generated
verify-generated: ## Check generated files, the frontend bundle and golden tests
	@$(HACK_DIR)/verify/generated.sh

.PHONY: verify-generated-fast
verify-generated-fast: ## Check generated files and schema compatibility
	@$(HACK_DIR)/verify/generated.sh --fast

.PHONY: verify-schema-compat
verify-schema-compat: ## Check for breaking Periwinkle schema changes
	@$(HACK_DIR)/verify/schema-compat.sh

.PHONY: verify-frontend-bundle
verify-frontend-bundle: ## Check the embedded bundle against a fresh frontend build
	@$(HACK_DIR)/verify/frontend-bundle.sh

##@ Analysis

.PHONY: cloc
CLOC_OPTS := --vcs=git --quiet --exclude-dir=testdata,examples --not-match-d='_pwk$$'

cloc: ## Count lines of code
	@echo "=== Source ==="
	@cloc $(CLOC_OPTS) --fmt=2 --not-match-f='(_test\.go|\.spec\.\w+|\.test\.\w+)$$' .
	@echo ""
	@echo "=== Tests ==="
	@cloc $(CLOC_OPTS) --fmt=2 --match-f='(_test\.go|\.spec\.\w+|\.test\.\w+)$$' .
	@echo ""
	@echo "=== Source % ==="
	@cloc $(CLOC_OPTS) --not-match-f='(_test\.go|\.spec\.\w+|\.test\.\w+)$$' --percent .
	@echo ""
	@echo "=== Tests % ==="
	@cloc $(CLOC_OPTS) --match-f='(_test\.go|\.spec\.\w+|\.test\.\w+)$$' --percent .

##@ Tools

.PHONY: tools-download
tools-download: ## Download protoc and the pinned Periwinkle CLI
	@$(HACK_DIR)/tools/download.sh

.PHONY: tools-protoc
tools-protoc: ## Download protoc (Protocol Buffers compiler)
	@$(HACK_DIR)/tools/protoc.sh

##@ Generate

.PHONY: generate-all
generate-all: ## Run all code generators
	@$(HACK_DIR)/generate/all.sh

.PHONY: generate-dal
generate-dal: ## Generate Go code from SQL using generate_dal
	@$(HACK_DIR)/generate/dal.sh

.PHONY: generate-dal-validate
generate-dal-validate: ## Validate generated DAL code is up to date
	@$(HACK_DIR)/generate/dal.sh --validate

.PHONY: generate-periwinkle
generate-periwinkle: ## Generate Go code from Periwinkle schemas
	@$(HACK_DIR)/generate/periwinkle.sh

.PHONY: generate-periwinkle-check
generate-periwinkle-check: ## Check Go code generated from Periwinkle schemas is up to date
	@$(HACK_DIR)/generate/periwinkle.sh --check

.PHONY: generate-protoc
generate-protoc: ## Generate Go code from Protocol Buffers
	@$(HACK_DIR)/generate/protoc.sh

.PHONY: generate-qt
generate-qt: ## Generate Go code from quicktemplate files
	@$(HACK_DIR)/generate/qt.sh

.PHONY: generate-interp-piko-symbols
generate-interp-piko-symbols: ## Generate bytecode interpreter piko runtime symbol tables
	@$(HACK_DIR)/generate/interp_piko_symbols.sh

.PHONY: generate-interp-piko-symbols-validate
generate-interp-piko-symbols-validate: ## Validate generated piko runtime symbol tables and types export data are up to date
	@$(HACK_DIR)/generate/interp_piko_symbols.sh --validate

.PHONY: generate-diagnostics-docs
generate-diagnostics-docs: ## Generate docs/reference/diagnostics.md and .json from the diagnostics catalogue
	@$(HACK_DIR)/generate/diagnostics_docs.sh

.PHONY: generate-diagnostics-docs-validate
generate-diagnostics-docs-validate: ## Validate the generated diagnostics reference is up to date
	@$(HACK_DIR)/generate/diagnostics_docs.sh --validate

.PHONY: generate-stdlib-bundle
generate-stdlib-bundle: ## Generate the embedded stdlib type bundle for the wasm playground
	@$(HACK_DIR)/generate/stdlib-bundle.sh

##@ Import

.PHONY: import-esbuild-update
import-esbuild-update: ## Update vendored esbuild
	@$(HACK_DIR)/import/esbuild-update.sh

##@ Plugins - VSCode

.PHONY: plugin-vscode-build
plugin-vscode-build: ## Build and package VSCode extension
	@$(HACK_DIR)/plugin/vscode.sh build

.PHONY: plugin-vscode-install
plugin-vscode-install: ## Build, package, and install in VSCode
	@$(HACK_DIR)/plugin/vscode.sh install

.PHONY: plugin-vscode-clean
plugin-vscode-clean: ## Clean VSCode extension build artefacts
	@$(HACK_DIR)/plugin/vscode.sh clean

##@ Plugins - IntelliJ

.PHONY: plugin-idea-build
plugin-idea-build: ## Build and package IntelliJ plugin
	@$(HACK_DIR)/plugin/idea.sh build

.PHONY: plugin-idea-install
plugin-idea-install: ## Build, package, and install in IDE
	@$(HACK_DIR)/plugin/idea.sh install

.PHONY: plugin-idea-run
plugin-idea-run: ## Run sandbox IDE with IntelliJ plugin
	@$(HACK_DIR)/plugin/idea.sh run

.PHONY: plugin-idea-clean
plugin-idea-clean: ## Clean IntelliJ plugin build artefacts
	@$(HACK_DIR)/plugin/idea.sh clean

##@ Plugins - Zed

.PHONY: plugin-zed-build
plugin-zed-build: ## Generate the grammar, test it, and build the Zed extension
	@$(HACK_DIR)/plugin/zed.sh build

.PHONY: plugin-zed-install
plugin-zed-install: ## Build, then print Zed dev-install instructions
	@$(HACK_DIR)/plugin/zed.sh install

.PHONY: plugin-zed-lint
plugin-zed-lint: ## Lint the Zed extension (clippy + clang-tidy)
	@$(HACK_DIR)/plugin/zed.sh lint

.PHONY: plugin-zed-sync-commit
plugin-zed-sync-commit: ## Pin extension.toml's grammar commit to HEAD
	@$(HACK_DIR)/plugin/zed.sh sync-commit

.PHONY: plugin-zed-clean
plugin-zed-clean: ## Clean Zed extension build artefacts
	@$(HACK_DIR)/plugin/zed.sh clean

##@ Pre-submit

.PHONY: check
check: ## Run vet, lint, fast generated-file checks and short Go tests
	$(GO) vet -tags "vips integration ffmpeg" $$($(GO) list -tags "vips integration ffmpeg" piko.sh/piko/... | grep -vE '^piko.sh/piko/tmp/')
	@$(MAKE) lint-go-all
	@$(MAKE) verify-generated-fast
	$(GO) test -race -count=1 -shuffle=on piko.sh/piko/... -short

##@ Development

.PHONY: lsp-debug
lsp-debug: ## Start LSP with Delve debugger (PROJECT=path)
	@$(HACK_DIR)/lsp/debug.sh $(PROJECT)

.PHONY: e2e-browser-run
e2e-browser-run: ## Run E2E browser tests interactively
	@$(HACK_DIR)/e2e/browser-run.sh

##@ VM

.PHONY: vm-windows-up
vm-windows-up: ## Start and provision Windows VM
	@$(HACK_DIR)/vm/windows.sh up

.PHONY: vm-windows-halt
vm-windows-halt: ## Stop Windows VM gracefully
	@$(HACK_DIR)/vm/windows.sh halt

.PHONY: vm-windows-destroy
vm-windows-destroy: ## Destroy Windows VM and all state
	@$(HACK_DIR)/vm/windows.sh destroy

.PHONY: vm-windows-status
vm-windows-status: ## Show Windows VM status
	@$(HACK_DIR)/vm/windows.sh status

.PHONY: vm-windows-ssh
vm-windows-ssh: ## Open SSH session to Windows VM
	@$(HACK_DIR)/vm/windows.sh ssh

.PHONY: vm-windows-test
vm-windows-test: ## Cross-compile and run Go tests on Windows VM
	@$(HACK_DIR)/vm/windows.sh test

.PHONY: vm-windows-outlook
vm-windows-outlook: ## Render emails in Outlook and capture screenshots
	@$(HACK_DIR)/vm/windows.sh outlook

##@ Supply Chain

.PHONY: sbom-cli
sbom-cli: build-cli ## Generate SBOM for CLI binary (current platform)
	@$(HACK_DIR)/release/sbom.sh $(BIN_DIR)/piko

.PHONY: sbom-lsp
sbom-lsp: build-lsp ## Generate SBOM for LSP binary (current platform)
	@$(HACK_DIR)/release/sbom.sh $(BIN_DIR)/lsp

##@ Clean

.PHONY: clean
clean: ## Clean build artefacts
	rm -rf $(BIN_DIR)
	rm -f COVERAGE_REPORT.md
	rm -f /tmp/piko-coverage-total.out /tmp/piko-coverage-total.deduped.out /tmp/coverage.out
	rm -f /tmp/pikopls-debug
	rm -f /tmp/pikopls-*.log /tmp/pikopls-*.log.gz
	rm -rf /tmp/chromedp-runner*
