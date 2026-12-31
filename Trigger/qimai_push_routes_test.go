package Trigger

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"gin-biz-web-api/model"
	"gin-biz-web-api/pkg/config"
	"gin-biz-web-api/pkg/orderpush"
)

type qimaiRouteFixture struct {
	routes                  orderpush.RouteConfig
	policies                orderpush.SkipConfig
	routeErr                error
	routeReads, policyReads int
	queries, runNames       []string
	orders                  map[string][]model.QIMAI_ORDER_DATA
	synced                  []uint
	logs                    fakeQimaiDeliveryLogCreator
	sales, notifications    []string
}

func (f *qimaiRouteFixture) GetRoutes(context.Context) (orderpush.RouteConfig, error) {
	f.routeReads++
	return f.routes, f.routeErr
}

func (f *qimaiRouteFixture) Get(context.Context) (orderpush.SkipConfig, error) {
	f.policyReads++
	return f.policies, nil
}

func (f *qimaiRouteFixture) FindByShopCodeAndStatus(_ context.Context, shopCode, status string) ([]model.QIMAI_ORDER_DATA, error) {
	f.queries = append(f.queries, shopCode+":"+status)
	if shopCode == "FAIL" {
		return nil, errors.New("store unavailable")
	}
	return f.orders[shopCode], nil
}

func (f *qimaiRouteFixture) MarkAsSynced(_ context.Context, id uint) error {
	f.synced = append(f.synced, id)
	return nil
}

func (f *qimaiRouteFixture) Create(_ context.Context, run *model.PipelineRun) (uint, error) {
	f.runNames = append(f.runNames, run.ErrorMessage)
	return uint(len(f.runNames)), nil
}

func (f *qimaiRouteFixture) Finish(context.Context, uint, string, int, int, string) error { return nil }

func (f *qimaiRouteFixture) RoundTrip(req *http.Request) (*http.Response, error) {
	data, err := io.ReadAll(req.Body)
	if err != nil {
		return nil, err
	}
	response := ""
	switch req.URL.Host {
	case "henglong.test":
		f.sales = append(f.sales, string(data))
		response = "<responsecode>0</responsecode>"
	case "xian.test":
		f.sales = append(f.sales, string(data))
		response = `{"errorCode":"0"}`
		if strings.Contains(string(data), "REJECT") {
			response = `{"errorCode":"1"}`
		}
	case "oapi.dingtalk.com":
		f.notifications = append(f.notifications, string(data))
		response = "{}"
	default:
		return nil, fmt.Errorf("unexpected host %q", req.URL.Host)
	}
	return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(response)), Request: req}, nil
}

func newQimaiRouteFixture(t *testing.T) *qimaiRouteFixture {
	t.Helper()
	dir := t.TempDir()
	const yaml = `cfg:
  henglong:
    sales_api_url: https://henglong.test/sales
    sync:
      shop_code: LEGACY-H
      status: "70"
      store_code: OLD
      mall_item_code: OLD-ITEM
  xian:
    url: https://xian.test/sales
    shop_id: OLD-ID
    shop_name: 旧店名
    app_secret: test
    sync:
      shop_code: LEGACY-X
      status: "70"
  dingtalk:
    default:
      token: test
    xian:
      token: test
`
	if err := os.WriteFile(filepath.Join(dir, "config.yaml"), []byte(yaml), 0600); err != nil {
		t.Fatal(err)
	}
	config.NewConfig("", dir+string(os.PathSeparator))
	f := &qimaiRouteFixture{routes: orderpush.RouteConfig{Configured: true}, orders: make(map[string][]model.QIMAI_ORDER_DATA)}
	original := http.DefaultTransport
	http.DefaultTransport = f
	t.Cleanup(func() { http.DefaultTransport = original })
	return f
}

func (f *qimaiRouteFixture) henglong() *SalesSyncTrigger {
	return &SalesSyncTrigger{qimaiPushWorker{qimaiDataDAO: f, pipelineRunDAO: f, logDAO: &f.logs, skipPolicy: f}}
}

func (f *qimaiRouteFixture) xian() *XianOrderTrigger {
	return &XianOrderTrigger{qimaiPushWorker{qimaiDataDAO: f, logDAO: &f.logs, skipPolicy: f}}
}

func TestQimaiHenglongRoutesByStoreWithIndependentPolicies(t *testing.T) {
	f := newQimaiRouteFixture(t)
	f.routes.Routes = []orderpush.Route{
		{Source: "bojun", Method: "henglong", Store: "OTHER", Enabled: true},
		{Source: "qimai", Method: "xian", Store: "X", Enabled: true},
		{Source: "qimai", Method: "henglong", Store: "DISABLED"},
		{Source: "qimai", Method: "henglong", Store: "A", Enabled: true, Status: "71", Code: "north", Name: "北店",
			Params: map[string]string{"mall_store_code": "H-1", "mall_item_code": "I-1"}},
		{Source: "qimai", Method: "henglong", Store: "B", Enabled: true, Status: "80", Code: "south", Name: "南店",
			Params: map[string]string{"mall_store_code": "H-2", "mall_item_code": "I-2"}},
	}
	f.policies.Targets = []orderpush.TargetSkipPolicy{{TargetCode: "north", Cycle: 2, Skip: 1}}
	f.orders["A"] = []model.QIMAI_ORDER_DATA{{ID: 1, OrderNo: "N1"}, {ID: 2, OrderNo: "N2"}}
	f.orders["B"] = []model.QIMAI_ORDER_DATA{{ID: 3, OrderNo: "S1"}, {ID: 4, OrderNo: "S2"}}
	if err := f.henglong().Trigger(t.Context()); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(f.queries, []string{"A:71", "B:80"}) || f.routeReads != 1 || f.policyReads != 1 {
		t.Fatalf("queries=%v, config reads=%d/%d", f.queries, f.routeReads, f.policyReads)
	}
	if len(f.sales) != 3 || !strings.Contains(f.sales[0], "<storecode>H-1</storecode>") ||
		!strings.Contains(f.sales[1], "<mallitemcode>I-2</mallitemcode>") || !strings.Contains(f.sales[2], "<txdocno>S2</txdocno>") {
		t.Fatalf("wrong sales payloads: %v", f.sales)
	}
	logs := f.logs.logs
	if len(logs) != 4 || logs[1].DestinationCode != "north" || !strings.Contains(logs[1].DestinationName, "北店") ||
		logs[1].ResponseBody != "skipped_by_order_push_policy" || logs[3].DestinationCode != "south" ||
		!slices.Equal(f.synced, []uint{1, 2, 3, 4}) {
		t.Fatalf("logs=%+v synced=%v", logs, f.synced)
	}
	if len(f.notifications) != 3 || !strings.Contains(f.notifications[2], "南店") || len(f.runNames) != 2 || !strings.Contains(f.runNames[0], "北店") {
		t.Fatalf("messages=%v, runs=%v", f.notifications, f.runNames)
	}
}

func TestQimaiXianRoutesUseConfiguredIdentityAndIsolateFailures(t *testing.T) {
	f := newQimaiRouteFixture(t)
	f.routes.Routes = []orderpush.Route{
		{Source: "qimai", Method: "xian", Store: "FAIL", Enabled: true, Status: "70", Code: "failed", Name: "异常店", Params: map[string]string{"shop_id": "X0"}},
		{Source: "qimai", Method: "xian", Store: "A", Enabled: true, Status: "75", Code: "east", Name: "东店", Params: map[string]string{"shop_id": "X1", "shop_name": "商场东店"}},
		{Source: "qimai", Method: "xian", Store: "B", Enabled: true, Status: "80", Code: "west", Name: "西店", Params: map[string]string{"shop_id": "X2"}},
	}
	f.orders["A"] = []model.QIMAI_ORDER_DATA{{ID: 1, OrderNo: "REJECT"}, {ID: 2, OrderNo: "E2"}}
	f.orders["B"] = []model.QIMAI_ORDER_DATA{{ID: 3, OrderNo: "W1"}}
	f.policies.Targets = []orderpush.TargetSkipPolicy{{TargetCode: "east", Cycle: 2, Skip: 1}}
	err := f.xian().Trigger(t.Context())
	if err == nil || !strings.Contains(err.Error(), "store unavailable") || !slices.Equal(f.queries, []string{"FAIL:70", "A:75", "B:80"}) {
		t.Fatalf("queries=%v error=%v", f.queries, err)
	}
	if f.routeReads != 1 || f.policyReads != 1 || !slices.Equal(f.synced, []uint{2, 3}) || len(f.sales) != 2 {
		t.Fatalf("config reads=%d/%d, synced=%v sales=%v", f.routeReads, f.policyReads, f.synced, f.sales)
	}
	for i, want := range []struct{ id, name string }{{"X1", "商场东店"}, {"X2", "西店"}} {
		var sale struct {
			ShopID   string `json:"shopId"`
			ShopName string `json:"shopName"`
		}
		if err := json.Unmarshal([]byte(f.sales[i]), &sale); err != nil || sale.ShopID != want.id || sale.ShopName != want.name {
			t.Fatalf("sale %d: %+v, error=%v", i, sale, err)
		}
	}
	if len(f.notifications) != 2 || !strings.Contains(f.notifications[0], "东店") || !strings.Contains(f.notifications[1], "西店") {
		t.Fatalf("messages=%v", f.notifications)
	}
	if !slices.ContainsFunc(f.logs.logs, func(l model.DeliveryLog) bool {
		return l.BusinessKey == "E2" && l.DestinationCode == "east" && l.ResponseBody == "skipped_by_order_push_policy"
	}) {
		t.Fatalf("missing store skip log: %+v", f.logs.logs)
	}
}

func TestQimaiManualPushCannotOverrideSavedRoute(t *testing.T) {
	f := newQimaiRouteFixture(t)
	f.routes.Routes = []orderpush.Route{
		{Source: "qimai", Method: "henglong", Store: "A", Enabled: true, Status: "75", Code: "east", Name: "东店", Params: map[string]string{"mall_store_code": "RIGHT", "mall_item_code": "ITEM"}},
		{Source: "qimai", Method: "henglong", Store: "B", Enabled: true, Status: "72", Code: "west", Name: "西店", Params: map[string]string{"mall_store_code": "B", "mall_item_code": "B1"}},
		{Source: "qimai", Method: "henglong", Store: "OFF", Code: "off"},
	}
	f.orders["A"] = []model.QIMAI_ORDER_DATA{{ID: 1, OrderNo: "Q1"}}
	if err := f.henglong().TriggerWithParams(t.Context(), " a ", "99", "WRONG", "WRONG"); err != nil {
		t.Fatal(err)
	}
	if err := f.henglong().TriggerWithParams(t.Context(), "OFF", "99", "WRONG", "WRONG"); err == nil {
		t.Fatal("disabled store accepted")
	}
	if !slices.Equal(f.queries, []string{"A:75"}) || len(f.sales) != 1 || !strings.Contains(f.sales[0], "<storecode>RIGHT</storecode>") {
		t.Fatalf("queries=%v sales=%v", f.queries, f.sales)
	}
}

func TestQimaiRoutesDoNotFallBackOnReadErrorOrEmptyConfig(t *testing.T) {
	f := newQimaiRouteFixture(t)
	f.routeErr = errors.New("routes unavailable")
	if err := f.henglong().Trigger(t.Context()); !errors.Is(err, f.routeErr) {
		t.Fatalf("error=%v", err)
	}
	f.routeErr = nil
	if err := f.xian().Trigger(t.Context()); err != nil {
		t.Fatal(err)
	}
	if len(f.queries) != 0 {
		t.Fatalf("unexpected queries: %v", f.queries)
	}
}

func TestQimaiUnconfiguredRoutesNeverConsumeLegacyOrders(t *testing.T) {
	f := newQimaiRouteFixture(t)
	f.routes = orderpush.RouteConfig{}
	if err := f.henglong().Trigger(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := f.xian().Trigger(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := f.henglong().TriggerWithParams(t.Context(), "MANUAL-H", "76", "NEW", "ITEM"); err == nil {
		t.Fatal("manual payload bypassed missing configuration")
	}
	if err := f.xian().TriggerWithParams(t.Context(), "MANUAL-X", "77"); err == nil {
		t.Fatal("manual Xian bypassed missing configuration")
	}
	if len(f.queries) != 0 || len(f.sales) != 0 {
		t.Fatalf("unexpected deliveries: %v %v", f.queries, f.sales)
	}
}

func TestQimaiMissingCredentialsDoNotConsumeSkippedOrders(t *testing.T) {
	f := newQimaiRouteFixture(t)
	t.Setenv("QIMAI_XIAN_MISSING_SECRET", "")
	f.routes.Routes = []orderpush.Route{{
		Source: "qimai", Method: "xian", Store: "A", Enabled: true, Status: "75", Code: "east", Name: "东店",
		Params: map[string]string{"shop_id": "X1", "xian_app_secret_env": "QIMAI_XIAN_MISSING_SECRET"},
	}}
	f.orders["A"] = []model.QIMAI_ORDER_DATA{{ID: 1, OrderNo: "Q1"}, {ID: 2, OrderNo: "Q2"}}
	f.policies.Targets = []orderpush.TargetSkipPolicy{{TargetCode: "east", Cycle: 2, Skip: 1}}
	if err := f.xian().Trigger(t.Context()); err == nil || len(f.synced) != 0 || len(f.sales) != 0 {
		t.Fatalf("error=%v synced=%v sales=%v", err, f.synced, f.sales)
	}
}
