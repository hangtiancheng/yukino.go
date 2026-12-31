.DEFAULT_GOAL := all
BIN := bin
EXTRA_TARGETS := build tidy cluster
include ../../scripts/go.mk

.PHONY: all clean $(EXTRA_TARGETS)
all: build

build:
	$(GO) build -o $(BIN)/ ./cmd/...

tidy:
	$(GO) mod tidy

# Bootstrap a local 3-node cluster (Ctrl-C to stop).
cluster: build
	$(BIN)/kvserver -n 3 -f test.conf -datadir ./data

clean:
	rm -rf $(BIN)
