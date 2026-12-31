package yukino_orm

import (
	"errors"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"
)

type predicate struct {
	expr    string
	args    []any
	columns []string
	or      bool
}

func placeholders(n int) string { return strings.TrimSuffix(strings.Repeat("?,", n), ",") }

func parseCondition(args ...any) (predicate, error) {
	var p predicate
	if len(args) == 1 {
		m, ok := args[0].(map[string]any)
		if !ok || len(m) == 0 {
			return p, errors.New("orm: expected a nonempty condition map")
		}
		var parts []string
		for _, k := range slices.Sorted(maps.Keys(m)) {
			sub, err := parseCondition(k, m[k])
			if err != nil {
				return p, err
			}
			parts = append(parts, sub.expr)
			p.args = append(p.args, sub.args...)
			p.columns = append(p.columns, k)
		}
		p.expr = "(" + strings.Join(parts, " AND ") + ")"
		return p, nil
	}
	if len(args) != 2 && len(args) != 3 {
		return p, errors.New("orm: expected column, optional operator and value")
	}
	name, _ := args[0].(string)
	if err := validName(name); err != nil {
		return p, err
	}
	p.columns = []string{name}
	op := "="
	if len(args) == 3 {
		raw, _ := args[1].(string)
		op = strings.ToUpper(strings.TrimSpace(raw))
	}
	col := quote(name)
	value := args[len(args)-1]
	switch op {
	case "=", "==", "<>", "!=", "<", ">", "<=", ">=", "LIKE", "NOT LIKE", "ILIKE":
		v := reflect.ValueOf(value)
		blob := v.Kind() == reflect.Slice && v.Type().Elem().Kind() == reflect.Uint8
		if value == nil || (v.Kind() == reflect.Pointer || blob) && v.IsNil() {
			switch op {
			case "=", "==":
				p.expr = col + " IS NULL"
			case "!=", "<>":
				p.expr = col + " IS NOT NULL"
			default:
				return p, fmt.Errorf("orm: invalid NULL comparison %s", op)
			}
			return p, nil
		}
		p.expr = col + " " + op + " ?"
		if op == "ILIKE" {
			p.expr = "lower(" + col + ") LIKE lower(?)"
		}
		p.args = []any{value}
	case "IN", "NOT IN", "BETWEEN", "NOT BETWEEN":
		v := reflect.ValueOf(value)
		if v.Kind() != reflect.Array && v.Kind() != reflect.Slice {
			return p, fmt.Errorf("orm: %s requires a slice or array", op)
		}
		if strings.HasSuffix(op, "BETWEEN") {
			if v.Len() != 2 {
				return p, errors.New("orm: BETWEEN requires two bounds")
			}
			p.expr = col + " " + op + " ? AND ?"
		} else if v.Len() == 0 {
			if op == "NOT IN" {
				return p, errors.New("orm: empty NOT IN would match every row")
			}
			p.expr = "0"
		} else {
			p.expr = col + " " + op + " (" + placeholders(v.Len()) + ")"
		}
		for i := 0; i < v.Len(); i++ {
			p.args = append(p.args, v.Index(i).Interface())
		}
	default:
		return p, fmt.Errorf("orm: unsupported operator %q", op)
	}
	return p, nil
}

func clause(keyword string, conditions []predicate) (string, []any) {
	if len(conditions) == 0 {
		return "", nil
	}
	var b strings.Builder
	b.WriteString(keyword)
	var args []any
	for i, p := range conditions {
		if i > 0 {
			if p.or {
				b.WriteString(" OR ")
			} else {
				b.WriteString(" AND ")
			}
		}
		b.WriteString(p.expr)
		args = append(args, p.args...)
	}
	return b.String(), args
}

func (q *Query) addPredicate(dst *[]predicate, or bool, args ...any) *Query {
	p, err := parseCondition(args...)
	if err != nil {
		q.setErr(err)
		return q
	}
	p.or = or
	*dst = append(*dst, p)
	return q
}

func (q *Query) Where(args ...any) *Query              { return q.addPredicate(&q.where, false, args...) }
func (q *Query) OrWhere(args ...any) *Query            { return q.addPredicate(&q.where, true, args...) }
func (q *Query) WhereNot(field string, v any) *Query   { return q.Where(field, "!=", v) }
func (q *Query) WhereNull(field string) *Query         { return q.Where(field, nil) }
func (q *Query) WhereNotNull(field string) *Query      { return q.WhereNot(field, nil) }
func (q *Query) WhereIn(field string, v any) *Query    { return q.Where(field, "IN", v) }
func (q *Query) WhereNotIn(field string, v any) *Query { return q.Where(field, "NOT IN", v) }
func (q *Query) WhereBetween(field string, low, high any) *Query {
	return q.Where(field, "BETWEEN", [2]any{low, high})
}

func (q *Query) WhereNotBetween(field string, low, high any) *Query {
	return q.Where(field, "NOT BETWEEN", [2]any{low, high})
}

func (q *Query) WhereLike(field, pattern string) *Query  { return q.Where(field, "LIKE", pattern) }
func (q *Query) WhereILike(field, pattern string) *Query { return q.Where(field, "ILIKE", pattern) }
func (q *Query) OrWhereNot(field string, v any) *Query   { return q.OrWhere(field, "!=", v) }
func (q *Query) OrWhereNull(field string) *Query         { return q.OrWhere(field, nil) }
func (q *Query) OrWhereNotNull(field string) *Query      { return q.OrWhereNot(field, nil) }
func (q *Query) OrWhereIn(field string, v any) *Query    { return q.OrWhere(field, "IN", v) }
func (q *Query) OrWhereNotIn(field string, v any) *Query { return q.OrWhere(field, "NOT IN", v) }
func (q *Query) OrWhereBetween(field string, low, high any) *Query {
	return q.OrWhere(field, "BETWEEN", [2]any{low, high})
}
