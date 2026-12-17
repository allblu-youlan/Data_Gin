package data_svc

import (
	"context"
	"errors"
	"testing"
	"time"

	send "gin-biz-web-api/Trigger/Send_Data"
	"gin-biz-web-api/config"
	"gin-biz-web-api/internal/qimaisync"
	"gin-biz-web-api/model"
	"gin-biz-web-api/pkg/orderpush"
)

type qimaiDeliveryFixture struct {
	rows     []qimaisync.DeliveryRow
	logs     map[uint]model.DeliveryLog
	complete map[int64]bool
	sends    []send.QimaiMallOrder
	bindings []qimaisync.DeliveryRow
	failAck  bool
}

func (f *qimaiDeliveryFixture) ListPending(_ context.Context, kind qimaisync.DeliveryKind, shop, status string, after int64, limit int) ([]qimaisync.DeliveryRow, error) {
	var rows []qimaisync.DeliveryRow
	for _, r := range f.rows {
		if r.Kind == kind && r.StoreCode == shop && r.ID > after && !f.complete[r.ID] {
			rows = append(rows, r)
			if len(rows) == limit {
				break
			}
		}
	}
	return rows, nil
}
func (f *qimaiDeliveryFixture) BindPushLog(_ context.Context, row qimaisync.DeliveryRow, id uint) (bool, error) {
	f.bindings = append(f.bindings, row)
	for i := range f.rows {
		r := &f.rows[i]
		if r.ID == row.ID && r.PushLogID == row.PushLogID {
			r.PushLogID = id
			return true, nil
		}
	}
	return false, nil
}

func TestQimaiMallDeliveryRecoversDeletedLogUsingOriginalBinding(t *testing.T) {
	f := qimaiDeliveryFixture{
		rows: []qimaisync.DeliveryRow{{ID: 8, StoreID: "store", StoreCode: "configured", Kind: qimaisync.SaleDelivery,
			BusinessNo: "D00325985056315822080", OrderNo: "D00325985056315822080", PushLogID: 55413, AmountFen: 6800, CompletedAt: time.Now()}},
		logs: map[uint]model.DeliveryLog{}, complete: map[int64]bool{},
	}
	s := qimaiMallDelivery{store: &f, logs: &f, target: config.QimaiMallTarget{Code: "kerry", ShopCode: "configured"},
		notify: func(context.Context, config.QimaiMallTarget, string) error { return nil },
		send: func(_ context.Context, _ config.QimaiMallTarget, order send.QimaiMallOrder) (*send.SalesDataResult, error) {
			f.sends = append(f.sends, order)
			return &send.SalesDataResult{Success: true}, nil
		},
	}
	var counts qimaiCounts
	if err := s.scan(t.Context(), qimaisync.SaleDelivery, "70", 100, orderpush.SkipPolicy{}, &counts); err != nil {
		t.Fatal(err)
	}
	if len(f.sends) != 1 || counts.success != 1 || !f.complete[8] || len(f.bindings) != 1 || f.bindings[0].PushLogID != 55413 {
		t.Fatalf("deleted log was not recovered through its original CAS binding: sends=%d counts=%+v completed=%v bindings=%+v", len(f.sends), counts, f.complete, f.bindings)
	}
	if f.sends[0].OrderNo != "D00325985056315822080" || f.sends[0].TransactionSerial == 0 || f.rows[0].PushLogID == 55413 || f.logs[f.rows[0].PushLogID].Status != "success" {
		t.Fatalf("new attempt lost its identity or audit: order=%+v row=%+v logs=%+v", f.sends[0], f.rows[0], f.logs)
	}
}

func TestQimaiMallDeletedLogsStillUseNormalSkipPolicy(t *testing.T) {
	f := qimaiDeliveryFixture{logs: map[uint]model.DeliveryLog{}, complete: map[int64]bool{}}
	for i, doc := range []string{"SALE-1", "SALE-2"} {
		f.rows = append(f.rows, qimaisync.DeliveryRow{ID: int64(i + 1), StoreID: "store", StoreCode: "configured", Kind: qimaisync.SaleDelivery,
			BusinessNo: doc, OrderNo: doc, PushLogID: uint(55413 + i), AmountFen: 100, CompletedAt: time.Now()})
	}
	s := qimaiMallDelivery{store: &f, logs: &f, target: config.QimaiMallTarget{Code: "kerry", ShopCode: "configured"},
		notify: func(context.Context, config.QimaiMallTarget, string) error { return nil },
		send: func(_ context.Context, _ config.QimaiMallTarget, order send.QimaiMallOrder) (*send.SalesDataResult, error) {
			f.sends = append(f.sends, order)
			return &send.SalesDataResult{Success: true}, nil
		},
	}
	var counts qimaiCounts
	if err := s.scan(t.Context(), qimaisync.SaleDelivery, "70", 1, orderpush.SkipPolicy{Cycle: 2, Skip: 1}, &counts); err != nil {
		t.Fatal(err)
	}
	if len(f.sends) != 1 || counts.success != 1 || counts.skipped != 1 || f.logs[2].Status != "skipped" || f.complete[2] {
		t.Fatalf("deleted-log recovery bypassed normal skip policy: sends=%d counts=%+v logs=%+v", len(f.sends), counts, f.logs)
	}
}

func TestQimaiMallDeliveryHoldsExistingUnknownAndMismatchedLogs(t *testing.T) {
	for _, tc := range []struct {
		name      string
		unrelated bool
	}{
		{name: "unknown"}, {name: "unrelated successful log", unrelated: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			previous := model.DeliveryLog{SourceCode: "qimai_order", DestinationCode: "kerry", DatasetKind: "sale", CleanRecordID: 8, BusinessKey: "SALE-8", Status: "unknown"}
			previous.ID = 1
			if tc.unrelated {
				previous.SourceCode, previous.DestinationCode, previous.DatasetKind, previous.Status, previous.Success = "bojun_order", "jialicheng", "retail_order", "success", true
			}
			f := qimaiDeliveryFixture{
				rows: []qimaisync.DeliveryRow{{ID: 8, StoreCode: "configured", Kind: qimaisync.SaleDelivery, BusinessNo: "SALE-8", OrderNo: "SALE-8", PushLogID: 1, CompletedAt: time.Now()}},
				logs: map[uint]model.DeliveryLog{1: previous}, complete: map[int64]bool{},
			}
			s := qimaiMallDelivery{store: &f, logs: &f, target: config.QimaiMallTarget{Code: "kerry", ShopCode: "configured"},
				notify: func(context.Context, config.QimaiMallTarget, string) error { return nil },
				send: func(context.Context, config.QimaiMallTarget, send.QimaiMallOrder) (*send.SalesDataResult, error) {
					t.Fatal("existing log was treated as deleted and resent")
					return nil, nil
				},
			}
			var counts qimaiCounts
			if err := s.scan(t.Context(), qimaisync.SaleDelivery, "70", 100, orderpush.SkipPolicy{}, &counts); err != nil {
				t.Fatal(err)
			}
			if len(f.logs) != 1 || len(f.bindings) != 0 || len(f.complete) != 0 {
				t.Fatalf("existing bound log was modified: logs=%+v bindings=%+v complete=%v", f.logs, f.bindings, f.complete)
			}
		})
	}
}
func (f *qimaiDeliveryFixture) CompletePush(_ context.Context, row qimaisync.DeliveryRow, id uint) (bool, error) {
	if f.failAck {
		f.failAck = false
		return false, errors.New("Oracle unavailable")
	}
	f.complete[row.ID] = true
	return true, nil
}
func (f *qimaiDeliveryFixture) Create(_ context.Context, l *model.DeliveryLog) (uint, error) {
	id := uint(len(f.logs) + 1)
	f.logs[id] = *l
	return id, nil
}
func (f *qimaiDeliveryFixture) FinishQimaiAttempt(_ context.Context, l *model.DeliveryLog) error {
	f.logs[l.ID] = *l
	return nil
}
func (f *qimaiDeliveryFixture) QimaiBoundAttempts(_ context.Context, ids []uint) (map[uint]model.DeliveryLog, error) {
	result := map[uint]model.DeliveryLog{}
	for _, id := range ids {
		if l, exists := f.logs[id]; exists {
			result[id] = l
		}
	}
	return result, nil
}

func TestQimaiMallDeliveryPagesAndReconcilesWithoutResending(t *testing.T) {
	now := time.Now()
	f := qimaiDeliveryFixture{complete: map[int64]bool{}, logs: map[uint]model.DeliveryLog{}, failAck: true}
	for i, doc := range []string{"A", "B", "C", "R1", "R2", "R3", "R4"} {
		r := qimaisync.DeliveryRow{ID: int64(i + 1), StoreID: "store", StoreCode: "configured", Kind: qimaisync.SaleDelivery, BusinessNo: doc, OrderNo: doc, AmountFen: 1234, CompletedAt: now}
		if i >= 3 {
			r.Kind = qimaisync.RefundDelivery
			r.OrderNo = "A"
			r.OriginalOrderNo = "A"
		}
		f.rows = append(f.rows, r)
	}
	s := qimaiMallDelivery{store: &f, logs: &f, target: config.QimaiMallTarget{Code: "another_mall", ShopCode: "configured"}, notify: func(context.Context, config.QimaiMallTarget, string) error { return nil }}
	s.send = func(_ context.Context, _ config.QimaiMallTarget, o send.QimaiMallOrder) (*send.SalesDataResult, error) {
		f.sends = append(f.sends, o)
		if o.Refund && (o.AmountFen != 1234 || o.OrderNo != "A" || o.OriginalOrderNo != "A") {
			t.Fatalf("refund mapping %+v", o)
		}
		switch o.RefundNo {
		case "R2":
			return &send.SalesDataResult{HTTPStatus: 200}, nil
		case "R3":
			return &send.SalesDataResult{}, errors.New("lost response")
		case "R4":
			return nil, errors.New("invalid input")
		default:
			return &send.SalesDataResult{Success: true, HTTPStatus: 200}, nil
		}
	}
	var counts qimaiCounts
	if err := s.scan(t.Context(), qimaisync.SaleDelivery, "70", 1, orderpush.SkipPolicy{}, &counts); err == nil {
		t.Fatal("expected first acknowledgement to fail")
	}
	policy := orderpush.SkipPolicy{Cycle: 2, Skip: 1}
	for range 2 {
		if err := s.scan(t.Context(), qimaisync.SaleDelivery, "70", 1, policy, &counts); err != nil {
			t.Fatal(err)
		}
		if err := s.scan(t.Context(), qimaisync.RefundDelivery, "30", 1, orderpush.SkipPolicy{}, &counts); err != nil {
			t.Fatal(err)
		}
	}
	want := []string{"success", "success", "skipped", "success", "rejected", "unknown", "not_sent"}
	if len(f.sends) != 6 || len(f.logs) != len(want) || len(f.complete) != 3 {
		t.Fatalf("sends=%d logs=%d complete=%v", len(f.sends), len(f.logs), f.complete)
	}
	for i, status := range want {
		if got := f.logs[uint(i+1)].Status; got != status {
			t.Errorf("log %d status %s want %s", i+1, got, status)
		}
	}
}

func TestRetryQimaiRechecksCurrentBindingBeforeSending(t *testing.T) {
	r := qimaisync.DeliveryRow{ID: 8, StoreCode: "shop", Kind: qimaisync.RefundDelivery, BusinessNo: "R1", PushLogID: 1, AmountFen: 1234, CompletedAt: time.Now()}
	previous := model.DeliveryLog{SourceCode: "qimai_order", BusinessKey: "R1", CleanRecordID: 8, DatasetKind: "refund", Status: "rejected"}
	previous.ID = 1
	f := qimaiDeliveryFixture{rows: []qimaisync.DeliveryRow{r}, logs: map[uint]model.DeliveryLog{1: previous}, complete: map[int64]bool{}}
	count := 0
	s := qimaiMallDelivery{store: &f, logs: &f, target: config.QimaiMallTarget{ShopCode: "shop", Code: "test", RefundStatus: "30"}, send: func(context.Context, config.QimaiMallTarget, send.QimaiMallOrder) (*send.SalesDataResult, error) {
		count++
		return &send.SalesDataResult{Success: true}, nil
	}, notify: func(context.Context, config.QimaiMallTarget, string) error { return nil }}
	got, err := s.retry(t.Context(), &previous)
	if err != nil || !got.Success || count != 1 || f.rows[0].PushLogID != 2 {
		t.Fatalf("result %+v, err %v, sends %d", got, err, count)
	}
	if _, err := s.retry(t.Context(), &previous); err == nil || count != 1 {
		t.Fatal("stale attempt was retried")
	}
	for _, status := range []string{"sending", "unknown", "skipped", "superseded", "success"} {
		previous.Status = status
		if _, err := retryQimaiDeliveryLog(t.Context(), &previous); err == nil {
			t.Fatal("retried", status)
		}
	}
}
