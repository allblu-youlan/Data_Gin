package reportoracle

import (
	"context"
	"database/sql/driver"
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

func TestTmallOrdersQuerySelectsPublicFieldsAndBindsTimeRange(t *testing.T) {
	for _, field := range []string{"", "modified"} {
		t.Run(field, func(t *testing.T) {
			values := make([]driver.Value, 36)
			values[0], values[1], values[2], values[11], values[17] = "9007199254740993123", "00000123", "2026-11-06 01:02:03", "0009-A", "123456789.12345678"
			rows := tmallTestRows(TmallOrders, values)
			adapter := newBojunQueryTestAdapter(t, func(_ context.Context, statement string, args []driver.NamedValue) (driver.Rows, error) {
				col := "CREATED"
				if field == "modified" {
					col = "MODIFIED"
				}
				for _, fragment := range []string{"FROM YL_DBS.ADS_TM_ORDERS_ITEM_SF a", "WHERE a." + col + " >= TO_DATE(:1, 'YYYY-MM-DD HH24:MI:SS')", "a." + col + " < TO_DATE(:2, 'YYYY-MM-DD HH24:MI:SS')", "a.TID = :3", "ORDER BY a." + col + ", a.ID", "OFFSET :4 ROWS FETCH NEXT :5 ROWS ONLY"} {
					if !strings.Contains(statement, fragment) {
						t.Fatalf("missing %q in %s", fragment, statement)
					}
				}
				if strings.Contains(statement, "COUNT(") || strings.Contains(statement, "9007199254740993123") || strings.Contains(statement, "DWD_TF_TM_ORDERS") || strings.Contains(statement, "CREATED_DWD") || strings.Contains(statement, "MODIFIED_DWD") {
					t.Fatalf("unbounded/unsafe query: %s", statement)
				}
				want := []any{"2026-11-06 00:00:00", "2026-11-07 00:00:00", "9007199254740993123", 50, 51}
				got := make([]any, len(args)-1)
				for i := range got {
					got[i] = args[i].Value
				}
				if !reflect.DeepEqual(got, want) {
					t.Fatalf("binds=%v want=%v", got, want)
				}
				return rows, nil
			})
			result, err := adapter.QueryTmall(t.Context(), TmallDataset("orders"), TmallQuery{StartTime: "2026-11-06 00:00:00", EndTime: "2026-11-07 00:00:00", TimeField: field, Filters: map[string]string{"TID": "9007199254740993123"}, Offset: 50, PageSize: 50})
			if err != nil {
				t.Fatal(err)
			}
			if len(result) != 1 || len(result[0]) != 36 || result[0]["ID"] != json.Number("9007199254740993123") || result[0]["TID"] != "00000123" || result[0]["NUM_IID"] != "0009-A" || result[0]["PAYMENT"] != json.Number("123456789.12345678") || result[0]["PAY_TIME"] != (*string)(nil) || !rows.closed {
				t.Fatalf("unexpected rows: %+v", result)
			}
		})
	}
}

func TestTmallOrdersRejectsInvalidTimeAndDimensionsBeforeQuery(t *testing.T) {
	valid := TmallQuery{StartTime: "2026-11-06 00:00:00", EndTime: "2026-11-07 00:00:00", PageSize: 50}
	for _, change := range []func(*TmallQuery){
		func(q *TmallQuery) { q.StartTime = "" },
		func(q *TmallQuery) { q.EndTime = q.StartTime },
		func(q *TmallQuery) { q.EndTime = "2026-11-05 00:00:00" },
		func(q *TmallQuery) { q.EndTime = "2026-12-08 00:00:00" },
		func(q *TmallQuery) { q.TimeField = "pay_time" },
		func(q *TmallQuery) { q.TimeField = "created_ads" },
		func(q *TmallQuery) { q.TimeField = "modified_ads" },
		func(q *TmallQuery) { q.TimeField = "mainorder_created" },
		func(q *TmallQuery) { q.TimeField = "mainorder_modified" },
		func(q *TmallQuery) { q.TimeField = "CREATED OR 1=1" },
		func(q *TmallQuery) { q.BatchNo = "202611060000" },
		func(q *TmallQuery) { q.StartDate = "2026-11-06" },
		func(q *TmallQuery) { q.Filters = map[string]string{"ID": "1"} },
		func(q *TmallQuery) { q.Filters = map[string]string{"PAYMENT": "1"} },
		func(q *TmallQuery) { q.Filters = map[string]string{"NUM_IID": strings.Repeat("a", 129)} },
	} {
		q := valid
		change(&q)
		adapter := newBojunQueryTestAdapter(t, func(context.Context, string, []driver.NamedValue) (driver.Rows, error) {
			t.Fatal("invalid query reached Oracle")
			return nil, nil
		})
		if _, err := adapter.QueryTmall(t.Context(), TmallDataset("orders"), q); err == nil {
			t.Fatalf("accepted %+v", q)
		}
	}
}
