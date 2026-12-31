package Trigger

import (
	"context"
	"strings"
	"testing"

	"gin-biz-web-api/model"
	"gin-biz-web-api/pkg/orderpush"
)

type fakeQimaiDeliveryLogCreator struct {
	logs []model.DeliveryLog
}

func TestWriteXianSkippedLogRecordsQimaiXianTarget(t *testing.T) {
	batch := qimaiPushBatch{
		route:  orderpush.Route{Code: orderpush.TargetQimaiXian, Name: "西岸野选"},
		policy: orderpush.SkipPolicy{Cycle: 5, Skip: 1},
	}
	log := batch.deliveryLog(model.QIMAI_ORDER_DATA{ID: 12, OrderNo: "X005"}, 5)
	if !log.Success {
		t.Fatal("skip log success = false, want true")
	}
	if log.SourceCode != "qimai_order" || log.DestinationCode != orderpush.TargetQimaiXian {
		t.Fatalf("log source/destination = %s/%s", log.SourceCode, log.DestinationCode)
	}
	if log.DestinationName != "企迈-西岸野选" {
		t.Fatalf("destination name = %s", log.DestinationName)
	}
}

func (f *fakeQimaiDeliveryLogCreator) Create(ctx context.Context, log *model.DeliveryLog) (uint, error) {
	_ = ctx
	f.logs = append(f.logs, *log)
	return uint(len(f.logs)), nil
}

func TestWriteQimaiSkippedLogRecordsPolicySkipAsSuccessfulDeliveryLog(t *testing.T) {
	batch := qimaiPushBatch{
		route:  orderpush.Route{Code: orderpush.TargetQimaiHangzhouHenglong, Name: "杭州恒隆"},
		policy: orderpush.SkipPolicy{Cycle: 5, Skip: 1},
	}
	log := batch.deliveryLog(model.QIMAI_ORDER_DATA{ID: 11, OrderNo: "Q005"}, 5)
	if !log.Success {
		t.Fatal("skip log success = false, want true")
	}
	if log.SourceCode != "qimai_order" || log.DestinationCode != orderpush.TargetQimaiHangzhouHenglong {
		t.Fatalf("log source/destination = %s/%s", log.SourceCode, log.DestinationCode)
	}
	if log.ResponseBody != "skipped_by_order_push_policy" {
		t.Fatalf("response body = %s", log.ResponseBody)
	}
	if !strings.Contains(log.ErrorMessage, "每 5 单少推 1 单") {
		t.Fatalf("error message = %s", log.ErrorMessage)
	}
}
