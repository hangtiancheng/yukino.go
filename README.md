<div align="center">

# Yukino.go

Six Go libraries, eight distributed components and four applications share a [Go workspace](go.work). Task Flow also includes a TypeScript client.

[![Go](https://img.shields.io/badge/Go-1.26%2B-00ADD8?logo=go&logoColor=white)](https://go.dev)
[![License: MIT](https://img.shields.io/badge/License-MIT-blue.svg)](./LICENSE)

</div>

---

## Modules

| Module                                      | What it is        | Inspired by                                        | Key traits                                                                                                                   |
| ------------------------------------------- | ----------------- | -------------------------------------------------- | ---------------------------------------------------------------------------------------------------------------------------- |
| [`yukino_http`](./libs/yukino_http)         | HTTP framework    | [Koa.js](https://koajs.com)                        | Deferred response, Trie routing, middleware onion, WebSocket (RFC 6455), SSE — zero external dependencies                    |
| [`yukino_orm`](./libs/yukino_orm)           | SQLite ORM        | [Knex.js](https://knexjs.org)                      | Chainable query builder, transactions, grouped aggregation, streaming, auto-increment sequences                              |
| [`yukino_cache`](./libs/yukino_cache)       | Distributed cache | [groupcache](https://github.com/golang/groupcache) | Read-through + singleflight, write propagation, dual-level LRU, consistent hashing, etcd discovery, live dashboard           |
| [`yukino_rpc`](./libs/yukino_rpc)           | RPC framework     | [grpc-go](https://github.com/grpc/grpc-go)         | grpc-go-style API over a custom TCP binary protocol, multiplexing, streaming, circuit breaker, rate limiting, load balancing |
| [`yukino_log`](./libs/yukino_log)           | Logging library   | C++ async logging backend                          | Synchronous front end, double-buffered file backend, level filtering, size- and day-based rotation                           |
| [`yukino_skiplist`](./libs/yukino_skiplist) | Ordered map       | C++ skip list                                      | Generic concurrent skip list, ordered iteration, snapshots, dump/load persistence                                            |

The libraries use separate module paths. The cache imports the HTTP library for its optional dashboard.

---

## yukino_http

Koa-style HTTP framework with a **deferred response** model: middleware sets `ctx.Status` / `ctx.Body`, and the response is written only after the whole onion chain completes — downstream middleware can still inspect and modify it after `next()` returns.

```bash
go get github.com/hangtiancheng/yukino.go/libs/yukino_http
```

```go
package main

import (
  "net/http"

  yukino "github.com/hangtiancheng/yukino.go/libs/yukino_http"
)

func main() {
  app := yukino.Default() // Logger + Recovery
  app.Get("/", func(ctx *yukino.Context, next func()) {
    ctx.Status = http.StatusOK
    ctx.String("Hello World")
  })
  app.Listen(":8000")
}
```

Highlights:

- Trie-based routing with `:param`, `*wildcard`, route groups, and static file serving
- Middleware composition with built-in `Logger` and `Recovery`
- WebSocket implemented from scratch (RFC 6455) — event-driven and imperative APIs, heartbeat support
- Server-Sent Events with heartbeat and channel streaming
- Graceful shutdown via `app.Shutdown(ctx)`

Full documentation: [`libs/yukino_http/README.md`](./libs/yukino_http/README.md)

---

## yukino_orm

A SQLite query builder using `database/sql` and the pure Go `modernc.org/sqlite` driver.

```bash
go get github.com/hangtiancheng/yukino.go/libs/yukino_orm
```

```go
type User struct {
    ID    int64  `db:"id,auto"`
    Name  string `db:"name,notnull"`
    Age   int
}

engine, err := yukino_orm.NewEngine(ctx, "demo.sqlite")
if err != nil {
    return err
}
defer engine.Close()
if err := engine.CreateTable(ctx, User{}); err != nil {
    return err
}

var adults []User
err = engine.Model(User{}).Where("age", ">=", 18).
    OrderBy("id", "desc").Limit(10).Find(ctx, &adults)
```

Use `Table` or `Model` to build parameterized queries. The ORM supports batch
inserts, conflict updates, transactions, grouped aggregates, row cursors and
atomic sequences. See the [SQLite ORM guide](./libs/yukino_orm/README.md).

---

## yukino_cache

A distributed caching framework that keeps groupcache's `Group + Getter` mental model and extends it for microservice scenarios: **write propagation**, **etcd service discovery**, and a **real-time WebSocket dashboard**.

```bash
go get github.com/hangtiancheng/yukino.go/libs/yukino_cache
```

```go
scores := cache.NewGroup("scores", 64<<20, cache.GetterFunc(
  func(ctx context.Context, key string) ([]byte, error) {
    return loadFromDB(ctx, key) // invoked on cache miss
  },
), cache.WithExpiration(5*time.Minute))
defer scores.Close()

view, err := scores.Get(ctx, "player:42") // read-through, singleflight-deduplicated
_ = scores.Set(ctx, "player:42", []byte("9999"))
_ = scores.Delete(ctx, "player:42")
```

Highlights:

- Read-through with singleflight to prevent cache stampede; `Set` / `Delete` asynchronously sync to the owning peer
- Bucket-sharded dual-level LRU (L1 → L2 promotion) with TTL and background cleanup
- Consistent hashing with virtual nodes (groupcache semantics)
- Distributed mode: gRPC transport + etcd-based peer discovery with lease keepalive and watch
- Optional WebSocket dashboard streaming live group statistics and cache entries

Full documentation: [`libs/yukino_cache/README.md`](./libs/yukino_cache/README.md)

---

## yukino_rpc

A lightweight RPC framework with a **grpc-go-aligned public API** (`NewServer` / `Register` / `Serve` / `Dial` / `Invoke`) running over a custom TCP binary protocol with full request multiplexing.

```bash
go get github.com/hangtiancheng/yukino.go/libs/yukino_rpc
```

```go
// Server
server := rpc.NewServer()
server.Register("Arith", &api.Arith{})
lis, _ := net.Listen("tcp", ":8080")
_ = server.Serve(lis)

// Client
conn, _ := rpc.Dial("127.0.0.1:8080", rpc.WithTimeout(3*time.Second))
defer conn.Close()

var reply api.Reply
_ = conn.Invoke(ctx, "Arith", "Add", &api.Args{A: 1, B: 2}, &reply)
```

Highlights:

- Three method signatures via reflection: grpc-go unary, net/rpc unary, and server-side streaming (`Send` / `Recv`)
- Pluggable codecs (JSON default, Protobuf) with Gzip compression; registry-based extension
- Resilience built in: circuit breaker (Closed / Open / HalfOpen), token-bucket rate limiting, connection pooling
- Load balancing: RoundRobin, Random, smooth Weighted Round-Robin — or your own `LoadBalancer`
- etcd v3 service registration and discovery with real-time watch

Full documentation: [`libs/yukino_rpc/README.md`](./libs/yukino_rpc/README.md)

---

## Applications

| Guide                                           | Entry point                                                       |
| ----------------------------------------------- | ----------------------------------------------------------------- |
| [Cloud storage](apps/cloud_storage/README.md)   | File server, upload agent and log backup daemon                   |
| [Raft KV](apps/raft_kv/README.md)               | Local cluster and command-line client                             |
| [Scheduled task](apps/scheduled_task/README.md) | MySQL and Redis scheduler with HTTP callbacks                     |
| [Task Flow](apps/task_flow/README.md)           | Conditional and scheduled AI tasks, reports and browser dashboard |

## Components

| Area                | Guides                                                                                                                                                 |
| ------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------ |
| Storage and routing | [Cache aside](components/cache_aside/README.md), [consistent hashing](components/consistent_hash/README.md), [LSM tree](components/lsm_tree/README.md) |
| Coordination        | [Raft](components/raft/README.md), [Redis leases](components/redis_lock/README.md), [TCC](components/tcc/README.md)                                    |
| Delivery            | [Redis Streams queue](components/redis_mq/README.md), [time wheel](components/time_wheel/README.md)                                                    |

## Development

Use Go 1.26 or later and GNU Make. Run commands from this directory. There is no root go.mod. The [Makefile](Makefile) reads the workspace module list, so new entries in go.work participate automatically.

| Command           | pnpm alias          | Scope                                                                     |
| ----------------- | ------------------- | ------------------------------------------------------------------------- |
| `make deps-check` | `pnpm deps:check`   | Resolve each module and its tests independently with GOWORK disabled      |
| `make test-go`    | `pnpm test:go`      | Go tests in all modules                                                   |
| `make race`       | `pnpm test:race`    | Go race detector, requires CGO and a matching C compiler                  |
| `make vet`        | `pnpm vet`          | Go vet                                                                    |
| `make cover`      | `pnpm cover`        | Combined profile in coverage/go.out                                       |
| `make build-go`   | `pnpm build:go`     | Compile all Go packages                                                   |
| `make fmt-check`  | `pnpm format:check` | Check formatting without writing files                                    |
| `make lint`       | `pnpm lint`         | golangci-lint v2 and Biome for the client                                 |
| `make test`       | `pnpm test`         | Go tests and Node tooling tests                                           |
| `make fmt`        | `pnpm fmt`          | Format Go, tooling and client sources                                     |
| `make check`      | `pnpm check`        | Formatting check, client lint, vet, tests and production builds           |
| `make build`      | `pnpm build`        | Compile Go packages and build the Task Flow client                        |
| `make preview`    | `pnpm preview`      | Serve the built client locally                                            |
| `make dev`        | `pnpm dev`          | Task Flow development server                                              |
| `make test-ui`    | `pnpm test:ui`      | Playwright with mocked APIs                                               |
| `make test-live`  | `pnpm test:live`    | Playwright against a disposable Task Flow backend                         |
| `make e2e`        | `pnpm test:e2e`     | Playwright with a running Task Flow backend                               |
| `make clean`      | `pnpm clean`        | Local binaries, client build and Go coverage profile. Keeps runtime data. |

For one module, use `go test ./components/raft/...` or change into that module and run `go test ./...`. Redis-backed ring tests start temporary instances when redis-server is on PATH. Tests requiring external databases are opt-in. Use disposable instances and the environment variables documented in each guide.

Node scripts use Node 24 or newer. For client builds, install pnpm 12.10.1 and build the two [local client dependencies](apps/task_flow/README.md) before running `pnpm install --frozen-lockfile`. Run `pnpm typecheck` for the client alone. The pre-commit hook formats staged Go and client files.

## Repository tools

- `pnpm deps:go` reports direct dependencies, separating workspace modules from external imports.
- `pnpm rename "old=>new" --root ./scripts` previews basename changes. Add `--apply` to rename. Existing targets are skipped with nonzero exit status. Rules run in order and directory children are processed first.

### Publish a module tag

Commit the changes you want to release. Supply one repository-relative module directory listed in `go.work`. Preview the version and commit first.

```sh
pnpm tag libs/yukino_http --dry-run
pnpm tag libs/yukino_http
```

The script reads local tags and the tags at the push destination of `origin`. It selects the highest numeric `<module>/vX.Y.Z` and increments only the patch number. For example, `libs/yukino_http/v0.0.10` becomes `libs/yukino_http/v0.0.11`. Modules without a stable tag start at `v0.0.1`. Prereleases, build metadata, malformed versions and tags for other modules are ignored. The root package version has no effect.

Both commands require read access to the push destination and committed workspace and module manifests. Publishing creates one lightweight tag on the remote at the displayed HEAD commit. Uncommitted edits are excluded. Run `git fetch --tags` to update local tags if needed.

For an offline estimate, run `pnpm tag libs/yukino_http --dry-run --local`. This reads only local tags, which can be stale in a shallow clone or after another release. The script rejects `--local` without `--dry-run`. Publishing always checks the remote and stops if the lookup fails or `origin` has multiple push URLs.

If the push fails or another publisher creates the same tag, check the remote before retrying. A new run recalculates the version and may select the next patch.

## License

[MIT](LICENSE) © hangtiancheng
