package reportoracle

import (
	"context"
	"database/sql/driver"
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

func TestTmallOrdersSFProjectsEveryRealSourceColumnAndKeepsAmountsDistinct(t *testing.T) {
	t.Parallel()
	// The order and data types come from the supplied ADS table DDL.
	names := []string{"ID", "TID", "CREATED", "MODIFIED", "PAY_TIME", "STATUS", "TITLE", "OID", "OUTER_SKU_ID", "ORIGINAL_OUTER_SKU_ID", "TOTAL_FEE", "NUM_IID", "ITEM_STATUS", "NUM", "DISCOUNT_FEE", "PRICE", "OUTER_IID", "PAYMENT", "DIVIDE_ORDER_FEE", "IS_COMBINE", "PRICE_PRE", "SKU_8", "ETL_PLATFORM_JSON_ID", "MAINORDER_CREATED", "MAINORDER_MODIFIED", "SYCM_DIVIDE_ORDER_FEE", "ITEM_POST_FEE", "SYCM_PAYMENT", "CREATED_ADS", "MODIFIED_ADS", "DWD_TM_ORDERS_ID", "DWD_TM_ORDERS_ITEM_ID", "RECEIVER_STATE", "RECEIVER_CITY", "RECEIVER_DISTRICT", "RECEIVER_TOWN"}
	columns := TmallColumns(TmallOrders)
	gotNames := make([]string, 0, len(columns))
	for _, column := range columns {
		gotNames = append(gotNames, column.Name)
	}
	if !reflect.DeepEqual(gotNames, names) {
		t.Fatalf("source columns = %v", gotNames)
	}
	values := make([]driver.Value, len(names))
	values[0], values[1], values[11] = "99999999999999999999", "000123", "000001234567890123456789"
	values[10], values[17], values[18] = "81.23456789", "70.12345678", "68.12345678"
	values[25], values[26], values[27] = "60.87654321", "2.00000001", "62.87654322"
	values[28], values[29] = "2026-12-22 10:11:12", "2026-12-22 11:12:13"
	rows := tmallTestRows(TmallOrders, values)
	adapter := newBojunQueryTestAdapter(t, func(_ context.Context, statement string, args []driver.NamedValue) (driver.Rows, error) {
		projection := strings.Split(statement, "\nFROM")[0]
		for _, name := range names {
			if !strings.Contains(projection, "a."+name) {
				t.Errorf("source column missing from SQL: %s", name)
			}
		}
		for _, name := range []string{"CREATED", "MODIFIED", "PAY_TIME", "MAINORDER_CREATED", "MAINORDER_MODIFIED", "CREATED_ADS", "MODIFIED_ADS"} {
			if !strings.Contains(projection, "TO_CHAR(a."+name+", 'YYYY-MM-DD HH24:MI:SS') AS "+name) {
				t.Errorf("date format missing: %s", name)
			}
		}
		if strings.Contains(statement, "NVL(") || strings.Contains(statement, "COALESCE(") || strings.Contains(statement, "SELECT *") || strings.Contains(statement, "DWD_TF_TM_ORDERS") {
			t.Fatalf("fabricated/fallback projection: %s", statement)
		}
		return rows, nil
	})
	result, err := adapter.QueryTmall(t.Context(), TmallOrders, TmallQuery{StartTime: "2026-12-22 00:00:00", EndTime: "2026-12-23 00:00:00", PageSize: 50})
	if err != nil {
		t.Fatal(err)
	}
	if result[0]["ID"] != json.Number("99999999999999999999") || result[0]["NUM_IID"] != "000001234567890123456789" {
		t.Fatalf("identifier precision/type changed: %v", result)
	}
	for name, want := range map[string]string{"TOTAL_FEE": "81.23456789", "PAYMENT": "70.12345678", "DIVIDE_ORDER_FEE": "68.12345678", "SYCM_DIVIDE_ORDER_FEE": "60.87654321", "ITEM_POST_FEE": "2.00000001", "SYCM_PAYMENT": "62.87654322"} {
		if result[0][name] != json.Number(want) {
			t.Errorf("%s = %v, want source %s", name, result[0][name], want)
		}
	}
	if result[0]["CREATED_ADS"] != "2026-12-22 10:11:12" || result[0]["MODIFIED_ADS"] != "2026-12-22 11:12:13" {
		t.Fatalf("ADS timestamps changed: %v", result[0])
	}
}

func TestTmallOrdersSFFiltersRespectCurrentSourceTypesAndLimits(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name, column, value string
		valid               bool
	}{
		{name: "long tid", column: "TID", value: strings.Repeat("1", 128), valid: true},
		{name: "too long tid", column: "TID", value: strings.Repeat("1", 129)},
		{name: "long oid", column: "OID", value: strings.Repeat("2", 128), valid: true},
		{name: "text product id", column: "NUM_IID", value: "0000123-A", valid: true},
		{name: "long text product id", column: "NUM_IID", value: strings.Repeat("p", 128), valid: true},
		{name: "unicode product id", column: "NUM_IID", value: strings.Repeat("货", 128), valid: true},
		{name: "too many product characters", column: "NUM_IID", value: strings.Repeat("货", 129)},
		{name: "status boundary", column: "STATUS", value: strings.Repeat("S", 50), valid: true},
		{name: "too long status", column: "STATUS", value: strings.Repeat("S", 51)},
		{name: "sku boundary", column: "OUTER_SKU_ID", value: strings.Repeat("s", 128), valid: true},
		{name: "too long sku", column: "OUTER_SKU_ID", value: strings.Repeat("s", 129)},
		{name: "item status boundary", column: "ITEM_STATUS", value: strings.Repeat("S", 100), valid: true},
		{name: "too long item status", column: "ITEM_STATUS", value: strings.Repeat("S", 101)},
		{name: "style boundary", column: "SKU_8", value: strings.Repeat("A", 80), valid: true},
		{name: "too long style", column: "SKU_8", value: strings.Repeat("A", 81)},
	} {
		t.Run(tt.name, func(t *testing.T) {
			query, err := NormalizeTmallQuery(TmallOrders, TmallQuery{StartTime: "2026-12-22 00:00:00", EndTime: "2026-12-23 00:00:00", PageSize: 50, Filters: map[string]string{tt.column: tt.value}})
			if tt.valid && (err != nil || query.Filters[tt.column] != tt.value) {
				t.Fatalf("valid dimension changed: %+v %v", query, err)
			}
			if !tt.valid && err == nil {
				t.Fatal("oversized source dimension accepted")
			}
		})
	}
}
