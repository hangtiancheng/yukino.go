package trigger

import (
	"context"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/hangtiancheng/yukino.go/apps/scheduled_task/common/conf"
	"github.com/hangtiancheng/yukino.go/apps/scheduled_task/common/model/vo"
	"github.com/hangtiancheng/yukino.go/apps/scheduled_task/common/utils"
	"github.com/hangtiancheng/yukino.go/apps/scheduled_task/internal/log"
	"github.com/hangtiancheng/yukino.go/apps/scheduled_task/internal/service/executor"

	"github.com/hangtiancheng/yukino.go/apps/scheduled_task/pkg/pool"
	"github.com/hangtiancheng/yukino.go/apps/scheduled_task/pkg/redis"
)

type Worker struct {
	task         taskService
	confProvider confProvider
	pool         pool.WorkerPool
	executor     interface {
		Start(context.Context)
		Work(context.Context, string) error
	}
	lockService *redis.Client
}

func NewWorker(executor *executor.Worker, task *TaskService, lockService *redis.Client, confProvider *conf.TriggerAppConfProvider) *Worker {
	return &Worker{
		executor:     executor,
		task:         task,
		lockService:  lockService,
		pool:         pool.NewGoWorkerPool(confProvider.Get().WorkersNum),
		confProvider: confProvider,
	}
}

func (w *Worker) Start(ctx context.Context) {
	if ctx != nil && w.executor != nil {
		w.executor.Start(ctx)
	}
}

func (w *Worker) Work(ctx context.Context, minuteBucketKey string, ack func()) error {
	if ctx == nil || ack == nil {
		return fmt.Errorf("context and ack callback are required")
	}
	if w.confProvider == nil || w.confProvider.Get() == nil || w.task == nil || w.executor == nil || w.pool == nil {
		return fmt.Errorf("trigger worker dependencies are incomplete")
	}

	startTime, err := getStartMinute(minuteBucketKey)
	if err != nil {
		return err
	}

	conf := w.confProvider.Get()
	gap := time.Duration(conf.ZRangeGapSeconds) * time.Second
	if gap <= 0 {
		return fmt.Errorf("zrange gap must be positive")
	}
	endTime := startTime.Add(time.Minute)
	workCtx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	var wg sync.WaitGroup
	// Anchor windows to the bucket clock. Overdue windows are immediately ready.
	for start := startTime; start.Before(endTime); start = start.Add(gap) {
		if err := waitUntil(workCtx, start); err != nil {
			break
		}
		wg.Go(func() {
			defer reportPanic("trigger batch", cancel)
			if err := w.handleBatch(workCtx, minuteBucketKey, start, minTime(start.Add(gap), endTime)); err != nil {
				cancel(err)
			}
		})
	}
	wg.Wait()
	if err := context.Cause(workCtx); err != nil {
		return err
	}
	ack()
	log.InfoContextf(ctx, "ack success, key: %s", minuteBucketKey)
	return nil
}

// Recover at each goroutine boundary before its wait group can signal success.
func reportPanic(operation string, report func(error)) {
	if fault := recover(); fault != nil {
		report(fmt.Errorf("%s panicked: %v", operation, fault))
	}
}

func waitUntil(ctx context.Context, at time.Time) error {
	if delay := time.Until(at); delay > 0 {
		select {
		case <-ctx.Done():
		case <-time.After(delay):
		}
	}
	return ctx.Err()
}

func minTime(left, right time.Time) time.Time {
	if left.Before(right) {
		return left
	}
	return right
}

func (w *Worker) handleBatch(ctx context.Context, key string, start, end time.Time) error {
	bucket, err := getBucket(key)
	if err != nil {
		return err
	}

	tasks, err := w.task.GetTasksByTime(ctx, key, bucket, start, end)
	if err != nil {
		return err
	}

	// Do not acknowledge the slice or cancel its context while jobs are queued.
	var jobs sync.WaitGroup
	var once sync.Once
	var firstErr error
	report := func(err error) {
		once.Do(func() { firstErr = err })
		log.ErrorContextf(ctx, "executor work failed, err: %v", err)
	}
	sort.SliceStable(tasks, func(i, j int) bool { return tasks[i].RunTimer.Before(tasks[j].RunTimer) })
	for _, task := range tasks {
		if err := waitUntil(ctx, task.RunTimer); err != nil {
			jobs.Wait()
			return err
		}
		jobs.Add(1)
		if err := w.pool.Submit(func() {
			defer jobs.Done()
			defer reportPanic("executor", report)
			if err := w.executor.Work(ctx, utils.UnionTimerIDUnix(task.TimerID, task.RunTimer.UnixMilli())); err != nil {
				report(err)
			}
		}); err != nil {
			jobs.Done()
			jobs.Wait()
			return err
		}
	}
	jobs.Wait()
	return firstErr
}

func getStartMinute(slice string) (time.Time, error) {
	timeBucket := strings.Split(slice, "_")
	if len(timeBucket) != 2 {
		return time.Time{}, fmt.Errorf("invalid format of msg key: %s", slice)
	}

	return utils.GetStartMinute(timeBucket[0])
}

func getBucket(slice string) (int, error) {
	timeBucket := strings.Split(slice, "_")
	if len(timeBucket) != 2 {
		return -1, fmt.Errorf("invalid format of msg key: %s", slice)
	}
	return strconv.Atoi(timeBucket[1])
}

type taskService interface {
	GetTasksByTime(ctx context.Context, key string, bucket int, start, end time.Time) ([]*vo.Task, error)
}

type confProvider interface {
	Get() *conf.TriggerAppConf
}
