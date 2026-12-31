package yukino_orm

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"
)

func indirect(v reflect.Value) reflect.Value {
	for v.Kind() == reflect.Pointer || v.Kind() == reflect.Interface {
		v = v.Elem()
	}
	return v
}

// rowValues sorts maps so placeholders and their arguments stay in sync.
func rowValues(row any, update bool) ([]string, []any, error) {
	v := indirect(reflect.ValueOf(row))
	var names []string
	var args []any
	switch v.Kind() {
	case reflect.Map:
		if v.Type().Key().Kind() != reflect.String || v.Len() == 0 {
			return nil, nil, errors.New("orm: nonempty string-keyed map required")
		}
		values := make(map[string]any, v.Len())
		for it := v.MapRange(); it.Next(); {
			name := it.Key().String()
			if err := validName(name); err != nil {
				return nil, nil, err
			}
			values[name] = it.Value().Interface()
		}
		names = slices.Sorted(maps.Keys(values))
		seen := make(map[string]bool, len(names))
		for _, name := range names {
			key := strings.ToLower(name)
			if seen[key] {
				return nil, nil, fmt.Errorf("orm: duplicate column %q", name)
			}
			seen[key] = true
			args = append(args, values[name])
		}
	case reflect.Struct:
		fields, err := fieldsOf(v.Type())
		if err != nil {
			return nil, nil, err
		}
		for _, f := range fields {
			value := v.Field(f.index)
			if update && f.pk || (f.auto || f.omitEmpty) && value.IsZero() {
				continue
			}
			names = append(names, f.name)
			args = append(args, value.Interface())
		}
	default:
		return nil, nil, fmt.Errorf("orm: expected struct or map, got %T", row)
	}
	return names, args, nil
}

func (q *Query) Insert(ctx context.Context, rows ...any) (sql.Result, error) {
	return q.insert(ctx, rows, nil)
}

// Upsert updates the supplied non-conflict columns when a unique key matches.
func (q *Query) Upsert(ctx context.Context, row any, conflict ...string) (sql.Result, error) {
	if len(conflict) == 0 {
		return nil, errors.New("orm: conflict columns required")
	}
	return q.insert(ctx, []any{row}, conflict)
}

func (q *Query) insert(ctx context.Context, rows []any, conflict []string) (sql.Result, error) {
	if err := q.plainTable(); err != nil {
		return nil, err
	}
	if len(rows) == 1 {
		v := indirect(reflect.ValueOf(rows[0]))
		if v.Kind() == reflect.Slice || v.Kind() == reflect.Array {
			rows = make([]any, v.Len())
			for i := range rows {
				rows[i] = v.Index(i).Interface()
			}
		}
	}
	if len(rows) == 0 {
		return nil, errors.New("orm: at least one row required")
	}
	var names []string
	var args []any
	var tuples []string
	for i, row := range rows {
		cols, values, err := rowValues(row, false)
		if err != nil {
			return nil, err
		}
		if i == 0 {
			names = cols
		} else if !slices.Equal(names, cols) {
			return nil, errors.New("orm: batch rows must have identical columns")
		}
		args = append(args, values...)
		tuples = append(tuples, "("+placeholders(len(cols))+")")
	}
	stmt := "INSERT INTO " + quote(q.table)
	if len(names) == 0 {
		if len(rows) != 1 || len(conflict) > 0 {
			return nil, errors.New("orm: missing insert columns")
		}
		return q.engine.Exec(ctx, stmt+" DEFAULT VALUES")
	}
	columns, err := columnList(names)
	if err != nil {
		return nil, err
	}
	stmt += " (" + columns + ") VALUES " + strings.Join(tuples, ", ")
	if len(conflict) > 0 {
		keys, err := columnList(conflict)
		if err != nil {
			return nil, err
		}
		conflictKeys := make(map[string]bool, len(conflict))
		for _, k := range conflict {
			key := strings.ToLower(k)
			if conflictKeys[key] {
				return nil, fmt.Errorf("orm: duplicate conflict column %q", k)
			}
			if !slices.ContainsFunc(names, func(n string) bool { return strings.EqualFold(n, k) }) {
				return nil, fmt.Errorf("orm: missing conflict column %q", k)
			}
			conflictKeys[key] = true
		}
		stmt += " ON CONFLICT (" + keys + ") DO "
		var sets []string
		for _, n := range names {
			if !conflictKeys[strings.ToLower(n)] {
				sets = append(sets, quote(n)+" = excluded."+quote(n))
			}
		}
		if len(sets) == 0 {
			stmt += "NOTHING"
		} else {
			stmt += "UPDATE SET " + strings.Join(sets, ", ")
		}
	}
	return q.engine.Exec(ctx, stmt, args...)
}

func (q *Query) mutate(ctx context.Context, assignment string, args ...any) (int64, error) {
	if err := q.writeTable(); err != nil {
		return 0, err
	}
	if len(q.where) == 0 && !q.allowAll {
		return 0, ErrMissingWhere
	}
	where, filterArgs := clause(" WHERE ", q.where)
	stmt := "DELETE FROM " + quote(q.table)
	if assignment != "" {
		stmt = "UPDATE " + quote(q.table) + " SET " + assignment
	}
	result, err := q.engine.Exec(ctx, stmt+where, append(args, filterArgs...)...)
	if err != nil {
		return 0, err
	}
	return result.RowsAffected()
}

func (q *Query) Update(ctx context.Context, patch any) (int64, error) {
	names, args, err := rowValues(patch, true)
	if err != nil {
		return 0, err
	}
	if len(names) == 0 {
		return 0, errors.New("orm: no update columns")
	}
	for i, name := range names {
		names[i] = quote(name) + " = ?"
	}
	return q.mutate(ctx, strings.Join(names, ", "), args...)
}

func (q *Query) Delete(ctx context.Context) (int64, error) { return q.mutate(ctx, "") }

func (q *Query) adjust(ctx context.Context, field, op string, amount []int64) (int64, error) {
	if err := validName(field); err != nil {
		return 0, err
	}
	n := int64(1)
	if len(amount) > 1 {
		return 0, errors.New("orm: expected at most one amount")
	}
	if len(amount) == 1 {
		n = amount[0]
	}
	col := quote(field)
	return q.mutate(ctx, col+" = "+col+" "+op+" ?", n)
}

func (q *Query) Increment(ctx context.Context, field string, amount ...int64) (int64, error) {
	return q.adjust(ctx, field, "+", amount)
}

func (q *Query) Decrement(ctx context.Context, field string, amount ...int64) (int64, error) {
	return q.adjust(ctx, field, "-", amount)
}
