package crontab

import (
	"errors"
	"strings"
	"testing"
	"time"

	"gin-biz-web-api/internal/service/data_svc"
	"gin-biz-web-api/pkg/logger"

	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
	"go.uber.org/zap/zaptest/observer"
)

func TestKaiyuGapCheckLogsFailureCountsAndReadableWindow(t *testing.T) {
	core, logs := observer.New(zap.DebugLevel)
	previous := logger.Logger
	logger.Logger = zap.New(core)
	t.Cleanup(func() { logger.Logger = previous })
	end := time.Date(2026, 12, 25, 1, 0, 0, 0, time.FixedZone("Asia/Shanghai", 8*3600))
	missing := &data_svc.KaiyuPassengerMissingResult{MissingHours: 312, UnboundMalls: 8}
	result := &data_svc.KaiyuPassengerBackfillResult{FailedHours: 1, FailedDays: 1, SourceMissingHours: 311, RemainingHours: 312}
	result.FailureSamples = []data_svc.KaiyuPassengerBackfillFailure{{Phase: "provider", MallID: 7, Date: "2026-12-24", Hour: "2026-12-24T00:00:00+08:00", Error: "http status 502"}}
	logKaiyuPassengerGapCheck(end, missing, result, errors.New("provider failure token=secret"))
	entries := logs.All()
	if len(entries) != 1 || entries[0].Level != zap.ErrorLevel {
		t.Fatalf("logs=%+v", entries)
	}
	fields := entries[0].ContextMap()
	for key, want := range map[string]any{
		"start_hour": "2026-12-23T01:00:00+08:00", "end_hour": "2026-12-25T01:00:00+08:00",
		"missing_hours": int64(312), "source_missing_hours": int64(311), "failed_hours": int64(1),
		"remaining_hours": int64(312), "unprocessed_hours": int64(0), "unbound": int64(8),
	} {
		if fields[key] != want {
			t.Errorf("%s=%v, want %v", key, fields[key], want)
		}
	}
	if strings.Contains(fields["error"].(string), "secret") {
		t.Fatalf("credential leaked: %v", fields)
	}
	samples, ok := fields["failure_samples"].([]data_svc.KaiyuPassengerBackfillFailure)
	if !ok || len(samples) != 1 || samples[0] != result.FailureSamples[0] || fields["failure_samples_omitted"] != int64(0) {
		t.Fatalf("failure samples missing from alert: %v", fields)
	}
}

func TestKaiyuGapCheckLogsRemainingGapsWithoutCallingThemFailures(t *testing.T) {
	for _, test := range []struct {
		name        string
		result      *data_svc.KaiyuPassengerBackfillResult
		err         error
		level       zapcore.Level
		message     string
		unprocessed int64
	}{
		{name: "complete", result: &data_svc.KaiyuPassengerBackfillResult{}, level: zap.InfoLevel, message: "补拉完成"},
		{name: "source gaps", result: &data_svc.KaiyuPassengerBackfillResult{SourceMissingHours: 311, RemainingHours: 311}, level: zap.InfoLevel, message: "扫描完成，来源响应仍有未匹配小时"},
		{name: "interrupted scan", result: &data_svc.KaiyuPassengerBackfillResult{SourceMissingHours: 2, FailedHours: 1, RemainingHours: 7, NextCursor: "2026-12-24:7"}, err: errors.New("scan unfinished"), level: zap.ErrorLevel, message: "未全部完成", unprocessed: 4},
		{name: "setup failure", err: errors.New("Oracle unavailable"), level: zap.ErrorLevel, message: "未全部完成"},
	} {
		t.Run(test.name, func(t *testing.T) {
			core, logs := observer.New(zap.DebugLevel)
			previous := logger.Logger
			logger.Logger = zap.New(core)
			t.Cleanup(func() { logger.Logger = previous })
			logKaiyuPassengerGapCheck(time.Now(), nil, test.result, test.err)
			entries := logs.All()
			if len(entries) != 1 || entries[0].Level != test.level || !strings.Contains(entries[0].Message, test.message) {
				t.Fatalf("logs=%+v", entries)
			}
			if test.result != nil && entries[0].ContextMap()["unprocessed_hours"] != test.unprocessed {
				t.Fatalf("incorrect unprocessed count: %v", entries[0].ContextMap())
			}
		})
	}
}
