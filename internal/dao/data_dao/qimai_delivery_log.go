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

// SuccessfulQimaiAttempts looks up one page of bound attempts in one DB query.
func (dao *DeliveryLogDAO) SuccessfulQimaiAttempts(ctx context.Context, target, kind string, ids []uint) (map[uint]model.DeliveryLog, error) {
	var logs []model.DeliveryLog
	if len(ids) > 0 {
		err := dao.db.WithContext(ctx).Select("id", "clean_record_id", "business_key").
			Where("id IN ? AND source_code = ? AND destination_code = ? AND dataset_kind = ? AND status = ? AND success = ?", ids, "qimai_order", target, kind, "success", true).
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
