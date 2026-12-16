package timer

import (
	"os"
	"testing"
	"time"

	"github.com/hangtiancheng/yukino.go/apps/scheduled_task/common/model/po"
	"github.com/hangtiancheng/yukino.go/apps/scheduled_task/pkg/mysql"
	driver "gorm.io/driver/mysql"
	"gorm.io/gorm"
)

func TestBatchRetryKeepsCompletedTasks(t *testing.T) {
	dsn := os.Getenv("SCHEDULED_TASK_TEST_DSN")
	if dsn == "" {
		t.Skip("requires SCHEDULED_TASK_TEST_DSN")
	}
	db, err := gorm.Open(driver.Open(dsn), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	defer sqlDB.Close()
	sqlDB.SetMaxOpenConns(1)
	if err := db.Exec(`CREATE TEMPORARY TABLE task (
 id BIGINT UNSIGNED AUTO_INCREMENT PRIMARY KEY, created_at DATETIME, updated_at DATETIME, deleted_at DATETIME,
 app VARCHAR(255), timer_id BIGINT, run_timer DATETIME, output TEXT, cost_time INT, status INT,
 UNIQUE KEY idx_def_timer(timer_id,run_timer))`).Error; err != nil {
		t.Fatal(err)
	}
	dao := NewTimerDAO(&mysql.Client{DB: db})
	at := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	if err := dao.BatchCreateRecords(t.Context(), []*po.Task{{TimerID: 1, RunTimer: at, Status: 2}}); err != nil {
		t.Fatal(err)
	}
	if err := dao.BatchCreateRecords(t.Context(), []*po.Task{{TimerID: 1, RunTimer: at}, {TimerID: 1, RunTimer: at.Add(time.Minute)}}); err != nil {
		t.Fatal(err)
	}
	var statuses []int
	if err := db.Table("task").Order("run_timer").Pluck("status", &statuses).Error; err != nil {
		t.Fatal(err)
	}
	if len(statuses) != 2 || statuses[0] != 2 || statuses[1] != 0 {
		t.Fatalf("statuses = %v", statuses)
	}
}
