package data_svc

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"gin-biz-web-api/internal/tableboard"
)

func TestBoardMappingOrdinarySchemaLookups(t *testing.T) {
	layout := tableboard.Layout{}
	for section := range 4 {
		s := tableboard.Section{}
		for week := range 8 {
			m := boardTestMetric()
			m.ID = fmt.Sprintf("s%dw%d", section, week)
			m.Filters = append(m.Filters, tableboard.Filter{Field: "AMOUNT", Op: "GT", Value: fmt.Sprint(week)})
			layout.Metrics = append(layout.Metrics, m)
			for store := range 8 {
				cell := tableboard.Cell{
					Kind: "formula", MetricID: m.ID, Period: tableboard.PeriodFilterOnly,
					Filters: []tableboard.Filter{{Field: "STORE", Op: "EQ", Value: fmt.Sprint(store)}},
				}
				s.Cells = append(s.Cells, []tableboard.Cell{cell})
			}
		}
		layout.Sections = append(layout.Sections, s)
	}
	calls := 0
	lookup := func(aggregateRequest) (boardRelation, error) {
		calls++
		return boardTestRelation(), nil
	}
	for i := 1; i <= 2; i++ {
		if err := validateBoardMetricMappings(t.Context(), layout, lookup); err != nil {
			t.Fatal(err)
		}
		if calls != i {
			t.Fatalf("round %d performed %d schema lookups", i, calls)
		}
	}
}

func TestBoardMappingChecksEveryValueAndRole(t *testing.T) {
	for _, tc := range []struct {
		name         string
		field, value string
		useAsAmount  bool
	}{
		{"default operand type", "AMOUNT", "not a number", false},
		{"default operand scope", "STORE", "denied", false},
		{"field role", "STORE", "allowed", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := boardTestMetric()
			m.Filters = []tableboard.Filter{{Field: tc.field, Op: "EQ", Value: "1"}}
			bad := m
			bad.ID = "other"
			bad.Filters = slices.Clone(m.Filters)
			bad.Filters[0].Value = tc.value
			if tc.useAsAmount {
				bad.ValueField = "STORE"
			}
			rel := boardTestRelation()
			rel.scopeField = "STORE"
			rel.scopeValues = map[string]bool{"1": true, "allowed": true}
			err := validateBoardMetricMappings(t.Context(), tableboard.Layout{Metrics: []tableboard.Metric{m, bad}}, func(aggregateRequest) (boardRelation, error) { return rel, nil })
			if err == nil {
				t.Fatal("bad second metric accepted")
			}
		})
	}
}

func TestBoardMappingManagedValidationIdentity(t *testing.T) {
	f := func(name, op, v string) tableboard.Filter { return tableboard.Filter{Field: name, Op: op, Value: v} }
	m := boardTestMetric()
	m.BojunTableID = 4
	m.ColumnIDs = map[string]uint{"STORE": 1, "AMOUNT": 2, "PAID_AT": 3, "STATUS": 4}
	first := aggregateRequest{metric: m, period: tableboard.PeriodFilterOnly, filters: []tableboard.Filter{f("STORE", "EQ", "1")}}
	check := func(t *testing.T, r aggregateRequest, same bool) {
		t.Helper()
		if (first.relationKey() == r.relationKey()) != same {
			t.Fatal("incorrect relation reuse")
		}
	}
	for _, tc := range []struct {
		name   string
		same   bool
		change func(*aggregateRequest)
	}{
		{"other values same restrictions", true, func(r *aggregateRequest) {
			r.metric.ID = "other"
			r.filters = []tableboard.Filter{f("STORE", "EQ", "2")}
		}},
		{"order and repetition do not alter authorization", true, func(r *aggregateRequest) {
			r.metric.Filters = []tableboard.Filter{f("STORE", "EQ", "2"), f("STATUS", "EQ", "PAID"), f("STATUS", "NE", "RETURNED")}
			r.filters = nil
		}},
		{"different restricted fields", false, func(r *aggregateRequest) { r.filters = []tableboard.Filter{f("STORE", "IS_NULL", "")} }},
		{"calendar restricts time", false, func(r *aggregateRequest) { r.period = "YEAR_TO_DATE" }},
		{"different mapped fields", false, func(r *aggregateRequest) { r.metric.Dimensions = []string{"STORE", "ORDER_NO"} }},
		{"different column mapping", false, func(r *aggregateRequest) { r.metric.ColumnIDs = map[string]uint{"STORE": 42} }},
		{"different catalog", false, func(r *aggregateRequest) { r.metric.BojunTableID++ }},
		{"missing managed identity", false, func(r *aggregateRequest) { r.metric.BojunTableID = 0 }},
		{"different datasource", false, func(r *aggregateRequest) { r.metric.DatasourceID++ }},
		{"different owner", false, func(r *aggregateRequest) { r.metric.Owner = "OTHER" }},
		{"different table", false, func(r *aggregateRequest) { r.metric.TableName = "OTHER" }},
	} {
		t.Run(tc.name, func(t *testing.T) { r := first; tc.change(&r); check(t, r, tc.same) })
	}
}

func TestBoardMappingBusinessDaySamplePredicates(t *testing.T) {
	m := boardTestMetric()
	m.TimeField = "BILLDAY"
	m.TimeFormat = "YYYYMMDD"
	v := metricValidation{metric: m, filters: [][]tableboard.Filter{
		{{Field: "STORE", Op: "EQ", Value: "A"}}, {{Field: "STORE", Op: "EQ", Value: "B"}},
	}}
	rel := boardTestRelation()
	samples, err := v.check(rel)
	if err != nil || len(samples) != 2 {
		t.Fatalf("calendar samples %+v error %v", samples, err)
	}
	for i, store := range []string{"A", "B"} {
		if len(samples[i].args) != 2 || samples[i].args[1].(sql.NamedArg).Value != store {
			t.Fatalf("lost filter for sample %s: %+v", store, samples[i])
		}
	}
	v.period = tableboard.PeriodFilterOnly
	if samples, err = v.check(rel); err != nil || len(samples) != 0 {
		t.Fatalf("filter-only samples %+v error %v", samples, err)
	}
	rel.scopeField = "STORE"
	rel.scopeValues = map[string]bool{"A": true}
	if _, err = v.check(rel); err == nil {
		t.Fatal("second cell filter outside scope accepted")
	}
}

func TestBoardRelationReuseAcrossRefreshJobs(t *testing.T) {
	layout := tableboard.Layout{}
	for i := range 8 {
		m := boardTestMetric()
		m.ID = fmt.Sprintf("metric-%d", i)
		m.DatasourceID = uint(i%2 + 1)
		m.Filters = append(m.Filters, tableboard.Filter{Field: "AMOUNT", Op: "GT", Value: fmt.Sprint(i)})
		layout.Metrics = append(layout.Metrics, m)
		layout.Sections = append(layout.Sections, tableboard.Section{ID: m.ID, Cells: [][]tableboard.Cell{{{Kind: "formula", MetricID: m.ID, Period: tableboard.PeriodFilterOnly}}}})
	}
	var calls, queries atomic.Int32
	for range 2 {
		var relations boardRequestRelations
		results := evaluateBoard(t.Context(), 7, layout, time.Now(), func(ctx context.Context, actor uint, r aggregateRequest, at time.Time) (map[string]BoardCellResult, error) {
			rel, err := relations.get(r, func(r aggregateRequest) (boardRelation, error) {
				calls.Add(1)
				return boardTestRelation(), nil
			})
			if err != nil {
				return nil, err
			}
			_, args, err := compileBoardAggregate(r, rel, at, at)
			if err != nil || len(args) != 2 {
				return nil, fmt.Errorf("unexpected aggregate binds %+v: %v", args, err)
			}
			queries.Add(1)
			return map[string]BoardCellResult{"": {Status: "ok"}}, nil
		}, nil)
		for _, result := range results {
			if result.Status != "ok" {
				t.Fatalf("failed job: %+v", result)
			}
		}
	}
	if calls.Load() != 4 || queries.Load() != 16 {
		t.Fatalf("lookups=%d queries=%d", calls.Load(), queries.Load())
	}
}

func TestBoardRelationLookupRetriesAfterFailure(t *testing.T) {
	var cache boardRequestRelations
	r := aggregateRequest{metric: boardTestMetric()}
	calls := 0
	resolve := func(aggregateRequest) (boardRelation, error) {
		calls++
		if calls == 1 {
			return boardRelation{}, errors.New("connection interrupted")
		}
		return boardTestRelation(), nil
	}
	if _, err := cache.get(r, resolve); err == nil {
		t.Fatal("source error lost")
	}
	for range 2 {
		if _, err := cache.get(r, resolve); err != nil {
			t.Fatal(err)
		}
	}
	if calls != 2 {
		t.Fatalf("calls=%d", calls)
	}
}
