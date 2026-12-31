package auth_svc

import (
	"time"

	"gin-biz-web-api/model"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// NoticeAccounts limits binding to active, dedicated accounts, including
// when a previous grant has expired or the credential has been revoked.
func NoticeAccounts(db *gorm.DB) *gorm.DB {
	now := time.Now().UTC()
	return db.Model(&model.User{}).
		Where("users.account_type = ? AND users.status = ? AND users.console_managed = ?", model.AccountTypeOpenAPI, model.AccountStatusActive, false).
		Where("EXISTS (SELECT 1 FROM open_api_credentials c WHERE c.user_id = users.id AND c.status = ?)", model.OpenAPICredentialStatusActive).
		Where("EXISTS (SELECT 1 FROM mall_weather_user_permissions p WHERE p.user_id = users.id AND p.permission = ? AND (p.expires_at IS NULL OR p.expires_at > ?))", model.PermissionNoticeReport, now).
		Where("NOT EXISTS (SELECT 1 FROM mall_weather_user_permissions p WHERE p.user_id = users.id AND p.permission <> ? AND (p.expires_at IS NULL OR p.expires_at > ?))", model.PermissionNoticeReport, now)
}

// Grant changes and binding hold the same user lock. Use locking reads here
// because the administrator check may already have opened an older snapshot
// before that lock was acquired under MySQL REPEATABLE READ.
func checkNoticeGrant(tx *gorm.DB, userID uint, permission string, now time.Time) error {
	var count int64
	current := clause.Locking{Strength: "UPDATE"}
	active := tx.Clauses(current).Model(&model.MallWeatherUserPermission{}).Where("user_id = ? AND (expires_at IS NULL OR expires_at > ?)", userID, now.UTC())
	if permission == model.PermissionNoticeReport {
		active = active.Where("permission <> ?", model.PermissionNoticeReport)
	} else {
		if err := tx.Clauses(current).Model(&model.NoticeDevice{}).Where("account_id = ?", userID).Count(&count).Error; err != nil {
			return err
		}
		if count > 0 {
			return ErrDataAuthorizationConflict
		}
		active = active.Where("permission = ?", model.PermissionNoticeReport)
	}
	if err := active.Count(&count).Error; err != nil {
		return err
	}
	if count > 0 {
		return ErrDataAuthorizationConflict
	}
	return nil
}

// SyncNoticePermissions runs inside the notice schema upgrade transaction.
func SyncNoticePermissions(tx *gorm.DB) error {
	var permissions []model.Permission
	for _, p := range PermissionCatalog() {
		switch p.Code {
		case model.PermissionNoticeRead, model.PermissionNoticeManage, model.PermissionNoticeReport:
			permissions = append(permissions, p)
		}
	}
	if err := tx.Clauses(clause.OnConflict{UpdateAll: true}).Create(&permissions).Error; err != nil {
		return err
	}
	var roles []model.Role
	if err := tx.Where("is_system = ? AND code IN ?", true, []string{model.RoleCodeAdmin, model.RoleCodeSuperAdmin}).Find(&roles).Error; err != nil {
		return err
	}
	for _, r := range roles {
		for _, p := range permissions {
			if defaultRoleIncludesPermission(r.Code, p) {
				if err := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&model.RolePermission{RoleID: r.ID, PermissionCode: p.Code}).Error; err != nil {
					return err
				}
			}
		}
	}
	return nil
}
