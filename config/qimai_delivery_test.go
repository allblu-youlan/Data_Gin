package config

import "testing"

func TestQimaiMallTargetsReadStoreMappings(t *testing.T) {
	t.Setenv("QIMAI_DELIVERY_TARGETS_JSON", `[{"code":"new_store","protocol":"xian","shop_code":"s99"}]`)
	targets, err := loadQimaiMallTargets()
	if err != nil || len(targets) != 1 || targets[0].ShopCode != "s99" || targets[0].RefundStatus != "30" || targets[0].SaleStatus != "70" {
		t.Fatalf("targets %v, err %v", targets, err)
	}
	for _, raw := range []string{`[{"code":"a","protocol":"xian","shop_code":"s"},{"code":"b","protocol":"xian","shop_code":"s"}]`, `[{"code":"a","protocol":"xian"}]`, `[{"code":"a","protocol":"other","shop_code":"s"}]`, `[]{}`} {
		t.Setenv("QIMAI_DELIVERY_TARGETS_JSON", raw)
		if _, err := loadQimaiMallTargets(); err == nil {
			t.Fatalf("accepted %s", raw)
		}
	}
}
