---
name: yukino-orm
description: >
  Build, modify or debug the SQLite ORM in libs/yukino_orm, including typed
  queries, schema generation, transactions, aggregation and row streaming.
---

# yukino_orm

The module lives in `libs/yukino_orm`. Read the [guide](../../../libs/yukino_orm/README.md)
and the relevant source before changing behavior. Go and driver versions
come from `go.mod` and the repository workspace.

| Area | Source |
| --- | --- |
| Connection options, transactions, sequences | [engine.go](../../../libs/yukino_orm/engine.go) |
| Naming, db tags, SQLite types, indexes | [naming.go](../../../libs/yukino_orm/naming.go), [schema.go](../../../libs/yukino_orm/schema.go) |
| Conditions and SELECT generation | [filter.go](../../../libs/yukino_orm/filter.go), [query.go](../../../libs/yukino_orm/query.go) |
| Batch inserts, conflict updates, filtered writes | [query_exec.go](../../../libs/yukino_orm/query_exec.go) |
| Scalar and grouped aggregation | [query_aggregate.go](../../../libs/yukino_orm/query_aggregate.go), [query_group.go](../../../libs/yukino_orm/query_group.go) |
| Cursor lifecycle and decoding | [query_stream.go](../../../libs/yukino_orm/query_stream.go) |

## Working conventions

- Use `NewEngine(ctx, dsn)` and close the engine with `Close()`. The driver
  is `modernc.org/sqlite`. Keep the module usable with CGO disabled.
- Use `CreateTable(ctx, model)` to create missing tables. Derive names with
  `Model` or choose `Table`. Fields use snake case or a `db` tag. Use
  `db:"id,auto"` for an automatically assigned integer primary key.
- Clone mutable queries before branching. Validate all identifiers and bind
  data with placeholders. Keep SQL and argument ordering deterministic.
- Preserve the unfiltered write guard and the explicit `AllowAll` opt-in.
  Test batch failures against real tables to verify atomicity.
- In `Transaction(ctx, func(tx *Engine) error)`, execute every operation
  through the supplied tx. Test both rollback and commit, including sequences.
- Close cursors and check iteration errors. Private in-memory engines use one
  connection, so finish reading before issuing another query on the pool.

## Verification

Run `CGO_ENABLED=0 go test ./...`, `go test -race ./...` and `go vet ./...`
from `libs/yukino_orm`. Use `:memory:` for isolated tests and paths under
`t.TempDir()` for file persistence and concurrent connection tests.

The [regression suite](../../../libs/yukino_orm/yukino_orm_test.go) covers
batch atomicity, cursor lifetime, nullable values, file sequences and
transaction isolation. For changes to SQL generation, check the bound
arguments as well as the result rows. Run `make deps-check` at the workspace
root to catch missing module checksums outside workspace mode.
