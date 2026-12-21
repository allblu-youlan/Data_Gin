package bootstrap

import (
	"context"
	"fmt"
	"time"

	"gin-biz-web-api/internal/openapimanagement"
	"gorm.io/gorm"
)

const configurableOpenAPIMigrationVersion = "2026-12-21-configurable-open-api-v1"

// ApplySchemaMigrations already holds the shared migration lock. The marker is
// written only after every table is ready, so interrupted DDL is retryable.
func applyConfigurableOpenAPIMigration(db *gorm.DB) error {
	if db == nil {
		return fmt.Errorf("migrate configurable APIs: database is unavailable")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	tx := db.WithContext(ctx)
	applied, err := schemaMigrationApplied(tx, configurableOpenAPIMigrationVersion)
	if err != nil || applied {
		return err
	}
	if err := tx.Set("gorm:table_options", "ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin").AutoMigrate(openapimanagement.Models()...); err != nil {
		return fmt.Errorf("migrate configurable APIs: %w", err)
	}
	return tx.Create(&schemaMigrationRecord{Version: configurableOpenAPIMigrationVersion, AppliedAt: time.Now().UTC()}).Error
}

func applySupplementalSchemaMigrations(db *gorm.DB) error {
	if err := applyOpenMonitoringPermissionMigration(db); err != nil {
		return err
	}
	return applyConfigurableOpenAPIMigration(db)
}
