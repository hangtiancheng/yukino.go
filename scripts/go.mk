# Shared targets for individual Go modules.
GO ?= go
GOFMT ?= gofmt
TEST_FLAGS ?=

.PHONY: help test race test-race vet fmt format fmt-check format-check lint check
help:
	@echo "test race vet fmt format-check lint check clean $(EXTRA_TARGETS)"

test:
	$(GO) test $(TEST_FLAGS) ./...

test-race: race
race:
	$(GO) test -race $(TEST_FLAGS) ./...

vet:
	$(GO) vet ./...

format: fmt
fmt:
	$(GOFMT) -l -w .

fmt-check: format-check
format-check:
	@files=$$( $(GOFMT) -l .) || exit 1; \
		test -z "$$files" || { echo "$$files"; exit 1; }

lint: format-check vet
check: lint test
