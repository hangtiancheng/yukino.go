package trigger

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
	"time"

	"github.com/hangtiancheng/yukino.go/apps/scheduled_task/common/model/vo"
	"github.com/hangtiancheng/yukino.go/apps/scheduled_task/pkg/pool"
)

type singleTask struct{}

func (singleTask) GetTasksByTime(context.Context, string, int, time.Time, time.Time) ([]*vo.Task, error) {
	return []*vo.Task{{TimerID: 1, RunTimer: time.Now()}}, nil
}

type delayedExecutor struct{ result chan error }

func (delayedExecutor) Start(context.Context)                {}
func (e delayedExecutor) Work(context.Context, string) error { return <-e.result }

func TestBatchWaitsForExecutorResult(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		workers := pool.NewGoWorkerPool(1)
		result := make(chan error, 1)
		w := Worker{pool: workers, task: singleTask{}, executor: delayedExecutor{result}}
		done := make(chan error, 1)
		go func() { done <- w.handleBatch(t.Context(), "minute_1", time.Now(), time.Now().Add(time.Minute)) }()
		synctest.Wait()
		if len(done) != 0 {
			t.Error("batch finished before execution")
		}
		want := errors.New("execution failed")
		result <- want
		if err := <-done; !errors.Is(err, want) {
			t.Errorf("batch returned %v", err)
		}
		workers.Close()
	})
}
