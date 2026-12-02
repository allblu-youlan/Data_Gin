package data_svc

import (
	"context"
	"errors"
	"time"

	"gin-biz-web-api/model"
	"gin-biz-web-api/pkg/database"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

func (s *TableEmailService) Save(ctx context.Context, actor, id uint, input TableEmailRuleInput) (*model.TableEmailRule, error) {
	oracleTimeout, sqlTimeout, err := tableEmailScanBudgets()
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, oracleTimeout+2*sqlTimeout)
	defer cancel()
	d := tableEmailDiag{operation: "table_email.save", ruleID: id}
	var before model.TableEmailRule
	pauseOnly := false
	if id != 0 {
		loadCtx, stop := context.WithTimeout(ctx, sqlTimeout)
		loadCtx, done := d.stage(loadCtx, "load_rule")
		err := s.db.WithContext(loadCtx).First(&before, id).Error
		database.RecordResult(err)
		err = done(err)
		stop()
		if err != nil {
			return nil, err
		}
		if before.LockVersion != input.LockVersion {
			return nil, ErrTableEmailConflict
		}
		paused := tableEmailInput(before)
		paused.Enabled = false
		pauseOnly = !input.Enabled && input == paused
	}
	var baseline string
	if !pauseOnly {
		var err error
		input, baseline, err = s.prepareRule(ctx, &d, before, input, oracleTimeout)
		if err != nil {
			return nil, err
		}
	}

	ctx, stop := context.WithTimeout(ctx, sqlTimeout)
	defer stop()
	var current model.TableEmailRule
	err = d.transaction(ctx, s.db, func(tx *gorm.DB) error {
		if id != 0 {
			lockCtx, done := d.stage(ctx, "validate_snapshot")
			err := tx.WithContext(lockCtx).Clauses(clause.Locking{Strength: "UPDATE"}).First(&current, id).Error
			if errors.Is(err, gorm.ErrRecordNotFound) {
				err = ErrTableEmailConflict
			}
			if err == nil && current.LockVersion != input.LockVersion {
				err = ErrTableEmailConflict
			}
			if stageErr := done(err); stageErr != nil {
				if errors.Is(err, ErrTableEmailConflict) {
					return ErrTableEmailConflict
				}
				return stageErr
			}
		}
		current.Name = input.Name
		current.DatasourceID = input.DatasourceID
		current.Owner = input.Owner
		current.TableNameValue = input.TableName
		current.CursorColumn = input.CursorColumn
		current.RecipientsTemplate = input.RecipientsTemplate
		current.SubjectTemplate = input.SubjectTemplate
		current.BodyTemplate = input.BodyTemplate
		current.Enabled = input.Enabled
		current.PollIntervalSeconds = input.PollIntervalSeconds
		current.LockVersion++
		current.UpdatedBy = actor
		columns := []string{"Name", "DatasourceID", "Owner", "TableNameValue", "CursorColumn", "RecipientsTemplate", "SubjectTemplate", "BodyTemplate", "Enabled", "PollIntervalSeconds", "LockVersion", "UpdatedBy", "UpdatedAt"}
		if baseline != "" {
			current.CursorValue = baseline
			current.Generation++
			current.NextCheckAt = s.now()
			current.LastError = ""
			columns = append(columns, "CursorValue", "Generation", "NextCheckAt", "LastError")
		}
		writeCtx, done := d.stage(ctx, "persist_rule")
		if id == 0 {
			current.CreatedBy = actor
			return done(tx.WithContext(writeCtx).Create(&current).Error)
		}
		return done(tx.WithContext(writeCtx).Model(&current).Select(columns).Updates(&current).Error)
	})
	return &current, err
}

func (s *TableEmailService) prepareRule(ctx context.Context, d *tableEmailDiag, before model.TableEmailRule, input TableEmailRuleInput, oracleTimeout time.Duration) (TableEmailRuleInput, string, error) {
	queryCtx, cancel := context.WithTimeout(ctx, oracleTimeout)
	defer cancel()
	openCtx, done := d.stage(queryCtx, "oracle_open")
	conn, err := s.open(openCtx, input.DatasourceID)
	if err = done(err); err != nil {
		return input, "", err
	}
	defer conn.Close()
	readCtx, done := d.stage(queryCtx, "oracle_read")
	var baseline string
	columns, err := tableEmailColumns(readCtx, conn, input)
	if err == nil {
		input, err = normalizeTableEmailRule(input, columns)
	}
	if err == nil {
		err = validateTableEmailOracleCursor(readCtx, conn, input)
	}
	if err == nil && tableEmailNeedsBaseline(before, input) {
		// Preserve the existing subscription boundary: high water at validation time.
		baseline, err = tableEmailHighWater(readCtx, conn, input)
	}
	stageErr := done(err)
	if errors.Is(err, ErrTableEmailInvalid) {
		return input, "", err
	}
	return input, baseline, stageErr
}
