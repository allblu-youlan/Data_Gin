package data_svc

import (
	"context"
	"errors"
	"strings"

	"gin-biz-web-api/internal/service/auth_svc"
	"gin-biz-web-api/model"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

var (
	ErrNoticeInvalid   = errors.New("notice: invalid configuration")
	ErrNoticeConflict  = errors.New("notice: configuration conflict")
	ErrNoticeForbidden = errors.New("notice: account or category not allowed")
)

type NoticeManagementService struct{ *OfficeMessageService }

func NewNoticeManagementService() *NoticeManagementService {
	return &NoticeManagementService{OfficeMessageService: NewOfficeMessageService()}
}

type NoticeOption struct {
	ID   uint   `json:"id"`
	Name string `json:"name"`
}

type NoticeOptions struct {
	Accounts []NoticeOption `json:"accounts"`
	Targets  []NoticeOption `json:"targets"`
}

func (s *NoticeManagementService) Options(ctx context.Context) (NoticeOptions, error) {
	var options NoticeOptions
	db := s.db.WithContext(ctx)
	if err := auth_svc.NoticeAccounts(db).Select("users.id, users.nickname AS name").
		Order("users.id DESC").Find(&options.Accounts).Error; err != nil {
		return options, err
	}
	botID, err := s.resolveOfficeFeishuBot("")
	if err != nil {
		options.Targets = []NoticeOption{}
		return options, nil
	}
	err = db.Table("office_push_targets AS t").
		Select("t.id, t.name").
		Joins("JOIN office_messages AS m ON m.id = t.message_id").
		Where("t.enabled AND t.channel = ? AND m.enabled AND m.source_type = ?", model.OfficePushChannelFeishu, model.OfficeMessageSourceEdited).
		Where("t.bot_app_id IN ?", []string{"", botID}).
		Where("TRIM(m.content) <> '' AND TRIM(t.receive_id) <> ''").
		Order("t.id DESC").Find(&options.Targets).Error
	return options, err
}

type NoticeDeviceInput struct {
	Name                string   `json:"name"`
	AccountID           uint     `json:"accountId"`
	EventTypes          []string `json:"eventTypes"`
	Enabled             bool     `json:"enabled"`
	ExpectedLockVersion uint64   `json:"expectedLockVersion"`
}

type NoticeDeviceView struct {
	model.NoticeDevice
	AccountName string `json:"accountName"`
}

func normalizeNoticeDevice(input NoticeDeviceInput) (model.NoticeDevice, error) {
	name := strings.TrimSpace(input.Name)
	if !validText(name, 1, 128) || input.AccountID == 0 {
		return model.NoticeDevice{}, ErrNoticeInvalid
	}
	if input.EventTypes == nil {
		input.EventTypes = []string{model.NoticeReceived}
	}
	if len(input.EventTypes) == 0 {
		return model.NoticeDevice{}, ErrNoticeInvalid
	}
	seen := map[string]bool{}
	for _, eventType := range input.EventTypes {
		if !model.ValidNoticeType(eventType) || seen[eventType] {
			return model.NoticeDevice{}, ErrNoticeInvalid
		}
		seen[eventType] = true
	}
	return model.NoticeDevice{Name: name, AccountID: input.AccountID, EventTypes: input.EventTypes, Enabled: input.Enabled}, nil
}

func noticeDevices(db *gorm.DB) *gorm.DB {
	return db.Model(&model.NoticeDevice{}).
		Select("notice_devices.*, users.nickname AS account_name").
		Joins("LEFT JOIN users ON users.id = notice_devices.account_id")
}

func (s *NoticeManagementService) Devices(ctx context.Context) ([]NoticeDeviceView, error) {
	var items []NoticeDeviceView
	err := noticeDevices(s.db.WithContext(ctx)).Order("notice_devices.id DESC").Find(&items).Error
	return items, err
}

func (s *NoticeManagementService) SaveDevice(ctx context.Context, actor, id uint, input NoticeDeviceInput) (NoticeDeviceView, error) {
	var saved NoticeDeviceView
	device, err := normalizeNoticeDevice(input)
	if err != nil || actor == 0 || (id == 0) != (input.ExpectedLockVersion == 0) {
		return saved, ErrNoticeInvalid
	}
	err = s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// Serialize with grant changes before checking account eligibility.
		var user model.User
		err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Select("id").Take(&user, device.AccountID).Error
		if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		var count int64
		if err := auth_svc.NoticeAccounts(tx).Where("users.id = ?", device.AccountID).Count(&count).Error; err != nil {
			return err
		}
		if count != 1 {
			// Do not require a fresh grant to disable an existing binding.
			if id == 0 || device.Enabled {
				return ErrNoticeForbidden
			}
			if err := tx.Model(&model.NoticeDevice{}).Where("id = ? AND account_id = ?", id, device.AccountID).Count(&count).Error; err != nil {
				return err
			}
			if count == 0 {
				return ErrNoticeForbidden
			}
		}
		device.UpdatedBy = actor
		action := "NOTICE_DEVICE_CREATE"
		if id == 0 {
			device.LockVersion, device.CreatedBy = 1, actor
			if err := tx.Create(&device).Error; err != nil {
				return err
			}
			id = device.ID
		} else {
			action = "NOTICE_DEVICE_UPDATE"
			device.LockVersion = input.ExpectedLockVersion + 1
			result := tx.Model(&model.NoticeDevice{}).Where("id = ? AND lock_version = ?", id, input.ExpectedLockVersion).
				Select("name", "account_id", "event_types", "enabled", "updated_by", "lock_version", "updated_at").Updates(&device)
			if result.Error != nil {
				return result.Error
			}
			if result.RowsAffected != 1 {
				return ErrNoticeConflict
			}
		}
		if err := noticeDevices(tx).Where("notice_devices.id = ?", id).Take(&saved).Error; err != nil {
			return err
		}
		return noticeAudit(tx, actor, action, "notice_device", id)
	})
	if isDuplicateKeyError(err) {
		return saved, ErrNoticeConflict
	}
	return saved, err
}

type NoticeRuleInput struct {
	Name                string `json:"name"`
	DeviceID            *uint  `json:"deviceId"`
	EventType           string `json:"eventType"`
	Priority            int    `json:"priority"`
	IsDefault           bool   `json:"isDefault"`
	TargetID            uint   `json:"targetId"`
	Enabled             bool   `json:"enabled"`
	ExpectedLockVersion uint64 `json:"expectedLockVersion"`
}

type NoticeRuleView struct {
	model.NoticeRule
	DeviceName string `json:"deviceName"`
	TargetName string `json:"targetName"`
}

func normalizeNoticeRule(input NoticeRuleInput) (model.NoticeRule, error) {
	name := strings.TrimSpace(input.Name)
	if !validText(name, 1, 128) || input.DeviceID == nil || input.TargetID == 0 || input.Priority < 0 || input.Priority > 9999 ||
		(input.IsDefault && input.EventType != "") || (!input.IsDefault && !model.ValidNoticeType(input.EventType)) {
		return model.NoticeRule{}, ErrNoticeInvalid
	}
	return model.NoticeRule{Name: name, DeviceID: *input.DeviceID, EventType: input.EventType, Priority: input.Priority,
		IsDefault: input.IsDefault, TargetID: input.TargetID, Enabled: input.Enabled}, nil
}

func noticeRules(db *gorm.DB) *gorm.DB {
	return db.Model(&model.NoticeRule{}).
		Select("notice_rules.*, d.name AS device_name, t.name AS target_name").
		Joins("LEFT JOIN notice_devices AS d ON d.id = notice_rules.device_id").
		Joins("LEFT JOIN office_push_targets AS t ON t.id = notice_rules.target_id")
}

func (s *NoticeManagementService) Rules(ctx context.Context) ([]NoticeRuleView, error) {
	var items []NoticeRuleView
	err := noticeRules(s.db.WithContext(ctx)).Order("notice_rules.priority, notice_rules.id").Find(&items).Error
	return items, err
}

func (s *NoticeManagementService) SaveRule(ctx context.Context, actor, id uint, input NoticeRuleInput) (NoticeRuleView, error) {
	var saved NoticeRuleView
	rule, err := normalizeNoticeRule(input)
	if err != nil || actor == 0 || (id == 0) != (input.ExpectedLockVersion == 0) {
		return saved, ErrNoticeInvalid
	}
	err = s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if rule.DeviceID != 0 {
			var count int64
			if err := tx.Model(&model.NoticeDevice{}).Where("id = ?", rule.DeviceID).Count(&count).Error; err != nil {
				return err
			}
			if count == 0 {
				return ErrNoticeInvalid
			}
		}
		_, _, available, err := s.noticeTarget(tx, rule.TargetID)
		if err != nil {
			return err
		}
		if !available {
			if rule.Enabled || id == 0 {
				return ErrNoticeInvalid
			}
			var count int64
			if err := tx.Model(&model.NoticeRule{}).Where("id = ? AND target_id = ?", id, rule.TargetID).Count(&count).Error; err != nil {
				return err
			}
			if count == 0 {
				return ErrNoticeInvalid
			}
		}
		rule.UpdatedBy = actor
		action := "NOTICE_RULE_CREATE"
		if id == 0 {
			rule.LockVersion, rule.CreatedBy = 1, actor
			if err := tx.Create(&rule).Error; err != nil {
				return err
			}
			id = rule.ID
		} else {
			action = "NOTICE_RULE_UPDATE"
			rule.LockVersion = input.ExpectedLockVersion + 1
			result := tx.Model(&model.NoticeRule{}).Where("id = ? AND lock_version = ?", id, input.ExpectedLockVersion).
				Select("name", "device_id", "event_type", "is_default", "priority", "target_id", "enabled", "updated_by", "lock_version", "updated_at").Updates(&rule)
			if result.Error != nil {
				return result.Error
			}
			if result.RowsAffected != 1 {
				return ErrNoticeConflict
			}
		}
		if err := noticeRules(tx).Where("notice_rules.id = ?", id).Take(&saved).Error; err != nil {
			return err
		}
		return noticeAudit(tx, actor, action, "notice_rule", id)
	})
	return saved, err
}

// Successful mutations and their audit entries commit together. No input or account credentials are copied.
func noticeAudit(tx *gorm.DB, actor uint, action, kind string, id uint) error {
	return tx.Create(&model.AuthAudit{ActorUserID: actor, Action: action, TargetType: kind, TargetID: id, Reason: "成功"}).Error
}
