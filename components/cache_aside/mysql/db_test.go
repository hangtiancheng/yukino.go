package mysql

import (
	"slices"
	"testing"

	"gorm.io/driver/mysql"
	"gorm.io/gorm"

	"github.com/hangtiancheng/yukino.go/components/cache_aside/example"
)

func TestPutIncludesZeroValueOnDuplicate(t *testing.T) {
	db, err := gorm.Open(mysql.New(mysql.Config{SkipInitializeWithVersion: true}), &gorm.Config{DryRun: true, DisableAutomaticPing: true, SkipDefaultTransaction: true})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Callback().Create().After("gorm:create").Register("test:duplicate", func(tx *gorm.DB) { tx.AddError(gorm.ErrDuplicatedKey) }); err != nil {
		t.Fatal(err)
	}
	var args []any
	if err := db.Callback().Update().After("gorm:update").Register("test:values", func(tx *gorm.DB) { args = slices.Clone(tx.Statement.Vars) }); err != nil {
		t.Fatal(err)
	}
	if err := NewWithGorm(db).Put(t.Context(), &example.Example{Key_: "key", Data: ""}); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(args, any("")) {
		t.Fatalf("missing empty data field: %v", args)
	}
}
