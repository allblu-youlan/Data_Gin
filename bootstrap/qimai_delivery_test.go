package bootstrap

import (
	"testing"
	"time"

	appConfig "gin-biz-web-api/config"
	"gin-biz-web-api/job"
)

func TestQimaiDeliveryRegistersEachConfiguredMallAndOnlyItsCode(t *testing.T) {
	cfg := appConfig.QimaiSyncConfig{Timeout: time.Minute, DeliveryTargets: []appConfig.QimaiMallTarget{{Code: "mall_1", ShopCode: "shop-a"}, {Code: "new_mall", ShopCode: "shop-b"}}}
	scheduler := &fakeScheduledTaskRegistrar{}
	registerQimaiMallSchedules(scheduler, cfg)
	if scheduler.calls != 0 {
		t.Fatal("disabled routes were scheduled")
	}
	cfg.DeliveryEnabled = true
	registerQimaiMallSchedules(scheduler, cfg)
	if scheduler.calls != 2 {
		t.Fatalf("got %d schedules", scheduler.calls)
	}
	for i, task := range scheduler.tasks {
		if scheduler.crons[i] != "@every 1m" || task.Type() != job.TypeQimaiMallDelivery {
			t.Fatal("unexpected task", task.Type())
		}
		var p job.QimaiDeliveryPayload
		if err := job.DecodeTaskPayload(task, &p); err != nil || p.TargetCode != cfg.DeliveryTargets[i].Code {
			t.Fatalf("payload %v err %v", p, err)
		}
	}
}
