// Package yukino_orm provides a SQLite query builder, struct mapping and
// transactions on top of database/sql. Engines are safe for concurrent use.
// Queries are mutable. Use Clone before branching a query.
package yukino_orm

import _ "modernc.org/sqlite"
