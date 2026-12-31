package data_svc

import (
	"context"
	"errors"
	"strings"

	"gin-biz-web-api/internal/service/auth_svc"
	"gin-biz-web-api/model"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// NoticeSourceID rejects non-random UUID formats. No device-provided field
// becomes a task identity or part of the message.
func NoticeSourceID(raw string) (string, error) {
	id, err := uuid.Parse(raw)
	if err != nil || id.Version() != 4 || id.Variant() != uuid.RFC4122 || !strings.EqualFold(id.String(), raw) {
		return "", ErrNoticeInvalid
	}
	return id.String(), nil
}

// AcceptNotice serializes reporting per device across instances. The first
// consistent read happens after the device lock, so a waiting retry sees the
// previous commit even at MySQL's REPEATABLE READ isolation level.
func (s *OfficeMessageService) AcceptNotice(ctx context.Context, accountID uint, eventType, sourceEventID string) (model.NoticeEvent, error) {
	var event model.NoticeEvent
	if accountID == 0 || !model.ValidNoticeType(eventType) {
		return event, ErrNoticeInvalid
	}
	var source *string
	if sourceEventID != "" {
		canonical, err := NoticeSourceID(sourceEventID)
		if err != nil {
			return event, err
		}
		source = &canonical
	}
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var device model.NoticeDevice
		err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("account_id = ?", accountID).Take(&device).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return ErrNoticeForbidden
		}
		if err != nil {
			return err
		}
		if !device.Enabled || !device.Allows(eventType) {
			return ErrNoticeForbidden
		}
		var allowed int64
		if err := auth_svc.NoticeAccounts(tx).Where("users.id = ?", accountID).Count(&allowed).Error; err != nil {
			return err
		}
		if allowed != 1 {
			return ErrNoticeForbidden
		}

		now := s.now().UTC()
		if err := tx.Model(&device).UpdateColumn("last_reported_at", now).Error; err != nil {
			return err
		}
		if source != nil {
			err := tx.Where("device_id = ? AND source_event_id = ?", device.ID, *source).Take(&event).Error
			if err == nil {
				if event.EventType != eventType {
					return ErrNoticeConflict
				}
				return nil
			}
			if !errors.Is(err, gorm.ErrRecordNotFound) {
				return err
			}
		}

		var target model.OfficePushTarget
		var message model.OfficeMessage
		event, target, message, err = s.resolveNotice(tx, device, eventType)
		if err != nil {
			return err
		}
		event.EventID, event.SourceEventID, event.AcceptedAt = uuid.NewString(), source, now
		if event.MatchStatus == model.NoticeMatched {
			snapshot, err := newOfficePushSnapshot(target, message)
			if err != nil {
				return err
			}
			run := model.OfficePushRun{RunUUID: uuid.NewString(), TargetID: target.ID, MessageID: message.ID, RequestedBy: accountID,
				Status: model.OfficePushRunStatusQueued, TriggerType: model.OfficePushTriggerDeviceEvent, ParametersJSON: "{}", SnapshotJSON: snapshot}
			if err := createOfficeRunWithOutbox(ctx, tx, &run, now); err != nil {
				return err
			}
			event.RunID = &run.ID
		}
		return tx.Create(&event).Error
	})
	if err != nil {
		return model.NoticeEvent{}, err
	}
	return event, nil
}
