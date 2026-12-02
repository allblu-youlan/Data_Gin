package bootstrap

import (
	"fmt"
	"time"

	"gin-biz-web-api/model"
	"gorm.io/gorm"
)

// The schema lock is held by ApplySchemaMigrations. MySQL commits DDL
// individually, so each additive step can resume after an interrupted run.
func migrateTableEmailAttempts(db *gorm.DB) error {
	const version = "2026-12-02-table-email-attempts-v1"
	applied, err := schemaMigrationApplied(db, version)
	if err != nil || applied {
		return err
	}
	delivery := &model.TableEmailDelivery{}
	m := db.Migrator()
	for _, field := range []string{"AttemptToken", "AttemptStartedAt", "AttemptExpiresAt"} {
		if !m.HasColumn(delivery, field) {
			if err := m.AddColumn(delivery, field); err != nil {
				return fmt.Errorf("add table email %s: %w", field, err)
			}
		}
	}
	const index = "idx_table_email_attempt_expiry"
	if !m.HasIndex(delivery, index) {
		if err := m.CreateIndex(delivery, index); err != nil {
			return fmt.Errorf("index table email attempt expiry: %w", err)
		}
	}
	return db.Create(&schemaMigrationRecord{Version: version, AppliedAt: time.Now().UTC()}).Error
}
