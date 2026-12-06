.PHONY: help build install test run-tests test-hardware check prereqs snapshot deb release clean

PKG ?= ./...
INSTALL_DIR ?= $(HOME)/bin
RUN ?=
GOCMD ?= go

# goreleaser is pinned so every release is built the same way.
GORELEASER_VERSION := v2.18.3
# Releases are tagged and pushed from this branch only.
RELEASE_BRANCH := main
# version/VERSION is the single source of truth: embedded in the binary
# (pctl --version, pctl version) and checked against the release tag.
TOOL_VERSION = $(shell cat version/VERSION)

# Release binaries are built without cgo; the race detector requires it, so only
# the test targets enable it.
BUILD_ENV = CGO_ENABLED=0
TEST_ENV = CGO_ENABLED=1

.DEFAULT_GOAL := help

help:
	@echo "Targets:"
	@echo "  build             build all packages and examples, and bin/pctl when cmd/pctl exists"
	@echo "  install           build, then copy bin/pctl to INSTALL_DIR (default ~/bin)"
	@echo "  test              race-enabled tests; honors PKG (default ./...) and RUN (default empty)"
	@echo "  run-tests         full suite, uncached, with -race"
	@echo "  test-hardware     opt-in real-device tests; needs PCTL_HARDWARE_CONFIG and PCTL_HARDWARE_TARGETS"
	@echo "  check             vet and gofmt -l (must print nothing)"
	@echo "  prereqs           install goreleaser if missing"
	@echo "  snapshot          build everything a release would publish into dist/, publishing nothing"
	@echo "  deb               snapshot, then list the .deb packages in dist/"
	@echo "  release           tag v\$$(cat version/VERSION), push main and the tag, publish (clean main only)"
	@echo "  clean             remove bin/ and dist/"

build:
	$(BUILD_ENV) go build ./...
	$(BUILD_ENV) go build -o /dev/null ./examples/...
	@if [ -d cmd/pctl ]; then mkdir -p bin && $(BUILD_ENV) go build -o bin/pctl ./cmd/pctl; fi

install: build
	install -d $(INSTALL_DIR)
	install -m 0755 bin/pctl $(INSTALL_DIR)/pctl

test:
	$(TEST_ENV) go test -race $(if $(RUN),-run '$(RUN)') $(PKG)

run-tests:
	$(TEST_ENV) go test -count=1 -race ./...

# Excluded from test and run-tests: it needs real devices and the hardware tag.
test-hardware:
	$(TEST_ENV) go test -tags hardware -count=1 -v ./cmd/pctl -run TestHardware

check:
	$(BUILD_ENV) go vet ./...
	@unformatted="$$(gofmt -l .)"; if [ -n "$$unformatted" ]; then echo "$$unformatted"; exit 1; fi

# Installs goreleaser if it is missing. go is a base toolchain that needs a
# system-level choice (go.dev), so it is checked, not installed.
prereqs:
	@command -v $(GOCMD) >/dev/null || { echo "$(GOCMD) is required and not installed"; exit 1; }
	@command -v goreleaser >/dev/null || { \
		echo $(GOCMD) install github.com/goreleaser/goreleaser/v2@$(GORELEASER_VERSION); \
		$(GOCMD) install github.com/goreleaser/goreleaser/v2@$(GORELEASER_VERSION) || exit 1; \
		gobin=$$($(GOCMD) env GOBIN); gobin=$${gobin:-$$($(GOCMD) env GOPATH)/bin}; \
		command -v goreleaser >/dev/null || { echo "goreleaser installed to $$gobin, which is not on PATH"; exit 1; }; \
	}

# Everything a release would publish, built into dist/ from the working tree
# (.goreleaser.yaml). A snapshot takes no version from git, so version/VERSION
# is passed in.
snapshot: prereqs
	TOOL_VERSION=$(TOOL_VERSION) goreleaser release --snapshot --clean

deb: snapshot
	ls -l dist/*.deb

# The whole release from a clean, up-to-date $(RELEASE_BRANCH) checkout: tags HEAD
# v<version/VERSION> (reusing that tag only if it already points at HEAD),
# pushes the branch and the tag, then publishes with goreleaser. The version
# is not bumped here: set version/VERSION and commit first. The token
# publishes the release and pushes the formula to gherlein/homebrew-tap. It
# comes from GITHUB_TOKEN if set, else from gh auth token, so a logged-in gh
# is all a release needs; HOMEBREW_TAP_TOKEN overrides it for the tap push
# only. The token lines are silent (@) so it never reaches make's output.
release: prereqs
	@test -z "$$(git status --porcelain)" || { echo "working tree is not clean: commit or stash first"; exit 1; }
	@test "$$(git rev-parse --abbrev-ref HEAD)" = "$(RELEASE_BRANCH)" || { echo "releases are made from $(RELEASE_BRANCH); switch to it first"; exit 1; }
	git fetch --quiet --tags origin $(RELEASE_BRANCH)
	@git merge-base --is-ancestor origin/$(RELEASE_BRANCH) HEAD || { echo "HEAD is behind origin/$(RELEASE_BRANCH): pull first"; exit 1; }
	@tag=v$(TOOL_VERSION); \
	if git rev-parse --quiet --verify "refs/tags/$$tag" >/dev/null; then \
		test "$$(git rev-list -n 1 "$$tag")" = "$$(git rev-parse HEAD)" || { \
			echo "tag $$tag already exists on another commit: bump version/VERSION"; exit 1; \
		}; \
		echo "tag $$tag already points at HEAD"; \
	else \
		echo git tag -a "$$tag" -m "powerctl $(TOOL_VERSION)"; \
		git tag -a "$$tag" -m "powerctl $(TOOL_VERSION)"; \
	fi
	git push origin $(RELEASE_BRANCH) v$(TOOL_VERSION)
	@token="$${GITHUB_TOKEN:-$$(gh auth token)}"; \
	test -n "$$token" || { echo 'no GitHub token: run gh auth login, or set GITHUB_TOKEN'; exit 1; }; \
	echo goreleaser release --clean; \
	GITHUB_TOKEN="$$token" HOMEBREW_TAP_TOKEN="$${HOMEBREW_TAP_TOKEN:-$$token}" goreleaser release --clean

clean:
	rm -rf bin dist
