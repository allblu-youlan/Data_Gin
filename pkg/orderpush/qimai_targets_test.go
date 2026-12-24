package orderpush

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	settings "gin-biz-web-api/pkg/config"
)

func setupQimaiTargetTestConfig(t *testing.T) {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "config.yaml"), []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	settings.NewConfig("", dir+string(os.PathSeparator))
	t.Setenv("QIMAI_DELIVERY_TARGETS_JSON", "")
	for _, prefix := range []string{"QIMAI_KERRY_YEXUAN_1F", "QIMAI_KERRY_YEXUAN_2F", "QIMAI_KERRY_XIAOYE_TEA"} {
		t.Setenv(prefix+"_SHOP_CODE", "")
	}
}

func setQimaiTargetKerryEnvironment(t *testing.T, prefix, shopCode string) {
	t.Helper()
	t.Setenv(prefix+"_SHOP_CODE", shopCode)
	for suffix, value := range map[string]string{
		"LOGIN_URL": "https://mall.test/login", "SALES_URL": "https://mall.test/sales",
		"PROGRAM_NAME": "test-program", "DEVICE_ID": prefix + "-device", "ACTIVATION_CODE": "test-activation",
		"LOCATION_CODE": prefix + "-location", "ITEM_CODE": "test-item", "CASHIER": "test-cashier",
		"STORE_CODE": prefix + "-store", "TILL_ID": "test-till", "STAFF_CODE": "test-staff",
	} {
		t.Setenv(prefix+"_"+suffix, value)
	}
}

func TestQimaiMallTargetsAppendConfiguredKerryStores(t *testing.T) {
	setupQimaiTargetTestConfig(t)
	cfg := settings.Instance()
	cfg.Set("cfg.henglong.sync.shop_code", "legacy-henglong")
	cfg.Set("cfg.henglong.sync.store_code", "H-STORE")
	cfg.Set("cfg.henglong.sync.mall_item_code", "H-ITEM")
	cfg.Set("cfg.xian.sync.shop_code", "legacy-xian")
	cfg.Set("cfg.xian.sync.status", "70")
	cfg.Set("cfg.henglong.sync.status", "70")
	for _, entry := range []struct{ prefix, shop string }{
		{"QIMAI_KERRY_YEXUAN_1F", "qmai-1f"},
		{"QIMAI_KERRY_YEXUAN_2F", "qmai-2f"},
		{"QIMAI_KERRY_XIAOYE_TEA", "qmai-tea"},
	} {
		setQimaiTargetKerryEnvironment(t, entry.prefix, entry.shop)
	}
	targets, err := QimaiMallTargets()
	if err != nil || len(targets) != 5 {
		t.Fatalf("targets = %+v, err = %v; want two existing and three Kerry stores", targets, err)
	}
	for _, target := range targets {
		if target.SaleStatus != "50" || target.RefundStatus != "30" {
			t.Errorf("%s: sale status = %q, refund status = %q; want 50 and 30", target.Code, target.SaleStatus, target.RefundStatus)
		}
	}
	for i, want := range []struct{ code, name, shop, prefix string }{
		{"qimai_hangzhou_kerry_yexuan_1f", "企迈-杭州嘉里城野选1楼", "qmai-1f", "QIMAI_KERRY_YEXUAN_1F"},
		{"qimai_hangzhou_kerry_yexuan_2f", "企迈-杭州嘉里城野选2楼", "qmai-2f", "QIMAI_KERRY_YEXUAN_2F"},
		{"qimai_hangzhou_kerry_xiaoye_tea", "企迈-杭州嘉里城小野茶坊", "qmai-tea", "QIMAI_KERRY_XIAOYE_TEA"},
	} {
		got := targets[i+2]
		if got.Code != want.code || got.Name != want.name || got.ShopCode != want.shop || got.Protocol != "kerry" {
			t.Errorf("Kerry target %d = %+v", i, got)
		}
		encoded, err := json.Marshal(got)
		if err != nil {
			t.Fatal(err)
		}
		var fields map[string]any
		if err := json.Unmarshal(encoded, &fields); err != nil || fields["kerry_env_prefix"] != want.prefix {
			t.Errorf("target %s lost its Kerry credential prefix", want.code)
		}
	}
}

func TestQimaiMallTargetsExplicitJSONKeepsReplacementSemantics(t *testing.T) {
	setupQimaiTargetTestConfig(t)
	setQimaiTargetKerryEnvironment(t, "QIMAI_KERRY_YEXUAN_1F", "default-shop")
	setQimaiTargetKerryEnvironment(t, "TEST_EXPLICIT_KERRY", "unused")
	t.Setenv("QIMAI_DELIVERY_TARGETS_JSON", `[{"code":"custom_kerry","protocol":"kerry","shop_code":"json-shop","sale_status":"80","kerry_env_prefix":"TEST_EXPLICIT_KERRY"}]`)
	targets, err := QimaiMallTargets()
	if err != nil || len(targets) != 1 || targets[0].Code != "custom_kerry" || targets[0].ShopCode != "json-shop" || targets[0].SaleStatus != "80" {
		t.Fatalf("explicit target replacement = %+v, err = %v", targets, err)
	}
}

func TestQimaiMallTargetsValidateKerryCredentials(t *testing.T) {
	for _, tc := range []struct{ name, prefix, missing string }{
		{"missing prefix", "", ""},
		{"incomplete device credentials", "TEST_VALIDATED_KERRY", "ACTIVATION_CODE"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			setupQimaiTargetTestConfig(t)
			setQimaiTargetKerryEnvironment(t, "TEST_VALIDATED_KERRY", "shop")
			if tc.missing != "" {
				t.Setenv(tc.prefix+"_"+tc.missing, "")
			}
			raw, err := json.Marshal([]map[string]string{{"code": "invalid_kerry", "protocol": "kerry", "shop_code": "shop", "kerry_env_prefix": tc.prefix}})
			if err != nil {
				t.Fatal(err)
			}
			t.Setenv("QIMAI_DELIVERY_TARGETS_JSON", string(raw))
			if _, err := QimaiMallTargets(); err == nil {
				t.Fatal("incomplete Kerry target was accepted")
			}
		})
	}
}

func TestQimaiMallTargetsOnlyEnableKerryStoresWithSourceCode(t *testing.T) {
	setupQimaiTargetTestConfig(t)
	setQimaiTargetKerryEnvironment(t, "QIMAI_KERRY_YEXUAN_2F", "qmai-2f")
	targets, err := QimaiMallTargets()
	if err != nil || len(targets) != 1 || targets[0].ShopCode != "qmai-2f" {
		t.Fatalf("targets = %+v, err = %v; want only the configured source store", targets, err)
	}
}

func TestQimaiMallTargetsWithoutSettings(t *testing.T) {
	const marker = "QIMAI_KERRY_NO_SETTINGS_TEST"
	if os.Getenv(marker) != "1" {
		executable, err := os.Executable()
		if err != nil {
			t.Fatal(err)
		}
		cmd := exec.Command(executable, "-test.run=^TestQimaiMallTargetsWithoutSettings$")
		cmd.Env = append(os.Environ(), marker+"=1")
		if output, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("load environment-only Kerry targets: %v\n%s", err, output)
		}
		return
	}
	if settings.Instance() != nil {
		t.Fatal("test must start without application settings")
	}
	t.Setenv("QIMAI_DELIVERY_TARGETS_JSON", "")
	t.Setenv("QIMAI_KERRY_YEXUAN_1F_SHOP_CODE", "")
	t.Setenv("QIMAI_KERRY_XIAOYE_TEA_SHOP_CODE", "")
	setQimaiTargetKerryEnvironment(t, "QIMAI_KERRY_YEXUAN_2F", "environment-only-2f")
	targets, err := QimaiMallTargets()
	if err != nil || len(targets) != 1 || targets[0].ShopCode != "environment-only-2f" {
		t.Fatalf("environment-only targets = %+v, error = %v", targets, err)
	}
}
