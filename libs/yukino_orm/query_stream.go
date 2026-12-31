package yukino_orm

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"reflect"
	"strings"
)

// Cursor owns the result set until Close or exhaustion.
type Cursor struct {
	rows       *sql.Rows
	columns    []string
	mappedType reflect.Type
	indexes    []int
}

func (q *Query) Cursor(ctx context.Context) (*Cursor, error) {
	stmt, args, err := q.SQL()
	if err != nil {
		return nil, err
	}
	return q.openCursor(ctx, stmt, args)
}

func (q *Query) openCursor(ctx context.Context, stmt string, args []any) (*Cursor, error) {
	rows, err := q.engine.Query(ctx, stmt, args...)
	if err != nil {
		return nil, err
	}
	cols, err := rows.Columns()
	if err != nil {
		rows.Close()
		return nil, err
	}
	return &Cursor{rows: rows, columns: cols}, nil
}

func (c *Cursor) Next() bool             { return c.rows.Next() }
func (c *Cursor) Close() error           { return c.rows.Close() }
func (c *Cursor) Err() error             { return c.rows.Err() }
func (c *Cursor) Scan(dest ...any) error { return c.rows.Scan(dest...) }

func destination(out any) (reflect.Value, error) {
	v := reflect.ValueOf(out)
	if v.Kind() != reflect.Pointer || v.IsNil() {
		return reflect.Value{}, errors.New("orm: destination must be a non-nil pointer")
	}
	return v.Elem(), nil
}

// mapFields resolves tags once for all rows of the same destination type.
func (c *Cursor) mapFields(t reflect.Type) error {
	if c.mappedType == t {
		return nil
	}
	fields, err := fieldsOf(t)
	if err != nil {
		return err
	}
	byName := make(map[string]int, len(fields))
	for _, f := range fields {
		byName[strings.ToLower(f.name)] = f.index
	}
	indexes := make([]int, len(c.columns))
	matched := false
	for i, col := range c.columns {
		idx, ok := byName[strings.ToLower(col)]
		if ok {
			matched = true
		} else {
			idx = -1
		}
		indexes[i] = idx
	}
	if !matched {
		return fmt.Errorf("orm: no matching fields on %s", t)
	}
	c.mappedType, c.indexes = t, indexes
	return nil
}

// Decode maps the current row to a struct, map[string]any or scalar.
func (c *Cursor) Decode(out any) error {
	dest, err := destination(out)
	if err != nil {
		return err
	}
	v := reflect.New(dest.Type()).Elem()
	target := v
	for target.Kind() == reflect.Pointer {
		target.Set(reflect.New(target.Type().Elem()))
		target = target.Elem()
	}
	values := make([]any, len(c.columns))
	switch {
	case target.Type() == reflect.TypeFor[map[string]any]():
		row := make(map[string]any, len(values))
		for i := range values {
			values[i] = new(any)
		}
		if err = c.rows.Scan(values...); err != nil {
			return err
		}
		for i, col := range c.columns {
			row[col] = *values[i].(*any)
		}
		target.Set(reflect.ValueOf(row))
	case target.Kind() == reflect.Struct && columnType(target.Type()) == "" && !target.Addr().Type().Implements(reflect.TypeFor[sql.Scanner]()):
		if err := c.mapFields(target.Type()); err != nil {
			return err
		}
		for i, idx := range c.indexes {
			if idx >= 0 {
				values[i] = target.Field(idx).Addr().Interface()
			} else {
				values[i] = new(any)
			}
		}
		if err = c.rows.Scan(values...); err != nil {
			return err
		}
	default:
		if len(c.columns) != 1 {
			return errors.New("orm: scalar destination requires one column")
		}
		if err = c.rows.Scan(v.Addr().Interface()); err != nil {
			return err
		}
	}
	dest.Set(v)
	return nil
}

func (c *Cursor) all(out any) error {
	defer c.Close()
	dest, err := destination(out)
	if err != nil || dest.Kind() != reflect.Slice {
		return errors.New("orm: expected pointer to slice")
	}
	result := reflect.MakeSlice(dest.Type(), 0, 0)
	for c.Next() {
		elem := reflect.New(dest.Type().Elem())
		if err = c.Decode(elem.Interface()); err != nil {
			return err
		}
		result = reflect.Append(result, elem.Elem())
	}
	if err = c.Err(); err != nil {
		return err
	}
	dest.Set(result)
	return nil
}

func (q *Query) Find(ctx context.Context, out any) error {
	c, err := q.Cursor(ctx)
	if err != nil {
		return err
	}
	return c.all(out)
}

func (q *Query) First(ctx context.Context, out any) error {
	if err := q.validate(); err != nil {
		return err
	}
	c, err := q.Clone().Limit(1).Cursor(ctx)
	if err != nil {
		return err
	}
	defer c.Close()
	if !c.Next() {
		if err = c.Err(); err != nil {
			return err
		}
		return ErrNotFound
	}
	return c.Decode(out)
}

func (q *Query) Each(ctx context.Context, fn func(*Cursor) error) error {
	if fn == nil {
		return errors.New("orm: callback required")
	}
	c, err := q.Cursor(ctx)
	if err != nil {
		return err
	}
	defer c.Close()
	for c.Next() {
		if err = fn(c); err != nil {
			return err
		}
	}
	return c.Err()
}
