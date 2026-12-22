package bootstrap

import (
	"context"
	"fmt"
	"time"

	"gin-biz-web-api/internal/apidoc"
	"gin-biz-web-api/internal/openapimanagement"
	"gorm.io/gorm"
)

const configurableOpenAPIMigrationVersion = openapimanagement.SchemaVersion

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
	if err != nil {
		return err
	}
	if applied {
		return applyTmallOrdersContractMigration(tx)
	}
	if err := tx.Set("gorm:table_options", "ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin").AutoMigrate(openapimanagement.Models()...); err != nil {
		return fmt.Errorf("migrate configurable APIs: %w", err)
	}
	if err := tx.Create(&schemaMigrationRecord{Version: configurableOpenAPIMigrationVersion, AppliedAt: time.Now().UTC()}).Error; err != nil {
		return err
	}
	return applyTmallOrdersContractMigration(tx)
}

const tmallOrdersContractMigrationVersion = "2026-12-22-tmall-orders-ads-sf-v1"

func applyTmallOrdersContractMigration(db *gorm.DB) error {
	applied, err := schemaMigrationApplied(db, tmallOrdersContractMigrationVersion)
	if err != nil || applied {
		return err
	}
	doc, err := apidoc.Build(map[string]bool{"POST /api/open/tmall/orders/realtime/query": true})
	if err != nil {
		return err
	}
	source := apidoc.ConfigurableSource(doc.Groups[0].Children[0].Operations[0])
	service := openapimanagement.NewService(db, map[string]apidoc.Operation{source.ID: source})
	if _, err := service.UpgradeTmallOrders(db.Statement.Context); err != nil {
		return fmt.Errorf("upgrade tmall order contracts: %w", err)
	}
	return db.Create(&schemaMigrationRecord{Version: tmallOrdersContractMigrationVersion, AppliedAt: time.Now().UTC()}).Error
}
