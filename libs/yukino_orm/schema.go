package yukino_orm

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"reflect"
	"regexp"
	"strings"
	"time"
)

var identifier = regexp.MustCompile("^[A-Za-z_][A-Za-z0-9_]*$")

func validName(s string) error {
	if !identifier.MatchString(s) {
		return fmt.Errorf("orm: invalid identifier %q", s)
	}
	return nil
}

// Bracket quoting keeps a missing column from being read as a string literal.
func quote(s string) string { return "[" + s + "]" }
func columnList(names []string) (string, error) {
	cols := make([]string, len(names))
	for i, n := range names {
		if err := validName(n); err != nil {
			return "", err
		}
		cols[i] = quote(n)
	}
	return strings.Join(cols, ", "), nil
}

type field struct {
	name                                 string
	index                                int
	typ                                  reflect.Type
	pk, auto, unique, notNull, omitEmpty bool
}

func fieldsOf(t reflect.Type) ([]field, error) {
	var fields []field
	seen := make(map[string]bool)
	for i := 0; i < t.NumField(); i++ {
		sf := t.Field(i)
		if !sf.IsExported() {
			continue
		}
		parts := strings.Split(sf.Tag.Get("db"), ",")
		name := parts[0]
		if name == "-" {
			continue
		}
		if name == "" {
			name = toSnake(sf.Name)
		}
		if err := validName(name); err != nil {
			return nil, err
		}
		if seen[strings.ToLower(name)] {
			return nil, fmt.Errorf("orm: duplicate field %q", name)
		}
		seen[strings.ToLower(name)] = true
		f := field{name: name, index: i, typ: sf.Type}
		for _, opt := range parts[1:] {
			switch opt {
			case "pk":
				f.pk = true
			case "auto":
				f.auto = true
				f.pk = true
			case "unique":
				f.unique = true
			case "notnull":
				f.notNull = true
			case "omitempty":
				f.omitEmpty = true
			default:
				return nil, fmt.Errorf("orm: unknown db option %q for %s", opt, name)
			}
		}
		fields = append(fields, f)
	}
	if len(fields) == 0 {
		return nil, errors.New("orm: no mapped fields")
	}
	return fields, nil
}

func columnType(t reflect.Type) string {
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	switch t {
	case reflect.TypeFor[time.Time](), reflect.TypeFor[sql.NullTime]():
		return "DATETIME"
	case reflect.TypeFor[sql.NullString]():
		return "TEXT"
	case reflect.TypeFor[sql.NullFloat64]():
		return "REAL"
	case reflect.TypeFor[sql.NullInt64](), reflect.TypeFor[sql.NullInt32](), reflect.TypeFor[sql.NullInt16](), reflect.TypeFor[sql.NullByte](), reflect.TypeFor[sql.NullBool]():
		return "INTEGER"
	}
	switch t.Kind() {
	case reflect.Bool, reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64, reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return "INTEGER"
	case reflect.Float32, reflect.Float64:
		return "REAL"
	case reflect.String:
		return "TEXT"
	case reflect.Slice:
		if t.Elem().Kind() == reflect.Uint8 {
			return "BLOB"
		}
	}
	return ""
}

// CreateTable creates a missing table. Existing schemas are left untouched.
func (e *Engine) CreateTable(ctx context.Context, model any) error {
	name := TableName(model)
	if name == "" {
		return ErrTableRequired
	}
	if err := validName(name); err != nil {
		return err
	}
	t := reflect.TypeOf(model)
	for t.Kind() == reflect.Pointer || t.Kind() == reflect.Slice || t.Kind() == reflect.Array {
		t = t.Elem()
	}
	fields, err := fieldsOf(t)
	if err != nil {
		return err
	}
	var defs []string
	for _, f := range fields {
		typ := columnType(f.typ)
		if typ == "" || f.auto && typ != "INTEGER" {
			return fmt.Errorf("orm: invalid type %s for %s", f.typ, f.name)
		}
		def := quote(f.name) + " " + typ
		if f.pk {
			def += " PRIMARY KEY"
		}
		if f.auto {
			def += " AUTOINCREMENT"
		}
		if f.notNull || f.pk {
			def += " NOT NULL"
		}
		if f.unique {
			def += " UNIQUE"
		}
		defs = append(defs, def)
	}
	_, err = e.Exec(ctx, "CREATE TABLE IF NOT EXISTS "+quote(name)+" ("+strings.Join(defs, ", ")+")")
	return err
}

func (q *Query) CreateIndex(ctx context.Context, name string, unique bool, columns ...string) error {
	if err := q.plainTable(); err != nil {
		return err
	}
	if err := validName(name); err != nil {
		return err
	}
	if len(columns) == 0 {
		return errors.New("orm: index columns required")
	}
	cols, err := columnList(columns)
	if err != nil {
		return err
	}
	prefix := "CREATE "
	if unique {
		prefix += "UNIQUE "
	}
	_, err = q.engine.Exec(ctx, prefix+"INDEX IF NOT EXISTS "+quote(name)+" ON "+quote(q.table)+" ("+cols+")")
	return err
}

func (q *Query) DropTable(ctx context.Context) error {
	if err := q.plainTable(); err != nil {
		return err
	}
	_, err := q.engine.Exec(ctx, "DROP TABLE IF EXISTS "+quote(q.table))
	return err
}
