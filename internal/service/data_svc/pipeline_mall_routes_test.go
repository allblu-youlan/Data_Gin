package data_svc

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"gin-biz-web-api/internal/service/config_svc"
	"gin-biz-web-api/pkg/config"
	"gin-biz-web-api/pkg/orderpush"
)

func TestPipelineMallPushUsesStoreTargetAndRejectsMismatches(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "config.yaml"), []byte("{}\n"), 0600); err != nil {
		t.Fatal(err)
	}
	config.NewConfig("", dir+string(os.PathSeparator))
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var data map[string]interface{}
		if err := json.NewDecoder(r.Body).Decode(&data); err != nil || data["mid"] != "M2" {
			t.Errorf("request=%+v err=%v", data, err)
		}
		fmt.Fprint(w, "{}")
	}))
	defer server.Close()
	t.Setenv("SHANGHAI_SHANGSHENG_URL", server.URL)
	t.Setenv("SHANGHAI_SHANGSHENG_GID", "G1")
	t.Setenv("SHANGHAI_SHANGSHENG_MID", "M1")
	t.Setenv("SHANGHAI_SHANGSHENG_VSN", "T1")
	f := newBojunRouteFixture()
	route := &f.routes.Routes[0]
	route.Method = "shangsheng"
	route.Params = map[string]string{"mid": "M2"}
	svc := &PipelineService{routes: f}
	order := map[string]any{"docno": "D1", "sale_time": "2026-12-01 12:00:00", "c_store_code": "branch", "amount": 21.5}
	inputs := map[string]any{"order": order, "target": "custom"}
	run := func() (map[string]any, error) { return svc.executeShanghaiMallPushStep(t.Context(), inputs) }
	for _, target := range []string{"custom", ""} {
		inputs["target"] = target
		out, err := run()
		if err != nil || out["target"] != "custom" || out["success"] != true {
			t.Fatalf("outputs=%v err=%v", out, err)
		}
	}
	inputs["target"] = "custom"
	order["c_store_code"] = "other"
	if _, err := run(); err == nil {
		t.Fatal("mismatched store accepted")
	}
	order["c_store_code"] = "branch"
	route.Enabled = false
	if _, err := run(); err == nil {
		t.Fatal("disabled target accepted")
	}
	route.Enabled = true
	route.Source = orderpush.SourceQimai
	if _, err := run(); err == nil {
		t.Fatal("qimai target accepted for bojun order")
	}
}

func TestPipelineMallRouteKeepsLegacyTargetUntilFirstSave(t *testing.T) {
	cfg := config_svc.DefaultOrderPushRoutes()
	if _, err := pipelineMallRoute(cfg, "henglong", ""); err == nil {
		t.Fatal("bare provider name bypassed required store parameters")
	}
	if r, err := pipelineMallRoute(cfg, "xinjia_center", ""); err != nil || r.Method != "xinjia_center" {
		t.Fatalf("legacy target=%+v err=%v", r, err)
	}
	cfg.Configured = true
	cfg.Routes = nil
	if _, err := pipelineMallRoute(cfg, "xinjia_center", ""); err == nil {
		t.Fatal("removed target fell back to old provider")
	}
	if _, err := pipelineMallRoute(newBojunRouteFixture().routes, "", ""); err == nil {
		t.Fatal("missing target and store sent to an arbitrary store")
	}
}
