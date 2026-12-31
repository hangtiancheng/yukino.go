package yukino_orm

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

type testUser struct {
	ID        int64  `db:"id,auto"`
	Name      string `db:"display_name,notnull"`
	Email     string `db:"email,unique"`
	Age       int
	City      string
	Active    bool
	CreatedAt time.Time
	Note      *string
	Photo     []byte
	Ignored   string `db:"-"`
}

func check(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func openTestEngine(t *testing.T, dsn string) *Engine {
	t.Helper()
	e, err := NewEngine(t.Context(), dsn)
	check(t, err)
	t.Cleanup(func() { check(t, e.Close()) })
	return e
}

func seeded(t *testing.T) *Engine {
	t.Helper()
	ctx := t.Context()
	e := openTestEngine(t, ":memory:")
	check(t, e.CreateTable(ctx, testUser{}))
	note := "one"
	users := []testUser{
		{Name: "Ada", Email: "a@x", Age: 21, City: "Oslo", Active: true, CreatedAt: time.Date(2025, 1, 2, 3, 4, 5, 0, time.UTC), Note: &note, Photo: []byte{0, 1, 255}},
		{Name: "Bo", Email: "b@x", Age: 17, City: "Lima"},
		{Name: "Cy", Email: "c@x", Age: 42, City: "Oslo"},
	}
	r, err := e.Model(&users).Insert(ctx, users)
	check(t, err)
	n, err := r.RowsAffected()
	check(t, err)
	if n != 3 {
		t.Fatalf("inserted %d", n)
	}
	return e
}

func TestFileAndSchema(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "data file.sqlite")
	e := openTestEngine(t, path)
	check(t, e.CreateTable(ctx, &testUser{}))
	q := e.Model(testUser{})
	check(t, q.CreateIndex(ctx, "by_city_age", false, "city", "age"))
	check(t, q.CreateIndex(ctx, "by_city_age", false, "city", "age"))
	r, err := q.Insert(ctx, map[string]any{"display_name": "a", "email": "a", "age": 34})
	check(t, err)
	id, err := r.LastInsertId()
	check(t, err)
	if id != 1 {
		t.Fatalf("got id %d", id)
	}
	check(t, e.Close())
	again := openTestEngine(t, path)
	check(t, again.CreateTable(ctx, testUser{}))
	var out struct {
		Name string `db:"display_name"`
	}
	check(t, again.Table("test_users").Where("id", id).First(ctx, &out))
	if out.Name != "a" {
		t.Fatal(out)
	}
	var n int
	check(t, again.DB().QueryRowContext(ctx, "SELECT count(*) FROM sqlite_schema WHERE type='index' AND name='by_city_age'").Scan(&n))
	if n != 1 {
		t.Fatal("missing index")
	}
	check(t, again.Model(testUser{}).DropTable(ctx))
	if _, err := again.Model(testUser{}).Count(ctx); err == nil {
		t.Fatal("table still present")
	}
}

func TestStructMapping(t *testing.T) {
	ctx := t.Context()
	q := seeded(t).Model(testUser{})
	var out []*testUser
	check(t, q.OrderBy("id").Find(ctx, &out))
	if len(out) != 3 || out[0].ID != 1 || out[0].Name != "Ada" || out[0].Note == nil || *out[0].Note != "one" || !out[0].Active || out[1].Note != nil || !slices.Equal(out[0].Photo, []byte{0, 1, 255}) || out[0].CreatedAt.Year() != 2025 {
		t.Fatalf("unexpected users: %+v", out)
	}
	var maps []map[string]any
	check(t, q.Clone().Select("id", "display_name").Limit(1).Find(ctx, &maps))
	if len(maps) != 1 || maps[0]["display_name"] != "Ada" || len(maps[0]) != 2 {
		t.Fatal(maps)
	}
	var user testUser
	check(t, q.Clone().Select("age").Offset(1).First(ctx, &user))
	if user.Name != "" || user.Age != 17 {
		t.Fatal(user)
	}
	if err := q.Where("age", "<", 1).First(ctx, &user); !errors.Is(err, sql.ErrNoRows) {
		t.Fatal(err)
	}
}

func TestFilters(t *testing.T) {
	ctx := t.Context()
	e := seeded(t)
	q := func() *Query { return e.Model(testUser{}) }
	cases := []struct {
		q *Query
		n int64
	}{
		{q().Where("age", ">", 18).Where("age", "<", 30), 1},
		{q().Where("age", ">", 18).Where("age", ">", 28), 1},
		{q().WhereIn("age", []int{17, 21}), 2},
		{q().WhereNotIn("age", []int{17, 21}), 1},
		{q().WhereIn("age", []int{}), 0},
		{q().WhereBetween("age", 17, 21), 2},
		{q().WhereNotBetween("age", 17, 21), 1},
		{q().WhereNull("note"), 2},
		{q().WhereNotNull("note"), 1},
		{q().Where("city", "Oslo").Where("note", nil), 1},
		{q().WhereLike("display_name", "A_a"), 1},
		{q().WhereILike("display_name", "a%"), 1},
		{q().Where("display_name", "' OR 1=1 --"), 0},
		{q().Where(map[string]any{"active": true, "age": 21}), 1},
		{q().Where("display_name", "Bo").OrWhere(map[string]any{"age": 21, "active": true}), 2},
		{q().OrWhere("city", "Lima").OrWhereBetween("age", 20, 40), 2},
		{q().WhereNot("city", "Oslo").OrWhereNotNull("note"), 2},
		{q().Where("age", 42).OrWhereIn("age", []int{17}), 2},
		{q().Where("age", 17).OrWhere("city", "Oslo").Where("active", true), 2},
	}
	for i, c := range cases {
		n, err := c.q.Count(ctx)
		if err != nil || n != c.n {
			t.Errorf("case %d: %d, %v, want %d", i, n, err, c.n)
		}
		yes, err := c.q.Exists(ctx)
		if err != nil || yes != (c.n > 0) {
			t.Errorf("exists case %d: %t %v", i, yes, err)
		}
	}
}

func TestParameterBindingAndClone(t *testing.T) {
	q := seeded(t).Table("test_users").Where(map[string]any{"city": "Oslo", "active": true})
	fields := []string{"age"}
	q.Select(fields...)
	fields[0] = "id"
	child := q.Clone().WhereIn("age", []int{20, 21}).OrderBy("age", "desc").Offset(1)
	stmt, args, err := child.SQL()
	check(t, err)
	if stmt != "SELECT [age] FROM [test_users] WHERE ([active] = ? AND [city] = ?) AND [age] IN (?,?) ORDER BY [age] DESC LIMIT -1 OFFSET ?" || !reflect.DeepEqual(args, []any{true, "Oslo", 20, 21, int64(1)}) {
		t.Fatalf("%s %#v", stmt, args)
	}
	var ages []int
	check(t, q.Find(t.Context(), &ages))
	if !slices.Equal(ages, []int{21}) {
		t.Fatal(ages)
	}
}

func TestUpdatesAndUpsert(t *testing.T) {
	ctx := t.Context()
	e := seeded(t)
	q := e.Model(testUser{})
	a := q.Clone().Where("id", 1)
	n, err := a.Increment(ctx, "age", 4)
	check(t, err)
	if n != 1 {
		t.Fatal(n)
	}
	_, err = a.Decrement(ctx, "age")
	check(t, err)
	var age int
	check(t, a.Clone().Select("age").First(ctx, &age))
	if age != 24 {
		t.Fatal(age)
	}
	_, err = a.Update(ctx, struct {
		ID   int `db:"id,pk"`
		Age  int
		City string `db:",omitempty"`
	}{ID: 99})
	check(t, err)
	var row testUser
	check(t, a.First(ctx, &row))
	if row.Age != 0 || row.City != "Oslo" {
		t.Fatal(row)
	}
	_, err = q.Upsert(ctx, map[string]any{"email": "a@x", "display_name": "Changed"}, "email")
	check(t, err)
	_, err = q.Upsert(ctx, map[string]any{"email": "d@x", "display_name": "Dee"}, "email")
	check(t, err)
	check(t, a.First(ctx, &row))
	if row.Name != "Changed" || row.City != "Oslo" {
		t.Fatal(row)
	}
	n, err = q.Clone().Where("email", "d@x").Delete(ctx)
	check(t, err)
	if n != 1 {
		t.Fatal(n)
	}
	n, err = q.Clone().AllowAll().Update(ctx, map[string]any{"age": 10})
	check(t, err)
	if n != 3 {
		t.Fatal(n)
	}
	if n, err = q.AllowAll().Delete(ctx); err != nil || n != 3 {
		t.Fatalf("delete %d %v", n, err)
	}
}

func TestBatchInsertIsAtomic(t *testing.T) {
	ctx := t.Context()
	q := seeded(t).Model(testUser{})
	if _, err := q.Insert(ctx, testUser{Email: "new"}, testUser{Email: "a@x"}); err == nil {
		t.Fatal("expected unique constraint")
	}
	if _, err := q.Insert(ctx, map[string]any{"age": 1}, map[string]any{"city": "a"}); err == nil {
		t.Fatal("mismatched columns")
	}
	if n, err := q.Count(ctx); err != nil || n != 3 {
		t.Fatalf("count %d: %v", n, err)
	}
}

func TestScalarAndGroupedQueries(t *testing.T) {
	ctx := t.Context()
	q := seeded(t).Model(testUser{})
	for i, op := range []func(context.Context, string) (float64, error){q.Sum, q.Avg, q.Min, q.Max} {
		n, err := op(ctx, "age")
		check(t, err)
		if math.Abs(n-[]float64{80, 80.0 / 3, 17, 42}[i]) > 1e-9 {
			t.Fatalf("op %d: %v", i, n)
		}
	}
	if n, err := q.Clone().Where("age", 0).Avg(ctx, "age"); err != nil || n != 0 {
		t.Fatalf("empty avg %v %v", n, err)
	}
	if n, err := q.CountDistinct(ctx, "city"); err != nil || n != 2 {
		t.Fatalf("distinct count %d %v", n, err)
	}
	cities, err := q.Clone().OrderBy("city").Distinct(ctx, "city")
	check(t, err)
	if !reflect.DeepEqual(cities, []any{"Lima", "Oslo"}) {
		t.Fatal(cities)
	}
	var names []string
	check(t, q.Clone().OrderBy("age", "DESC").Offset(1).Limit(1).Pluck(ctx, "display_name", &names))
	if !slices.Equal(names, []string{"Ada"}) {
		t.Fatal(names)
	}
	var totals []struct {
		City                       string
		N, Total, Youngest, Oldest int
		Mean                       float64
	}
	grouped := q.Clone().Where("age", ">", 10).GroupBy("city").CountAs("n").SumAs("age", "total").MinAs("age", "youngest").MaxAs("age", "oldest").AvgAs("age", "mean").Having("n", ">", 1).OrderBy("total", "desc")
	check(t, grouped.Aggregate(ctx, &totals))
	if len(totals) != 1 || totals[0].N != 2 || totals[0].City != "Oslo" || totals[0].Total != 63 || totals[0].Youngest != 21 || totals[0].Oldest != 42 || totals[0].Mean != 31.5 {
		t.Fatalf("totals %+v", totals)
	}
	if _, err := grouped.Count(ctx); err == nil {
		t.Fatal("accepted group state in scalar query")
	}
}

func TestCursorLifetime(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	q := seeded(t).Model(testUser{}).OrderBy("id")
	sentinel := errors.New("early exit")
	if err := q.Each(ctx, func(c *Cursor) error {
		var u testUser
		if err := c.Decode(&u); err != nil {
			return err
		}
		if u.Name != "Ada" {
			t.Fatal(u)
		}
		return sentinel
	}); !errors.Is(err, sentinel) {
		t.Fatal(err)
	}
	c, err := q.Select("id", "note").Cursor(ctx)
	check(t, err)
	defer c.Close()
	n := 0
	for c.Next() {
		var id int
		var note sql.NullString
		check(t, c.Scan(&id, &note))
		if note.Valid != (id == 1) {
			t.Fatal(note)
		}
		n++
	}
	check(t, c.Err())
	if n != 3 {
		t.Fatal(n)
	}
}

func TestTransactionAndSequences(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	e := seeded(t)
	sentinel := errors.New("rollback")
	write := func(tx *Engine) error {
		_, err := tx.Model(testUser{}).Where("id", 1).Update(ctx, map[string]any{"age": 999})
		if err != nil {
			return err
		}
		if _, err = tx.NextSequence(ctx, "orders"); err != nil {
			return err
		}
		return sentinel
	}
	if err := e.Transaction(ctx, write); !errors.Is(err, sentinel) {
		t.Fatal(err)
	}
	func() {
		defer func() {
			if recover() != sentinel {
				t.Fatal("panic not propagated")
			}
		}()
		_ = e.Transaction(ctx, func(tx *Engine) error { panic(write(tx)) })
	}()
	if yes, err := e.Table("test_users").Where("age", 999).Exists(ctx); err != nil || yes {
		t.Fatalf("rollback %v %v", yes, err)
	}
	check(t, e.Transaction(ctx, func(tx *Engine) error {
		if n, err := tx.NextSequence(ctx, "orders"); err != nil || n != 1 {
			return fmt.Errorf("sequence %d %v", n, err)
		}
		_, err := tx.Table("test_users").Where("id", 1).Delete(ctx)
		return err
	}))
	if n, err := e.NextSequence(ctx, "orders"); err != nil || n != 2 {
		t.Fatalf("next %d %v", n, err)
	}
	if n, err := e.Model(testUser{}).Count(ctx); err != nil || n != 2 {
		t.Fatalf("commit %d %v", n, err)
	}
}

func TestConcurrentFileSequence(t *testing.T) {
	e := openTestEngine(t, filepath.Join(t.TempDir(), "counter.sqlite"))
	var wg sync.WaitGroup
	const count = 16
	ids := make(chan int64, count)
	for range count {
		wg.Go(func() {
			id, err := e.NextSequence(t.Context(), "invoice")
			if err != nil {
				t.Error(err)
				return
			}
			ids <- id
		})
	}
	wg.Wait()
	close(ids)
	seen := map[int64]bool{}
	for id := range ids {
		if seen[id] || id < 1 || id > count {
			t.Fatal(id)
		}
		seen[id] = true
	}
	if len(seen) != count {
		t.Fatal(seen)
	}
}

func TestForeignKeysAndCancellation(t *testing.T) {
	e := openTestEngine(t, ":memory:")
	ctx := t.Context()
	_, err := e.Exec(ctx, "CREATE TABLE parents(id INTEGER PRIMARY KEY)")
	check(t, err)
	_, err = e.Exec(ctx, "CREATE TABLE children(id INTEGER REFERENCES parents(id))")
	check(t, err)
	if _, err = e.Table("children").Insert(ctx, map[string]int{"id": 1}); err == nil {
		t.Fatal("expected foreign key error")
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err = e.Table("parents").Count(cancelled); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

func TestInvalidQueries(t *testing.T) {
	e := seeded(t)
	ctx := t.Context()
	q := func() *Query { return e.Model(testUser{}) }
	for i, bad := range []*Query{
		e.Table("x; DROP TABLE test_users"), e.Model(42), e.Table(""), q().Where("x] OR 1", 1), q().Where("age", "?; DROP", 1),
		q().Where("age", "between", []int{1}), q().WhereIn("age", 42), q().WhereNotIn("age", []int{}),
		q().Where(map[string]any{}), q().WhereNotNull(""), q().Where("age", ">", nil), q().Select("name, email"), q().OrderBy("id", "asc;"),
		q().Offset(-1), q().Limit(-1), q().GroupBy("age").CountAs("AGE"), q().GroupBy("age").CountAs("total").SumAs("age", "total"),
		q().GroupBy("city").Having("other", 1), q().GroupBy("city").OrderBy("other"), q().GroupBy("age").Select("age"), q().CountAs("n"),
	} {
		if _, _, err := bad.SQL(); err == nil {
			t.Errorf("case %d accepted", i)
		}
	}
	if _, err := q().Delete(ctx); !errors.Is(err, ErrMissingWhere) {
		t.Fatal(err)
	}
	if _, err := q().Update(ctx, map[string]any{"age": 1}); !errors.Is(err, ErrMissingWhere) {
		t.Fatal(err)
	}
	if _, err := q().Where("id", 1).Limit(1).Delete(ctx); err == nil {
		t.Fatal("accepted limit on delete")
	}
	if _, err := q().Where("id", 1).Insert(ctx, testUser{}); err == nil {
		t.Fatal("accepted filtered insert")
	}
	if _, err := q().Insert(ctx, map[string]any{"name]": 1}); err == nil {
		t.Fatal("accepted bad field")
	}
	if err := q().CreateIndex(ctx, "idx", false, "age]"); err == nil {
		t.Fatal("accepted bad index")
	}
	if _, err := q().Sum(ctx, "age)"); err == nil {
		t.Fatal("accepted bad aggregate")
	}
	if err := q().Find(ctx, []testUser{}); err == nil {
		t.Fatal("accepted non-pointer")
	}
	var out []int
	if err := q().Select("missing").Find(ctx, &out); err == nil {
		t.Fatal("read non-existent field")
	}
	if _, err := NewEngine(ctx, "  "); err == nil {
		t.Fatal("blank path")
	}
	if _, err := e.NextSequence(ctx, ""); err == nil {
		t.Fatal("blank sequence")
	}
	if err := e.CreateTable(ctx, struct{}{}); err == nil {
		t.Fatal("unnamed model")
	}
}

func TestTableName(t *testing.T) {
	type APIKey struct{}
	type City struct{}
	for name, model := range map[string]any{"api_keys": &[]*APIKey{}, "cities": City{}, "test_users": (*testUser)(nil)} {
		if got := TableName(model); got != name {
			t.Errorf("%s != %s", got, name)
		}
	}
	if got := toSnake("UserID"); !strings.EqualFold(got, "user_id") {
		t.Fatal(got)
	}
}

func TestHavingAliasCanMatchInputName(t *testing.T) {
	q := seeded(t).Model(testUser{}).GroupBy("city").SumAs("age", "age").Having("age", ">", 50)
	var rows []struct {
		City string
		Age  int
	}
	check(t, q.Aggregate(t.Context(), &rows))
	if len(rows) != 1 || rows[0].Age != 63 {
		t.Fatalf("unexpected totals: %+v", rows)
	}
}

func TestTypedNilAndNullableScalars(t *testing.T) {
	ctx := t.Context()
	q := seeded(t).Model(testUser{})
	var note *string
	n, err := q.Clone().Where("note", note).Count(ctx)
	check(t, err)
	if n != 2 {
		t.Fatalf("typed nil matched %d rows", n)
	}
	var notes []*string
	check(t, q.OrderBy("id").Pluck(ctx, "note", &notes))
	if len(notes) != 3 || notes[0] == nil || *notes[0] != "one" || notes[1] != nil {
		t.Fatal(notes)
	}
}

func TestTransactionIsolationAndRawSQL(t *testing.T) {
	ctx := t.Context()
	e := seeded(t)
	var saved *Engine
	check(t, e.Transaction(ctx, func(tx *Engine) error {
		saved = tx
		if err := tx.Transaction(ctx, func(*Engine) error { return nil }); err == nil {
			t.Fatal("nested transaction")
		}
		if err := tx.Close(); err == nil {
			t.Fatal("transaction closed pool")
		}
		if _, err := tx.Exec(ctx, "UPDATE test_users SET age=? WHERE id=?", 25, 1); err != nil {
			return err
		}
		rows, err := tx.Query(ctx, "SELECT age FROM test_users WHERE id=?", 1)
		if err != nil {
			return err
		}
		defer rows.Close()
		var age int
		if !rows.Next() {
			t.Fatal("no row")
		}
		if err = rows.Scan(&age); err != nil {
			return err
		}
		if age != 25 {
			t.Fatal(age)
		}
		return rows.Err()
	}))
	if _, err := saved.Table("test_users").Count(ctx); !errors.Is(err, sql.ErrTxDone) {
		t.Fatalf("transaction reused: %v", err)
	}
}

func TestSQLiteURIAndQuotedColumns(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "orders.sqlite")
	e := openTestEngine(t, "file:"+path+"?_busy_timeout=1250")
	_, err := e.Exec(ctx, "CREATE TABLE [order] ([select] TEXT PRIMARY KEY)")
	check(t, err)
	value := "O'Reilly; [order] ?"
	q := e.Table("order")
	_, err = q.Insert(ctx, map[string]string{"select": value})
	check(t, err)
	r, err := q.Upsert(ctx, map[string]string{"select": value}, "select")
	check(t, err)
	n, err := r.RowsAffected()
	check(t, err)
	if n != 0 {
		t.Fatal("key-only conflict updated a row")
	}
	var timeout int
	check(t, e.DB().QueryRowContext(ctx, "PRAGMA busy_timeout").Scan(&timeout))
	if timeout != 1250 {
		t.Fatal(timeout)
	}
	check(t, e.Close())
	ro := openTestEngine(t, "file:"+path+"?mode=ro")
	var got string
	check(t, ro.Table("order").Where("select", value).First(ctx, &got))
	if got != value {
		t.Fatal(got)
	}
	if _, err = ro.Table("order").AllowAll().Delete(ctx); err == nil {
		t.Fatal("read-only write succeeded")
	}
}

func TestRejectAmbiguousMapWrites(t *testing.T) {
	ctx := t.Context()
	q := seeded(t).Model(testUser{})
	if _, err := q.Insert(ctx, map[string]any{"display_name": "A", "DISPLAY_NAME": "B"}); err == nil {
		t.Error("insert accepted conflicting values for the same column")
	}
	if _, err := q.Clone().Where("id", 1).Update(ctx, map[string]int{"age": 20, "AGE": 30}); err == nil {
		t.Error("update accepted conflicting values for the same column")
	}
	if _, err := q.Upsert(ctx, map[string]any{"EMAIL": "a@x", "display_name": "Ada"}, "email"); err != nil {
		t.Errorf("conflict key should match case-insensitively: %v", err)
	}
}

func TestNilBlobFilter(t *testing.T) {
	ctx := t.Context()
	q := seeded(t).Model(testUser{})
	var photo []byte
	n, err := q.Where("photo", photo).Count(ctx)
	check(t, err)
	if n != 2 {
		t.Fatalf("matched %d NULL photos, want 2", n)
	}
}
