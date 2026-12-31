package time_wheel

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	time_wheel_http "github.com/hangtiancheng/yukino.go/components/time_wheel/pkg/http"
	"github.com/hangtiancheng/yukino.go/components/time_wheel/pkg/redis"
)

type RedisDelayTask struct {
	Key         string            `json:"key"`
	CallbackURL string            `json:"callback_url"`
	Method      string            `json:"method"`
	Req         any               `json:"req"`
	Header      map[string]string `json:"header"`
}

type RedisDelayQueue struct {
	sync.Once
	redisClient *redis.Client
	httpClient  *time_wheel_http.Client
	stopChan    chan struct{}
	ctx         context.Context
	cancel      context.CancelFunc
	done        chan struct{}
	dispatchWG  sync.WaitGroup
	ticker      *time.Ticker
}

func NewRedisDelayQueue(redisClient *redis.Client, httpClient *time_wheel_http.Client) *RedisDelayQueue {
	ctx, cancel := context.WithCancel(context.Background())
	r := RedisDelayQueue{
		ctx:         ctx,
		cancel:      cancel,
		done:        make(chan struct{}),
		ticker:      time.NewTicker(time.Second),
		redisClient: redisClient,
		httpClient:  httpClient,
		stopChan:    make(chan struct{}),
	}

	go r.run()
	return &r
}

func (r *RedisDelayQueue) Stop() {
	r.Do(func() {
		r.cancel()
		close(r.stopChan)
		r.ticker.Stop()
	})
	<-r.done
	r.dispatchWG.Wait()
}

func (r *RedisDelayQueue) AddTask(ctx context.Context, key string, task *RedisDelayTask, executeAt time.Time) error {
	if ctx == nil || r.redisClient == nil {
		return fmt.Errorf("context and redis client are required")
	}
	if key == "" {
		return fmt.Errorf("empty task key")
	}
	if err := r.addTaskPreCheck(task); err != nil {
		return err
	}

	taskCopy := *task
	taskCopy.Key = key
	taskBody, err := json.Marshal(&taskCopy)
	if err != nil {
		return fmt.Errorf("marshal task %s: %w", key, err)
	}
	_, err = r.redisClient.Eval(ctx, LuaAddTasks, 2, []any{
		r.getTaskQueueKey(),
		r.getTaskIndexKey(),
		taskScore(executeAt),
		string(taskBody),
		key,
	})
	return err
}

func (r *RedisDelayQueue) RemoveTask(ctx context.Context, key string, executeAt time.Time) error {
	if ctx == nil || r.redisClient == nil {
		return fmt.Errorf("context and redis client are required")
	}
	if key == "" {
		return fmt.Errorf("empty task key")
	}
	_, err := r.redisClient.Eval(ctx, LuaDeleteTask, 2, []any{
		r.getTaskQueueKey(),
		r.getTaskIndexKey(),
		key,
	})
	return err
}

func (r *RedisDelayQueue) run() {
	defer close(r.done)
	for {
		select {
		case <-r.stopChan:
			return
		case <-r.ticker.C:
			r.executeTasks()
		}
	}
}

func (r *RedisDelayQueue) executeTasks() {
	defer func() {
		if err := recover(); err != nil {
			slog.Error("execute tasks panicked", "panic", err)
		}
	}()
	if r.redisClient == nil || r.httpClient == nil {
		slog.Error("time wheel requires redis and http clients")
		return
	}

	fetchCtx, cancel := context.WithTimeout(r.ctx, time.Second*10)
	defer cancel()
	tasks, err := r.getExecutableTasks(fetchCtx)
	if err != nil {
		slog.Error("fetch executable tasks failed", "error", err)
		return
	}
	if len(tasks) == 0 {
		return
	}

	r.dispatchWG.Add(1)
	go r.deliverTasks(tasks)
}

func (r *RedisDelayQueue) deliverTasks(tasks []*RedisDelayTask) {
	defer r.dispatchWG.Done()
	defer func() {
		if err := recover(); err != nil {
			slog.Error("deliver tasks panicked", "panic", err)
		}
	}()

	ctxWithTimeout, cancel := context.WithTimeout(r.ctx, time.Second*30)
	defer cancel()

	var wg sync.WaitGroup
	jobs := make(chan *RedisDelayTask)
	for worker := 0; worker < 16; worker++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for task := range jobs {
				if err := r.executeTask(ctxWithTimeout, task); err != nil {
					slog.Error("execute task failed", "error", err)
				}
			}
		}()
	}
	for _, task := range tasks {
		select {
		case jobs <- task:
		case <-ctxWithTimeout.Done():
		}
	}
	close(jobs)
	wg.Wait()
}

func (r *RedisDelayQueue) executeTask(ctx context.Context, task *RedisDelayTask) (err error) {
	defer func() {
		if fault := recover(); fault != nil {
			err = fmt.Errorf("time wheel callback panicked: %v", fault)
		}
	}()
	if err := r.addTaskPreCheck(task); err != nil {
		return err
	}
	if r.httpClient == nil {
		return fmt.Errorf("nil http client")
	}
	return r.httpClient.JSONDo(ctx, task.Method, task.CallbackURL, task.Header, task.Req, nil)
}

func (r *RedisDelayQueue) addTaskPreCheck(task *RedisDelayTask) error {
	if task == nil {
		return fmt.Errorf("nil task")
	}
	if task.Method != http.MethodGet && task.Method != http.MethodPost {
		return fmt.Errorf("invalid method: %s", task.Method)
	}
	u, err := url.Parse(task.CallbackURL)
	if err != nil || u.Hostname() == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return fmt.Errorf("invalid url: %s", task.CallbackURL)
	}
	return nil
}

func (r *RedisDelayQueue) getExecutableTasks(ctx context.Context) ([]*RedisDelayTask, error) {
	now := time.Now()
	rawReply, err := r.redisClient.Eval(ctx, LuaZrangeTasks, 2, []any{
		r.getTaskQueueKey(), r.getTaskIndexKey(), taskScore(now),
	})
	if err != nil {
		return nil, err
	}

	replies, ok := rawReply.([]any)
	if !ok {
		return nil, fmt.Errorf("invalid replies: %T", rawReply)
	}

	tasks := make([]*RedisDelayTask, 0, len(replies))
	for i := range replies {
		var task RedisDelayTask
		decoder := json.NewDecoder(strings.NewReader(toString(replies[i])))
		decoder.UseNumber()
		if err := decoder.Decode(&task); err != nil {
			slog.Error("invalid claimed time wheel task", "error", err)
			continue
		}
		if task.Key == "" {
			slog.Error("claimed time wheel task has no key")
			continue
		}
		tasks = append(tasks, &task)
	}

	return tasks, nil
}

func (r *RedisDelayQueue) getTaskQueueKey() string {
	return "yukino_time_wheel_tasks:{wheel}"
}

func (r *RedisDelayQueue) getTaskIndexKey() string {
	return "yukino_time_wheel_task_index:{wheel}"
}

// Keep existing Unix-second scores readable while retaining subsecond deadlines.
func taskScore(t time.Time) float64 {
	return float64(t.Unix()) + float64(t.Nanosecond())/1e9
}

func toString(v any) string {
	switch s := v.(type) {
	case string:
		return s
	case []byte:
		return string(s)
	default:
		return fmt.Sprintf("%v", v)
	}
}
