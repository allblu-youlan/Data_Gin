package reportoracle

import (
	"context"
	"database/sql/driver"
	"errors"
	"reflect"
	"strings"
	"testing"
)

func TestResultTableCatalogCanSkipColumnCounts(t *testing.T) {
	for _, test := range []struct {
		name string
		skip bool
	}{
		{name: "normal catalog retains column counts"},
		{name: "table picker omits column metadata work", skip: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			ctx := t.Context()
			rows := &bojunQueryTestRows{columns: []string{"OWNER", "TABLE_NAME", "COLUMN_COUNT", "CURSOR_KEY"}, values: [][]driver.Value{{"DEMO", "SALES", int64(0), "DEMO\x1fSALES"}}}
			adapter := newBojunQueryTestAdapter(t, func(gotCtx context.Context, statement string, args []driver.NamedValue) (driver.Rows, error) {
				if gotCtx != ctx {
					t.Fatal("caller context was not propagated")
				}
				statement = strings.ToLower(statement)
				if counted := strings.Contains(statement, "all_tab_columns") || strings.Contains(statement, "count(*)"); counted == test.skip {
					t.Fatalf("column metadata aggregation present = %v, skip = %v", counted, test.skip)
				}
				for _, required := range []string{"all_tables", "all_synonyms", "synonyms.db_link is null", "instr(", "rownum <= row_limit"} {
					if !strings.Contains(statement, required) {
						t.Fatalf("table visibility/search/pagination lost: %s", required)
					}
				}
				for _, forbidden := range []string{"dba_tables", "dba_tab_columns", "all_views", "fin_analysis"} {
					if strings.Contains(statement, forbidden) {
						t.Fatalf("unexpected permission expansion or interpolated search: %s", forbidden)
					}
				}
				if len(args) < 4 || !reflect.DeepEqual([]any{args[0].Value, args[1].Value, args[2].Value, args[3].Value}, []any{"DEMO", "FIN_ANALYSIS", nil, 100}) {
					t.Fatalf("unexpected catalog bindings: %#v", args)
				}
				return rows, nil
			})
			tables, err := adapter.ListResultTables(ctx, ResultTableCatalogQuery{Owner: " demo ", Search: " fin_analysis ", Limit: 100, SkipColumnCount: test.skip})
			if err != nil || len(tables) != 1 || tables[0].Name != "SALES" || tables[0].Owner != "DEMO" || !rows.closed {
				t.Fatalf("catalog result = %+v, error = %v, closed = %v", tables, err, rows.closed)
			}
		})
	}
}

func TestResultTableOptionsPreserveQueryAndReadErrors(t *testing.T) {
	for _, phase := range []string{"query", "read"} {
		t.Run(phase, func(t *testing.T) {
			cause := context.DeadlineExceeded
			adapter := newBojunQueryTestAdapter(t, func(context.Context, string, []driver.NamedValue) (driver.Rows, error) {
				if phase == "query" {
					return nil, cause
				}
				return &bojunQueryTestRows{columns: []string{"OWNER", "TABLE_NAME", "COLUMN_COUNT", "CURSOR_KEY"}, nextErr: cause}, nil
			})
			_, err := adapter.ListResultTables(t.Context(), ResultTableCatalogQuery{Limit: 100, SkipColumnCount: true})
			if !errors.Is(err, cause) {
				t.Fatalf("underlying error lost: %v", err)
			}
		})
	}
}

func TestNormalizeResultTableCatalogQuery(t *testing.T) {
	query, err := NormalizeResultTableCatalogQuery(ResultTableCatalogQuery{Owner: " demo ", Search: " fin_analysis ", Limit: 100, SkipColumnCount: true})
	if err != nil || query.Owner != "DEMO" || query.Search != "FIN_ANALYSIS" || !query.SkipColumnCount {
		t.Fatalf("normalized query = %+v, error = %v", query, err)
	}
	for _, test := range []struct {
		name  string
		query ResultTableCatalogQuery
	}{
		{name: "invalid owner", query: ResultTableCatalogQuery{Owner: "DEMO.TABLE", Limit: 100}},
		{name: "search exceeds bound", query: ResultTableCatalogQuery{Search: strings.Repeat("x", 129), Limit: 100}},
		{name: "invalid cursor", query: ResultTableCatalogQuery{AfterKey: "invalid", Limit: 100}},
		{name: "invalid limit", query: ResultTableCatalogQuery{Limit: 102}},
	} {
		t.Run(test.name, func(t *testing.T) {
			if _, err := NormalizeResultTableCatalogQuery(test.query); !errors.Is(err, ErrInvalidConfiguration) {
				t.Fatalf("invalid query error = %v", err)
			}
		})
	}
}
