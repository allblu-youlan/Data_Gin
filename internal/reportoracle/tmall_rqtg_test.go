package reportoracle

import (
	"context"
	"database/sql/driver"
	"encoding/json"
	"slices"
	"strings"
	"testing"
)

func TestQueryTmallRqtgDaily(t *testing.T) {
	values := make([]driver.Value, 91)
	values[1], values[13], values[87] = "2028-02-29 23:59:59", "123456789012.123456", "老客"
	adapter := newBojunQueryTestAdapter(t, func(_ context.Context, statement string, args []driver.NamedValue) (driver.Rows, error) {
		for _, fragment := range []string{
			"TO_CHAR(a.PAY_DATE, 'YYYY-MM-DD HH24:MI:SS') AS PAY_DATE",
			"FROM YL_DBS.ODS_TM_RQTG_PRODUCT_DAY a",
			"WHERE a.PAY_DATE >= TO_DATE(:1, 'YYYY-MM-DD') AND a.PAY_DATE < TO_DATE(:2, 'YYYY-MM-DD')",
			"AND a.AUDIENCE_TYPE = :3", "AND a.PRODUCT_ID = :4",
			"ORDER BY a.PAY_DATE, a.ID", "OFFSET :5 ROWS FETCH NEXT :6 ROWS ONLY",
		} {
			if !strings.Contains(statement, fragment) {
				t.Fatalf("missing %q in %s", fragment, statement)
			}
		}
		want := []any{"2028-02-29", "2028-03-01", "老客", "00123", 20, 21}
		if len(args) != len(want)+1 {
			t.Fatalf("unexpected binds: %v", args)
		}
		for i, value := range want {
			if args[i].Value != value {
				t.Fatalf("bind %d = %v, want %v", i+1, args[i].Value, value)
			}
		}
		return tmallTestRows(TmallRqtg, values), nil
	})
	query := TmallQuery{StartDate: "2028-02-29", EndDate: "2028-02-29", PageSize: 20, Offset: 20,
		Filters: map[string]string{"PRODUCT_ID": "00123", "AUDIENCE_TYPE": "老客"}}
	got, err := adapter.QueryTmall(t.Context(), TmallRqtg, query)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || len(got[0]) != 91 || got[0]["AUDIENCE_TYPE"] != "老客" ||
		got[0]["PAY_DATE"] != "2028-02-29 23:59:59" || got[0]["COST"] != json.Number("123456789012.123456") {
		t.Fatalf("rows=%v", got)
	}
}

func TestTmallRqtgDailyColumnsAndFilters(t *testing.T) {
	columns := TmallColumns(TmallRqtg)
	if len(columns) != 91 {
		t.Fatalf("column count = %d, want 91", len(columns))
	}
	if columns[1].Name != "PAY_DATE" || columns[1].DataType != "DATE" || columns[1].Length != 7 ||
		columns[87].Name != "AUDIENCE_TYPE" || columns[87].DataType != "VARCHAR2" || columns[87].Length != 20 || !columns[87].Nullable {
		t.Fatalf("date=%+v audience=%+v", columns[1], columns[87])
	}
	var filters []string
	var names []string
	for _, column := range columns {
		if column.Name != "AUDIENCE_TYPE" {
			names = append(names, column.Name)
		}
		if column.Comment == "" {
			t.Errorf("missing comment for %s", column.Name)
		}
		if column.Filterable {
			filters = append(filters, column.Name)
		}
	}
	var qztgNames []string
	for _, column := range TmallColumns(TmallQztg) {
		qztgNames = append(qztgNames, column.Name)
	}
	if !slices.Equal(names, qztgNames) {
		t.Fatalf("unexpected shared column order: %v", names)
	}
	want := []string{"SCENE_ID", "SCENE_NAME", "ORI_SUB_SCENE_ID", "ORI_SUB_SCENE_NAME", "PLAN_ID", "PLAN_NAME", "PRODUCT_ID", "PRODUCT_TYPE", "PRODUCT_NAME", "AUDIENCE_TYPE", "BATCH_ID"}
	if !slices.Equal(filters, want) {
		t.Fatalf("dimension filters = %v, want %v", filters, want)
	}
	query := TmallQuery{StartDate: "2026-01-01", EndDate: "2026-01-01", PageSize: 50, Filters: map[string]string{"AUDIENCE_TYPE": "新客"}}
	if _, err := NormalizeTmallQuery(TmallQztg, query); err == nil {
		t.Fatal("accepted audience filter on full-site promotion")
	}
	query.Filters["AUDIENCE_TYPE"] = strings.Repeat("A", 21)
	if _, err := NormalizeTmallQuery(TmallRqtg, query); err == nil {
		t.Fatal("accepted overlong audience type")
	}
}
