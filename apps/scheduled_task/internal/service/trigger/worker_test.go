package trigger

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
	"time"

	"github.com/hangtiancheng/yukino.go/apps/scheduled_task/common/conf"
	"github.com/hangtiancheng/yukino.go/apps/scheduled_task/common/model/vo"
	"github.com/hangtiancheng/yukino.go/apps/scheduled_task/common/utils"
	"github.com/hangtiancheng/yukino.go/apps/scheduled_task/pkg/pool"
)

type singleTask struct{}

func (singleTask) GetTasksByTime(context.Context, string, int, time.Time, time.Time) ([]*vo.Task, error) {
	return []*vo.Task{{TimerID: 1, RunTimer: time.Now()}}, nil
}

type delayedExecutor struct{ result chan error }

func (delayedExecutor) Start(context.Context)                {}
func (e delayedExecutor) Work(context.Context, string) error { return <-e.result }

type panickingExecutor struct{}

func (panickingExecutor) Start(context.Context)              {}
func (panickingExecutor) Work(context.Context, string) error { panic("executor fault") }

type panickingTasks struct{}

func (panickingTasks) GetTasksByTime(context.Context, string, int, time.Time, time.Time) ([]*vo.Task, error) {
	panic("lookup fault")
}

func TestTriggerDoesNotAckPanic(t *testing.T) {
	workers := pool.NewGoWorkerPool(1)
	defer workers.Close()
	w := Worker{pool: workers, executor: panickingExecutor{}, confProvider: conf.NewTriggerAppConfProvider(&conf.TriggerAppConf{ZRangeGapSeconds: 60})}
	for _, source := range []taskService{singleTask{}, panickingTasks{}} {
		w.task = source
		acked := false
		err := w.Work(t.Context(), utils.GetSliceMsgKey(time.Now(), 0), func() { acked = true })
		if err == nil || acked {
			t.Fatalf("%T: panic was treated as success, err=%v acked=%v", source, err, acked)
		}
	}
}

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

type timedTasks struct{ at time.Time }

func (tasks timedTasks) GetTasksByTime(_ context.Context, _ string, _ int, start, end time.Time) ([]*vo.Task, error) {
	if tasks.at.Before(start) || !tasks.at.Before(end) {
		return nil, nil
	}
	return []*vo.Task{{TimerID: 1, RunTimer: tasks.at}}, nil
}

type recordTime struct{ calls chan time.Time }

func (recordTime) Start(context.Context)                {}
func (r recordTime) Work(context.Context, string) error { r.calls <- time.Now(); return nil }

func TestTriggerUsesAbsoluteDeadlines(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		workers := pool.NewGoWorkerPool(1)
		defer workers.Close()
		exec := recordTime{make(chan time.Time, 1)}
		w := Worker{pool: workers, executor: exec, confProvider: conf.NewTriggerAppConfProvider(&conf.TriggerAppConf{ZRangeGapSeconds: 10})}
		now := time.Now().Truncate(time.Minute)
		for _, at := range []time.Time{now.Add(-time.Second), now.Add(8 * time.Second)} {
			w.task = timedTasks{at}
			start := time.Now()
			acked := false
			if err := w.Work(t.Context(), utils.GetSliceMsgKey(at, 0), func() { acked = true }); err != nil {
				t.Fatal(err)
			}
			if !acked || len(exec.calls) != 1 {
				t.Fatal("expected one execution and acknowledgement")
			}
			if got := <-exec.calls; got.Before(at) || (!got.Equal(at) && !got.Equal(start)) {
				t.Errorf("executed at %v, due %v, started %v", got, at, start)
			}
			if at.Before(start) && !time.Now().Equal(start) {
				t.Error("replaying past minute consumed another minute")
			}
		}
	})
}
