package yukino_orm

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
)

type aggregate struct{ expr, alias string }

func (q *Query) GroupBy(fields ...string) *Query {
	if len(fields) == 0 {
		q.setErr(errors.New("orm: group columns required"))
	}
	for _, f := range fields {
		q.checkName(f)
	}
	q.groups = append(q.groups, fields...)
	return q
}

func (q *Query) Having(args ...any) *Query { return q.addPredicate(&q.having, false, args...) }
func (q *Query) addAggregate(op, field, alias string) *Query {
	q.checkName(alias)
	col := "*"
	if op != "COUNT" {
		q.checkName(field)
		col = quote(field)
	}
	q.aggregates = append(q.aggregates, aggregate{op + "(" + col + ")", alias})
	return q
}

func (q *Query) CountAs(alias string) *Query      { return q.addAggregate("COUNT", "", alias) }
func (q *Query) SumAs(field, alias string) *Query { return q.addAggregate("SUM", field, alias) }
func (q *Query) AvgAs(field, alias string) *Query { return q.addAggregate("AVG", field, alias) }
func (q *Query) MinAs(field, alias string) *Query { return q.addAggregate("MIN", field, alias) }
func (q *Query) MaxAs(field, alias string) *Query { return q.addAggregate("MAX", field, alias) }

func (q *Query) groupSQL() (string, string, error) {
	if len(q.groups) == 0 || len(q.fields) > 0 {
		return "", "", errors.New("orm: grouped queries require GroupBy without Select")
	}
	cols := make(map[string]bool)
	var projection, group []string
	for _, f := range q.groups {
		key := strings.ToLower(f)
		if cols[key] {
			return "", "", fmt.Errorf("orm: duplicate group column %q", f)
		}
		cols[key] = true
		group = append(group, quote(f))
	}
	projection = append(projection, group...)
	for _, a := range q.aggregates {
		key := strings.ToLower(a.alias)
		if cols[key] {
			return "", "", fmt.Errorf("orm: duplicate alias %q", a.alias)
		}
		cols[key] = true
		projection = append(projection, a.expr+" AS "+quote(a.alias))
	}
	for _, p := range q.having {
		for _, f := range p.columns {
			if !cols[strings.ToLower(f)] {
				return "", "", fmt.Errorf("orm: unknown HAVING column %q", f)
			}
		}
	}
	for _, o := range q.order {
		if !cols[strings.ToLower(o.name)] {
			return "", "", fmt.Errorf("orm: unknown ORDER BY column %q", o.name)
		}
	}
	return strings.Join(projection, ", "), " GROUP BY " + strings.Join(group, ", "), nil
}

func (q *Query) Aggregate(ctx context.Context, out any) error {
	if err := q.validate(); err != nil {
		return err
	}
	if len(q.groups) == 0 {
		return errors.New("orm: GroupBy required")
	}
	return q.Find(ctx, out)
}

var quotedColumn = regexp.MustCompile(`\[[A-Za-z_][A-Za-z0-9_]*\]`)

// SQLite resolves input columns before aliases in HAVING. Expand the aliases
// in the generated expression before binding any user values.
func (q *Query) havingSQL() (string, []any) {
	clauseSQL, args := clause(" HAVING ", q.having)
	expressions := make(map[string]string, len(q.aggregates))
	for _, a := range q.aggregates {
		expressions[strings.ToLower(quote(a.alias))] = a.expr
	}
	sql := quotedColumn.ReplaceAllStringFunc(clauseSQL, func(col string) string {
		if expr, ok := expressions[strings.ToLower(col)]; ok {
			return expr
		}
		return col
	})
	return sql, args
}
