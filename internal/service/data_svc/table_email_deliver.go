package data_svc

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/textproto"
	"time"

	"gin-biz-web-api/job"
	"gin-biz-web-api/model"
	"gin-biz-web-api/pkg/database"
	"gin-biz-web-api/pkg/email"

	"github.com/google/uuid"
	"github.com/hibiken/asynq"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type tableEmailAttempt struct {
	row        model.TableEmailDelivery
	recipients []string
}

func (s *TableEmailService) Deliver(ctx context.Context, payload job.TableEmailDeliveryPayload, retryAllowed bool) error {
	b, err := tableEmailDeliveryBudgets()
	if err != nil {
		return err
	}
	d := tableEmailDiag{operation: "table_email.deliver", deliveryID: payload.DeliveryID, retryVersion: payload.RetryVersion}
	attempt, err := s.claimEmail(ctx, &d, b)
	if err != nil || attempt == nil {
		return err
	}
	expiresAt := *attempt.row.AttemptExpiresAt
	if !s.now().Before(expiresAt) {
		return fmt.Errorf("%w: table email claim expired before SMTP", asynq.SkipRetry)
	}
	sendDeadline := time.Now().Add(b.SMTP)
	if expiresAt.Before(sendDeadline) {
		sendDeadline = expiresAt
	}
	sendCtx, cancel := context.WithDeadline(ctx, sendDeadline)
	sendCtx, done := d.stage(sendCtx, "smtp_connect")
	sendCtx = email.WithSMTPConnected(sendCtx, func() {
		done(nil)
		_, done = d.stage(sendCtx, "smtp_send")
	})
	err = sendCtx.Err()
	if err == nil {
		err = s.send(sendCtx, attempt.recipients, attempt.row.Subject, tableEmailHTML(attempt.row.Body))
	}
	done(err)
	cancel()
	status, detail, sendErr := tableEmailOutcome(err, retryAllowed)
	confirmCtx, stop := context.WithTimeout(context.WithoutCancel(ctx), b.Confirm)
	defer stop()
	if err := s.confirmEmail(confirmCtx, &d, attempt.row.AttemptToken, status, detail); err != nil {
		if status == "sent" {
			return fmt.Errorf("table email: SMTP accepted delivery_id=%d retry_version=%d; database confirmation pending: %w", d.deliveryID, d.retryVersion, err)
		}
		return errors.Join(sendErr, err)
	}
	return sendErr
}

func (s *TableEmailService) claimEmail(ctx context.Context, d *tableEmailDiag, b deliveryBudgets) (*tableEmailAttempt, error) {
	claimCtx, cancel := context.WithTimeout(ctx, b.Claim)
	defer cancel()
	var attempt *tableEmailAttempt
	err := d.transaction(claimCtx, s.db, func(tx *gorm.DB) error {
		stageCtx, done := d.stage(claimCtx, "claim_delivery")
		var err error
		attempt, err = s.lockAndClaimEmail(tx.WithContext(stageCtx), d, b.Lease)
		return done(err)
	})
	if err == nil || attempt == nil {
		return attempt, err
	}
	// The UPDATE succeeded inside the callback, but COMMIT was not acknowledged.
	// Only a fresh read of our specific sending token authorizes SMTP.
	proofCtx, stop := context.WithTimeout(ctx, b.Claim)
	defer stop()
	proofCtx, done := d.stage(proofCtx, "verify_claim")
	var count int64
	verifyErr := tableEmailAttemptQuery(s.db.WithContext(proofCtx), d, attempt.row.AttemptToken).
		Where("status = ? AND attempt_expires_at > ?", "sending", s.now()).Count(&count).Error
	database.RecordResult(verifyErr)
	if verifyErr = done(verifyErr); verifyErr != nil || count != 1 {
		return nil, errors.Join(err, verifyErr)
	}
	return attempt, nil
}

func (s *TableEmailService) lockAndClaimEmail(tx *gorm.DB, d *tableEmailDiag, lease time.Duration) (*tableEmailAttempt, error) {
	var row model.TableEmailDelivery
	err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&row, d.deliveryID).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	d.ruleID = row.RuleID
	if row.RetryVersion != d.retryVersion || (row.Status != "queued" && row.Status != "retrying") {
		return nil, nil
	}
	var rule model.TableEmailRule
	err = tx.Clauses(clause.Locking{Strength: "SHARE"}).First(&rule, row.RuleID).Error
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, err
	}
	if errors.Is(err, gorm.ErrRecordNotFound) || !rule.Enabled || rule.Generation != row.Generation {
		row.Status, row.LastError = "cancelled", "提醒已暂停、删除或更换监听起点"
	} else {
		cancelTableEmailFeedback(rule.TableNameValue, &row)
	}
	if row.Status == "cancelled" {
		return nil, tx.Model(&row).Updates(map[string]any{"status": row.Status, "last_error": row.LastError}).Error
	}
	var recipients []string
	if err := json.Unmarshal([]byte(row.RecipientsJSON), &recipients); err != nil {
		return nil, err
	}
	now := s.now()
	row.AttemptToken = uuid.NewString()
	expiresAt := now.Add(lease)
	row.AttemptExpiresAt = &expiresAt
	result := tx.Model(&row).Updates(map[string]any{
		"status": "sending", "attempt_token": row.AttemptToken, "attempt_started_at": now,
		"attempt_expires_at": expiresAt, "attempts": row.Attempts + 1, "last_error": "",
	})
	if result.Error != nil {
		return nil, result.Error
	}
	if result.RowsAffected != 1 {
		return nil, errors.New("table email: claim did not update one delivery")
	}
	return &tableEmailAttempt{row: row, recipients: recipients}, nil
}

func tableEmailAttemptQuery(db *gorm.DB, d *tableEmailDiag, token string) *gorm.DB {
	return db.Model(&model.TableEmailDelivery{}).Where("id = ? AND retry_version = ? AND attempt_token = ?", d.deliveryID, d.retryVersion, token)
}

func tableEmailOutcome(err error, retryAllowed bool) (status, detail string, taskErr error) {
	if err == nil {
		return "sent", "", nil
	}
	var smtpErr *email.SMTPError
	if errors.As(err, &smtpErr) && smtpErr.Unknown {
		const uncertain = "邮件可能已被服务器接受，发送结果待核对"
		return "unknown", uncertain, fmt.Errorf("%w: table email: SMTP outcome unknown: %s", asynq.SkipRetry, uncertain)
	}
	detail, permanent := tableEmailSMTPFailure(err)
	var reply *textproto.Error
	if smtpErr != nil && errors.As(err, &reply) && reply.Code >= 500 && reply.Code < 600 {
		permanent = true
	}
	taskErr = fmt.Errorf("table email: SMTP delivery failed: %s", detail)
	if permanent {
		return "failed", detail, fmt.Errorf("%w: %v", asynq.SkipRetry, taskErr)
	}
	if retryAllowed {
		return "retrying", detail, taskErr
	}
	return "failed", detail, taskErr
}

// A lost acknowledgment can leave the first update already committed. A
// repeated update must match the exact sending attempt, or prove its outcome
// via a read. No confirmation path calls back into SMTP.
func (s *TableEmailService) confirmEmail(ctx context.Context, d *tableEmailDiag, token, status, detail string) error {
	ctx, done := d.stage(ctx, "confirm_delivery")
	values := map[string]any{"status": status, "last_error": detail}
	if status == "sent" {
		values["sent_at"] = s.now()
	}
	for attempt := 0; ; attempt++ {
		query := tableEmailAttemptQuery(s.db.WithContext(ctx), d, token)
		result := query.Where("status = ?", "sending").Updates(values)
		err := result.Error
		database.RecordResult(err)
		if err == nil && result.RowsAffected == 1 {
			return done(nil)
		}
		if err == nil {
			var count int64
			err = tableEmailAttemptQuery(s.db.WithContext(ctx), d, token).Where("status = ?", status).Count(&count).Error
			database.RecordResult(err)
			if err == nil && count == 1 {
				return done(nil)
			}
			if err == nil {
				err = fmt.Errorf("%w: table email attempt no longer current", asynq.SkipRetry)
				return done(err)
			}
		}
		if attempt >= 2 {
			return done(err)
		}
		select {
		case <-ctx.Done():
			return done(errors.Join(err, ctx.Err()))
		case <-time.After(time.Duration(attempt+1) * 100 * time.Millisecond):
		}
	}
}
