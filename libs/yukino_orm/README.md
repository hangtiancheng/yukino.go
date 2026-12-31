# Yukino ORM

A SQLite query builder for Go. It uses `database/sql` and the pure Go
`modernc.org/sqlite` driver. Tests run locally with CGO disabled.

## Local development

Use `CGO_ENABLED=0 go test ./...` for the pure-Go driver and run the race suite separately with CGO enabled. For concurrency tests use a file in `t.TempDir()`. Private in-memory databases share a single connection per engine.

[Workspace commands](../../README.md#development)

## Quick start

```sh
go get github.com/hangtiancheng/yukino.go/libs/yukino_orm
```

```go
package main

import (
    "context"
    "fmt"
    "log"

    orm "github.com/hangtiancheng/yukino.go/libs/yukino_orm"
)

type Product struct {
    ID       int64  `db:"id,auto"`
    SKU      string `db:"sku,unique,notnull"`
    Category string
    Stock    int
    Notes    *string
}

func main() {
    ctx := context.Background()
    db, err := orm.NewEngine(ctx, ":memory:")
    if err != nil {
        log.Fatal(err)
    }
    defer db.Close()

    if err := db.CreateTable(ctx, Product{}); err != nil {
        log.Fatal(err)
    }
    products := db.Model(Product{})
    result, err := products.Insert(ctx, []Product{
        {SKU: "A01", Category: "books", Stock: 3},
        {SKU: "B02", Category: "books", Stock: 5},
    })
    if err != nil {
        log.Fatal(err)
    }
    count, err := result.RowsAffected()
    if err != nil {
        log.Fatal(err)
    }
    var skus []string
    err = products.Clone().Where("stock", ">=", 4).OrderBy("sku").
        Pluck(ctx, "sku", &skus)
    if err != nil {
        log.Fatal(err)
    }
    fmt.Println(count, skus) // 2 [B02]
}
```

## Connections and schemas

`NewEngine(ctx, dsn)` opens and pings a database. Use a path such as
`shop.sqlite`, a URI such as `file:shop.sqlite?mode=ro`, or `:memory:`.
Foreign keys are enabled and the busy timeout is 5000 ms by default. Configure
these with `_foreign_keys` and `_busy_timeout` in the DSN. In-memory engines
use one open connection to keep the same database across calls.

Reuse the engine across goroutines and call `Close()` at shutdown. `DB()`
exposes the underlying connection pool. `Exec(ctx, sql, args...)` and
`Query(ctx, sql, args...)` run SQL on the active engine, including inside a
transaction. Bind values with `?` and close the rows returned by `Query`.

`Model(Product{})` derives `products` from the Go type name. Pointers and a
slice or array of models work too. `Table("inventory")` chooses an explicit
name. `CreateTable(ctx, Product{})` creates a missing table from exported
fields. Use explicit SQL through `Exec` for schema changes, foreign keys,
composite primary keys and custom naming.

| Field declaration | Behavior |
| --- | --- |
| `CreatedAt time.Time` | Maps to `created_at DATETIME` |
| `db:"sku"` | Uses the given column name |
| `db:"id,auto"` | Integer primary key with AUTOINCREMENT. Zero values are omitted on insert |
| `db:"code,pk"` | Primary key without AUTOINCREMENT |
| `db:"email,unique,notnull"` | Adds UNIQUE and NOT NULL constraints |
| `db:",omitempty"` | Skips a Go zero value during struct writes |
| `db:"-"` | Ignores the field |

Strings map to TEXT, integers and booleans to INTEGER, floats to REAL, and
`[]byte` to BLOB. Use pointers or `sql.NullString`, `sql.NullInt64`,
`sql.NullFloat64`, `sql.NullBool` and `sql.NullTime` for nullable fields.
NULL fails to scan into a non-nullable number or string.

```go
err := db.Model(Product{}).CreateIndex(ctx, "by_category_stock", false, "category", "stock")
```

The boolean selects a unique index. `DropTable(ctx)` removes the entire table.
Index creation and table deletion require a query without filters or modifiers.

## Building a query

Chain methods mutate their receiver. Create a query per goroutine and use
`Clone()` before branching. Bound values such as byte slices remain shared.
The first builder error is returned by `SQL()` or execution.

```go
available := db.Table("products").Where("stock", ">", 0)
books := available.Clone().Where("category", "books")
stmt, args, err := books.SQL()
// SELECT * FROM [products] WHERE [stock] > ? AND [category] = ?
// args contains 0 and "books"

var rows []Product
err = books.OrderBy("stock", "desc").Limit(20).Offset(10).Find(ctx, &rows)
```

- Identifiers follow `[A-Za-z_][A-Za-z0-9_]*`. Use column names in queries.
  Values use bound parameters. Expressions belong in explicitly written SQL.
- `Where` accepts a nonempty `map[string]any`, a column and value, or a
  column, operator and value. Map entries form a parenthesized conjunction.
  `OrWhere` joins the next predicate with OR. SQLite evaluates AND before OR.
- Operators include `=`, `==`, `!=`, `<>`, comparisons, `IN`, `NOT IN`,
  `BETWEEN`, `NOT BETWEEN`, `LIKE`, `NOT LIKE` and `ILIKE`. The last uses
  `lower` on both operands. LIKE patterns use `%` and `_`.
- Equality or inequality with nil becomes IS NULL or IS NOT NULL.
  `WhereNull`, `WhereNotNull`, `WhereNot`, `WhereLike` and `WhereILike`
  are shortcuts. `WhereBetween` and `WhereNotBetween` take two inclusive
  bounds. `WhereIn` and `WhereNotIn` take a slice or array. Empty IN matches
  zero rows. Empty NOT IN returns an error.
- `Select` replaces the column list. `OrderBy` appends an ASC or DESC sort.
  Zero limit means unlimited. Offset works independently of limit.

## Reading and writing

`First(ctx, &row)` returns `ErrNotFound` (`sql.ErrNoRows`) for an empty result.
`Find(ctx, &rows)` fills a slice, including slices of pointers. A row can be
a struct, a `map[string]any`, or a scalar for a single-column selection.
Struct reads ignore extra result columns and require at least one match.

```go
result, err := db.Table("products").Upsert(ctx, map[string]any{
    "sku": "A01", "category": "books", "stock": 10,
}, "sku")
```

`Insert` and `Upsert` return `sql.Result`. Use `RowsAffected()` for a count
and `LastInsertId()` after an insert. A batch is one statement and requires
the same columns in the same order across rows. Maps are sorted by key.
Upsert requires the conflict columns of an existing primary key or unique
index. It updates supplied columns outside that key. A key-only conflict
performs DO NOTHING.

```go
n, err := db.Table("products").Where("sku", "A01").
    Update(ctx, map[string]any{"stock": 0, "notes": nil})
```

`Update`, `Delete`, `Increment` and `Decrement` return affected row counts.
Struct updates skip tagged primary keys and include zero values unless
`omitempty` is set. Maps specify an exact patch. Increment and decrement
default to one. Writes reject selection, sorting, pagination and grouping.
Unfiltered updates and deletes return `ErrMissingWhere`. Call `AllowAll()`
on a fresh query to deliberately change all rows.

## Aggregation

`Count`, `Exists`, `CountDistinct`, `Sum`, `Avg`, `Min` and `Max` use the full
filtered set before sorting or pagination. Numeric aggregates return
`float64` and yield zero on empty input. `Distinct(ctx, column)` returns
`[]any`. `Pluck(ctx, column, &values)` fills a typed slice. Both respect
ordering and pagination.

```go
var totals []struct {
    Category string
    Items    int
    Units    int64
}
err := db.Model(Product{}).GroupBy("category").
    CountAs("items").SumAs("stock", "units").
    Having("units", ">", 5).OrderBy("units", "desc").
    Aggregate(ctx, &totals)
```

Grouped queries use group keys and aliases as the projection. Use unique
aliases for `CountAs`, `SumAs`, `AvgAs`, `MinAs` and `MaxAs`. Having and
sorting refer to these output columns.

## Transactions and sequences

```go
err := db.Transaction(ctx, func(tx *orm.Engine) error {
    n, err := tx.Table("products").Where("sku", "A01").
        Where("stock", ">", 0).Decrement(ctx, "stock")
    if err != nil {
        return err
    }
    if n == 0 {
        return orm.ErrNotFound
    }
    _, err = tx.NextSequence(ctx, "orders")
    return err
})
```

Use the supplied `tx` for every operation in the callback. A nil return
commits. Errors and panics roll back, and panics propagate. Nested transactions
are rejected. `DB()` always exposes the outer pool.

`NextSequence` increments a named counter in `yukino_sequences` using one
UPSERT with RETURNING. The first value is 1. In a transaction the counter
participates in rollback.

## Streaming

```go
err := db.Table("products").OrderBy("id").Each(ctx, func(c *orm.Cursor) error {
    var p Product
    if err := c.Decode(&p); err != nil {
        return err
    }
    fmt.Println(p.SKU)
    return nil
})
```

`Each` closes rows automatically and stops on a callback error. For manual
iteration, obtain `Cursor(ctx)`, defer `Close()`, call `Next()` before each
`Decode(&row)` or `Scan(&a, &b)`, and check `Err()` after the loop.
An open cursor holds a connection. Finish iteration before another query on
a single-connection pool.

## Verification

```sh
cd libs/yukino_orm
CGO_ENABLED=0 go test ./...
go test -race ./...
go vet ./...
```
