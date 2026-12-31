package orderpush

import (
	"strings"
	"testing"
)

func TestQimaiTableTargetUsesSavedStoreAndStatus(t *testing.T) {
	t.Setenv("QIMAI_DELIVERY_TARGETS_JSON", `[{"code":"stale","protocol":"xian","shop_code":"S1"}]`)
	t.Setenv("QIMAI_XIAN_TEST_URL", "https://test.invalid/sales")
	t.Setenv("QIMAI_XIAN_TEST_SECRET", "fixture")
	cfg := RouteConfig{Configured: true, Routes: []Route{
		{Source: "bojun", Method: "henglong", Code: "other", Enabled: true},
		{Source: "qimai", Method: "xian", Code: "off", Store: "S1", Enabled: false},
		{Source: "qimai", Method: "xian", Code: "active", Name: "测试店", Store: "S2", Status: "55", Enabled: true,
			Params: map[string]string{"refund_status": "35", "shop_id": "X2", "xian_url_env": "QIMAI_XIAN_TEST_URL", "xian_app_secret_env": "QIMAI_XIAN_TEST_SECRET"}},
	}}
	for _, code := range []string{"stale", "other", "off"} {
		if _, err := cfg.QimaiTableTarget(code); err == nil {
			t.Errorf("unexpected target %s", code)
		}
	}
	target, err := cfg.QimaiTableTarget("active")
	if err != nil || target.ShopCode != "S2" || target.Name != "企迈-测试店" || target.SaleStatus != "55" || target.RefundStatus != "35" ||
		target.XianURL != "https://test.invalid/sales" || target.XianShopID != "X2" || target.XianShopName != "测试店" || target.XianAppSecretEnv != "QIMAI_XIAN_TEST_SECRET" {
		t.Fatalf("target=%+v err=%v", target, err)
	}
}

func TestQimaiTableTargetRequiresCompleteRoute(t *testing.T) {
	r := Route{Source: "qimai", Method: "henglong", Code: "target", Name: "测试店", Store: "S1", Status: "50", Enabled: true,
		Params: map[string]string{"mall_store_code": "M1", "mall_item_code": "I1"}}
	cfg := RouteConfig{Configured: true, Routes: []Route{r}}
	if _, err := cfg.QimaiTableTarget("target"); err == nil {
		t.Fatal("missing refund status accepted")
	}
	r.Params["refund_status"] = "30"
	got, err := cfg.QimaiTableTarget("target")
	if err != nil || got.StoreCode != "M1" || got.MallItemCode != "I1" {
		t.Fatalf("target=%+v, err=%v", got, err)
	}
}

func TestQimaiTableTargetChecksSelectedStoreCredentialsOnly(t *testing.T) {
	const prefix = "QIMAI_KERRY_TEST"
	cfg := RouteConfig{Configured: true, Routes: []Route{
		{Source: "qimai", Method: "kerry", Code: "a", Name: "A", Store: "S1", Status: "50", Enabled: true, Params: map[string]string{"refund_status": "30", "kerry_env_prefix": prefix}},
		{Source: "qimai", Method: "xian", Code: "b", Name: "B", Store: "S2", Status: "50", Enabled: true, Params: map[string]string{"refund_status": "30", "shop_id": "ID", "xian_app_secret_env": "QIMAI_XIAN_MISSING_SECRET"}},
	}}
	t.Setenv("QIMAI_XIAN_MISSING_SECRET", "")
	t.Setenv(prefix+"_ACTIVATION_CODE", "")
	if _, err := cfg.QimaiTableTarget("a"); err == nil {
		t.Fatal("incomplete Kerry credentials accepted")
	}
	if _, err := cfg.QimaiTableTarget("b"); err == nil {
		t.Fatal("unavailable Xian credentials silently fell back to default")
	}
	for _, suffix := range strings.Fields("LOGIN_URL SALES_URL PROGRAM_NAME DEVICE_ID ACTIVATION_CODE LOCATION_CODE ITEM_CODE CASHIER STORE_CODE TILL_ID STAFF_CODE") {
		t.Setenv(prefix+"_"+suffix, "test-only")
	}
	got, err := cfg.QimaiTableTarget("a")
	if err != nil || got.KerryEnvPrefix != prefix {
		t.Fatalf("target=%+v err=%v", got, err)
	}
}
