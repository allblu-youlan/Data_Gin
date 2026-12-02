package data_svc

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"unicode/utf8"

	"gin-biz-web-api/internal/dao/data_dao"
	"gin-biz-web-api/model"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

func (s *TableEmailService) Retry(ctx context.Context, id uint) error {
	return s.requeueDelivery(ctx, id, 0, nil, "")
}

func (s *TableEmailService) ResendUnknown(ctx context.Context, actor, id uint, expectedVersion uint64, reason string) error {
	reason = strings.TrimSpace(reason)
	if actor == 0 || reason == "" || utf8.RuneCountInString(reason) > 500 {
		return tableEmailInvalid("人工重发需要登录并填写 1–500 字的核对原因")
	}
	return s.requeueDelivery(ctx, id, actor, &expectedVersion, reason)
}

func (s *TableEmailService) requeueDelivery(ctx context.Context, id, actor uint, expectedVersion *uint64, reason string) error {
	budget, err := tableEmailDeliveryBudgets()
	if err != nil {
		return err
	}
	d := tableEmailDiag{operation: "table_email.requeue", deliveryID: id}
	readCtx, stop := context.WithTimeout(ctx, budget.Claim)
	defer stop()
	var delivery model.TableEmailDelivery
	var rule model.TableEmailRule
	readCtx, done := d.stage(readCtx, "load_delivery")
	if err := done(s.db.WithContext(readCtx).First(&delivery, id).Error); err != nil {
		return err
	}
	d.ruleID, d.retryVersion = delivery.RuleID, delivery.RetryVersion
	if expectedVersion == nil && delivery.Status != "failed" {
		return tableEmailInvalid("只能重试失败的发送记录")
	}
	if expectedVersion != nil && (delivery.Status != "unknown" || *expectedVersion != delivery.RetryVersion) {
		return ErrTableEmailConflict
	}
	readCtx, done = d.stage(readCtx, "load_rule")
	if err := done(s.db.WithContext(readCtx).First(&rule, delivery.RuleID).Error); err != nil {
		return err
	}
	stop()
	if !rule.Enabled || rule.Generation != delivery.Generation {
		return tableEmailInvalid("请先启用原提醒规则；已更换监听起点的记录不能重试")
	}

	updates := map[string]any{"status": "queued", "retry_version": delivery.RetryVersion + 1, "last_error": "", "attempt_token": nil, "attempt_started_at": nil, "attempt_expires_at": nil}
	if delivery.Status == "failed" && string(delivery.RecipientsJSON) == "[]" {
		var row map[string]any
		decoder := json.NewDecoder(strings.NewReader(string(delivery.SnapshotJSON)))
		decoder.UseNumber()
		if err := decoder.Decode(&row); err != nil {
			return tableEmailInvalid("触发记录快照无法读取")
		}
		prepared, err := newTableEmailDelivery(rule, row)
		if err != nil {
			return err
		}
		if prepared.Status != "queued" {
			return tableEmailInvalid(prepared.LastError)
		}
		updates["recipients_json"] = prepared.RecipientsJSON
		updates["subject"] = prepared.Subject
		updates["body"] = prepared.Body
	}

	txCtx, cancel := context.WithTimeout(ctx, budget.Claim)
	defer cancel()
	return d.transaction(txCtx, s.db, func(tx *gorm.DB) (resultErr error) {
		writeCtx, finish := d.stage(txCtx, "requeue_delivery")
		tx = tx.WithContext(writeCtx)
		defer func() {
			safeErr := finish(resultErr)
			if resultErr != ErrTableEmailConflict {
				resultErr = safeErr
			}
		}()
		var latest model.TableEmailDelivery
		if err := tx.Select("id", "status", "retry_version").Clauses(clause.Locking{Strength: "UPDATE"}).First(&latest, id).Error; err != nil {
			return err
		}
		if latest.RetryVersion != delivery.RetryVersion || latest.Status != delivery.Status {
			return ErrTableEmailConflict
		}
		var current model.TableEmailRule
		if err := tx.Select("id", "lock_version", "generation", "enabled").Clauses(clause.Locking{Strength: "SHARE"}).First(&current, rule.ID).Error; err != nil {
			return err
		}
		if !current.Enabled || current.Generation != rule.Generation || current.LockVersion != rule.LockVersion {
			return ErrTableEmailConflict
		}
		if err := tx.Model(&latest).Updates(updates).Error; err != nil {
			return err
		}
		delivery.RetryVersion++
		outbox, err := tableEmailOutbox(delivery, s.now())
		if err != nil {
			return err
		}
		if err = data_dao.NewAsyncJobOutboxDAO(tx).Create(writeCtx, &outbox); err != nil {
			return err
		}
		if expectedVersion == nil {
			return nil
		}
		return tx.Create(&model.AuthAudit{ActorUserID: actor, Action: "table_email.resend_unknown", TargetType: "table_email_delivery", TargetID: id, Reason: reason, AfterJSON: model.JSONText(fmt.Sprintf(`{"retry_version":%d}`, delivery.RetryVersion))}).Error
	})
}
