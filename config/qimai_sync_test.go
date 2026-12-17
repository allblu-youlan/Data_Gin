package config

import (
	"strings"
	"testing"
	"time"
)

func qimaiSyncTestEnvironment(t *testing.T) {
	t.Helper()
	for _, name := range []string{
		"QIMAI_DELIVERY_ENABLED", "QIMAI_DELIVERY_TARGETS_JSON",
		"QIMAI_SYNC_ENABLED", "QIMAI_SYNC_SQLSERVER_HOST", "QIMAI_SYNC_SQLSERVER_PORT",
		"QIMAI_SYNC_SQLSERVER_DATABASE", "QIMAI_SYNC_SQLSERVER_USERNAME", "QIMAI_SYNC_SQLSERVER_PASSWORD",
		"QIMAI_SYNC_SQLSERVER_HOST_IN_CERTIFICATE", "QIMAI_SYNC_SQLSERVER_CA_FILE",
		"QIMAI_SYNC_SQLSERVER_TRUST_SERVER_CERTIFICATE",
		"QIMAI_SYNC_ORACLE_HOST", "QIMAI_SYNC_ORACLE_PORT", "QIMAI_SYNC_ORACLE_SERVICE_NAME",
		"QIMAI_SYNC_ORACLE_USERNAME", "QIMAI_SYNC_ORACLE_PASSWORD", "QIMAI_SYNC_BATCH_SIZE", "QIMAI_SYNC_TIMEOUT",
	} {
		t.Setenv(name, "")
	}
}

func enableQimaiSyncTestEnvironment(t *testing.T) {
	t.Helper()
	qimaiSyncTestEnvironment(t)
	for name, value := range map[string]string{
		"QIMAI_SYNC_ENABLED": "true", "QIMAI_SYNC_SQLSERVER_HOST": "sql.example.test",
		"QIMAI_SYNC_SQLSERVER_DATABASE": "qimai_push_order", "QIMAI_SYNC_SQLSERVER_USERNAME": "reader",
		"QIMAI_SYNC_SQLSERVER_PASSWORD": "source-secret", "QIMAI_SYNC_ORACLE_HOST": "oracle.example.test",
		"QIMAI_SYNC_ORACLE_SERVICE_NAME": "ORCL", "QIMAI_SYNC_ORACLE_USERNAME": "sync_user",
		"QIMAI_SYNC_ORACLE_PASSWORD": "target-secret",
	} {
		t.Setenv(name, value)
	}
}

func TestLoadQimaiSyncConfigDisabledWithoutDatabaseCredentials(t *testing.T) {
	qimaiSyncTestEnvironment(t)
	cfg, err := LoadQimaiSyncConfig()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Enabled || cfg.BatchSize != 1000 || cfg.Timeout != 10*time.Minute || cfg.SQLServer.Port != 1433 || cfg.Oracle.Port != 1521 {
		t.Fatalf("unexpected disabled defaults: enabled=%v batch=%d timeout=%s ports=%d/%d", cfg.Enabled, cfg.BatchSize, cfg.Timeout, cfg.SQLServer.Port, cfg.Oracle.Port)
	}
}

func TestLoadQimaiSyncConfigUsesIndependentEnvironment(t *testing.T) {
	enableQimaiSyncTestEnvironment(t)
	t.Setenv("QIMAI_SYNC_BATCH_SIZE", "250")
	t.Setenv("QIMAI_SYNC_TIMEOUT", "3m")
	t.Setenv("QIMAI_SYNC_SQLSERVER_PORT", "1444")
	t.Setenv("QIMAI_SYNC_SQLSERVER_TRUST_SERVER_CERTIFICATE", "true")
	t.Setenv("QIMAI_SYNC_SQLSERVER_HOST_IN_CERTIFICATE", "db.internal.example")
	t.Setenv("QIMAI_SYNC_SQLSERVER_CA_FILE", "/app/storage/qimai/ca.pem")
	t.Setenv("QIMAI_SYNC_ORACLE_PORT", "1522")
	t.Setenv("DB_PASSWORD", "unrelated-secret")
	cfg, err := LoadQimaiSyncConfig()
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.Enabled || cfg.BatchSize != 250 || cfg.Timeout != 3*time.Minute || cfg.SQLServer.Port != 1444 || cfg.Oracle.Port != 1522 || !cfg.SQLServer.TrustServerCertificate {
		t.Fatal("sync environment overrides were not applied")
	}
	if cfg.SQLServer.HostInCertificate != "db.internal.example" || cfg.SQLServer.CAFile != "/app/storage/qimai/ca.pem" {
		t.Fatal("source TLS settings were not applied")
	}
	if cfg.SQLServer.Database != "qimai_push_order" || cfg.SQLServer.Password != "source-secret" || cfg.Oracle.Password != "target-secret" || cfg.Oracle.Timezone != "Asia/Shanghai" || cfg.SQLServer.ConnectTimeout <= 0 || cfg.Oracle.ConnectTimeout <= 0 {
		t.Fatal("sync databases did not use independent connection configuration")
	}
}

func TestLoadQimaiSyncConfigRejectsMissingCredentialsAndInvalidLimits(t *testing.T) {
	for _, test := range []struct{ name, env, value string }{
		{"source password", "QIMAI_SYNC_SQLSERVER_PASSWORD", ""},
		{"target service", "QIMAI_SYNC_ORACLE_SERVICE_NAME", ""},
		{"target username", "QIMAI_SYNC_ORACLE_USERNAME", ""},
		{"source port", "QIMAI_SYNC_SQLSERVER_PORT", "0"},
		{"source certificate trust", "QIMAI_SYNC_SQLSERVER_TRUST_SERVER_CERTIFICATE", "maybe"},
		{"target port", "QIMAI_SYNC_ORACLE_PORT", "65536"},
		{"batch", "QIMAI_SYNC_BATCH_SIZE", "0"},
		{"timeout", "QIMAI_SYNC_TIMEOUT", "-1s"},
		{"enabled", "QIMAI_SYNC_ENABLED", "source-secret"},
	} {
		t.Run(test.name, func(t *testing.T) {
			enableQimaiSyncTestEnvironment(t)
			t.Setenv(test.env, test.value)
			_, err := LoadQimaiSyncConfig()
			if err == nil {
				t.Fatal("invalid sync configuration was accepted")
			}
			if strings.Contains(err.Error(), "source-secret") || strings.Contains(err.Error(), "target-secret") {
				t.Fatal("configuration error contains credential values")
			}
		})
	}
}
