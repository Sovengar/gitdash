# Dev shortcuts. After any change: `make install` (the binary lives in $(PREFIX)/bin).

SHELL := /bin/bash

PREFIX      ?= $(HOME)/.local
BINDIR      := $(PREFIX)/bin
BIN         := bin/gitdash
PKG         := ./cmd/gitdash

# Same version dbx uses; run with `go run`, no global binary.
GOLANGCI_LINT_VERSION := v2.15.0
# Pinned like the linter: a gate, not a latest-resolution surprise.
GOVULNCHECK_VERSION := v1.10.0
MUTATE_BASE ?= main

.DEFAULT_GOAL := help
.PHONY: help build install uninstall fmt fmt-check vet lint test test-race check all run print fixtures smoke smoke-tui init hooks pre-push watch-ci tidy clean mutate-all mutate-all-diff mutate-dry coverage coverage-check bench bench-check scan package

# Toolchain: every Go invocation below runs through the project one, resolved by
# "mise which go", which honours this directory's .mise.toml even when mise's shims
# are not first in PATH (this machine puts the static installs/ dirs in front of
# them). GOROOT is cleared because a stale one can disagree with the binary.
# Override with: make GO=/path/to/go
GO_BIN ?= $(shell mise which go 2>/dev/null || command -v go)
GO     ?= env -u GOROOT $(GO_BIN)

help: ## Shows this help
	@grep -hE '^[a-zA-Z0-9_-]+:.*?## ' $(MAKEFILE_LIST) | \
		awk 'BEGIN {FS = ":.*?## "}; {printf "  \033[36m%-11s\033[0m %s\n", $$1, $$2}'

build: ## Builds the binary at bin/gitdash
	$(GO) build -o $(BIN) $(PKG)

install: build ## Installs bin/gitdash into PREFIX/bin (default ~/.local/bin; mandatory after changes)
	install -d $(DESTDIR)$(BINDIR)
	install -m 0755 $(BIN) $(DESTDIR)$(BINDIR)/gitdash

uninstall: ## Deletes the installed binary from PREFIX/bin (default ~/.local/bin)
	rm -f $(DESTDIR)$(BINDIR)/gitdash

# .worktrees is pruned on purpose: those are other branches' checkouts (often dirty WIP), and gofmt over them re-checks the same code twice at best and blocks main's gate with someone's unfinished file at worst.
GO_SRC = find . -path ./.worktrees -prune -o -name '*.go' -print

fmt: ## Runs gofmt over the tree
	gofmt -w $$($(GO_SRC))

fmt-check: ## Checks gofmt formatting without writing (fails if anything is pending)
	@out="$$(gofmt -l $$($(GO_SRC)))"; \
	if [ -n "$$out" ]; then echo "gofmt pending in:"; echo "$$out"; exit 1; fi

vet: ## go vet
	$(GO) vet ./...

# lint: fmt-check + golangci-lint; govet runs inside it, the `vet` target above is manual.
lint: ## golangci-lint only (pinned, always via go run); formatting is fmt-check
	$(GO) run github.com/golangci/golangci-lint/v2/cmd/golangci-lint@$(GOLANGCI_LINT_VERSION) run

# The suite creates throwaway repos and the code under test shells out to git, so an
# operator's global config (merge.ff=only is the known offender) must not leak in.
TEST_GIT_ENV := GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_SYSTEM=/dev/null

test: ## Runs the test suite with -race (same class as CI)
	$(TEST_GIT_ENV) $(GO) test -race -count=1 ./...

test-race: test ## Alias of test: the suite already runs with -race

# Vulnerability scan of the module graph and the symbols the code really calls.
# Pinned like the linter: a gate, not a "latest" surprise. Its own target because
# the perf stage and a human run it too, not only CI.
scan: ## govulncheck over the module and the code (pinned)
	$(GO) run golang.org/x/vuln/cmd/govulncheck@${GOVULNCHECK_VERSION} ./...

# Coverage: the deduplicated `go test -coverprofile` output plus main()'s subprocess profile.
COVER_PROFILE ?= coverage.out
COVER_MAIN ?= .covmain/main.txt

# .covmain is deleted, not reused: a previous build's counters point at ranges today's code no longer has.
coverage: ## Deduplicated coverage profile + the one of main()'s subprocess
	@$(GO) test -count=1 -coverpkg ./... -coverprofile=$(COVER_PROFILE) ./... > /dev/null
	@rm -rf .covmain
	@mkdir -p .covmain
	@$(GO) build -cover -o .covmain/gitdash $(PKG)
	@XDG_CONFIG_HOME="$$(mktemp -d)" GOCOVERDIR="$$PWD/.covmain" \
		./.covmain/gitdash --print >/dev/null 2>&1 || true
	@$(GO) tool covdata textfmt -i=.covmain -o=$(COVER_MAIN)
	@echo "profiles: $(COVER_PROFILE) $(COVER_MAIN)"

coverage-check: coverage ## Gate: this change's DIFF at 100% (the total is printed, never enforced)
	@extra=""; [ -f "$(COVER_MAIN)" ] && extra="-a $$PWD/$(COVER_MAIN)"; \
		scripts/diff-coverage.sh "$(COVER_PROFILE)" "$(MUTATE_BASE)" $$extra

# Benchmarks with a threshold, NOT in the commit stage: they run in
# .github/workflows/perf.yml (weekly + on demand), because a measurement on a
# shared runner is noise in a gate that blocks every PR.
bench: ## Runs the benchmarks and prints ns/op, B/op and allocs/op
	$(GO) test -run '^$' -bench . -benchmem ./...

bench-check: ## Gate: the allocation budget in scripts/bench-budget.txt
	@scripts/bench-gate.sh

# The release artifacts, cross-compiled into dist/ and checksummed. The same
# script ci.yml uploads and the release downloads: one target list, no drift.
package: ## Cross-compiles the release artifacts into dist/ + checksums
	@scripts/package.sh

check: fmt-check build lint scan test smoke ## the CI gate: fmt, build, lint, scan, test, acceptance
	@echo "check OK"

all: check test-race ## check + test-race

run: ## Starts the TUI against your real config
	$(GO) run $(PKG)

print: ## One-shot table mode (--print)
	$(GO) run $(PKG) --print

fixtures: ## Regenerates testdata/playground (git repo fixtures)
	./scripts/gen-fixtures.sh

# The acceptance stage of the pipeline: the REAL binary in a throwaway XDG tree,
# asserting the CLI contract both ways (happy path paints, error exits non-zero).
# CI runs this same script in the `Test` job, seconds after the build.
smoke: build ## Acceptance smoke on the built artifact (the CI stage)
	@scripts/smoke.sh $(BIN)

# The TUI itself, still worth eyeballing by hand: tmux + fixtures + capture-pane.
# NOT a CI stage: it needs tmux and it would not fail on a wrong row.
smoke-tui: build ## TUI smoke test in tmux with an isolated config and the fixtures
	@test -d testdata/playground || { echo "testdata/playground is missing — run 'make fixtures'"; exit 1; }
	@tmp="$$(mktemp -d)"; mkdir -p "$$tmp/gitdash"; \
	printf 'roots = ["%s/testdata/playground"]\n' "$(CURDIR)" > "$$tmp/gitdash/config.toml"; \
	tmux kill-session -t gitdash-smoke 2>/dev/null || true; \
	tmux new-session -d -s gitdash-smoke \
		"XDG_CONFIG_HOME=$$tmp XDG_STATE_HOME=$$tmp/state XDG_CACHE_HOME=$$tmp/cache $(CURDIR)/$(BIN)"; \
	sleep 3; tmux capture-pane -t gitdash-smoke -p; \
	tmux kill-session -t gitdash-smoke 2>/dev/null || true; \
	rm -rf "$$tmp"

# Initialize a fresh clone: hook wiring and a tool check. The logic lives in
# scripts/init.sh, never in the Makefile.
init: ## Wires .githooks (core.hooksPath) and checks the tools
	@scripts/init.sh

hooks: init ## Alias of init: the hook wiring is what it does

# The local mirror of the CI commit stage, meant to run BEFORE pushing.
#
# Same stages, same order, same tools as .github/workflows/ci.yml: build the
# artifact, the full-tree compile gate, lint, the whole suite ONCE with the race
# detector and a coverage profile, main()'s subprocess profile, the acceptance
# smoke on that artifact, then the diff coverage gate. If this is green locally,
# the push should be green; a red here is cheaper than a red in CI.
#
# Deliberately NOT included: `mutation` (minutes in CI, run it with
# `make mutate-all-diff` when the change touches logic worth attacking).
pre-push: ## The CI commit stage locally: build, lint, suite once, acceptance, coverage
	@echo "==> build artifact"
	$(GO) build -o $(BIN) $(PKG)
	$(GO) build ./...
	@echo "==> lint"
	@$(MAKE) --no-print-directory lint
	@echo "==> vulnerability scan"
	@$(MAKE) --no-print-directory scan
	@echo "==> test (race + coverage profile)"
	$(GO) test -race -count=1 -coverpkg ./... -coverprofile=$(COVER_PROFILE) ./...
	@echo "==> coverage of the subprocess (main)"
	@rm -rf .covmain && mkdir -p .covmain
	@$(GO) build -cover -o .covmain/gitdash $(PKG)
	@XDG_CONFIG_HOME="$$(mktemp -d)" GOCOVERDIR="$$PWD/.covmain" \
		./.covmain/gitdash --print >/dev/null 2>&1 || true
	@$(GO) tool covdata textfmt -i=.covmain -o=$(COVER_MAIN)
	@echo "==> acceptance smoke (built artifact)"
	@scripts/smoke.sh $(BIN)
	@echo "==> package release artifacts"
	@scripts/package.sh > /dev/null
	@echo "==> coverage gate (diff 100%, total informational)"
	@scripts/diff-coverage.sh "$(COVER_PROFILE)" "$(MUTATE_BASE)" -a "$$PWD/$(COVER_MAIN)"
	@echo "✓ pre-push green: commit stage + acceptance + coverage"

# Block until the remote verdict of this branch's review is known: 0 green,
# 1 red, 2 could not watch. Meant to run as a background job.
watch-ci: ## Blocks until the remote CI verdict (0 green, 1 red, 2 could not watch)
	@scripts/watch-ci.sh $(ARGS)

tidy: ## go mod tidy
	$(GO) mod tidy

mutate-all:
	@scripts/mutate.sh --run

mutate-all-diff:
	@scripts/mutate.sh --diff

mutate-dry:
	@scripts/mutate.sh --diff --dry

clean: ## Deletes the artefacts in bin/
	rm -rf bin
