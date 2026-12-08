package bootstrap

import (
	"gin-biz-web-api/internal/service/auth_svc"
	"gin-biz-web-api/model"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"time"
)

func applyModulePermissions(db *gorm.DB) error {
	if err := applyOpenMonitoringPermissionMigration(db); err != nil {
		return err
	}
	if err := applyTmallRqtgPermissionMigration(db); err != nil {
		return err
	}
	const version = "2026-12-03-asset-permissions"
	return db.Transaction(func(tx *gorm.DB) error {
		applied, err := schemaMigrationApplied(tx, version)
		if err != nil || applied {
			return err
		}
		var roles []model.Role
		if err = tx.Where("code IN ? AND is_system = ?", []string{model.RoleCodeAdmin, model.RoleCodeSuperAdmin}, true).Find(&roles).Error; err != nil {
			return err
		}
		for _, p := range auth_svc.PermissionCatalog() {
			if p.Module != "数据资产" {
				continue
			}
			if err = tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&p).Error; err != nil {
				return err
			}
			for _, r := range roles {
				if err = tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&model.RolePermission{RoleID: r.ID, PermissionCode: p.Code}).Error; err != nil {
					return err
				}
			}
		}
		return tx.Create(&schemaMigrationRecord{Version: version, AppliedAt: time.Now().UTC()}).Error
	})
}
