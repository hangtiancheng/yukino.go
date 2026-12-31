package executor

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	net_http "net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/hangtiancheng/yukino.go/apps/scheduled_task/common/consts"
	"github.com/hangtiancheng/yukino.go/apps/scheduled_task/common/model/vo"
	"github.com/hangtiancheng/yukino.go/apps/scheduled_task/common/utils"
	task_dao "github.com/hangtiancheng/yukino.go/apps/scheduled_task/internal/dao/task"
	"github.com/hangtiancheng/yukino.go/apps/scheduled_task/internal/log"
	"github.com/hangtiancheng/yukino.go/apps/scheduled_task/pkg/bloom"
	"github.com/hangtiancheng/yukino.go/apps/scheduled_task/pkg/promethus"
	"github.com/hangtiancheng/yukino.go/apps/scheduled_task/pkg/xhttp"
	"gorm.io/gorm"
)

type Worker struct {
	timerService *TimerService
	taskDAO      *task_dao.TaskDAO
	httpClient   *xhttp.JSONClient
	bloomFilter  *bloom.Filter
	reporter     *promethus.Reporter
}

func NewWorker(timerService *TimerService, taskDAO *task_dao.TaskDAO, httpClient *xhttp.JSONClient, bloomFilter *bloom.Filter, reporter *promethus.Reporter) *Worker {
	return &Worker{
		timerService: timerService,
		taskDAO:      taskDAO,
		httpClient:   httpClient,
		bloomFilter:  bloomFilter,
		reporter:     reporter,
	}
}

func (w *Worker) Start(ctx context.Context) {
	if w != nil && w.timerService != nil {
		w.timerService.Start(ctx)
	}
}

func (w *Worker) Work(ctx context.Context, timerIDUnixKey string) error {
	if w == nil || ctx == nil || w.bloomFilter == nil || w.taskDAO == nil || w.timerService == nil || w.httpClient == nil {
		return fmt.Errorf("executor dependencies and context are required")
	}
	timerID, unix, err := utils.SplitTimerIDUnix(timerIDUnixKey)
	if err != nil {
		return err
	}

	if exist, err := w.bloomFilter.Exist(ctx, utils.GetTaskBloomFilterKey(utils.GetDayStr(time.UnixMilli(unix))), timerIDUnixKey); err != nil || exist {
		log.WarnContextf(ctx, "bloom filter check failed, start to check db, bloom key: %s, timerIDUnixKey: %s, err: %v, exist: %t", utils.GetTaskBloomFilterKey(utils.GetDayStr(time.UnixMilli(unix))), timerIDUnixKey, err, exist)
		task, err := w.taskDAO.GetTask(ctx, task_dao.WithTimerID(timerID), task_dao.WithRunTimer(time.UnixMilli(unix)))
		if err == nil && task.Status != consts.NotRun.ToInt() {
			log.WarnContextf(ctx, "task is already executed, timerID: %d, exec_time: %v", timerID, task.RunTimer)
			return nil
		}
	}

	return w.executeAndPostProcess(ctx, timerID, unix)
}

func (w *Worker) executeAndPostProcess(ctx context.Context, timerID uint, unix int64) error {
	timer, err := w.timerService.GetTimer(ctx, timerID)
	// A queued occurrence may outlive its timer definition.
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("get timer failed, id: %d, err: %w", timerID, err)
	}

	if timer.Status != consts.Enable {
		log.WarnContextf(ctx, "timer has already been unable, timerID: %d", timerID)
		return nil
	}

	claimed, err := w.taskDAO.Claim(ctx, timerID, time.UnixMilli(unix))
	if err != nil {
		return fmt.Errorf("claim task %d at %d: %w", timerID, unix, err)
	}
	if !claimed {
		return nil
	}
	execTime := time.Now()
	resp, err := w.execute(ctx, timer)
	return w.postProcess(ctx, resp, err, timer.App, timerID, unix, execTime)
}

func (w *Worker) execute(ctx context.Context, timer *vo.Timer) (map[string]any, error) {
	if w == nil || ctx == nil || w.httpClient == nil || timer == nil || timer.NotifyHTTPParam == nil {
		return nil, fmt.Errorf("http client, context, timer, and notification parameters are required")
	}
	var (
		resp map[string]any
		err  error
	)
	switch strings.ToUpper(timer.NotifyHTTPParam.Method) {
	case net_http.MethodGet:
		err = w.httpClient.Get(ctx, timer.NotifyHTTPParam.URL, timer.NotifyHTTPParam.Header, nil, &resp)
	case net_http.MethodPatch:
		err = w.httpClient.Patch(ctx, timer.NotifyHTTPParam.URL, timer.NotifyHTTPParam.Header, timer.NotifyHTTPParam.Body, &resp)
	case net_http.MethodDelete:
		err = w.httpClient.Delete(ctx, timer.NotifyHTTPParam.URL, timer.NotifyHTTPParam.Header, timer.NotifyHTTPParam.Body, &resp)
	case net_http.MethodPost:
		err = w.httpClient.Post(ctx, timer.NotifyHTTPParam.URL, timer.NotifyHTTPParam.Header, timer.NotifyHTTPParam.Body, &resp)
	default:
		err = fmt.Errorf("invalid http method: %s, timer: %s", timer.NotifyHTTPParam.Method, timer.Name)
	}

	return resp, err
}

func (w *Worker) postProcess(ctx context.Context, resp map[string]any, execErr error, app string, timerID uint, unix int64, execTime time.Time) error {
	if w == nil || ctx == nil || w.bloomFilter == nil || w.taskDAO == nil {
		return fmt.Errorf("executor post-process dependencies and context are required")
	}
	// A cancelled batch must still record the outcome of an issued callback.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	status := consts.Succeed
	if execErr != nil {
		status = consts.Failed
	}
	body, _ := json.Marshal(resp)
	// task.output is VARCHAR(256). Keep a valid JSON result even for large replies.
	if utf8.RuneCount(body) > 256 {
		body = []byte(`{"truncated":true}`)
	}
	if err := w.taskDAO.Finish(ctx, timerID, time.UnixMilli(unix), status, string(body), time.Since(execTime)); err != nil {
		return err
	}
	if w.reporter != nil {
		go w.reportMonitorData(app, unix, execTime)
	}
	if err := w.bloomFilter.Set(ctx, utils.GetTaskBloomFilterKey(utils.GetDayStr(time.UnixMilli(unix))), utils.UnionTimerIDUnix(timerID, unix), consts.BloomFilterKeyExpireSeconds); err != nil {
		log.ErrorContextf(ctx, "set bloom filter failed, key: %s, err: %v", utils.GetTaskBloomFilterKey(utils.GetDayStr(time.UnixMilli(unix))), err)
	}

	return nil
}

func (w *Worker) reportMonitorData(app string, expectExecTimeUnix int64, actualExecTime time.Time) {
	if w == nil || w.reporter == nil {
		return
	}
	w.reporter.ReportExecRecord(app)
	w.reporter.ReportTimerDelayRecord(app, float64(actualExecTime.UnixMilli()-expectExecTimeUnix))
}
