package data_svc

import (
	"context"
	"errors"
	"fmt"
	"net/textproto"
	"time"

	"gin-biz-web-api/pkg/database"
	"gin-biz-web-api/pkg/email"
	"gin-biz-web-api/pkg/logger"
	"github.com/hibiken/asynq"
	"go.uber.org/zap"
	"gorm.io/gorm"
)

type tableEmailDiag struct {
	operation          string
	ruleID, deliveryID uint
	retryVersion       uint64
}

type tableEmailStageError struct {
	description string
	cause       error
}

func (e *tableEmailStageError) Error() string { return e.description }
func (e *tableEmailStageError) Unwrap() error { return e.cause }

// The process-wide pool delta covers the stage's time window, including other
// concurrent tasks. Instance IDs change on restart, so windows never span boots.
func (d *tableEmailDiag) stage(ctx context.Context, stage string) (context.Context, func(error) error) {
	start := time.Now()
	before, hadPool := database.ConnectionStats()
	return logger.WithDatabaseStage(ctx), func(err error) error {
		level := zap.DebugLevel
		if err != nil {
			level = zap.WarnLevel
		}
		class := database.FailureClass(err)
		elapsed := time.Since(start)
		var smtpErr *email.SMTPError
		if (stage == "smtp_connect" || stage == "smtp_send") && errors.As(err, &smtpErr) {
			stage = smtpErr.Stage
			elapsed = smtpErr.Elapsed
			var reply *textproto.Error
			if errors.As(err, &reply) {
				class = fmt.Sprintf("smtp_%d", reply.Code)
			}
		}
		entry := zap.L().Check(level, "Table email stage")
		if entry != nil {
			taskID, _ := asynq.GetTaskID(ctx)
			fields := []zap.Field{
				zap.String("operation", d.operation), zap.String("stage", stage), zap.String("task_id", taskID),
				zap.Uint("rule_id", d.ruleID), zap.String("instance", database.InstanceID()),
				zap.Int64("elapsed_ms", elapsed.Milliseconds()), zap.String("error_class", class),
				zap.Bool("cancelled", errors.Is(ctx.Err(), context.Canceled)),
				zap.Bool("deadline_exceeded", errors.Is(ctx.Err(), context.DeadlineExceeded)),
			}
			if d.deliveryID != 0 {
				fields = append(fields, zap.Uint("delivery_id", d.deliveryID), zap.Uint64("retry_version", d.retryVersion))
			}
			if deadline, ok := ctx.Deadline(); ok {
				fields = append(fields, zap.Int64("remaining_ms", max(0, time.Until(deadline).Milliseconds())))
			}
			if after, ok := database.ConnectionStats(); ok && err != nil {
				fields = append(fields, zap.Int("db_max_open", after.MaxOpenConnections),
					zap.Int("db_open", after.OpenConnections), zap.Int("db_in_use", after.InUse), zap.Int("db_idle", after.Idle))
				if hadPool {
					fields = append(fields, zap.Int64("db_wait_count_delta", after.WaitCount-before.WaitCount),
						zap.Duration("db_wait_duration_delta", after.WaitDuration-before.WaitDuration),
						zap.Int64("db_idle_closed_delta", after.MaxIdleClosed-before.MaxIdleClosed),
						zap.Int64("db_idle_time_closed_delta", after.MaxIdleTimeClosed-before.MaxIdleTimeClosed),
						zap.Int64("db_lifetime_closed_delta", after.MaxLifetimeClosed-before.MaxLifetimeClosed))
				}
			}
			entry.Write(fields...)
		}
		if err == nil {
			return nil
		}
		return &tableEmailStageError{
			description: fmt.Sprintf("%s phase=%s rule_id=%d: %s", d.operation, stage, d.ruleID, class),
			cause:       err,
		}
	}
}

func (d *tableEmailDiag) transaction(ctx context.Context, db *gorm.DB, body func(*gorm.DB) error) error {
	ctx, finishBegin := d.stage(ctx, "begin")
	finish := finishBegin
	err := database.TransactionWithBeginRetry(db.WithContext(ctx), func(tx *gorm.DB) error {
		finishBegin(nil)
		finish = nil
		if err := body(tx); err != nil {
			return err
		}
		_, finish = d.stage(ctx, "commit")
		return nil
	})
	if finish != nil {
		return finish(err)
	}
	return err
}
