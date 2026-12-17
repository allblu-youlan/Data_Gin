package qimaisync

import (
	"context"
	"database/sql/driver"
	"strings"
	"testing"
	"time"
)

func TestListPendingUsesBoundSourceFiltersAndStableCursor(t *testing.T) {
	for _, tc := range []struct {
		kind                                       DeliveryKind
		table, status, business, amount, completed string
	}{
		{SaleDelivery, "QIMAI_01_SALES_ORDER", "ORDER_STATUS_CODE", "ORDER_NO", "PAID_AMOUNT_FEN", "COMPLETED_AT"},
		{RefundDelivery, "QIMAI_05_REFUND_ORDER", "REFUND_STATUS_CODE", "REFUND_NO", "PAID_REFUND_AMOUNT_FEN", "REFUND_PROCESSED_AT"},
	} {
		t.Run(string(tc.kind), func(t *testing.T) {
			ready := false
			ts := time.Date(2026, 12, 1, 12, 15, 0, 0, time.UTC)
			state := &oracleTestDB{query: func(query string, args []driver.NamedValue) ([][]driver.Value, error) {
				for _, want := range []string{"FROM " + tc.table, tc.business + " AS BUSINESS_NO", tc.amount, tc.completed + " IS NOT NULL OR PUSH_LOG_ID IS NOT NULL", "PUSH_LOG_ID, ROW_HASH FROM", "WHERE IS_PUSHED = 0 AND STORE_CODE = :1 AND " + tc.status + " = :2 AND ID > :3", "EXISTS (SELECT 1 FROM QIMAI_SYNC_RUN WHERE RUN_ID = :4 AND STATUS = :5)", "ORDER BY ID FETCH FIRST :6 ROWS ONLY"} {
					if !strings.Contains(query, want) {
						t.Fatalf("missing %q in %q", want, query)
					}
				}
				if strings.Contains(query, "PUSH_LOG_ID IS NULL") || strings.Contains(query, "SHOP-01") {
					t.Fatal(query)
				}
				if len(args) != 6 || args[0].Value != "SHOP-01" || args[1].Value != "30" || args[2].Value != int64(8) || args[3].Value != deliveryMarkerID || args[4].Value != deliveryMarkerStatus || args[5].Value != 2 {
					t.Fatalf("unexpected args %#v", args)
				}
				if !ready {
					return nil, nil
				}
				return [][]driver.Value{{int64(9), "store", "SHOP-01", "s1", "o1", nil, int64(100), nil, int64(51), "version-a"}, {int64(11), "store", "SHOP-01", "r2", "o2", "original", int64(200), ts, int64(101), "version-b"}}, nil
			}}
			store := newOracleTestStore(t, state)
			rows, err := store.ListPending(t.Context(), tc.kind, "SHOP-01", "30", 8, 2)
			if err != nil || len(rows) != 0 {
				t.Fatalf("baseline gate: %v %v", rows, err)
			}
			ready = true
			rows, err = store.ListPending(t.Context(), tc.kind, "SHOP-01", "30", 8, 2)
			if err != nil || len(rows) != 2 {
				t.Fatalf("pending rows: %v %v", rows, err)
			}
			if !rows[0].CompletedAt.IsZero() || rows[0].PushLogID != 51 || rows[0].RowHash != "version-a" || rows[0].OriginalOrderNo != "" {
				t.Fatalf("nullable: %+v", rows[0])
			}
			want := DeliveryRow{Kind: tc.kind, ID: 11, StoreID: "store", StoreCode: "SHOP-01", BusinessNo: "r2", OrderNo: "o2", OriginalOrderNo: "original", AmountFen: 200, CompletedAt: ts, PushLogID: 101, RowHash: "version-b"}
			if rows[1] != want {
				t.Fatalf("mapping: %+v", rows[1])
			}
		})
	}
}
func TestListPendingRejectsUnknownSourceAndBlankFilters(t *testing.T) {
	var store *OracleStore
	for _, tc := range []struct {
		kind         DeliveryKind
		shop, status string
	}{{"unknown", "store", "70"}, {SaleDelivery, " ", "70"}, {RefundDelivery, "store", " "}} {
		if _, err := store.ListPending(t.Context(), tc.kind, tc.shop, tc.status, 0, 1); err == nil {
			t.Fatalf("accepted %+v", tc)
		}
	}
}

func TestDeliveryAttemptOwnershipAndCompletion(t *testing.T) {
	row := DeliveryRow{Kind: RefundDelivery, ID: 9, StoreID: "S", BusinessNo: "R", RowHash: "version-a", CompletedAt: time.Now()}
	var active uint
	var affected int64
	done := false
	state := &oracleTestDB{affected: func(string) int64 { return affected }}
	state.exec = func(query string, args []driver.NamedValue) error {
		for _, want := range []string{"UPDATE QIMAI_05_REFUND_ORDER SET PUSH_LOG_ID = :1", "WHERE ID = :2 AND STORE_ID = :3 AND REFUND_NO = :4 AND IS_PUSHED = 0 AND NVL(PUSH_LOG_ID, 0) = :5"} {
			if !strings.Contains(query, want) {
				t.Fatal(query)
			}
		}
		if args[1].Value != row.ID || args[2].Value != row.StoreID || args[3].Value != row.BusinessNo {
			t.Fatalf("invalid key: %#v", args)
		}
		affected = 0
		if strings.Contains(query, ", IS_PUSHED = 1") {
			if len(args) != 5 || strings.Contains(query, "ROW_HASH") || strings.Contains(query, "REFUND_PROCESSED_AT IS NOT NULL") {
				t.Fatal("completion must only depend on ownership", query, args)
			}
		} else {
			if !strings.Contains(query, "AND ROW_HASH = :6 AND REFUND_PROCESSED_AT IS NOT NULL") || len(args) != 6 {
				t.Fatal("missing source version or eligibility check on claim", query, args)
			}
			if args[5].Value != "version-a" {
				return nil
			}
		}
		if !done && args[4].Value.(uint) == active {
			affected = 1
			active = args[0].Value.(uint)
			done = strings.Contains(query, ", IS_PUSHED = 1")
		}
		return nil
	}
	store := newOracleTestStore(t, state)
	stale := row
	stale.RowHash = "older-version"
	if won, err := store.BindPushLog(t.Context(), stale, 8); won || err != nil {
		t.Fatalf("stale row won claim: %t %v", won, err)
	}
	unready := row
	unready.CompletedAt = time.Time{}
	if won, err := store.BindPushLog(t.Context(), unready, 8); won || err != nil {
		t.Fatalf("claimed row without processing time: %t %v", won, err)
	}
	for _, step := range []struct {
		name              string
		update            func(context.Context, DeliveryRow, uint) (bool, error)
		observed, attempt uint
		want              bool
	}{
		{"claim an unbound row", store.BindPushLog, 0, 10, true},
		{"reject competing claim", store.BindPushLog, 0, 11, false},
		{"replace a reconciled attempt", store.BindPushLog, 10, 12, true},
		{"reject stale completion", store.CompletePush, 10, 10, false},
		{"complete current attempt", store.CompletePush, 12, 12, true},
		{"reject duplicate completion", store.CompletePush, 12, 12, false},
	} {
		row.PushLogID = step.observed
		updated, err := step.update(t.Context(), row, step.attempt)
		if err != nil || updated != step.want {
			t.Fatalf("%s: updated=%t want=%t err=%v", step.name, updated, step.want, err)
		}
	}
}
