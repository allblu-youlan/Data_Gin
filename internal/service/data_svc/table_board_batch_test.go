package data_svc

import (
	"database/sql"
	"fmt"
	"os"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"gin-biz-web-api/internal/reportoracle"
	"gin-biz-web-api/internal/tableboard"
	mysqlDriver "github.com/go-sql-driver/mysql"
	"github.com/godror/godror"
)

func boardBatchTestRequests() []aggregateRequest {
	m := boardTestMetric()
	status := tableboard.Filter{Field: "STATUS", Op: "EQ", Value: "PAID ' 仅绑定"}
	out := make([]aggregateRequest, 0, 4)
	for n, agg := range []string{"SUM", "AVG", "COUNT", "COUNT_DISTINCT"} {
		metric := m
		metric.Aggregate = agg
		if agg == "COUNT_DISTINCT" {
			metric.ValueField = "ORDER_NO"
		}
		metric.Filters = []tableboard.Filter{status, {Field: "AMOUNT", Op: "GT", Value: fmt.Sprint(n - 3)}}
		out = append(out, aggregateRequest{metric: metric, period: tableboard.PeriodFilterOnly, groupField: "STORE", groupValues: []string{"A", "B"}})
	}
	return out
}

func TestBoardBatchSQLSharesBindsAndFilters(t *testing.T) {
	requests := boardBatchTestRequests()
	slices.Reverse(requests[1].groupValues)
	query, args, err := compileBoardAggregateBatch(requests, boardTestRelation())
	if err != nil {
		t.Fatal(err)
	}
	analysis, ok := reportoracle.AnalyzeSelect(query)
	if !ok || len(analysis.NamedBinds) != len(args) {
		t.Fatalf("invalid SELECT/binds: %q %#v", query, args)
	}
	if strings.Contains(query, "仅绑定") || strings.Count(query, `"STATUS"`) != 1 || !strings.Contains(query, `GROUP BY "STORE"`) || strings.Contains(query, "ELSE 0") {
		t.Fatal(query)
	}
	for _, piece := range []string{"COUNT(CASE", "SUM(CASE", "AVG(CASE", "COUNT(DISTINCT CASE"} {
		if !strings.Contains(query, piece) {
			t.Errorf("missing %s in %s", piece, query)
		}
	}
	if len(args) != 7 {
		t.Fatalf("got %d binds, want 1 common, 4 varying, 2 group", len(args))
	}
	for _, arg := range args {
		if _, ok := analysis.NamedBinds[arg.(sql.NamedArg).Name]; !ok {
			t.Fatalf("unused bind: %+v", arg)
		}
	}
}

func TestBoardBatchShapePreservesRequestedGroups(t *testing.T) {
	a := boardBatchTestRequests()[0]
	b := a
	b.groupValues = []string{"B", "A", "B"}
	shape, ok := boardAggregateBatchShape(a)
	other, valid := boardAggregateBatchShape(b)
	if !ok || !valid || shape != other || !slices.Equal(b.groupValues, []string{"B", "A", "B"}) {
		t.Fatal("group key must compare sets without rewriting inputs")
	}
	a.groupField = ""
	a.groupValues = nil
	b.groupField = ""
	b.groupValues = []string{}
	shape, _ = boardAggregateBatchShape(a)
	other, _ = boardAggregateBatchShape(b)
	if shape != other {
		t.Fatal("empty and nil scalar group sets differ")
	}
}

func TestBoardBatchRejectsIncompatibleRequests(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*aggregateRequest, *boardRelation)
	}{
		{"different table", func(r *aggregateRequest, _ *boardRelation) { r.metric.TableName = "OTHER" }},
		{"managed", func(r *aggregateRequest, _ *boardRelation) { r.metric.BojunTableID = 9 }},
		{"calendar", func(r *aggregateRequest, _ *boardRelation) { r.period = "MONTH_TO_DATE" }},
		{"different channel spaces", func(r *aggregateRequest, _ *boardRelation) { r.groupValues = []string{"A ", "B"} }},
		{"unknown aggregate", func(r *aggregateRequest, _ *boardRelation) { r.metric.Aggregate = "MEDIAN" }},
		{"invalid number", func(r *aggregateRequest, _ *boardRelation) { r.metric.Filters[1].Value = "NaN" }},
		{"invalid field role", func(r *aggregateRequest, _ *boardRelation) { r.metric.ValueField = "STORE" }},
		{"scoped projection", func(_ *aggregateRequest, rel *boardRelation) { rel.scopeField = "STORE" }},
		{"policy binds", func(_ *aggregateRequest, rel *boardRelation) { rel.args = []any{sql.Named("policy", 1)} }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := boardBatchTestRequests()
			rel := boardTestRelation()
			tc.change(&r[1], &rel)
			if _, _, err := compileBoardAggregateBatch(r, rel); err == nil {
				t.Fatal("invalid batch accepted")
			}
		})
	}
}

func TestMySQLBoardBatchMatchesSingleAggregates(t *testing.T) {
	dsn := os.Getenv("TABLE_BOARD_TEST_DSN")
	if dsn == "" {
		t.Skip("set TABLE_BOARD_TEST_DSN for SQL differential test")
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
	ctx := t.Context()
	c, err := db.Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	for _, stmt := range []string{
		`SET SESSION sql_mode='ANSI_QUOTES'`,
		`CREATE TEMPORARY TABLE board_orders (
			ORDER_NO VARCHAR(32), STORE VARCHAR(32), AMOUNT DECIMAL(20,4), STATUS VARCHAR(20), PAID_AT DATE
		)`,
		`INSERT INTO board_orders (ORDER_NO,STORE,AMOUNT,STATUS) VALUES
			('1','A',12.31,'paid'),('1','A',1.09,'paid'),('2','A',NULL,'paid'),
			(NULL,'B',NULL,'paid'),('4','C',42,'void'),('5',NULL,17.93,'paid')`,
	} {
		if _, err = c.ExecContext(ctx, stmt); err != nil {
			t.Fatal(err)
		}
	}
	bind := regexp.MustCompile(":board[0-9]+")
	run := func(t *testing.T, stmt string, args []any) *sql.Rows {
		t.Helper()
		named := map[string]any{}
		for _, arg := range args {
			a := arg.(sql.NamedArg)
			value := a.Value
			if n, ok := value.(godror.Number); ok {
				value = string(n)
			}
			named[":"+a.Name] = value
		}
		var positional []any
		stmt = bind.ReplaceAllStringFunc(stmt, func(name string) string {
			positional = append(positional, named[name])
			return "?"
		})
		rows, e := c.QueryContext(ctx, stmt, positional...)
		if e != nil {
			t.Fatalf("query %s: %v", stmt, e)
		}
		return rows
	}
	for _, grouped := range []bool{false, true} {
		t.Run(fmt.Sprintf("grouped=%v", grouped), func(t *testing.T) {
			r := boardBatchTestRequests()
			for i := range r {
				r[i].metric.Filters = []tableboard.Filter{{Field: "STATUS", Op: "EQ", Value: "paid"}}
				if i == 1 {
					r[i].metric.Filters = append(r[i].metric.Filters, tableboard.Filter{Field: "AMOUNT", Op: "GT", Value: "1.10"})
				}
				if grouped {
					r[i].groupValues = []string{"A", "B", "C", "missing"}
				} else {
					r[i].groupField = ""
					r[i].groupValues = nil
					r[i].filters = []tableboard.Filter{{Field: "STORE", Op: "IS_NULL"}}
				}
			}
			rel := boardTestRelation()
			stmt, args, e := compileBoardAggregateBatch(r, rel)
			if e != nil {
				t.Fatal(e)
			}
			rows := run(t, stmt, args)
			out, e := readBoardAggregateBatch(rows, r, rel)
			rows.Close()
			if e != nil {
				t.Fatal(e)
			}
			for i, req := range r {
				stmt, argv, e := compileBoardAggregate(req, rel, time.Time{}, time.Time{})
				if e != nil {
					t.Fatal(e)
				}
				rows = run(t, stmt, argv)
				single, e := readBoardAggregate(rows, req, rel, time.Time{}, time.Time{})
				rows.Close()
				if e != nil || !reflect.DeepEqual(out[i], single) {
					t.Fatalf("job %s: got %v want %v err %v", req.metric.Aggregate, out[i], single, e)
				}
			}
		})
	}
}
