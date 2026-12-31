package config

import (
	"errors"
	"testing"
)

func TestQimaiDeliveryStartsWithoutStaticStoreMappings(t *testing.T) {
	enableQimaiSyncTestEnvironment(t)
	t.Setenv("QIMAI_DELIVERY_ENABLED", "true")
	t.Setenv("QIMAI_DELIVERY_TARGETS_JSON", "invalid obsolete configuration")
	cfg, err := LoadQimaiSyncConfig()
	if err != nil || !cfg.Enabled || !cfg.DeliveryEnabled || cfg.Oracle.Host != "oracle.example.test" {
		t.Fatalf("store configuration blocked mirror or dynamic delivery: %+v %v", cfg, err)
	}
}

func TestInvalidDeliverySwitchPreservesValidatedSync(t *testing.T) {
	enableQimaiSyncTestEnvironment(t)
	t.Setenv("QIMAI_DELIVERY_ENABLED", "invalid")
	cfg, err := LoadQimaiSyncConfig()
	var routeError *QimaiDeliveryConfigError
	if !errors.As(err, &routeError) || !cfg.Enabled || cfg.DeliveryEnabled {
		t.Fatal("invalid delivery switch affected source synchronization")
	}
}
