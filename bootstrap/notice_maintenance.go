package bootstrap

import (
	"context"
	"time"

	"gin-biz-web-api/internal/service/data_svc"
	"gin-biz-web-api/job"
	"gin-biz-web-api/pkg/config"
	"gin-biz-web-api/pkg/console"

	"github.com/hibiken/asynq"
)

func registerNoticeMaintenance(scheduler scheduledTaskRegistrar) {
	task := asynq.NewTask(job.TypeNoticeMaintenance, nil, asynq.Queue(job.OfficePushQueueName), asynq.Timeout(30*time.Second))
	if _, err := scheduler.Register("*/5 * * * *", task, asynq.Unique(4*time.Minute)); err != nil {
		console.Warning("Failed to register notice maintenance: %v", err)
	}
}

func handleNoticeMaintenance(ctx context.Context, task *asynq.Task) error {
	if task == nil || task.Type() != job.TypeNoticeMaintenance || len(task.Payload()) != 0 {
		return asynq.SkipRetry
	}
	return data_svc.MaintainNotices(ctx, config.GetInt("cfg.feishu_mention.retention_days", 90))
}
