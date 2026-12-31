package yukino_orm

import (
	"errors"
	"fmt"
	"slices"
	"strings"
)

type ordering struct{ name, direction string }

// Query is a mutable builder. Its first construction error is returned on execution.
type Query struct {
	engine         *Engine
	table          string
	where, having  []predicate
	fields, groups []string
	aggregates     []aggregate
	order          []ordering
	limit, offset  int64
	allowAll       bool
	err            error
}

func (q *Query) setErr(err error) {
	if q.err == nil {
		q.err = err
	}
}

func (q *Query) checkName(name string) { q.setErr(validName(name)) }
func (q *Query) validate() error {
	if q == nil {
		return ErrTableRequired
	}
	if q.err != nil {
		return q.err
	}
	if q.engine == nil || q.engine.runner == nil || q.table == "" {
		return ErrTableRequired
	}
	return nil
}

func (q *Query) grouped() bool { return len(q.groups)+len(q.having)+len(q.aggregates) > 0 }

func (q *Query) writeTable() error {
	if err := q.validate(); err != nil {
		return err
	}
	if q.grouped() || len(q.fields)+len(q.order) > 0 || q.limit > 0 || q.offset > 0 {
		return errors.New("orm: selection, grouping, ordering and pagination are read-only")
	}
	return nil
}

func (q *Query) plainTable() error {
	if err := q.writeTable(); err != nil {
		return err
	}
	if len(q.where) > 0 {
		return errors.New("orm: operation does not accept a filter")
	}
	return nil
}

// AllowAll explicitly permits an unfiltered Update, Increment, Decrement or Delete.
func (q *Query) AllowAll() *Query { q.allowAll = true; return q }

func (q *Query) Clone() *Query {
	if q == nil {
		return nil
	}
	c := *q
	c.where = slices.Clone(q.where)
	c.having = slices.Clone(q.having)
	c.fields = slices.Clone(q.fields)
	c.groups = slices.Clone(q.groups)
	c.aggregates = slices.Clone(q.aggregates)
	c.order = slices.Clone(q.order)
	return &c
}

func (q *Query) Select(fields ...string) *Query {
	for _, f := range fields {
		q.checkName(f)
	}
	q.fields = slices.Clone(fields)
	return q
}

func (q *Query) OrderBy(field string, direction ...string) *Query {
	q.checkName(field)
	dir := "ASC"
	if len(direction) > 0 {
		dir = strings.ToUpper(strings.TrimSpace(direction[0]))
	}
	if len(direction) > 1 || dir != "ASC" && dir != "DESC" {
		q.setErr(fmt.Errorf("orm: invalid order direction %q", dir))
	}
	q.order = append(q.order, ordering{field, dir})
	return q
}

func (q *Query) Limit(n int64) *Query {
	if n < 0 {
		q.setErr(errors.New("orm: negative limit"))
	}
	q.limit = n
	return q
}

func (q *Query) Offset(n int64) *Query {
	if n < 0 {
		q.setErr(errors.New("orm: negative offset"))
	}
	q.offset = n
	return q
}

// SQL returns the SELECT statement and bound values in placeholder order.
func (q *Query) SQL() (string, []any, error) {
	if err := q.validate(); err != nil {
		return "", nil, err
	}
	projection := "*"
	if len(q.fields) > 0 {
		var err error
		projection, err = columnList(q.fields)
		if err != nil {
			return "", nil, err
		}
	}
	var group string
	if q.grouped() {
		var err error
		projection, group, err = q.groupSQL()
		if err != nil {
			return "", nil, err
		}
	}
	stmt, args := q.selectSQL(projection, group)
	return stmt, args, nil
}

func (q *Query) selectSQL(projection, group string) (string, []any) {
	where, args := clause(" WHERE ", q.where)
	stmt := "SELECT " + projection + " FROM " + quote(q.table) + where + group
	if len(q.having) > 0 {
		having, values := q.havingSQL()
		stmt += having
		args = append(args, values...)
	}
	if len(q.order) > 0 {
		var orders []string
		for _, o := range q.order {
			orders = append(orders, quote(o.name)+" "+o.direction)
		}
		stmt += " ORDER BY " + strings.Join(orders, ", ")
	}
	if q.limit > 0 {
		stmt += " LIMIT ?"
		args = append(args, q.limit)
	} else if q.offset > 0 {
		stmt += " LIMIT -1"
	}
	if q.offset > 0 {
		stmt += " OFFSET ?"
		args = append(args, q.offset)
	}
	return stmt, args
}
