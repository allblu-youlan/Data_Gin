package data_svc

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"gin-biz-web-api/internal/reportoracle"
	"gin-biz-web-api/internal/tableboard"

	mysqlDriver "github.com/go-sql-driver/mysql"
	"github.com/xuri/excelize/v2"
)

func periodParameterLayout() tableboard.Layout {
	m := boardTestMetric()
	m.Filters = []tableboard.Filter{{Field: "YEAR_NO", Op: "EQ", ParameterID: "year"}}
	m.Dimensions = []string{"WEEK_NO"}
	cell := tableboard.Cell{Kind: "formula", MetricID: m.ID, Period: tableboard.PeriodFilterOnly,
		Filters: []tableboard.Filter{{Field: "WEEK_NO", Op: "LTE", ParameterID: "week"}}}
	return tableboard.Layout{Sources: []tableboard.Source{}, Foreground: "#000000", Background: "#ffffff",
		Metrics: []tableboard.Metric{m}, Parameters: []tableboard.Parameter{
			{ID: "year", Label: "年份", Value: "2026", MetricID: m.ID, Field: "YEAR_NO"},
			{ID: "week", Label: "周", Value: "46", MetricID: m.ID, Field: "WEEK_NO"}},
		Sections: []tableboard.Section{{ID: "sales", Title: "汇总", Cells: [][]tableboard.Cell{
			{{Kind: "text", Text: "{{year}} 年 {{week}} 周"}, cell, cell, {Kind: "expression", Expression: "=SUM(B1:C1)", Format: "integer"}},
		}}}}
}

func periodParameterRelation() boardRelation {
	rel := boardTestRelation()
	for _, field := range []string{"YEAR_NO", "WEEK_NO"} {
		rel.schema = append(rel.schema, reportoracle.ResultColumn{Name: field, DataType: "NUMBER"})
	}
	return rel
}

func TestBoardParametersResolveBeforeGroupingAndExport(t *testing.T) {
	layout := periodParameterLayout()
	calls := 0
	run := func(_ context.Context, _ uint, r aggregateRequest, _ time.Time) (map[string]BoardCellResult, error) {
		calls++
		q, args, err := compileBoardAggregate(r, periodParameterRelation(), time.Time{}, time.Time{})
		if err != nil {
			return nil, err
		}
		if !strings.Contains(q, `"YEAR_NO" = :board1 AND "WEEK_NO" <= :board2`) || len(args) != 2 ||
			fmt.Sprint(args[0].(sql.NamedArg).Value) != layout.Parameters[0].Value || fmt.Sprint(args[1].(sql.NamedArg).Value) != layout.Parameters[1].Value {
			return nil, fmt.Errorf("unexpected query = %s %v", q, args)
		}
		v := "17"
		if layout.Parameters[0].Value == "2025" {
			v = "6"
		}
		return map[string]BoardCellResult{"": {Status: "ok", Value: &v}}, nil
	}
	for i, tc := range []struct{ year, week, title, total string }{{"2026", "46", "2026 年 46 周", "34"}, {"2025", "5", "2025 年 5 周", "12"}} {
		layout.Parameters[0].Value = tc.year
		layout.Parameters[1].Value = tc.week
		// The literal override on C1 resolves to the same query as the bindings on B1.
		literal := &layout.Sections[0].Cells[0][2]
		raw, err := json.Marshal([]tableboard.Filter{{Field: "YEAR_NO", Op: "EQ", Value: tc.year}})
		if err != nil {
			t.Fatal(err)
		}
		literal.Overrides = map[string]json.RawMessage{"filters": raw}
		literal.Filters = []tableboard.Filter{{Field: "WEEK_NO", Op: "LTE", Value: tc.week}}
		results := evaluateBoard(t.Context(), 1, layout, time.Now(), run, nil)
		export, err := BuildBoardSnapshot(layout, results)
		if err != nil {
			t.Fatal(err)
		}
		if calls != i+1 || len(results) != 4 || results[0].Display != tc.title || results[3].Display != tc.total {
			t.Fatal(calls, results)
		}
		data, err := RenderBoardCSV(export)
		if err != nil || !strings.Contains(string(data), tc.title) || !strings.Contains(string(data), ","+tc.total+"\n") {
			t.Fatal(string(data), err)
		}
		data, err = RenderBoardXLSX(export)
		if err != nil {
			t.Fatal(err)
		}
		book, err := excelize.OpenReader(bytes.NewReader(data))
		if err != nil {
			t.Fatal(err)
		}
		for a, want := range map[string]string{"A1": tc.title, "D1": tc.total} {
			got, err := book.GetCellValue("1 汇总", a)
			if err != nil || got != want {
				t.Fatalf("%s=%s want %s err=%v", a, got, want, err)
			}
		}
		if err := book.Close(); err != nil {
			t.Fatal(err)
		}
	}
}

func TestMySQLBoardParameterYearsShareOneTable(t *testing.T) {
	dsn := os.Getenv("TABLE_BOARD_TEST_DSN")
	if dsn == "" {
		t.Skip("set TABLE_BOARD_TEST_DSN for parameter integration")
	}
	cfg, err := mysqlDriver.ParseDSN(dsn)
	if err != nil || !strings.HasSuffix(cfg.DBName, "_test") {
		t.Fatal("dedicated test database required")
	}
	db, err := sql.Open("mysql", dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	conn, err := db.Conn(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	for _, q := range []string{"SET SESSION sql_mode='ANSI_QUOTES'", "CREATE TEMPORARY TABLE board_orders (AMOUNT INT,YEAR_NO INT,WEEK_NO INT)",
		"INSERT INTO board_orders VALUES (7,2026,1),(10,2026,46),(100,2026,47),(6,2025,5),(11,2025,45)"} {
		if _, err = conn.ExecContext(t.Context(), q); err != nil {
			t.Fatal(err)
		}
	}
	layout := periodParameterLayout()
	bind := regexp.MustCompile(`:board[0-9]+`)
	run := func(ctx context.Context, _ uint, r aggregateRequest, _ time.Time) (map[string]BoardCellResult, error) {
		rel := periodParameterRelation()
		q, args, err := compileBoardAggregate(r, rel, time.Time{}, time.Time{})
		if err != nil {
			return nil, err
		}
		for i, a := range args {
			args[i] = fmt.Sprint(a.(sql.NamedArg).Value)
		}
		rows, err := conn.QueryContext(ctx, bind.ReplaceAllString(q, "?"), args...)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		return readBoardAggregate(rows, r, rel, time.Time{}, time.Time{})
	}
	for _, tc := range []struct {
		year, week, sum string
		offset          int
	}{
		{"2026", "46", "17", 0}, {"2025", "5", "6", 0}, {"2025", "46", "17", 0},
		{"2026", "46", "7", -1}, {"2026", "2", "0", -4},
	} {
		layout.Sections[0].Cells[0][1].Filters[0].ParameterOffset = tc.offset
		layout.Parameters[0].Value = tc.year
		layout.Parameters[1].Value = tc.week
		cells := evaluateBoard(t.Context(), 1, layout, time.Now(), run, nil)
		var vals []string
		for _, c := range cells {
			if c.Address == "B1" && c.Status == "ok" {
				vals = append(vals, *c.Value)
			}
		}
		if len(vals) != 1 || vals[0] != tc.sum {
			t.Fatal(tc, cells)
		}
	}
}

func TestBoardCandidateQueryFormatsBusinessDatesAndKeepsScope(t *testing.T) {
	m := boardTestMetric()
	m.Dimensions = []string{"PAID_AT"}
	rel := boardTestRelation()
	rel.from = `(SELECT * FROM board_orders WHERE "STORE" = :scope)`
	rel.args = []any{sql.Named("scope", "authorized")}
	query, args, err := compileBoardCandidateQuery(m, "PAID_AT", "2026", rel)
	if err != nil || !strings.Contains(query, `TO_CHAR("PAID_AT", 'YYYY-MM-DD HH24:MI:SS')`) ||
		!strings.Contains(query, rel.from) || !strings.Contains(query, `"STATUS" = :board2`) || len(args) != 3 {
		t.Fatal(query, args, err)
	}
	if _, _, err := compileBoardCandidateQuery(m, "PAID_AT", "", boardRelation{}); err == nil {
		t.Fatal("removed field accepted")
	}
}

func TestBoardParameterSnapshotResolvesTextWithoutNumericCells(t *testing.T) {
	layout := periodParameterLayout()
	layout.Sections[0].Cells = [][]tableboard.Cell{{{Kind: "text", Text: "第{{week}}周"}}}
	export, err := BuildBoardSnapshot(layout, nil)
	if err != nil || export.Sections[0].Rows[0][0] != "第46周" {
		t.Fatal(export, err)
	}
}

func TestBoardParameterUsesLiveFieldAndScope(t *testing.T) {
	layout := periodParameterLayout()
	b, err := layout.Bindings()
	if err != nil {
		t.Fatal(err)
	}
	m, err := b.ResolveMetric(layout.Metrics[0])
	if err != nil {
		t.Fatal(err)
	}
	r := aggregateRequest{metric: m, period: tableboard.PeriodFilterOnly}
	if _, _, err := compileBoardAggregate(r, boardTestRelation(), time.Time{}, time.Time{}); err == nil {
		t.Fatal("removed parameter field accepted")
	}
	rel := periodParameterRelation()
	rel.scopeField = "YEAR_NO"
	rel.scopeValues = map[string]bool{"2025": true}
	if _, _, err := compileBoardAggregate(r, rel, time.Time{}, time.Time{}); err == nil {
		t.Fatal("parameter used an unauthorized value")
	}
}

func TestBoardOffsetFactsShareQueriesAcrossChannels(t *testing.T) {
	layout := periodParameterLayout()
	source := layout.Metrics[0]
	layout.Metrics = nil
	layout.Sections[0].Cells = nil
	rel := periodParameterRelation()
	rel.schema = append(rel.schema, reportoracle.ResultColumn{Name: "QUANTITY", DataType: "NUMBER"})
	for i, field := range []string{"AMOUNT", "QUANTITY"} {
		for lag := range 5 - i {
			m := source
			m.ID = fmt.Sprintf("metric-%s-%d", field, lag)
			m.ValueField = field
			m.Dimensions = []string{"STORE"}
			m.Filters = []tableboard.Filter{
				{Field: "YEAR_NO", Op: "EQ", ParameterID: "year"},
				{Field: "WEEK_NO", Op: "EQ", ParameterID: "week", ParameterOffset: -lag},
			}
			layout.Metrics = append(layout.Metrics, m)
			var row []tableboard.Cell
			for _, store := range []string{"A", "B"} {
				row = append(row, tableboard.Cell{Kind: "formula", MetricID: m.ID, Period: tableboard.PeriodFilterOnly,
					Filters: []tableboard.Filter{{Field: "STORE", Op: "EQ", Value: store}}})
			}
			layout.Sections[0].Cells = append(layout.Sections[0].Cells, row)
		}
	}
	for i := range layout.Parameters {
		layout.Parameters[i].MetricID = layout.Metrics[0].ID
	}
	for _, week := range []int{46, 45, 2} {
		layout.Parameters[1].Value = strconv.Itoa(week)
		if err := layout.Validate(); err != nil {
			t.Fatal(err)
		}
		expected := map[string]bool{}
		for i, field := range []string{"AMOUNT", "QUANTITY"} {
			for lag := range 5 - i {
				expected[field+":"+strconv.Itoa(week-lag)] = true
			}
		}
		run := func(_ context.Context, _ uint, r aggregateRequest, _ time.Time) (map[string]BoardCellResult, error) {
			q, args, err := compileBoardAggregate(r, rel, time.Time{}, time.Time{})
			if err != nil {
				return nil, err
			}
			if !strings.Contains(q, `GROUP BY "STORE"`) || !strings.Contains(q, `"WEEK_NO" = :board2`) ||
				!slices.Equal(r.groupValues, []string{"A", "B"}) || len(args) != 4 || fmt.Sprint(args[0].(sql.NamedArg).Value) != "2026" {
				return nil, fmt.Errorf("unexpected grouped SQL: %s %v", q, args)
			}
			bound := fmt.Sprint(args[1].(sql.NamedArg).Value)
			key := r.metric.ValueField + ":" + bound
			if !expected[key] {
				return nil, fmt.Errorf("duplicate or unexpected query: %s", key)
			}
			delete(expected, key)
			return map[string]BoardCellResult{"A": {Status: "ok", Value: &bound}, "B": {Status: "ok", Value: &bound}}, nil
		}
		results := evaluateBoard(t.Context(), 1, layout, time.Now(), run, nil)
		if len(results) != 18 || len(expected) != 0 {
			t.Fatal("missing result or grouped query", results, expected)
		}
		for _, v := range results {
			if v.Status != "ok" {
				t.Fatal(v)
			}
		}
	}
}

func TestBoardUnresolvedOffsetRejectedBySQLCompiler(t *testing.T) {
	filter := tableboard.Filter{Field: "WEEK_NO", Op: "EQ", Value: "46", ParameterOffset: -1}
	if _, err := boardFilters(periodParameterRelation(), []tableboard.Filter{filter}); err == nil {
		t.Fatal("unresolved offset accepted as a literal")
	}
}
