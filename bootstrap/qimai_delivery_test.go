package bootstrap

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	appConfig "gin-biz-web-api/config"
	"gin-biz-web-api/job"
	"gin-biz-web-api/pkg/orderpush"
	"github.com/hibiken/asynq"
)

func TestQimaiDeliverySchedulesRouteDiscoveryOnlyWhenEnabled(t *testing.T) {
	cfg := appConfig.QimaiSyncConfig{Timeout: time.Minute}
	scheduler := &fakeScheduledTaskRegistrar{}
	registerQimaiMallSchedules(scheduler, cfg)
	if scheduler.calls != 0 {
		t.Fatal("disabled routes were scheduled")
	}
	cfg.DeliveryEnabled = true
	registerQimaiMallSchedules(scheduler, cfg)
	if scheduler.calls != 1 || scheduler.crons[0] != "@every 1m" || scheduler.tasks[0].Type() != job.TypeQimaiMallDelivery {
		t.Fatalf("schedules=%v", scheduler.tasks)
	}
	var payload job.QimaiDeliveryPayload
	if err := job.DecodeTaskPayload(scheduler.tasks[0], &payload); err != nil || !payload.Dispatch || payload.TargetCode != "" {
		t.Fatalf("payload=%v err=%v", payload, err)
	}
}

func TestQimaiDeliveryReloadsRoutesBeforeDispatchAndBeforeSending(t *testing.T) {
	cfg := appConfig.QimaiSyncConfig{DeliveryEnabled: true, Timeout: time.Minute}
	var snapshot orderpush.RouteConfig
	var queued []*asynq.Task
	var sent []string
	var readErr error
	worker := qimaiDeliveryWorker{
		cfg:  cfg,
		load: func(context.Context) (orderpush.RouteConfig, error) { return snapshot, readErr },
		enqueue: func(_ context.Context, task *asynq.Task) error {
			queued = append(queued, task)
			return nil
		},
		deliver: func(_ context.Context, target appConfig.QimaiMallTarget) error {
			sent = append(sent, target.Name)
			return nil
		},
	}
	task := job.NewQimaiMallDispatchTask()
	if err := worker.process(t.Context(), task); err != nil || len(queued) != 0 {
		t.Fatal("unconfigured worker enqueued orders", err)
	}
	snapshot = orderpush.RouteConfig{Configured: true, Routes: []orderpush.Route{
		{Source: "bojun", Code: "other", Enabled: true},
		{Source: "qimai", Code: "disabled", Enabled: false},
		{Source: "qimai", Code: "first", Method: "henglong", Name: "旧店名", Store: "S1", Enabled: true, Status: "50", Params: map[string]string{"mall_store_code": "M1", "mall_item_code": "I1", "refund_status": "30"}},
		{Source: "qimai", Code: "second", Method: "henglong", Name: "B", Store: "S2", Enabled: true, Status: "50", Params: map[string]string{"mall_store_code": "M2", "mall_item_code": "I2", "refund_status": "30"}},
	}}
	if err := worker.process(t.Context(), task); err != nil || len(queued) != 2 {
		t.Fatalf("queued=%v err=%v", queued, err)
	}
	for i, code := range []string{"first", "second"} {
		var payload job.QimaiDeliveryPayload
		if err := job.DecodeTaskPayload(queued[i], &payload); err != nil || payload.TargetCode != code || payload.Dispatch {
			t.Fatalf("payload=%v err=%v", payload, err)
		}
	}
	snapshot.Routes[2].Name = "新店名"
	snapshot.Routes[3].Enabled = false
	if err := worker.process(t.Context(), queued[0]); err != nil {
		t.Fatal(err)
	}
	if err := worker.process(t.Context(), queued[1]); !errors.Is(err, asynq.SkipRetry) {
		t.Fatalf("disabled target retry=%v", err)
	}
	readErr = errors.New("database unavailable")
	if err := worker.process(t.Context(), queued[0]); !errors.Is(err, readErr) {
		t.Fatalf("read error=%v", err)
	}
	if !slices.Equal(sent, []string{"企迈-新店名"}) {
		t.Fatalf("sent=%v", sent)
	}
}
