package executor

import (
	"context"
	"errors"
	"testing"

	"github.com/hangtiancheng/yukino.go/apps/scheduled_task/common/model/po"
	timer_dao "github.com/hangtiancheng/yukino.go/apps/scheduled_task/internal/dao/timer"
	"gorm.io/gorm"
)

type missingTimerDAO struct {
	timerDAO
	err error
}

func (d missingTimerDAO) GetTimer(context.Context, ...timer_dao.Option) (*po.Timer, error) {
	return nil, d.err
}

func TestExecutorSkipsDeletedTimersButReportsLookupFailures(t *testing.T) {
	service := &TimerService{timerDAO: missingTimerDAO{err: gorm.ErrRecordNotFound}}
	worker := Worker{timerService: service}
	if err := worker.executeAndPostProcess(t.Context(), 1, 0); err != nil {
		t.Fatalf("deleted timer failed the batch: %v", err)
	}
	want := errors.New("database unavailable")
	service.timerDAO = missingTimerDAO{err: want}
	if err := worker.executeAndPostProcess(t.Context(), 1, 0); !errors.Is(err, want) {
		t.Fatalf("expected lookup error, got %v", err)
	}
}
