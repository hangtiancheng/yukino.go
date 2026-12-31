package task

import (
	"os"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/hangtiancheng/yukino.go/apps/scheduled_task/common/consts"
	"github.com/hangtiancheng/yukino.go/apps/scheduled_task/pkg/mysql"
	driver "gorm.io/driver/mysql"
	"gorm.io/gorm"
)

func TestClaimOnceAndCheckLiveTimer(t *testing.T) {
	dsn := os.Getenv("SCHEDULED_TASK_TEST_DSN")
	if dsn == "" {
		t.Skip("requires SCHEDULED_TASK_TEST_DSN")
	}
	db, err := gorm.Open(driver.Open(dsn), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	conn, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	conn.SetMaxOpenConns(1)
	ctx := t.Context()
	at := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	for _, query := range []string{
		"CREATE TEMPORARY TABLE timer (id BIGINT PRIMARY KEY,status INT,deleted_at DATETIME)",
		"CREATE TEMPORARY TABLE task (timer_id BIGINT,run_timer DATETIME,status INT,updated_at DATETIME,deleted_at DATETIME,output VARCHAR(256),cost_time INT,PRIMARY KEY(timer_id,run_timer))",
		"INSERT INTO timer VALUES (1,1,NULL)",
		"INSERT INTO task(timer_id,run_timer,status) VALUES (1,'2026-01-01',0)",
	} {
		if err := db.Exec(query).Error; err != nil {
			t.Fatal(err)
		}
	}
	dao := NewTaskDAO(&mysql.Client{DB: db})
	if ok, err := dao.Claim(ctx, 1, at); ok || err != nil {
		t.Fatalf("disabled claim %t %v", ok, err)
	}
	if err := db.Exec("UPDATE timer SET status=2").Error; err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	var winners atomic.Int32
	for range 12 {
		wg.Go(func() {
			ok, err := dao.Claim(ctx, 1, at)
			if err != nil {
				t.Error(err)
			}
			if ok {
				winners.Add(1)
			}
		})
	}
	wg.Wait()
	if winners.Load() != 1 {
		t.Fatalf("claims %d", winners.Load())
	}
	if err := dao.Finish(ctx, 1, at, consts.Succeed, "{}", time.Second); err != nil {
		t.Fatal(err)
	}
	if ok, err := dao.Claim(ctx, 1, at); ok || err != nil {
		t.Fatalf("completed claim %t %v", ok, err)
	}
}
