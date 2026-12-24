package config

import (
	"errors"
	"testing"
)

func TestQimaiMallTargetsReadStoreMappings(t *testing.T) {
	t.Setenv("QIMAI_DELIVERY_TARGETS_JSON", `[{"code":"new_store","protocol":"xian","shop_code":"s99"}]`)
	targets, err := QimaiMallTargets()
	if err != nil || len(targets) != 1 || targets[0].ShopCode != "s99" || targets[0].RefundStatus != "30" || targets[0].SaleStatus != "50" {
		t.Fatalf("targets %v, err %v", targets, err)
	}
	for _, raw := range []string{`[{"code":"a","protocol":"xian","shop_code":"s"},{"code":"b","protocol":"xian","shop_code":"s"}]`, `[{"code":"a","protocol":"xian"}]`, `[{"code":"a","protocol":"other","shop_code":"s"}]`, `[]{}`} {
		t.Setenv("QIMAI_DELIVERY_TARGETS_JSON", raw)
		if _, err := QimaiMallTargets(); err == nil {
			t.Fatalf("accepted %s", raw)
		}
	}
}

func TestQimaiMallTargetsRequireSeparateStoreIdentities(t *testing.T) {
	t.Setenv("SECOND_MALL_SECRET", "test-only")
	tests := []struct {
		name, targets string
		valid         bool
	}{
		{"two default Xian identities", `[{"code":"a","protocol":"xian","shop_code":"s1"},{"code":"b","protocol":"xian","shop_code":"s2"}]`, false},
		{"same explicit Xian identity", `[{"code":"a","protocol":"xian","shop_code":"s1","xian_shop_id":"10","xian_shop_name":"a","xian_app_secret_env":"SECOND_MALL_SECRET"},{"code":"b","protocol":"xian","shop_code":"s2","xian_shop_id":"10","xian_shop_name":"b","xian_app_secret_env":"SECOND_MALL_SECRET"}]`, false},
		{"one default and one explicit", `[{"code":"a","protocol":"xian","shop_code":"s1"},{"code":"b","protocol":"xian","shop_code":"s2","xian_shop_id":"20","xian_shop_name":"b","xian_app_secret_env":"SECOND_MALL_SECRET"}]`, true},
		{"same Henglong location", `[{"code":"a","protocol":"henglong","shop_code":"s1","store_code":"10","mall_item_code":"i"},{"code":"b","protocol":"henglong","shop_code":"s2","store_code":"10","mall_item_code":"i"}]`, false},
		{"case-insensitive policy keys", `[{"code":"a","protocol":"xian","shop_code":"s1"},{"code":"A","protocol":"henglong","shop_code":"s2","store_code":"10","mall_item_code":"i"}]`, false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("QIMAI_DELIVERY_TARGETS_JSON", tc.targets)
			if _, err := QimaiMallTargets(); (err == nil) != tc.valid {
				t.Fatalf("wanted valid %t, error %v", tc.valid, err)
			}
		})
	}
}

func TestInvalidDeliveryMappingPreservesValidatedSync(t *testing.T) {
	enableQimaiSyncTestEnvironment(t)
	t.Setenv("QIMAI_DELIVERY_ENABLED", "true")
	t.Setenv("QIMAI_DELIVERY_TARGETS_JSON", "[]")
	cfg, err := LoadQimaiSyncConfig()
	var routeError *QimaiDeliveryConfigError
	if !errors.As(err, &routeError) || !cfg.Enabled || cfg.DeliveryEnabled || cfg.Oracle.Host != "oracle.example.test" {
		t.Fatal("invalid target did not isolate the publish and delivery paths")
	}
}
