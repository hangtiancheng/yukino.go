package yukino_orm

import (
	"context"
	"errors"
)

// Scalar aggregates use the full filtered set before sorting and pagination.
func (q *Query) scalar(ctx context.Context, expr string, out any) error {
	if err := q.validate(); err != nil {
		return err
	}
	if q.grouped() {
		return errors.New("orm: use Aggregate for grouped queries")
	}
	where, args := clause(" WHERE ", q.where)
	return q.engine.runner.QueryRowContext(ctx, "SELECT "+expr+" FROM "+quote(q.table)+where, args...).Scan(out)
}

func (q *Query) Count(ctx context.Context) (int64, error) {
	var n int64
	err := q.scalar(ctx, "COUNT(*)", &n)
	return n, err
}

func (q *Query) CountDistinct(ctx context.Context, field string) (int64, error) {
	if err := validName(field); err != nil {
		return 0, err
	}
	var n int64
	err := q.scalar(ctx, "COUNT(DISTINCT "+quote(field)+")", &n)
	return n, err
}

func (q *Query) Exists(ctx context.Context) (bool, error) {
	if err := q.validate(); err != nil {
		return false, err
	}
	if q.grouped() {
		return false, errors.New("orm: use Aggregate for grouped queries")
	}
	where, args := clause(" WHERE ", q.where)
	var yes bool
	err := q.engine.runner.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM "+quote(q.table)+where+")", args...).Scan(&yes)
	return yes, err
}

func (q *Query) number(ctx context.Context, op, field string) (float64, error) {
	if err := validName(field); err != nil {
		return 0, err
	}
	var n float64
	err := q.scalar(ctx, "COALESCE("+op+"("+quote(field)+"), 0)", &n)
	return n, err
}

func (q *Query) Sum(ctx context.Context, field string) (float64, error) {
	return q.number(ctx, "SUM", field)
}

func (q *Query) Avg(ctx context.Context, field string) (float64, error) {
	return q.number(ctx, "AVG", field)
}

func (q *Query) Min(ctx context.Context, field string) (float64, error) {
	return q.number(ctx, "MIN", field)
}

func (q *Query) Max(ctx context.Context, field string) (float64, error) {
	return q.number(ctx, "MAX", field)
}

func (q *Query) Pluck(ctx context.Context, field string, out any) error {
	if err := q.validate(); err != nil {
		return err
	}
	return q.Clone().Select(field).Find(ctx, out)
}

func (q *Query) Distinct(ctx context.Context, field string) ([]any, error) {
	if err := q.validate(); err != nil {
		return nil, err
	}
	if q.grouped() {
		return nil, errors.New("orm: use Aggregate for grouped queries")
	}
	if err := validName(field); err != nil {
		return nil, err
	}
	stmt, args := q.selectSQL("DISTINCT "+quote(field), "")
	c, err := q.openCursor(ctx, stmt, args)
	if err != nil {
		return nil, err
	}
	var out []any
	err = c.all(&out)
	return out, err
}
