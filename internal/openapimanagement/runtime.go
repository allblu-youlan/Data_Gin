package openapimanagement

import (
	"context"
	"fmt"
	"time"

	"gin-biz-web-api/internal/apidoc"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

func grants(tx *gorm.DB, id uint) ([]Grant, error) {
	type row struct {
		AccountID uint
		Nickname  string
		Account   string
		ExpiresAt *time.Time
	}
	rows := []row{}
	if err := tx.Table("open_api_grants AS g").Select("g.account_id, u.nickname, u.account, g.expires_at").
		Joins("JOIN users AS u ON u.id = g.account_id").Where("g.definition_id = ?", id).
		Order("g.account_id").Scan(&rows).Error; err != nil {
		return nil, err
	}
	result := make([]Grant, 0, len(rows))
	for _, row := range rows {
		name := row.Nickname
		if name == "" {
			name = row.Account
		}
		result = append(result, Grant{AccountID: row.AccountID, AccountName: name, ExpiresAt: row.ExpiresAt})
	}
	return result, nil
}

func (s *Service) Grants(ctx context.Context, id uint) ([]Grant, error) {
	if _, err := s.Get(ctx, id); err != nil {
		return nil, err
	}
	return grants(s.db.WithContext(ctx), id)
}

func (s *Service) ReplaceGrants(ctx context.Context, actor, id uint, accountIDs []uint, expiresAt *time.Time) ([]Grant, error) {
	if expiresAt != nil && !expiresAt.After(time.Now()) {
		return nil, fmt.Errorf("%w: 授权有效期须晚于当前时间", ErrInvalid)
	}
	unique := make([]uint, 0, len(accountIDs))
	seen := map[uint]bool{}
	for _, accountID := range accountIDs {
		if !seen[accountID] {
			seen[accountID] = true
			unique = append(unique, accountID)
		}
	}
	result := []Grant{}
	err := s.transaction(ctx, func(tx *gorm.DB) error {
		var definition definitionRecord
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&definition, id).Error; err != nil {
			return normalizeError(err)
		}
		if definition.Origin == "NATIVE" {
			return fmt.Errorf("%w: 现有接口沿用原账号权限，请在数据授权中管理", ErrInvalid)
		}
		if len(unique) != 0 {
			var count int64
			if err := tx.Table("users").Where("id IN ? AND account_type = ? AND status = ?", unique, "OPEN_API", "ACTIVE").Count(&count).Error; err != nil {
				return err
			}
			if count != int64(len(unique)) {
				return fmt.Errorf("%w: 只能授权有效的开放接口账号", ErrInvalid)
			}
		}
		if err := tx.Where("definition_id = ?", id).Delete(&grantRecord{}).Error; err != nil {
			return err
		}
		for _, accountID := range unique {
			if err := tx.Create(&grantRecord{DefinitionID: id, AccountID: accountID, ExpiresAt: expiresAt}).Error; err != nil {
				return err
			}
		}
		definition.LockVersion++
		if err := tx.Save(&definition).Error; err != nil {
			return err
		}
		if err := audit(tx, actor, "grants_replace", definitionTarget(id)); err != nil {
			return err
		}
		var err error
		result, err = grants(tx, id)
		return err
	})
	if err != nil {
		return nil, err
	}
	return result, nil
}

func (s *Service) Resolve(ctx context.Context, code string, account uint) (Version, error) {
	if err := s.requireDatabase(); err != nil {
		return Version{}, err
	}
	tx := s.db.WithContext(ctx)
	var definition definitionRecord
	if err := tx.Where("code = ?", code).First(&definition).Error; err != nil {
		return Version{}, normalizeError(err)
	}
	if definition.Origin == "NATIVE" || definition.Status != "ACTIVE" || definition.PublishedVersion == 0 {
		return Version{}, ErrForbidden
	}
	var count int64
	if err := tx.Table("open_api_grants AS g").Joins("JOIN users AS u ON u.id = g.account_id").
		Where("g.definition_id = ? AND g.account_id = ? AND (g.expires_at IS NULL OR g.expires_at > ?) AND u.account_type = ? AND u.status = ?",
			definition.ID, account, time.Now(), "OPEN_API", "ACTIVE").Count(&count).Error; err != nil {
		return Version{}, err
	}
	if count == 0 {
		return Version{}, ErrForbidden
	}
	var record versionRecord
	if err := tx.Select("number", "title", "created_at", "contract_json").
		Where("definition_id = ? AND number = ?", definition.ID, definition.PublishedVersion).First(&record).Error; err != nil {
		return Version{}, normalizeError(err)
	}
	version, err := versionDTO(record)
	if err != nil {
		return Version{}, err
	}
	if _, exists := s.sources[version.Contract.Config.SourceID]; !exists {
		return Version{}, ErrNotFound
	}
	return version, nil
}

func (s *Service) CurrentOperations(ctx context.Context) ([]apidoc.Operation, error) {
	if err := s.requireDatabase(); err != nil {
		return nil, err
	}
	records := []versionRecord{}
	if err := s.db.WithContext(ctx).Table("open_api_versions AS v").Select("v.contract_json").
		Joins("JOIN open_api_definitions AS d ON d.id = v.definition_id AND d.published_version = v.number").
		Where("d.status = ?", "ACTIVE").Order("d.id").Scan(&records).Error; err != nil {
		return nil, err
	}
	operations := make([]apidoc.Operation, 0, len(records))
	for _, record := range records {
		version, err := versionDTO(record)
		if err != nil {
			return nil, err
		}
		if _, exists := s.sources[version.Contract.Config.SourceID]; !exists {
			continue
		}
		operations = append(operations, version.Contract.Operation)
	}
	return operations, nil
}

func (s *Service) Document(ctx context.Context, code string, number uint64, format string) ([]byte, string, error) {
	if err := s.requireDatabase(); err != nil {
		return nil, "", err
	}
	column, contentType := "", ""
	switch format {
	case "docx", "word":
		column, contentType = "word", "application/vnd.openxmlformats-officedocument.wordprocessingml.document"
	case "openapi", "json":
		column, contentType = "open_api", "application/json; charset=utf-8"
	default:
		return nil, "", fmt.Errorf("%w: 文档格式不支持", ErrInvalid)
	}
	tx := s.db.WithContext(ctx)
	var definition definitionRecord
	if err := tx.Where("code = ? AND published_version > 0", code).First(&definition).Error; err != nil {
		return nil, "", normalizeError(err)
	}
	if number == 0 {
		number = definition.PublishedVersion
	}
	var record versionRecord
	if err := tx.Select(column).Where("definition_id = ? AND number = ?", definition.ID, number).First(&record).Error; err != nil {
		return nil, "", normalizeError(err)
	}
	data := record.Word
	if column == "open_api" {
		data = record.OpenAPI
	}
	return data, contentType, nil
}
