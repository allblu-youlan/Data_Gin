package data_svc

import (
	"context"
	"errors"
	"time"

	"gin-biz-web-api/model"
	"gin-biz-web-api/pkg/database"

	"gorm.io/gorm"
)

// MaintainNotices shares the office delivery scheduler and the configured
// Feishu retention horizon. Never issue a replacement send from maintenance.
func MaintainNotices(ctx context.Context, days int) error {
	return maintainNotices(ctx, database.DB, time.Now().UTC(), days)
}

func maintainNotices(ctx context.Context, db *gorm.DB, now time.Time, days int) error {
	if db == nil || days <= 0 {
		return errors.New("invalid notice maintenance configuration")
	}
	db = db.WithContext(ctx)
	// If the queue redelivered before the previous lease expired, its worker
	// correctly skipped the run. Close the abandoned lease once it expires.
	if err := db.Model(&model.OfficePushRun{}).
		Where("trigger_type = ? AND status = ? AND lease_expires_at <= ?", model.OfficePushTriggerDeviceEvent, model.OfficePushRunStatusRunning, now).
		Updates(unknownNoticeDelivery(now)).Error; err != nil {
		return err
	}

	// Bound each maintenance pass. Retain the identity of all in-flight sends.
	return db.Exec(`DELETE FROM notice_events
  WHERE accepted_at < ? AND (run_id IS NULL OR EXISTS (
   SELECT 1 FROM office_push_runs r WHERE r.id = notice_events.run_id
    AND r.status IN (?, ?, ?)
  )) ORDER BY accepted_at, id LIMIT 1000`, now.AddDate(0, 0, -days),
		model.OfficePushRunStatusSucceeded, model.OfficePushRunStatusFailed, model.OfficePushRunStatusUnknown).Error
}
