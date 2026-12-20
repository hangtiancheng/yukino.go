package task

import (
	"context"
	"errors"
	"time"

	"github.com/hangtiancheng/yukino.go/apps/scheduled_task/common/consts"
	"github.com/hangtiancheng/yukino.go/apps/scheduled_task/common/model/po"
	"github.com/hangtiancheng/yukino.go/apps/scheduled_task/pkg/mysql"
)

type TaskDAO struct {
	client *mysql.Client
}

func NewTaskDAO(client *mysql.Client) *TaskDAO {
	return &TaskDAO{
		client: client,
	}
}

func (t *TaskDAO) GetTask(ctx context.Context, opts ...Option) (*po.Task, error) {
	if t == nil || t.client == nil || t.client.DB == nil || ctx == nil {
		return nil, errors.New("task dao and context are required")
	}
	db := t.client.WithContext(ctx)
	for _, opt := range opts {
		if opt != nil {
			db = opt(db)
		}
	}

	var task po.Task
	return &task, db.First(&task).Error
}

func (t *TaskDAO) GetTasks(ctx context.Context, opts ...Option) ([]*po.Task, error) {
	if t == nil || t.client == nil || t.client.DB == nil || ctx == nil {
		return nil, errors.New("task dao and context are required")
	}
	db := t.client.WithContext(ctx)
	for _, opt := range opts {
		if opt != nil {
			db = opt(db)
		}
	}

	var tasks []*po.Task
	return tasks, db.Model(&po.Task{}).Scan(&tasks).Error
}

func (t *TaskDAO) UpdateTask(ctx context.Context, task *po.Task) error {
	if t == nil || t.client == nil || t.client.DB == nil || ctx == nil || task == nil {
		return errors.New("task dao, context, and task are required")
	}
	return t.client.DB.WithContext(ctx).Updates(task).Error
}

func (t *TaskDAO) Count(ctx context.Context, opts ...Option) (int64, error) {
	if t == nil || t.client == nil || t.client.DB == nil || ctx == nil {
		return 0, errors.New("task dao and context are required")
	}
	db := t.client.DB.WithContext(ctx).Model(&po.Task{})
	for _, opt := range opts {
		if opt != nil {
			db = opt(db)
		}
	}
	var cnt int64
	return cnt, db.Count(&cnt).Error
}

func (t *TaskDAO) CountGroupByMinute(ctx context.Context, startTimeStr, endTimeStr string) ([]*po.MinuteTaskCnt, error) {
	if t == nil || t.client == nil || t.client.DB == nil || ctx == nil {
		return nil, errors.New("task dao and context are required")
	}

	var res []*po.MinuteTaskCnt
	return res, t.client.DB.WithContext(ctx).Raw(SQLGetMinuteTaskCnt, startTimeStr, endTimeStr).Scan(&res).Error
}

// Claim atomically checks the authoritative timer status and claims this occurrence.
// A cached task or a negative Bloom lookup alone cannot authorize a callback.
func (t *TaskDAO) Claim(ctx context.Context, timerID uint, at time.Time) (bool, error) {
	if t == nil || t.client == nil || t.client.DB == nil || ctx == nil {
		return false, errors.New("task dao and context are required")
	}
	db := t.client.DB.WithContext(ctx)
	enabled := db.Model(&po.Timer{}).Select("1").Where("id = ? AND status = ?", timerID, consts.Enable)
	result := db.Model(&po.Task{}).
		Where("timer_id = ? AND run_timer = ? AND status = ?", timerID, at, consts.NotRun).
		Where("EXISTS (?)", enabled).Update("status", consts.Running)
	return result.RowsAffected == 1, result.Error
}

func (t *TaskDAO) Finish(ctx context.Context, timerID uint, at time.Time, status consts.TaskStatus, output string, cost time.Duration) error {
	if t == nil || t.client == nil || t.client.DB == nil || ctx == nil {
		return errors.New("task dao and context are required")
	}
	if status != consts.Succeed && status != consts.Failed {
		return errors.New("invalid final task status")
	}
	result := t.client.DB.WithContext(ctx).Model(&po.Task{}).
		Where("timer_id = ? AND run_timer = ? AND status = ?", timerID, at, consts.Running).
		Updates(map[string]any{"status": status, "output": output, "cost_time": cost.Milliseconds()})
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected != 1 {
		return errors.New("task is no longer running")
	}
	return nil
}
