package trigger

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/hangtiancheng/yukino.go/apps/scheduled_task/common/conf"
	"github.com/hangtiancheng/yukino.go/apps/scheduled_task/common/model/vo"
	"github.com/hangtiancheng/yukino.go/apps/scheduled_task/common/utils"
	"github.com/hangtiancheng/yukino.go/apps/scheduled_task/internal/log"
	"github.com/hangtiancheng/yukino.go/apps/scheduled_task/internal/service/executor"
	"github.com/hangtiancheng/yukino.go/apps/scheduled_task/pkg/concurrency"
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
	ticker := time.NewTicker(gap)
	defer ticker.Stop()

	endTime := startTime.Add(time.Minute)
	workCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	notifier := concurrency.NewSafeChan(int(time.Minute/gap) + 2)
	defer notifier.Close()

	var wg sync.WaitGroup
	submitBatch := func(start time.Time) {
		wg.Go(func() {
			if err := w.handleBatch(workCtx, minuteBucketKey, start, minTime(start.Add(gap), endTime)); err != nil {
				notifier.Put(err)
			}
		})
	}
	submitBatch(startTime)

loop:
	for {
		select {
		case <-ctx.Done():
			cancel()
			wg.Wait()
			return ctx.Err()
		case e := <-notifier.GetChan():
			if batchErr, ok := e.(error); ok {
				cancel()
				wg.Wait()
				return batchErr
			}
		case <-ticker.C:
		}

		if startTime = startTime.Add(gap); !startTime.Before(endTime) {
			break loop
		}

		submitBatch(startTime)
	}

	wg.Wait()
	if err := ctx.Err(); err != nil {
		return err
	}
	select {
	case e := <-notifier.GetChan():
		err, _ = e.(error)
		return err
	default:
	}

	ack()
	log.InfoContextf(ctx, "ack success, key: %s", minuteBucketKey)
	return nil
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
	for _, task := range tasks {
		jobs.Add(1)
		if err := w.pool.Submit(func() {
			defer jobs.Done()
			if err := w.executor.Work(ctx, utils.UnionTimerIDUnix(task.TimerID, task.RunTimer.UnixMilli())); err != nil {
				once.Do(func() { firstErr = err })
				log.ErrorContextf(ctx, "executor work failed, err: %v", err)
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
