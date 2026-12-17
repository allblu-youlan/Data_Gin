package bootstrap

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	appConfig "gin-biz-web-api/config"
	"gin-biz-web-api/internal/qimaisync"
	"gin-biz-web-api/internal/weather"
	"gin-biz-web-api/job"
	"gin-biz-web-api/pkg/console"
	"gin-biz-web-api/pkg/redis"

	"github.com/hibiken/asynq"
)

type qimaiSyncProcessor interface{ Process(context.Context) error }

// Configuration is read after setupConfig loads the process environment/.env.
func qimaiSyncConfig() appConfig.QimaiSyncConfig {
	cfg, err := appConfig.LoadQimaiSyncConfig()
	var deliveryErr *appConfig.QimaiDeliveryConfigError
	if errors.As(err, &deliveryErr) {
		console.Warning("Qimai delivery disabled: %v", deliveryErr)
		return cfg
	}
	if err != nil {
		console.Warning("Qimai sync configuration invalid: %v", err)
		return appConfig.QimaiSyncConfig{}
	}
	return cfg
}

func qimaiSyncServerSpecs(base []queueJobServerSpec, enabled bool) []queueJobServerSpec {
	specs := make([]queueJobServerSpec, 0, len(base)+1)
	for _, spec := range base {
		queues := make(map[string]int, len(spec.queues))
		for name, weight := range spec.queues {
			if name != job.QimaiSyncQueueName {
				queues[name] = weight
			}
		}
		if len(queues) > 0 {
			spec.queues = queues
			specs = append(specs, spec)
		}
	}
	if enabled {
		specs = append(specs, queueJobServerSpec{name: "qimai sync", concurrency: 1, queues: map[string]int{job.QimaiSyncQueueName: 1}})
	}
	return specs
}

func registerQimaiSyncWorker(mux *asynq.ServeMux, cfg appConfig.QimaiSyncConfig, client *asynq.Client) {
	if !cfg.Enabled {
		return
	}
	locker, err := weather.NewRedisTaskLocker(redis.Instance().Client, "qimai:sync:lock:", 2*time.Minute)
	if err != nil {
		console.Warning("Qimai sync lock initialization failed: %v", err)
		return
	}
	mux.HandleFunc(job.TypeQimaiSync, newQimaiSyncHandler(qimaisync.NewProcessor(cfg, locker)))
	// Initial execution creates the tables without waiting for the next cron tick.
	if _, err := client.Enqueue(job.NewQimaiSyncTask(cfg.Timeout)); err != nil && !errors.Is(err, asynq.ErrDuplicateTask) {
		console.Warning("Failed to enqueue initial Qimai sync: %v", err)
	}
}

func newQimaiSyncHandler(processor qimaiSyncProcessor) asynq.HandlerFunc {
	return func(ctx context.Context, task *asynq.Task) error {
		if task == nil || task.Type() != job.TypeQimaiSync || processor == nil {
			return asynq.SkipRetry
		}
		var payload map[string]json.RawMessage
		if json.Unmarshal(task.Payload(), &payload) != nil || payload == nil || len(payload) != 0 {
			return asynq.SkipRetry
		}
		return processor.Process(ctx)
	}
}

func registerQimaiSyncSchedule(scheduler scheduledTaskRegistrar, enabled bool, timeout time.Duration) {
	if !enabled || scheduler == nil {
		return
	}
	if _, err := scheduler.Register(job.QimaiSyncCron, job.NewQimaiSyncTask(timeout)); err != nil {
		console.Warning("Failed to register Qimai sync schedule: %v", err)
	}
}
