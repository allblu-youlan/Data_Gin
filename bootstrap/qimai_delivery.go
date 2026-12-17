package bootstrap

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"time"

	appConfig "gin-biz-web-api/config"
	"gin-biz-web-api/internal/service/data_svc"
	"gin-biz-web-api/internal/weather"
	"gin-biz-web-api/job"
	"gin-biz-web-api/pkg/console"
	"gin-biz-web-api/pkg/redis"
	"github.com/hibiken/asynq"
)

func registerQimaiMallSchedules(scheduler scheduledTaskRegistrar, cfg appConfig.QimaiSyncConfig) {
	if !cfg.DeliveryEnabled {
		return
	}
	for _, target := range cfg.DeliveryTargets {
		if _, err := scheduler.Register("@every 1m", job.NewQimaiMallDeliveryTask(target.Code, cfg.Timeout)); err != nil {
			console.Warning("Failed to register Qimai delivery for %s: %v", target.Code, err)
		}
	}
}

func qimaiDeliveryHandler(cfg appConfig.QimaiSyncConfig) asynq.HandlerFunc {
	return func(parent context.Context, task *asynq.Task) error {
		if !cfg.DeliveryEnabled {
			return nil
		}
		var payload job.QimaiDeliveryPayload
		if err := job.DecodeTaskPayload(task, &payload); err != nil {
			return err
		}
		for _, target := range cfg.DeliveryTargets {
			if target.Code != payload.TargetCode {
				continue
			}
			ctx, cancel := context.WithTimeout(parent, cfg.Timeout)
			defer cancel()
			client := redis.Instance()
			if client == nil {
				return errors.New("qimai delivery redis unavailable")
			}
			locker, err := weather.NewRedisTaskLocker(client.Client, redis.GenNamespace("lock:qimai:delivery:"), cfg.Timeout+time.Minute)
			if err != nil {
				return err
			}
			key := fmt.Sprintf("store:%x", sha256.Sum256([]byte(target.ShopCode)))
			lock, acquired, err := locker.Acquire(ctx, key)
			if err != nil || !acquired {
				return err
			}
			defer func() {
				release, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
				defer cancel()
				if err := lock.Release(release); err != nil {
					console.Warning("Qimai delivery lock release failed: %v", err)
				}
			}()
			return data_svc.RunQimaiMallDelivery(ctx, cfg, target)
		}
		return fmt.Errorf("unknown Qimai mall target %q: %w", payload.TargetCode, asynq.SkipRetry)
	}
}
