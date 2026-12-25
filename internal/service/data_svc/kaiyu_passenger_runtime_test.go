package data_svc

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"gin-biz-web-api/model"
	"gin-biz-web-api/pkg/kaiyu"
)

func TestKaiyuGapCheckCompletionPreservesFailureDiagnosis(t *testing.T) {
	day := time.Date(2026, 12, 24, 0, 0, 0, 0, kaiyuLocation)
	for _, phase := range []string{"provider", "store"} {
		t.Run(phase, func(t *testing.T) {
			groups := []kaiyuMissingDay{
				{mall: KaiyuPassengerMallOption{MallID: 7, ShopID: "failed"}, day: day, hours: []time.Time{day}},
				{mall: KaiyuPassengerMallOption{MallID: 8, ShopID: "empty"}, day: day, hours: []time.Time{day}},
			}
			client := kaiyuBackfillClientFunc(func(_ context.Context, shop string, _ time.Time) ([]kaiyu.HourlyPassenger, error) {
				if shop == "empty" {
					return nil, nil
				}
				if phase == "provider" {
					return nil, errors.New("kaiyu: http status 502 token=provider-secret")
				}
				return []kaiyu.HourlyPassenger{{ShopID: shop, Dateline: "2026-12-24 00:00"}}, nil
			})
			writer := kaiyuBackfillWriterFunc(func(context.Context, model.KaiyuPassengerHourly) error {
				return errors.New("ORA-01950: no privileges password=oracle-secret")
			})
			result, err := fillKaiyuMissingDays(t.Context(), groups, 2, "", len(groups), client, writer)
			if err != nil {
				t.Fatal(err)
			}
			err = kaiyuPassengerBackfillCompletionError(result)
			if err == nil {
				t.Fatal("failed hour was reported as completed")
			}
			message := err.Error()
			for _, want := range []string{"失败 1 小时", "来源响应未匹配 1 小时", "仍缺 2 小时", "phase=" + phase, "mall_id=7", "2026-12-24T00:00:00+08:00"} {
				if !strings.Contains(message, want) {
					t.Errorf("diagnostic %q missing from %q", want, message)
				}
			}
			cause := "http status 502"
			if phase == "store" {
				cause = "ORA-01950"
			}
			if !strings.Contains(message, cause) || strings.Contains(message, "provider-secret") || strings.Contains(message, "oracle-secret") {
				t.Errorf("cause missing or not redacted: %s", message)
			}
		})
	}
}

func TestKaiyuGapCheckCompletionDistinguishesSourceGapsAndUnprocessedWork(t *testing.T) {
	if err := kaiyuPassengerBackfillCompletionError(&KaiyuPassengerBackfillResult{SourceMissingHours: 311, RemainingHours: 311}); err != nil {
		t.Fatalf("source gaps alone are not execution failures: %v", err)
	}
	if err := kaiyuPassengerBackfillCompletionError(&KaiyuPassengerBackfillResult{NextCursor: "2026-12-24:7", RemainingHours: 4}); err == nil {
		t.Fatal("unfinished scan reported as completed")
	}
}
