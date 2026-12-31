package data_svc

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"gin-biz-web-api/internal/reportoracle"
	"gin-biz-web-api/model"
	"gin-biz-web-api/pkg/config"
	"gin-biz-web-api/pkg/orderpush"
)

type bojunRouteFixture struct {
	bojunPageTestSkipConfig
	routes orderpush.RouteConfig
	err    error
	reads  int
}

func (f *bojunRouteFixture) GetRoutes(context.Context) (orderpush.RouteConfig, error) {
	f.reads++
	return f.routes, f.err
}

func newBojunRouteFixture() *bojunRouteFixture {
	f := &bojunRouteFixture{routes: orderpush.RouteConfig{Configured: true, Routes: []orderpush.Route{
		{Store: "BRANCH", Name: "滨江店", Code: "custom", Source: orderpush.SourceBojun, Method: orderpush.MethodHenglong, Enabled: true,
			Params: map[string]string{"mall_store_code": "009", "mall_item_code": "SKU-42"}},
	}}}
	f.config.Targets = []orderpush.TargetSkipPolicy{{TargetCode: "custom", Cycle: 2, Skip: 1}}
	return f
}

func TestBojunAPIRouteSnapshotAppliesToPolicyAcrossPages(t *testing.T) {
	f := newBojunRouteFixture()
	var decisions []bool
	svc := &BojunOrderService{
		retailOrderDAO: &fakeBojunRetailOrderWriter{existing: map[string]bool{}}, rawDataDAO: &fakeBojunRawDataCreator{},
		pipelineRunDAO: &fakeBojunPipelineRunRecorder{}, skipPolicy: f,
		pushService: bojunPageTestPusher(func(_ *model.BojunRetailOrder, pos int, p OrderPushSkipPolicy) bojunOrderPushResult {
			decisions = append(decisions, p.ShouldSkip(pos))
			return bojunOrderPushResult{Success: true}
		}),
	}
	_, err := runBojunAPIPageForTest(t, svc, []map[string]interface{}{{"docno": "D1", "cStoreCode": "branch"}}, []map[string]interface{}{{"docno": "D2", "cStoreCode": "BRANCH"}})
	if err != nil || f.reads != 1 || len(decisions) != 2 || decisions[0] || !decisions[1] {
		t.Fatalf("reads=%d decisions=%v err=%v", f.reads, decisions, err)
	}
}

func TestBojunOracleRouteControlsRequestLogAndWriteBack(t *testing.T) {
	var bodies []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		data, _ := io.ReadAll(r.Body)
		bodies = append(bodies, string(data))
		io.WriteString(w, "<responsecode>0</responsecode>")
	}))
	defer server.Close()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "config.yaml"), []byte("HengLong:\n  SalesAPIURL: "+server.URL+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	config.NewConfig("", dir+string(os.PathSeparator))
	f := newBojunRouteFixture()
	conn := &fakeBojunOracleConnection{maxID: 13, rows: []reportoracle.BojunRetailRow{
		{RetailID: 11, StoreCode: "BRANCH", DocNo: "D1", StatusTime: time.Now(), PushAmount: 12.33, IsToShop: "Y"},
		{RetailID: 12, StoreCode: "BRANCH", DocNo: "D2", StatusTime: time.Now(), PushAmount: 5, IsToShop: "Y"},
		{RetailID: 13, StoreCode: "ABCN002A001", DocNo: "D3", StatusTime: time.Now(), PushAmount: 10, IsToShop: "Y"},
	}}
	state := &fakeBojunOracleStateStore{state: model.BojunOracleSyncState{SourceCode: bojunOracleDatasourceCode, LastRetailID: 10, Initialized: true}, leaseAcquired: true}
	svc := newTestBojunOracleOrderService(conn, state)
	logs := &fakeDeliveryLogCreator{}
	svc.skipPolicy = f
	svc.pushService = &BojunOrderPushService{retailOrderDAO: svc.retailOrderDAO, logDAO: logs, pipelineRunDAO: &fakeBojunPipelineRunRecorder{}}
	result, err := svc.SyncIncremental(t.Context())
	if err != nil || result.FailedCount != 0 || f.reads != 1 || len(bodies) != 1 || !strings.Contains(bodies[0], "<storecode>009</storecode>") || !strings.Contains(bodies[0], "<mallitemcode>SKU-42</mallitemcode>") {
		t.Fatalf("requests=%d config reads=%d result=%+v err=%v", len(bodies), f.reads, result, err)
	}
	if len(logs.logs) != 2 || logs.logs[0].DestinationCode != "custom" || logs.logs[0].DestinationName != "滨江店" || logs.logs[1].ResponseBody != "skipped_by_order_push_policy" || len(conn.writeBackIDs) != 2 || conn.writeBackIDs[1] != 12 || result.SkippedCount != 1 {
		t.Fatalf("logs=%+v writebacks=%v skipped=%d", logs.logs, conn.writeBackIDs, result.SkippedCount)
	}
}

func TestBojunRouteReadFailureStopsBeforeProcessing(t *testing.T) {
	f := &bojunRouteFixture{err: errors.New("config unavailable")}
	store := &fakeBojunRetailOrderWriter{existing: map[string]bool{}}
	svc := &BojunOrderService{retailOrderDAO: store, rawDataDAO: &fakeBojunRawDataCreator{}, pipelineRunDAO: &fakeBojunPipelineRunRecorder{}, skipPolicy: f}
	_, err := runBojunAPIPageForTest(t, svc, []map[string]interface{}{{"docno": "D1", "cStoreCode": "branch"}})
	if !errors.Is(err, f.err) || len(store.created) != 0 {
		t.Fatalf("err=%v created=%v", err, store.created)
	}
}

func TestBojunRetryRequiresOriginalTargetToStillBeEnabled(t *testing.T) {
	f := newBojunRouteFixture()
	s := BojunOrderPushService{routes: f}
	if _, err := s.resolveTarget(t.Context(), "BRANCH", "old"); err == nil {
		t.Fatal("changed target was eligible for retry")
	}
	if r, err := s.resolveTarget(t.Context(), "branch", "custom"); err != nil || r.Params["mall_store_code"] != "009" {
		t.Fatalf("target=%+v err=%v", r, err)
	}
	f.routes.Routes[0].Enabled = false
	if _, err := s.resolveTarget(t.Context(), "BRANCH", "custom"); err == nil {
		t.Fatal("disabled target was eligible for retry")
	}
}

func bojunTestRoutes() orderpush.RouteConfig {
	return orderpush.RouteConfig{Configured: true, Routes: []orderpush.Route{
		{Code: "jialicheng", Name: "上海嘉里城", Source: "bojun", Store: "ABCN001A004", Method: "kerry", Enabled: true, Params: map[string]string{"env_prefix": "SHANGHAI_JIALICHENG"}},
		{Code: "hangzhou_kerry_allblu", Name: "杭州嘉里城allblu正式店", Source: "bojun", Store: "ABCN002A002", Method: "kerry", Enabled: true, Params: map[string]string{"env_prefix": "BOJUN_KERRY_ALLBLU", "recover_pending": "true", "use_completed_at": "true"}},
		{Code: "bojun_hangzhou_henglong", Name: "杭州恒隆", Source: "bojun", Store: "ABCN002A001", Method: "henglong", Enabled: true, Params: map[string]string{"mall_store_code": "416201", "mall_item_code": "E6600000099"}},
		{Code: "qiantan", Name: "前滩", Source: "bojun", Store: "ABCN001P012", Method: "qiantan", Enabled: true, Params: map[string]string{"env_prefix": "SHANGHAI_QIANTAN"}},
		{Code: "shangsheng", Name: "上生新所", Source: "bojun", Store: "ABCN001A001", Method: "shangsheng", Enabled: true, Params: map[string]string{"env_prefix": "SHANGHAI_SHANGSHENG"}},
		{Code: "xinjia_center", Source: "bojun", Name: "店铺", Store: "ABCN001A008", Method: "xinjia_center", Enabled: true, Params: map[string]string{"env_prefix": "SHANGHAI_XINJIA_CENTER"}},
		{Code: "panlong", Name: "蟠龙", Source: "bojun", Store: "ABCN001A005", Method: "syandata", Enabled: true, Params: map[string]string{"env_prefix": "SHANGHAI_PANLONG"}},
		{Code: "xintiandi", Name: "新天地", Source: "bojun", Store: "ABCN001A003", Method: "syandata", Enabled: true, Params: map[string]string{"env_prefix": "SHANGHAI_XINTIANDI"}},
	}}
}

func TestDeliveryLogDisplayUsesCurrentRoutesAndKeepsCustomNames(t *testing.T) {
	fixture := newBojunRouteFixture()
	svc := DeliveryService{skipPolicy: fixture}
	logs := []model.DeliveryLog{{DestinationCode: "custom", DestinationName: "旧名称"}, {DestinationCode: "custom", DestinationID: 12, DestinationName: "自定义"}, {DestinationCode: "removed", DestinationName: "历史店铺"}}
	svc.applyStoreNames(t.Context(), logs)
	if logs[0].DestinationName != "滨江店" || logs[1].DestinationName != "自定义" || logs[2].DestinationName != "历史店铺" {
		t.Fatalf("names: %+v", logs)
	}
}
