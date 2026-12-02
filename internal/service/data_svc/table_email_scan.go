package data_svc

import (
	"context"
	"errors"
	"fmt"
	"time"

	"gin-biz-web-api/internal/dao/data_dao"
	"gin-biz-web-api/model"
	"gin-biz-web-api/pkg/database"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// Scan reads at most one batch per due rule. Workers may prepare the same
// interval concurrently, but only one can commit a still-current snapshot.
func (s *TableEmailService) Scan(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	oracleTimeout, sqlTimeout, err := tableEmailScanBudgets()
	if err != nil {
		return err
	}
	d := tableEmailDiag{operation: "table_email.scan"}
	var rules []model.TableEmailRule
	loadCtx, cancel := context.WithTimeout(ctx, sqlTimeout)
	loadCtx, done := d.stage(loadCtx, "load_rule")
	err = s.db.WithContext(loadCtx).Where("enabled = ? AND next_check_at <= ?", true, s.now()).Order("next_check_at ASC, id ASC").Limit(100).Find(&rules).Error
	database.RecordResult(err)
	err = done(err)
	cancel()
	if err != nil {
		return err
	}
	for _, r := range rules {
		if err := ctx.Err(); err != nil {
			return err
		}
		if deadline, ok := ctx.Deadline(); ok && time.Until(deadline) < oracleTimeout+sqlTimeout {
			return nil
		}
		d.ruleID = r.ID
		if err := s.scanSnapshot(ctx, &d, r, oracleTimeout, sqlTimeout); err != nil {
			return err
		}
	}
	return nil
}

func (s *TableEmailService) readScanRows(ctx context.Context, d *tableEmailDiag, r model.TableEmailRule, oracleTimeout time.Duration) ([]map[string]any, error) {
	queryCtx, cancel := context.WithTimeout(ctx, oracleTimeout)
	defer cancel()
	openCtx, done := d.stage(queryCtx, "oracle_open")
	conn, err := s.open(openCtx, r.DatasourceID)
	if err = done(err); err != nil {
		return nil, err
	}
	defer conn.Close()
	readCtx, done := d.stage(queryCtx, "oracle_read")
	rows, err := tableEmailReadRows(readCtx, conn, tableEmailInput(r), r.CursorValue)
	return rows, done(err)
}

func (s *TableEmailService) scanSnapshot(ctx context.Context, d *tableEmailDiag, r model.TableEmailRule, oracleTimeout, sqlTimeout time.Duration) error {
	rows, readErr := s.readScanRows(ctx, d, r, oracleTimeout)
	if err := ctx.Err(); err != nil {
		return err
	}
	var deliveries []model.TableEmailDelivery
	lastError := ""
	if readErr != nil {
		lastError = readErr.Error() // stage errors expose only a safe classification.
		ctx = context.WithoutCancel(ctx)
	} else {
		_, done := d.stage(ctx, "prepare_delivery")
		for _, row := range rows {
			if err := ctx.Err(); err != nil {
				return done(err)
			}
			delivery, err := newTableEmailDelivery(r, row)
			if err != nil {
				return done(err)
			}
			deliveries = append(deliveries, delivery)
		}
		done(nil)
	}
	ctx, cancel := context.WithTimeout(ctx, sqlTimeout)
	defer cancel()
	err := d.transaction(ctx, s.db, func(tx *gorm.DB) error {
		lockCtx, done := d.stage(ctx, "validate_snapshot")
		var latest model.TableEmailRule
		err := tx.WithContext(lockCtx).Clauses(clause.Locking{Strength: "UPDATE"}).First(&latest, r.ID).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return done(nil)
		}
		if err = done(err); err != nil {
			return err
		}
		if !latest.Enabled || latest.LockVersion != r.LockVersion || latest.Generation != r.Generation || latest.CursorValue != r.CursorValue || !latest.NextCheckAt.Equal(r.NextCheckAt) {
			return nil
		}
		persistCtx, done := d.stage(ctx, "persist_delivery_outbox_cursor")
		return done(s.persistScan(tx.WithContext(persistCtx), latest, deliveries, lastError))
	})
	if err != nil {
		return errors.Join(readErr, err)
	}
	return nil
}

func (s *TableEmailService) persistScan(tx *gorm.DB, rule model.TableEmailRule, deliveries []model.TableEmailDelivery, lastError string) error {
	outboxDAO := data_dao.NewAsyncJobOutboxDAO(tx)
	for _, delivery := range deliveries {
		if err := tx.Create(&delivery).Error; err != nil {
			return fmt.Errorf("create delivery snapshot: %w", err)
		}
		if delivery.Status == "queued" {
			outbox, err := tableEmailOutbox(delivery, s.now())
			if err != nil {
				return err
			}
			if err := outboxDAO.Create(tx.Statement.Context, &outbox); err != nil {
				return fmt.Errorf("create delivery outbox: %w", err)
			}
		}
		rule.CursorValue = delivery.SourceValue
	}
	now := s.now()
	return tx.Model(&rule).Updates(map[string]any{"cursor_value": rule.CursorValue, "last_error": lastError, "last_checked_at": now, "next_check_at": now.Add(time.Duration(rule.PollIntervalSeconds) * time.Second)}).Error
}
