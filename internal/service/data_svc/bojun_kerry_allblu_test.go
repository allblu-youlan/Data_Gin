package data_svc

import (
	"errors"
	"testing"
	"time"

	"gin-biz-web-api/model"
	"gin-biz-web-api/pkg/providerhttp"
	"gin-biz-web-api/pkg/shanghaimall"
)

func TestBojunHangzhouKerryUsesCompletedTime(t *testing.T) {
	completedAt := time.Date(2026, 12, 17, 6, 23, 45, 0, time.UTC)
	for _, orderType := range []string{"CMR", "RET"} {
		t.Run(orderType, func(t *testing.T) {
			order := &model.BojunRetailOrder{DocNo: "ALLBLU-TIME", BillDate: 20261217, CompletedAt: &completedAt, OrderTypeCode: orderType}
			got := retailOrderForTarget(order, string(shanghaimall.TargetHangzhouKerryAllblu))
			if got.SaleTime != "2026-12-17 14:23:45" {
				t.Fatalf("Hangzhou ledger time = %q, want original completion time in Shanghai", got.SaleTime)
			}
			legacy := retailOrderForTarget(order, string(shanghaimall.TargetJialiCheng))
			if legacy.SaleTime != "2026-12-17 00:00:00" {
				t.Fatalf("Shanghai legacy time changed: %q", legacy.SaleTime)
			}
		})
	}
}

func TestBojunHangzhouKerryWithoutCompletedTimeKeepsBillDate(t *testing.T) {
	for _, completedAt := range []*time.Time{nil, new(time.Time)} {
		order := &model.BojunRetailOrder{BillDate: 20261217, CompletedAt: completedAt}
		got := retailOrderForTarget(order, string(shanghaimall.TargetHangzhouKerryAllblu))
		if got.SaleTime != "2026-12-17 00:00:00" {
			t.Fatalf("missing completion time produced invalid sale time: %q", got.SaleTime)
		}
	}
}

func TestBojunKerryStoresResolveIndependentTargets(t *testing.T) {
	for _, tc := range []struct{ store, code, name string }{
		{store: "ABCN001A004", code: "jialicheng", name: "上海嘉里城"},
		{store: " abcn002a002 ", code: "hangzhou_kerry_allblu", name: "杭州嘉里城allblu正式店"},
	} {
		t.Run(tc.code, func(t *testing.T) {
			target, ok := bojunTargetForStore(tc.store)
			if !ok || target.Code != tc.code || target.Name != tc.name {
				t.Fatalf("store %q resolved=%t target=%+v", tc.store, ok, target)
			}
		})
	}
}

func TestBojunKerryLoginCircuitsDeferOnlyMatchingStore(t *testing.T) {
	for _, closed := range []string{"jialicheng", "hangzhou_kerry_allblu"} {
		t.Run(closed, func(t *testing.T) {
			shanghai := &fakeBojunLoginCircuit{allowed: closed != "jialicheng", wait: 30 * time.Second}
			hangzhou := &fakeBojunLoginCircuit{allowed: closed != "hangzhou_kerry_allblu", wait: 30 * time.Second}
			service := &BojunOrderPushService{loginCircuits: map[string]providerhttp.ProviderCircuitBreaker{
				"jialicheng": shanghai, "hangzhou_kerry_allblu": hangzhou,
			}}
			for _, code := range []string{"jialicheng", "hangzhou_kerry_allblu"} {
				err := service.allowLogin(t.Context(), bojunOrderPushTarget{Code: code})
				var deferred *bojunLoginDeferredError
				if code == closed {
					if !errors.As(err, &deferred) || deferred.target != code {
						t.Fatalf("closed circuit %s error=%v, want this store deferred", code, err)
					}
				} else if err != nil {
					t.Fatalf("open store %s was blocked by %s: %v", code, closed, err)
				}
			}
			if err := service.reportLogin(t.Context(), bojunOrderPushTarget{Code: "hangzhou_kerry_allblu"}, nil); err != nil {
				t.Fatal(err)
			}
			if hangzhou.successes != 1 || shanghai.successes != 0 {
				t.Fatalf("Hangzhou login updated another store's circuit: Shanghai=%+v Hangzhou=%+v", shanghai, hangzhou)
			}
		})
	}
}

func TestBojunHangzhouKerryCooldownDoesNotWriteOrderStatus(t *testing.T) {
	store, logs, runs := &fakeBojunSyncUpdater{}, &fakeDeliveryLogCreator{}, &fakeBojunPipelineRunRecorder{}
	service := &BojunOrderPushService{
		retailOrderDAO: store, logDAO: logs, pipelineRunDAO: runs,
		loginCircuits: map[string]providerhttp.ProviderCircuitBreaker{
			"hangzhou_kerry_allblu": &fakeBojunLoginCircuit{wait: 30 * time.Second},
		},
	}
	result := service.PushNewOrder(t.Context(), &model.BojunRetailOrder{
		BaseModel: model.BaseModel{ID: 1}, StoreCode: "ABCN002A002", DocNo: "ALLBLU-COOLDOWN", BillDate: 20261217,
	})
	var deferred *bojunLoginDeferredError
	if !errors.As(result.Error, &deferred) || result.Skipped || result.Success {
		t.Fatalf("result=%+v, want a deferred Hangzhou order", result)
	}
	if len(store.updates) != 0 || len(logs.logs) != 0 || runs.finishStatus != "" {
		t.Fatalf("cooldown changed order status: updates=%v logs=%d run=%s", store.updates, len(logs.logs), runs.finishStatus)
	}
}
