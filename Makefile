GO ?= go
PNPM ?= pnpm
CLIENT := apps/task_flow/client
DIRS := $(shell $(GO) list -m -f '{{.Dir}}')
MODULES := $(addsuffix /...,$(DIRS))
ifeq ($(strip $(MODULES)),)
$(error Cannot enumerate modules in go.work)
endif

.PHONY: all check deps-check build build-go build-client test test-go test-scripts race vet cover lint lint-go lint-client fmt format format-go fmt-check dev preview e2e test-ui test-live clean
all: check
check: fmt-check lint-client vet test build
deps-check:
	@set -e; for dir in $(DIRS); do \
		echo "Checking $$dir"; \
		(cd "$$dir" && GOWORK=off $(GO) list -mod=readonly -deps -test ./... >/dev/null); \
	done
build: build-go build-client
build-go:
	$(GO) build $(MODULES)
build-client:
	$(PNPM) --dir $(CLIENT) run build
test: test-go test-scripts
test-go:
	$(GO) test $(MODULES)
test-scripts:
	node --test scripts/*.test.ts
race:
	$(GO) test -race $(MODULES)
cover:
	mkdir -p coverage
	$(GO) test -covermode=atomic -coverprofile=coverage/go.out $(MODULES)
	$(GO) tool cover -func=coverage/go.out
vet:
	$(GO) vet $(MODULES)
lint: lint-go lint-client
lint-client:
	$(PNPM) --dir $(CLIENT) run $(if $(filter --fix,$(LINT_FLAGS)),lint:fix,lint)
lint-go:
	golangci-lint run $(LINT_FLAGS) $(MODULES)
fmt: format
format-go:
	gofmt -w $(DIRS)
format: format-go
	$(PNPM) --dir $(CLIENT) exec prettier --write "../../../scripts/*.ts" ../../../package.json
	$(PNPM) --dir $(CLIENT) run format
fmt-check:
	@files=$$(gofmt -l $(DIRS)) && { test -z "$$files" || { echo "$$files"; exit 1; }; }
	$(PNPM) --dir $(CLIENT) exec prettier --check "../../../scripts/*.ts" ../../../package.json
	$(PNPM) --dir $(CLIENT) run format:check
dev preview:
	$(PNPM) --dir $(CLIENT) run $@
e2e:
	$(PNPM) --dir $(CLIENT) run test
test-ui test-live:
	$(PNPM) --dir $(CLIENT) run test:$(patsubst test-%,%,$@)
clean:
	$(MAKE) -C apps/cloud_storage clean
	$(MAKE) -C apps/raft_kv clean
	$(MAKE) -C components/tcc clean
	rm -f apps/scheduled_task/bin/scheduled_task
	rm -rf $(CLIENT)/dist coverage/go.out
