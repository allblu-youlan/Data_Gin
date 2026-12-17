package data_dao

import (
	"context"
	"errors"
	"time"

	"gin-biz-web-api/model"
)

// FinishQimaiAttempt records the mall's answer before the Oracle acknowledgement.
// Only the worker which reserved this attempt may transition it out of sending.
func (dao *DeliveryLogDAO) FinishQimaiAttempt(ctx context.Context, attempt *model.DeliveryLog) error {
	now := time.Now()
	result := dao.db.WithContext(ctx).Model(&model.DeliveryLog{}).
		Where("id = ? AND status = ?", attempt.ID, "sending").
		Updates(map[string]any{
			"status": attempt.Status, "success": attempt.Success, "error_message": attempt.ErrorMessage,
			"request_body": attempt.RequestBody, "response_body": attempt.ResponseBody, "http_status": attempt.HTTPStatus,
			"finished_at": model.TimeNormal{Time: now}, "sent_at": model.TimeNormal{Time: now}, "updated_at": now.Unix(),
		})
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected != 1 {
		return errors.New("qimai delivery log is no longer sending")
	}
	return nil
}

// QimaiBoundAttempts includes every existing bound ID, even when its source or
// target differs. Such a log must never be mistaken for a deleted attempt.
func (dao *DeliveryLogDAO) QimaiBoundAttempts(ctx context.Context, ids []uint) (map[uint]model.DeliveryLog, error) {
	var logs []model.DeliveryLog
	if len(ids) > 0 {
		err := dao.db.WithContext(ctx).Select("id", "clean_record_id", "business_key", "source_code", "destination_code", "dataset_kind", "status", "success").
			Where("id IN ?", ids).
			Find(&logs).Error
		if err != nil {
			return nil, err
		}
	}
	result := make(map[uint]model.DeliveryLog, len(logs))
	for _, item := range logs {
		result[item.ID] = item
	}
	return result, nil
}
