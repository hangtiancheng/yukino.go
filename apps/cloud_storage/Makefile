.DEFAULT_GOAL := all
BIN := bin
EXTRA_TARGETS := build run-server run-agent run-backup
include ../../scripts/go.mk

.PHONY: all clean $(EXTRA_TARGETS)
all: build

build:
	$(GO) build -o $(BIN)/ ./cmd/...

run-server: build
	./$(BIN)/storaged -config configs/storage.json -log-config configs/log.json

run-agent: build
	./$(BIN)/storage-agent -config configs/agent.json -log-config configs/log.json

run-backup: build
	./$(BIN)/logbackupd -addr 0.0.0.0:8080 -out ./logfile/backup.log

clean:
	rm -rf $(BIN)
