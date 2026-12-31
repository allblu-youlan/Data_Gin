package data_svc

import (
	"context"
	"errors"
	"strings"

	"gin-biz-web-api/internal/service/auth_svc"
	"gin-biz-web-api/model"

	"gorm.io/gorm"
)

// Only the receiver and static text needed by the office snapshot are read.
// The same validation runs on rule writes, previews and accepted events.
func (s *OfficeMessageService) noticeTarget(tx *gorm.DB, id uint) (model.OfficePushTarget, model.OfficeMessage, bool, error) {
	var target model.OfficePushTarget
	var message model.OfficeMessage
	err := tx.Select("id", "name", "enabled", "channel", "bot_app_id", "receive_id_type", "receive_id", "message_id").
		Take(&target, id).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return target, message, false, nil
	}
	if err != nil {
		return target, message, false, err
	}
	if !target.Enabled || target.Channel != model.OfficePushChannelFeishu || !validOfficeReceiveIDType(target.ReceiveIDType) || strings.TrimSpace(target.ReceiveID) == "" {
		return target, message, false, nil
	}
	err = tx.Select("id", "name", "source_type", "content", "enabled").
		Where("id = ? AND enabled AND source_type = ?", target.MessageID, model.OfficeMessageSourceEdited).Take(&message).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return target, message, false, nil
	}
	if err != nil {
		return target, message, false, err
	}
	if message.SourceType != model.OfficeMessageSourceEdited || strings.TrimSpace(message.Content) == "" || s.preparePersistedOfficePushTarget(&target, message) != nil {
		return target, message, false, nil
	}
	message.ParameterSchemaJSON, message.ColumnMappingJSON = "[]", "[]"
	return target, message, true, nil
}

func (s *OfficeMessageService) resolveNotice(tx *gorm.DB, device model.NoticeDevice, eventType string) (model.NoticeEvent, model.OfficePushTarget, model.OfficeMessage, error) {
	event := model.NoticeEvent{DeviceID: device.ID, DeviceName: device.Name, EventType: eventType, MatchStatus: model.NoticeUnmatched}
	var rule model.NoticeRule
	// Among two possible scopes, the positive device ID sorts ahead of global scope (0).
	err := tx.Where("enabled AND device_id IN ?", []uint{0, device.ID}).
		Where("(is_default = ? AND event_type = ?) OR (is_default = ? AND event_type = ?)", false, eventType, true, "").
		Order("is_default ASC, device_id DESC, priority ASC, id ASC").Take(&rule).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		event.ErrorCode = model.NoticeUnmatched
		return event, model.OfficePushTarget{}, model.OfficeMessage{}, nil
	}
	if err != nil {
		return event, model.OfficePushTarget{}, model.OfficeMessage{}, err
	}
	event.RuleID, event.RuleName, event.RuleVersion = rule.ID, rule.Name, rule.LockVersion
	target, message, available, err := s.noticeTarget(tx, rule.TargetID)
	if err != nil {
		return event, target, message, err
	}
	event.TargetID, event.TargetName = rule.TargetID, target.Name
	event.MatchStatus = model.NoticeMatched
	if !available {
		event.MatchStatus, event.ErrorCode = model.NoticeTargetUnavailable, model.NoticeTargetUnavailable
	}
	return event, target, message, nil
}

type NoticePreview struct {
	MatchStatus string `json:"matchStatus"`
	RuleID      uint   `json:"ruleId"`
	RuleName    string `json:"ruleName"`
	RuleVersion uint64 `json:"ruleVersion"`
	TargetID    uint   `json:"targetId"`
	TargetName  string `json:"targetName"`
	Reason      string `json:"reason"`
}

func (s *NoticeManagementService) Preview(ctx context.Context, deviceID uint, eventType string) (NoticePreview, error) {
	var preview NoticePreview
	if deviceID == 0 || !model.ValidNoticeType(eventType) {
		return preview, ErrNoticeInvalid
	}
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var device model.NoticeDevice
		if err := tx.Take(&device, deviceID).Error; err != nil {
			return err
		}
		if !device.Enabled || !device.Allows(eventType) {
			return ErrNoticeForbidden
		}
		var count int64
		if err := auth_svc.NoticeAccounts(tx).Where("users.id = ?", device.AccountID).Count(&count).Error; err != nil {
			return err
		}
		if count != 1 {
			return ErrNoticeForbidden
		}
		event, _, _, err := s.resolveNotice(tx, device, eventType)
		if err != nil {
			return err
		}
		reason := "已按设备范围、事件类型和优先级命中首条规则"
		if event.MatchStatus != model.NoticeMatched {
			reason = noticeMatchReason(event.MatchStatus)
		}
		preview = NoticePreview{MatchStatus: event.MatchStatus, RuleID: event.RuleID, RuleName: event.RuleName, RuleVersion: event.RuleVersion,
			TargetID: event.TargetID, TargetName: event.TargetName, Reason: reason}
		return nil
	})
	return preview, err
}

func noticeMatchReason(status string) string {
	switch status {
	case model.NoticeUnmatched:
		return "未找到匹配的启用规则"
	case model.NoticeTargetUnavailable:
		return "命中规则的飞书目标、固定文本或机器人已不可用，未改投其他目标"
	default:
		return ""
	}
}
