.PHONY: help build install test run-tests test-hardware check release-snapshot clean

PKG ?= ./...
INSTALL_DIR ?= $(HOME)/bin
RUN ?=
VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)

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
	@echo "  release-snapshot  build release archives into dist/ without publishing (goreleaser --snapshot)"
	@echo "  clean             remove bin/ and dist/"

build:
	$(BUILD_ENV) go build ./...
	$(BUILD_ENV) go build -o /dev/null ./examples/...
	@if [ -d cmd/pctl ]; then mkdir -p bin && $(BUILD_ENV) go build -ldflags "-X main.version=$(VERSION)" -o bin/pctl ./cmd/pctl; fi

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

# --snapshot never tags, pushes or publishes, so no tokens are needed.
release-snapshot:
	goreleaser release --snapshot --clean

clean:
	rm -rf bin dist
