package data_svc

import (
	"database/sql"
	"strings"
	"testing"
	"time"

	"gin-biz-web-api/internal/tableboard"
)

func TestBoardFiltersCompileAuthorizedParameterizedComparisons(t *testing.T) {
	for op, symbol := range map[string]string{"EQ": "=", "NE": "<>", "LT": "<", "LTE": "<=", "GT": ">", "GTE": ">="} {
		t.Run(op, func(t *testing.T) {
			m := boardTestMetric()
			m.Filters = []tableboard.Filter{{Field: "STORE", Op: op, Value: "0007"}}
			if err := m.Validate(); err != nil {
				t.Fatal(err)
			}
			query, args, err := compileBoardAggregate(aggregateRequest{metric: m, period: tableboard.PeriodFilterOnly}, boardTestRelation(), time.Time{}, time.Time{})
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(query, `"STORE" `+symbol+" :board1") || strings.Contains(query, "0007") || len(args) != 1 || args[0].(sql.NamedArg).Value != "0007" {
				t.Fatalf("query=%s args=%v", query, args)
			}
		})
	}
	if _, err := boardFilters(boardTestRelation(), []tableboard.Filter{{Field: "STORE", Op: "OTHER", Value: "x"}}); err == nil {
		t.Fatal("unknown comparison accepted")
	}
}
