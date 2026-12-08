package bootstrap

import (
	"context"
	"fmt"
	"time"

	"gin-biz-web-api/internal/service/auth_svc"

	"gorm.io/gorm"
)

const (
	openMonitoringPermissionMigrationVersion = "2026-11-12-open-monitoring-permissions-v1"
	tmallRqtgPermissionMigrationVersion      = "2026-12-07-tmall-rqtg-permission-v1"
)

func applyOpenMonitoringPermissionMigration(db *gorm.DB) error {
	return applyPermissionMigration(db, openMonitoringPermissionMigrationVersion, auth_svc.SyncOpenMonitoringPermissionSeeds)
}

func applyTmallRqtgPermissionMigration(db *gorm.DB) error {
	return applyPermissionMigration(db, tmallRqtgPermissionMigrationVersion, auth_svc.SyncTmallRqtgPermission)
}

// The caller holds the existing schema migration lock. Permission writes and
// their marker share a transaction so failed upgrades remain retryable.
func applyPermissionMigration(db *gorm.DB, version string, syncPermissions func(context.Context, *gorm.DB) error) error {
	if db == nil {
		return fmt.Errorf("migrate permissions %s: database is unavailable", version)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	return db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		applied, err := schemaMigrationApplied(tx, version)
		if err != nil || applied {
			return err
		}
		if err := syncPermissions(ctx, tx); err != nil {
			return err
		}
		marker := schemaMigrationRecord{
			Version: version, AppliedAt: time.Now().UTC(),
		}
		if err := tx.Create(&marker).Error; err != nil {
			return fmt.Errorf("write permission migration marker %s: %w", version, err)
		}
		return nil
	})
}
