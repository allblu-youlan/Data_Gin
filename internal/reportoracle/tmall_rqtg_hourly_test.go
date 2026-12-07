package reportoracle

import (
	"os"
	"reflect"
	"regexp"
	"strings"
	"testing"
)

func TestTmallRqtgHourlyColumnsMatchDDL(t *testing.T) {
	ddl, err := os.ReadFile("../../docs/sql/open_tmall_rqtg_plan_hour.sql")
	if err != nil {
		t.Fatal(err)
	}
	definitions := regexp.MustCompile(`(?m)^\s*([A-Z][A-Z0-9_]*)\s+(NUMBER|VARCHAR2|DATE)\b([^\n]*)$`).FindAllStringSubmatch(string(ddl), -1)
	columns := TmallColumns(TmallRqtgHourly)
	if len(definitions) != 119 || len(columns) != len(definitions) {
		t.Fatalf("DDL has %d columns; query has %d, want 119", len(definitions), len(columns))
	}
	filters := []string{}
	for i, definition := range definitions {
		column := columns[i]
		nullable := !strings.Contains(definition[3], "NOT NULL") && definition[1] != "ID"
		if column.Name != definition[1] || column.DataType != definition[2] || column.Nullable != nullable || column.Comment == "" {
			t.Errorf("column %d: %+v disagrees with %s", i, column, definition[0])
		}
		if column.Filterable {
			filters = append(filters, column.Name)
		}
	}
	if !reflect.DeepEqual(filters, []string{"STATUS", "PLAN_ID", "PLAN_GROUP"}) {
		t.Fatalf("filterable columns: %v", filters)
	}
}

func TestTmallRqtgHourlyFiltersAndPagination(t *testing.T) {
	const dataset = TmallRqtgHourly
	query, err := NormalizeTmallQuery(dataset, TmallQuery{
		BatchNo: "202612071500", Filters: map[string]string{"PLAN_ID": "001", "PLAN_GROUP": " 女装 ", "STATUS": "投放中"},
		PageSize: 50, Offset: 100,
	})
	if err != nil {
		t.Fatal(err)
	}
	statement, arguments := buildTmallQuery(tmallTables[dataset], query)
	const suffix = "FROM YL_DBS.ODS_TM_RQTG_PLAN_HOUR a\nWHERE a.BATCH_NO = :1\n  AND a.PLAN_GROUP = :2\n  AND a.PLAN_ID = :3\n  AND a.STATUS = :4\nORDER BY a.ID\nOFFSET :5 ROWS FETCH NEXT :6 ROWS ONLY"
	if !strings.HasSuffix(statement, suffix) || !reflect.DeepEqual(arguments, []any{"202612071500", "女装", "001", "投放中", 100, 51}) {
		t.Fatalf("unexpected query: %s\nbinds: %v", statement, arguments)
	}
	for _, column := range []string{"PLAN_ID", "STATUS", "PLAN_GROUP"} {
		limit := 32
		if column == "PLAN_GROUP" {
			limit = 64
		}
		query.Filters = map[string]string{column: strings.Repeat("中", limit+1)}
		if _, err := NormalizeTmallQuery(dataset, query); err == nil {
			t.Errorf("%s accepted %d characters", column, limit+1)
		}
	}
}
