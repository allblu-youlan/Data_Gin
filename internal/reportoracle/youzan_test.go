package reportoracle

import (
	"context"
	"database/sql/driver"
	"encoding/json"
	"errors"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/godror/godror"
)

func TestNormalizeYouzanQuery(t *testing.T) {
	query := YouzanQuery{
		StartTime: " 2026-10-01 00:00:00 ", EndTime: "2026-11-01 00:00:00",
		Filters: map[string]string{"TID": " E001 "}, PageSize: 100, Offset: 99900,
	}
	got, err := NormalizeYouzanQuery(YouzanOrders, query)
	if err != nil {
		t.Fatal(err)
	}
	if got.TimeField != "modifiedDwd" || got.StartTime != "2026-10-01 00:00:00" || got.Filters["TID"] != "E001" {
		t.Fatalf("unexpected normalization: %#v", got)
	}
	got.Filters["TID"] = "changed"
	if query.Filters["TID"] != " E001 " {
		t.Fatal("normalization mutated the caller's filters")
	}
	for _, dataset := range []YouzanDataset{YouzanOrders, YouzanOrderItems} {
		got, err := NormalizeYouzanQuery(dataset, YouzanQuery{Filters: map[string]string{"TID": "E001"}, PageSize: 1})
		if err != nil || got.TimeField != "modifiedDwd" {
			t.Fatalf("exact TID lookup for %s failed: %#v, %v", dataset, got, err)
		}
	}
}

func TestQueryYouzanRejectsInvalidQueriesBeforeDatabase(t *testing.T) {
	valid := YouzanQuery{StartTime: "2026-10-01 00:00:00", EndTime: "2026-11-01 00:00:00", PageSize: 20}
	for _, test := range []struct {
		name    string
		dataset YouzanDataset
		change  func(*YouzanQuery)
	}{
		{name: "unknown dataset", dataset: "other"},
		{name: "missing range", change: func(q *YouzanQuery) { q.StartTime, q.EndTime = "", "" }},
		{name: "partial range with TID", change: func(q *YouzanQuery) { q.EndTime = ""; q.Filters = map[string]string{"TID": "E001"} }},
		{name: "missing start", change: func(q *YouzanQuery) { q.StartTime = "" }},
		{name: "too long", change: func(q *YouzanQuery) { q.EndTime = "2026-11-01 00:00:01" }},
		{name: "empty range", change: func(q *YouzanQuery) { q.EndTime = q.StartTime }},
		{name: "reversed range", change: func(q *YouzanQuery) { q.EndTime = "2026-09-30 00:00:00" }},
		{name: "invalid time", change: func(q *YouzanQuery) { q.StartTime = "2026-09-31 00:00:00" }},
		{name: "noncanonical time", change: func(q *YouzanQuery) { q.StartTime = "2026-10-01 0:00:00" }},
		{name: "unknown time field", change: func(q *YouzanQuery) { q.TimeField = "created; DROP TABLE x" }},
		{name: "unknown filter", change: func(q *YouzanQuery) { q.Filters = map[string]string{"BUYER_PHONE": "123"} }},
		{name: "empty filter", change: func(q *YouzanQuery) { q.Filters = map[string]string{"TID": " "} }},
		{name: "long TID", change: func(q *YouzanQuery) { q.Filters = map[string]string{"TID": strings.Repeat("a", 201)} }},
		{name: "long status", change: func(q *YouzanQuery) { q.Filters = map[string]string{"STATUS": strings.Repeat("a", 101)} }},
		{name: "main cannot filter SKU", change: func(q *YouzanQuery) { q.Filters = map[string]string{"SKU_NO": "a"} }},
		{name: "items cannot filter status", dataset: YouzanOrderItems, change: func(q *YouzanQuery) { q.Filters = map[string]string{"STATUS": "a"} }},
		{name: "zero page size", change: func(q *YouzanQuery) { q.PageSize = 0 }},
		{name: "large page size", change: func(q *YouzanQuery) { q.PageSize = 101 }},
		{name: "negative offset", change: func(q *YouzanQuery) { q.Offset = -1 }},
		{name: "too deep page", change: func(q *YouzanQuery) { q.Offset = 1000 * q.PageSize }},
	} {
		t.Run(test.name, func(t *testing.T) {
			query := valid
			if test.change != nil {
				test.change(&query)
			}
			dataset := test.dataset
			if dataset == "" {
				dataset = YouzanOrders
			}
			adapter := newBojunQueryTestAdapter(t, func(context.Context, string, []driver.NamedValue) (driver.Rows, error) {
				t.Fatal("invalid query reached the database")
				return nil, nil
			})
			if _, err := adapter.QueryYouzan(t.Context(), dataset, query); err == nil {
				t.Fatal("expected query validation error")
			}
		})
	}
}

func TestQueryYouzanProjectionBindingsAndExactValues(t *testing.T) {
	for _, test := range []struct {
		name        string
		dataset     YouzanDataset
		table       string
		columns     string
		columnCount int
		timeField   string
		timeColumn  string
		filters     map[string]string
		bindings    []any
	}{
		{
			name: "orders modified time", dataset: YouzanOrders, table: "YL_DBS.DWD_YOUZAN_ORDERS",
			columns:     "ID,TID,STATUS,STATUS_STR,TYPE,NODE_KDT_ID,ROOT_KDT_ID,SHOP_NAME,CREATED,UPDATE_TIME,PAY_TIME,SUCCESS_TIME,CONSIGN_TIME,CONFIRM_TIME,TOTAL_FEE,POST_FEE,PAYMENT,REFUND_STATE,CREATED_DWD,MODIFIED_DWD",
			columnCount: 78,
			timeColumn:  "MODIFIED_DWD", filters: map[string]string{"TID": "001' OR 1=1 --", "STATUS": "WAIT_BUYER_PAY", "ROOT_KDT_ID": "002", "NODE_KDT_ID": "001"},
			bindings: []any{"2026-10-01 00:00:00", "2026-10-02 00:00:00", "001", "002", "WAIT_BUYER_PAY", "001' OR 1=1 --", 40, 21},
		},
		{
			name: "items created time", dataset: YouzanOrderItems, table: "YL_DBS.DWD_YOUZAN_ORDERS_ITEM",
			columns:     "ID,TID,OID,TITLE,NUM,ITEM_ID,SKU_ID,ITEM_NO,SKU_NO,ITEM_BARCODE,SKU_BARCODE,PRICE,DISCOUNT_PRICE,TOTAL_FEE,PAYMENT,CREATED,UPDATE_TIME,CREATED_DWD,MODIFIED_DWD",
			columnCount: 55, timeField: "created", timeColumn: "CREATED",
			filters:  map[string]string{"TID": "E001", "OID": "0002", "ITEM_ID": "0003", "SKU_ID": "0004", "SKU_NO": "SKU-5"},
			bindings: []any{"2026-10-01 00:00:00", "2026-10-02 00:00:00", "0003", "0002", "0004", "SKU-5", "E001", 40, 21},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			schema := youzanSchemaProjection(t, strings.TrimPrefix(test.table, "YL_DBS."), test.columns)
			if len(schema) != test.columnCount {
				t.Fatalf("schema has %d columns, want %d", len(schema), test.columnCount)
			}
			columns := make([]string, len(schema))
			values := make([]driver.Value, len(columns))
			projection := make([]string, len(columns))
			largeCLOB := `{"详情":"` + strings.Repeat("有赞地址及规格详情🌟", 1024) + `","tail":"complete"}`
			for i, field := range schema {
				column := field.Name
				columns[i] = column
				projection[i] = "a." + column
				values[i] = "value-" + column
				switch field.DataType {
				case "DATE":
					projection[i] = "TO_CHAR(a." + column + ", 'YYYY-MM-DD HH24:MI:SS')"
					values[i] = "2026-12-02 23:59:58"
				case "NUMBER":
					values[i] = "1"
				case "CLOB":
					values[i] = largeCLOB
				}
				switch column {
				case "ID", "ETL_PLATFORM_JSON_ID", "ODS_YOUZAN_ORDERS_ID", "ODS_YOUZAN_ORDERS_ITEM_ID":
					values[i] = "12345678901234567890"
				case "PAYMENT", "FENXIAO_PRICE", "FENXIAO_PAYMENT":
					values[i] = "123456789012.12345678"
				case "TID":
					values[i] = "001"
				case "SKU_8":
					values[i] = "00123456"
				case "ORIGINAL_SKU_ID":
					values[i] = "000123456789012345"
				case "IS_COMBINE":
					values[i] = "N"
				case "BUYER_PHONE", "RECEIVER_TEL":
					values[i] = "00000123456"
				case "UPDATE_TIME":
					values[i] = nil
				}
			}
			rows := &bojunQueryTestRows{columns: columns, values: [][]driver.Value{values, make([]driver.Value, len(columns))}}
			adapter := newBojunQueryTestAdapter(t, func(ctx context.Context, statement string, args []driver.NamedValue) (driver.Rows, error) {
				if ctx != t.Context() {
					t.Fatal("query did not propagate request context")
				}
				wantPrefix := "SELECT " + strings.Join(projection, ", ") + "\nFROM " + test.table + " a\n"
				if !strings.HasPrefix(statement, wantPrefix) {
					t.Fatalf("unexpected projection or table: %s", statement)
				}
				for _, fragment := range []string{
					"WHERE a." + test.timeColumn + " >= TO_DATE(:1, 'YYYY-MM-DD HH24:MI:SS') AND a." + test.timeColumn + " < TO_DATE(:2, 'YYYY-MM-DD HH24:MI:SS')",
					"ORDER BY a." + test.timeColumn + ", a.ID\nOFFSET",
				} {
					if !strings.Contains(statement, fragment) {
						t.Fatalf("missing %q in %s", fragment, statement)
					}
				}
				if strings.Contains(statement, "OR 1=1") || strings.Contains(statement, "COUNT(") {
					t.Fatalf("unexpected interpolation or count query: %s", statement)
				}
				assertYouzanBindings(t, args, test.bindings)
				return rows, nil
			})
			got, err := adapter.QueryYouzan(t.Context(), test.dataset, YouzanQuery{
				StartTime: "2026-10-01 00:00:00", EndTime: "2026-10-02 00:00:00", TimeField: test.timeField,
				Filters: test.filters, Offset: 40, PageSize: 20,
			})
			if err != nil {
				t.Fatal(err)
			}
			if len(got) != 2 || !rows.closed {
				t.Fatalf("returned %d rows; closed=%v", len(got), rows.closed)
			}
			for rowIndex, row := range got {
				if len(row) != test.columnCount {
					t.Fatalf("row %d has %d fields, want %d", rowIndex, len(row), test.columnCount)
				}
				for i, column := range columns {
					value, present := row[column]
					if !present {
						t.Errorf("row %d is missing %s", rowIndex, column)
						continue
					}
					if rowIndex == 1 || values[i] == nil {
						if value != nil {
							t.Errorf("row %d %s must preserve NULL", rowIndex, column)
						}
					} else if value == nil || *value != values[i] {
						t.Errorf("row %d %s lost its exact value", rowIndex, column)
					}
				}
			}
		})
	}
}

func TestQueryYouzanExactTIDWithoutTime(t *testing.T) {
	adapter := newBojunQueryTestAdapter(t, func(_ context.Context, statement string, args []driver.NamedValue) (driver.Rows, error) {
		if !strings.Contains(statement, "\nWHERE a.TID = :1\nORDER BY a.ID\nOFFSET :2 ROWS FETCH NEXT :3 ROWS ONLY") || strings.Contains(statement, "TO_DATE(") {
			t.Fatalf("unexpected exact TID query: %s", statement)
		}
		assertYouzanBindings(t, args, []any{"E001", 0, 11})
		return &bojunQueryTestRows{}, nil
	})
	got, err := adapter.QueryYouzan(t.Context(), YouzanOrderItems, YouzanQuery{Filters: map[string]string{"TID": "E001"}, PageSize: 10})
	if err != nil || got == nil || len(got) != 0 {
		t.Fatalf("expected a non-nil empty result: %#v, %v", got, err)
	}
}

func TestQueryYouzanPropagatesDatabaseErrorsAndClosesRows(t *testing.T) {
	wantErr := errors.New("database unavailable")
	for _, test := range []struct {
		name     string
		queryErr error
		rows     *bojunQueryTestRows
	}{
		{name: "query", queryErr: wantErr},
		{name: "iteration", rows: &bojunQueryTestRows{nextErr: wantErr}},
		{name: "close", rows: &bojunQueryTestRows{closeErr: wantErr}},
	} {
		t.Run(test.name, func(t *testing.T) {
			adapter := newBojunQueryTestAdapter(t, func(context.Context, string, []driver.NamedValue) (driver.Rows, error) {
				if test.queryErr != nil {
					return nil, test.queryErr
				}
				return test.rows, nil
			})
			_, err := adapter.QueryYouzan(t.Context(), YouzanOrders, YouzanQuery{Filters: map[string]string{"TID": "E001"}, PageSize: 1})
			if !errors.Is(err, wantErr) || (test.rows != nil && !test.rows.closed) {
				t.Fatalf("expected closed rows and wrapped database error, got %v", err)
			}
		})
	}
}

func assertYouzanBindings(t *testing.T, args []driver.NamedValue, want []any) {
	t.Helper()
	if len(args) != len(want)+2 {
		t.Fatalf("unexpected arguments: %#v", args)
	}
	got := make([]any, len(want))
	for i := range want {
		got[i] = args[i].Value
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("bindings = %#v, want %#v", got, want)
	}
	for _, argument := range args[len(want):] {
		if _, ok := argument.Value.(godror.Option); !ok {
			t.Fatal("query must include Oracle number and CLOB string options")
		}
	}
}

type youzanSchemaTestColumn struct {
	TableName string `json:"TABLE_NAME"`
	Name      string `json:"COLUMN_NAME"`
	DataType  string `json:"DATA_TYPE"`
}

// The fixture is the 2026-12-03 Oracle dictionary export, independent of the
// implementation. Existing API fields stay first; added fields follow DB order.
func youzanSchemaProjection(t *testing.T, table, existingColumns string) []youzanSchemaTestColumn {
	t.Helper()
	raw, err := os.ReadFile("testdata/youzan_schema_20261203.json")
	if err != nil {
		t.Fatal(err)
	}
	var columns []youzanSchemaTestColumn
	if err := json.Unmarshal(raw, &columns); err != nil {
		t.Fatal(err)
	}
	byName := make(map[string]youzanSchemaTestColumn)
	for _, column := range columns {
		if column.TableName == table {
			byName[column.Name] = column
		}
	}
	ordered := make([]youzanSchemaTestColumn, 0, len(byName))
	for _, name := range strings.Split(existingColumns, ",") {
		column, ok := byName[name]
		if !ok {
			t.Fatalf("existing column %s is absent from %s schema", name, table)
		}
		ordered = append(ordered, column)
		delete(byName, name)
	}
	for _, column := range columns {
		if column.TableName == table {
			if _, remaining := byName[column.Name]; remaining {
				ordered = append(ordered, column)
				delete(byName, column.Name)
			}
		}
	}
	return ordered
}
