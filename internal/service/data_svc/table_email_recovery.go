package data_svc

import (
	"context"

	"gin-biz-web-api/model"
	"go.uber.org/zap"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// An expired attempt might already have reached the mail server. Only an
// operator may create its next outbox task after checking the server history.
func (s *TableEmailService) RecoverExpired(ctx context.Context) error {
	budget, err := tableEmailDeliveryBudgets()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, budget.Claim)
	defer cancel()
	d := tableEmailDiag{operation: "table_email.recover"}
	var recovered int64
	err = d.transaction(ctx, s.db, func(tx *gorm.DB) error {
		ctx, done := d.stage(ctx, "recover_expired")
		expired := tx.WithContext(ctx).Model(&model.TableEmailDelivery{}).Where("status = ? AND attempt_expires_at <= ?", "sending", s.now())
		var ids []uint
		if err := expired.Session(&gorm.Session{}).Clauses(clause.Locking{Strength: "UPDATE", Options: "SKIP LOCKED"}).Order("attempt_expires_at, id").Limit(100).Pluck("id", &ids).Error; err != nil {
			return done(err)
		}
		if len(ids) == 0 {
			return done(nil)
		}
		result := expired.Where("id IN ?", ids).Updates(map[string]any{"status": "unknown", "last_error": "发送尝试已超时，邮件可能已被接收，请核对邮件服务器记录"})
		recovered = result.RowsAffected
		return done(result.Error)
	})
	if err == nil && recovered > 0 {
		zap.L().Warn("Expired table email attempts require reconciliation", zap.Int64("deliveries", recovered))
	}
	return err
}
