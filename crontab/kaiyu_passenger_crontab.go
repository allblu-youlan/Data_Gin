package crontab

import (
	"context"
	"sync/atomic"
	"time"

	"gin-biz-web-api/internal/service/data_svc"
	"gin-biz-web-api/pkg/logger"
	"gin-biz-web-api/pkg/providerhttp"

	"go.uber.org/zap"
)

type KaiyuPassengerCrontab struct{}

var kaiyuPassengerRunning atomic.Bool

func (j KaiyuPassengerCrontab) Run() { j.RunContext(context.Background()) }
func (KaiyuPassengerCrontab) RunContext(ctx context.Context) {
	if ctx == nil || ctx.Err() != nil || !kaiyuPassengerRunning.CompareAndSwap(false, true) {
		return
	}
	defer kaiyuPassengerRunning.Store(false)
	ctx, cancel := context.WithTimeout(ctx, 20*time.Minute)
	defer cancel()
	end := data_svc.KaiyuPreviousHour(time.Now()).Add(time.Hour)
	missing, result, err := data_svc.RunKaiyuPassengerGapCheck(ctx, end.Add(-48*time.Hour), end, true)
	logKaiyuPassengerGapCheck(end, missing, result, err)
}

func logKaiyuPassengerGapCheck(end time.Time, missing *data_svc.KaiyuPassengerMissingResult, result *data_svc.KaiyuPassengerBackfillResult, err error) {
	// Explicit strings also retain the time zone in the error-email JSON encoder.
	fields := []zap.Field{
		zap.String("start_hour", end.Add(-48*time.Hour).Format(time.RFC3339)),
		zap.String("end_hour", end.Format(time.RFC3339)),
	}
	if missing != nil {
		fields = append(fields, zap.Int("missing_hours", missing.MissingHours), zap.Int("unbound", missing.UnboundMalls))
	}
	if result != nil {
		fields = append(fields,
			zap.Int("saved_hours", result.SavedHours),
			zap.Int("source_missing_hours", result.SourceMissingHours),
			zap.Int("failed_hours", result.FailedHours),
			zap.Int("failed_days", result.FailedDays),
			zap.Int("scanned_days", result.ScannedDays),
			zap.Int("remaining_hours", result.RemainingHours),
			zap.Int("unprocessed_hours", max(0, result.RemainingHours-result.SourceMissingHours-result.FailedHours)),
		)
		if len(result.FailureSamples) > 0 {
			fields = append(fields,
				zap.Any("failure_samples", result.FailureSamples),
				zap.Int("failure_samples_omitted", max(0, result.FailedDays-len(result.FailureSamples))),
			)
		}
		if result.NextCursor != "" {
			fields = append(fields, zap.String("next_cursor", result.NextCursor))
		}
	}
	if err != nil {
		logger.Error("开域小时客流查缺补拉未全部完成", append(fields, zap.String("error", providerhttp.RedactText(err.Error())))...)
		return
	}
	if result != nil && result.SourceMissingHours > 0 {
		logger.Info("开域最近48小时客流扫描完成，来源响应仍有未匹配小时", fields...)
		return
	}
	logger.Info("开域最近48小时客流查缺补拉完成", fields...)
}
