package data_svc

import (
	"context"
	"database/sql"
	"errors"
	"gin-biz-web-api/internal/dataasset"
	"gin-biz-web-api/internal/service/auth_svc"
	"gin-biz-web-api/model"
	"gin-biz-web-api/pkg/database"
	"gorm.io/gorm"
	"strconv"
)

func assetSession(ctx context.Context, user model.User) (*dataasset.Session, error) {
	if user.BaseModel == nil || user.AccountType != model.AccountTypeConsole || user.Status != model.AccountStatusActive {
		return nil, dataasset.DeniedWorker()
	}
	db := database.DB.WithContext(ctx)
	var roleIDs []string
	err := db.Table("roles").Joins("JOIN user_roles ur ON ur.role_id=roles.id").Where("ur.user_id=? AND roles.status=?", user.ID, model.RoleStatusActive).Pluck("roles.id", &roleIDs).Error
	if err != nil {
		return nil, err
	}
	return &dataasset.Session{Actor: strconv.FormatUint(uint64(user.ID), 10), Roles: roleIDs, Acquire: AcquireAssetSource, ValidateRoles: func(ctx context.Context, ids []string) error {
		if len(ids) == 0 {
			return nil
		}
		var count int64
		if err := database.DB.WithContext(ctx).Model(&model.Role{}).Where("id IN ? AND status=?", ids, model.RoleStatusActive).Count(&count).Error; err != nil {
			return err
		}
		if count != int64(len(ids)) {
			return errors.New("角色不可用")
		}
		return nil
	}}, nil
}

type AssetCapabilities struct{ Admin, Retry, Records bool }

func OpenAssetSession(ctx context.Context, user model.User, caps AssetCapabilities) (*dataasset.Session, error) {
	s, e := assetSession(ctx, user)
	if e != nil {
		return nil, e
	}
	a := auth_svc.NewAuthorizer(database.DB)
	if caps.Admin {
		s.Admin, e = a.HasPermission(ctx, user, "asset.admin")
		if e != nil {
			return nil, e
		}
	}
	if caps.Records {
		s.RecordsRead, e = a.HasPermission(ctx, user, "asset.records.read")
		if e != nil {
			return nil, e
		}
	}
	if caps.Retry {
		s.Manage, e = a.HasPermission(ctx, user, "asset.manage")
		if e != nil {
			return nil, e
		}
		s.Writeback, e = a.HasPermission(ctx, user, "asset.writeback")
		if e != nil {
			return nil, e
		}
	}
	s.DB, s.Close, e = AcquireAssetCatalog(ctx)
	return s, e
}
func AssetWriterSession(ctx context.Context, db *sql.DB, actor string) (*dataasset.Session, error) {
	var user model.User
	e := database.DB.WithContext(ctx).Where("id=?", actor).First(&user).Error
	if errors.Is(e, gorm.ErrRecordNotFound) {
		return nil, dataasset.DeniedWorker()
	}
	if e != nil {
		return nil, e
	}
	a := auth_svc.NewAuthorizer(database.DB)
	for _, code := range []string{"asset.read", "asset.writeback"} {
		ok, e := a.HasPermission(ctx, user, code)
		if e != nil {
			return nil, e
		}
		if !ok {
			return nil, dataasset.DeniedWorker()
		}
	}
	s, e := assetSession(ctx, user)
	if e != nil {
		return nil, e
	}
	s.DB = db
	return s, nil
}
