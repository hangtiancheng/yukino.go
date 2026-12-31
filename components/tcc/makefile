.DEFAULT_GOAL := test
EXTRA_TARGETS := build cover
include ../../scripts/go.mk

.PHONY: clean $(EXTRA_TARGETS)
build:
	$(GO) build ./...

cover:
	$(GO) test $(TEST_FLAGS) -coverprofile=codecov.report -covermode=atomic ./...
	$(GO) tool cover -func=codecov.report

clean:
	rm -f codecov.report
