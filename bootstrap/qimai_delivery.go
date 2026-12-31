package bootstrap

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"time"

	appConfig "gin-biz-web-api/config"
	"gin-biz-web-api/global"
	"gin-biz-web-api/internal/service/config_svc"
	"gin-biz-web-api/internal/service/data_svc"
	"gin-biz-web-api/internal/weather"
	"gin-biz-web-api/job"
	"gin-biz-web-api/pkg/console"
	"gin-biz-web-api/pkg/orderpush"
	"gin-biz-web-api/pkg/redis"
	"github.com/hibiken/asynq"
)

func registerQimaiMallSchedules(scheduler scheduledTaskRegistrar, cfg appConfig.QimaiSyncConfig) {
	if !cfg.DeliveryEnabled {
		return
	}
	if _, err := scheduler.Register("@every 1m", job.NewQimaiMallDispatchTask()); err != nil {
		console.Warning("Failed to register Qimai delivery dispatch: %v", err)
	}
}

type qimaiDeliveryWorker struct {
	cfg     appConfig.QimaiSyncConfig
	load    func(context.Context) (orderpush.RouteConfig, error)
	enqueue func(context.Context, *asynq.Task) error
	deliver func(context.Context, appConfig.QimaiMallTarget) error
}

func qimaiDeliveryHandler(cfg appConfig.QimaiSyncConfig) asynq.HandlerFunc {
	worker := qimaiDeliveryWorker{
		cfg: cfg,
		load: func(ctx context.Context) (orderpush.RouteConfig, error) {
			return config_svc.NewOrderPushSkipConfigService().GetRoutes(ctx)
		},
		enqueue: func(ctx context.Context, task *asynq.Task) error {
			if global.QueueJobClient == nil {
				return errors.New("qimai delivery queue unavailable")
			}
			_, err := global.QueueJobClient.EnqueueContext(ctx, task)
			return err
		},
		deliver: func(ctx context.Context, target appConfig.QimaiMallTarget) error {
			return deliverQimaiTarget(ctx, cfg, target)
		},
	}
	return worker.process
}

func (w qimaiDeliveryWorker) process(ctx context.Context, task *asynq.Task) error {
	if !w.cfg.DeliveryEnabled {
		return nil
	}
	var payload job.QimaiDeliveryPayload
	if err := job.DecodeTaskPayload(task, &payload); err != nil {
		return err
	}
	if payload.Dispatch == (payload.TargetCode != "") {
		return fmt.Errorf("invalid Qimai delivery payload: %w", asynq.SkipRetry)
	}
	snapshot, err := w.load(ctx)
	if err != nil {
		return err
	}
	if payload.Dispatch {
		if !snapshot.Configured {
			return nil
		}
		var failures []error
		for _, route := range snapshot.Routes {
			if !route.Enabled || route.Source != orderpush.SourceQimai {
				continue
			}
			err := w.enqueue(ctx, job.NewQimaiMallDeliveryTask(route.Code, w.cfg.Timeout))
			if err != nil && !errors.Is(err, asynq.ErrDuplicateTask) {
				failures = append(failures, fmt.Errorf("queue Qimai target %s: %w", route.Code, err))
			}
		}
		return errors.Join(failures...)
	}
	target, err := snapshot.QimaiTableTarget(payload.TargetCode)
	if errors.Is(err, orderpush.ErrQimaiTargetRemoved) {
		return fmt.Errorf("%v: %w", err, asynq.SkipRetry)
	}
	if err != nil {
		return err
	}
	return w.deliver(ctx, target)
}

func deliverQimaiTarget(parent context.Context, cfg appConfig.QimaiSyncConfig, target appConfig.QimaiMallTarget) error {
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
