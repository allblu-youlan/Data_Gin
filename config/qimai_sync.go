package config

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"gin-biz-web-api/internal/reportoracle"
)

// QimaiSyncConfig isolates this integration from the application's other databases.
type QimaiSyncConfig struct {
	Enabled         bool
	DeliveryEnabled bool
	DeliveryTargets []QimaiMallTarget
	SQLServer       QimaiSQLServerConfig
	Oracle          reportoracle.Config
	BatchSize       int
	Timeout         time.Duration
}

type QimaiSQLServerConfig struct {
	Host                   string
	HostInCertificate      string
	CAFile                 string
	TrustServerCertificate bool
	Port                   int
	Database               string
	Username               string
	Password               string
	ConnectTimeout         time.Duration
}

// LoadQimaiSyncConfig validates synchronization before optional mall delivery. A disabled
// integration does not require credentials or connect to either database.
func LoadQimaiSyncConfig() (QimaiSyncConfig, error) {
	cfg := QimaiSyncConfig{
		SQLServer: QimaiSQLServerConfig{Port: 1433, ConnectTimeout: 10 * time.Second},
		Oracle: reportoracle.Config{
			Port: 1521, Timezone: "Asia/Shanghai", ConnectTimeout: 10 * time.Second,
			MaxOpenConnections: 4, MaxIdleConnections: 2,
			ConnectionLifetime: 30 * time.Minute, ConnectionIdleTime: 5 * time.Minute,
			PrefetchRows: 1000, FetchArraySize: 1000,
		},
		BatchSize: 1000, Timeout: 10 * time.Minute,
	}
	if value := strings.TrimSpace(os.Getenv("QIMAI_SYNC_ENABLED")); value != "" {
		enabled, err := strconv.ParseBool(value)
		if err != nil {
			return cfg, fmt.Errorf("invalid QIMAI_SYNC_ENABLED")
		}
		cfg.Enabled = enabled
	}
	if !cfg.Enabled {
		return withQimaiDelivery(cfg)
	}
	cfg.SQLServer.Host = strings.TrimSpace(os.Getenv("QIMAI_SYNC_SQLSERVER_HOST"))
	cfg.SQLServer.HostInCertificate = strings.TrimSpace(os.Getenv("QIMAI_SYNC_SQLSERVER_HOST_IN_CERTIFICATE"))
	cfg.SQLServer.CAFile = strings.TrimSpace(os.Getenv("QIMAI_SYNC_SQLSERVER_CA_FILE"))
	if value := strings.TrimSpace(os.Getenv("QIMAI_SYNC_SQLSERVER_TRUST_SERVER_CERTIFICATE")); value != "" {
		trust, err := strconv.ParseBool(value)
		if err != nil {
			return cfg, fmt.Errorf("invalid QIMAI_SYNC_SQLSERVER_TRUST_SERVER_CERTIFICATE")
		}
		cfg.SQLServer.TrustServerCertificate = trust
	}
	cfg.SQLServer.Database = strings.TrimSpace(os.Getenv("QIMAI_SYNC_SQLSERVER_DATABASE"))
	cfg.SQLServer.Username = strings.TrimSpace(os.Getenv("QIMAI_SYNC_SQLSERVER_USERNAME"))
	cfg.SQLServer.Password = os.Getenv("QIMAI_SYNC_SQLSERVER_PASSWORD")
	cfg.Oracle.Host = strings.TrimSpace(os.Getenv("QIMAI_SYNC_ORACLE_HOST"))
	cfg.Oracle.ServiceName = strings.TrimSpace(os.Getenv("QIMAI_SYNC_ORACLE_SERVICE_NAME"))
	cfg.Oracle.Username = strings.TrimSpace(os.Getenv("QIMAI_SYNC_ORACLE_USERNAME"))
	cfg.Oracle.Password = os.Getenv("QIMAI_SYNC_ORACLE_PASSWORD")
	for _, item := range []struct {
		name    string
		value   *int
		maximum int
	}{
		{"QIMAI_SYNC_SQLSERVER_PORT", &cfg.SQLServer.Port, 65535},
		{"QIMAI_SYNC_ORACLE_PORT", &cfg.Oracle.Port, 65535},
		{"QIMAI_SYNC_BATCH_SIZE", &cfg.BatchSize, 0},
	} {
		if value := strings.TrimSpace(os.Getenv(item.name)); value != "" {
			parsed, err := strconv.Atoi(value)
			if err != nil || parsed < 1 || (item.maximum > 0 && parsed > item.maximum) {
				return cfg, fmt.Errorf("invalid %s", item.name)
			}
			*item.value = parsed
		}
	}
	if value := strings.TrimSpace(os.Getenv("QIMAI_SYNC_TIMEOUT")); value != "" {
		parsed, err := time.ParseDuration(value)
		if err != nil || parsed <= 0 {
			return cfg, fmt.Errorf("invalid QIMAI_SYNC_TIMEOUT")
		}
		cfg.Timeout = parsed
	}
	for _, item := range []struct{ name, value string }{
		{"QIMAI_SYNC_SQLSERVER_HOST", cfg.SQLServer.Host},
		{"QIMAI_SYNC_SQLSERVER_DATABASE", cfg.SQLServer.Database},
		{"QIMAI_SYNC_SQLSERVER_USERNAME", cfg.SQLServer.Username},
		{"QIMAI_SYNC_SQLSERVER_PASSWORD", cfg.SQLServer.Password},
		{"QIMAI_SYNC_ORACLE_HOST", cfg.Oracle.Host},
		{"QIMAI_SYNC_ORACLE_SERVICE_NAME", cfg.Oracle.ServiceName},
		{"QIMAI_SYNC_ORACLE_USERNAME", cfg.Oracle.Username},
		{"QIMAI_SYNC_ORACLE_PASSWORD", cfg.Oracle.Password},
	} {
		if strings.TrimSpace(item.value) == "" {
			return cfg, fmt.Errorf("%s is required when QIMAI_SYNC_ENABLED is true", item.name)
		}
	}
	if _, err := reportoracle.BuildConnectString(cfg.Oracle); err != nil {
		return cfg, fmt.Errorf("invalid QIMAI_SYNC_ORACLE connection settings")
	}
	return withQimaiDelivery(cfg)
}

// Invalid mall routes must not interrupt the already running SQL Server mirror.
// A route error always returns the validated sync settings with delivery disabled.
type QimaiDeliveryConfigError struct{ Reason error }

func (e *QimaiDeliveryConfigError) Error() string { return e.Reason.Error() }

func withQimaiDelivery(cfg QimaiSyncConfig) (QimaiSyncConfig, error) {
	value := strings.TrimSpace(os.Getenv("QIMAI_DELIVERY_ENABLED"))
	if value == "" {
		return cfg, nil
	}
	enabled, err := strconv.ParseBool(value)
	if err != nil {
		return cfg, &QimaiDeliveryConfigError{fmt.Errorf("invalid QIMAI_DELIVERY_ENABLED")}
	}
	if !enabled {
		return cfg, nil
	}
	if !cfg.Enabled {
		return cfg, &QimaiDeliveryConfigError{fmt.Errorf("QIMAI_DELIVERY_ENABLED requires QIMAI_SYNC_ENABLED")}
	}
	targets, err := QimaiMallTargets()
	if err != nil {
		return cfg, &QimaiDeliveryConfigError{err}
	}
	cfg.DeliveryEnabled, cfg.DeliveryTargets = true, targets
	return cfg, nil
}
