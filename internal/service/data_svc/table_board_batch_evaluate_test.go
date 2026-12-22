package data_svc

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"gin-biz-web-api/internal/reportrepo"
	"gin-biz-web-api/internal/tableboard"
)

func boardBatchTestLayout(count int) tableboard.Layout {
	layout := tableboard.Layout{Sources: []tableboard.Source{}}
	section := tableboard.Section{ID: "summary", Title: "Summary"}
	for i := range count {
		m := boardTestMetric()
		m.ID = fmt.Sprintf("metric%d", i)
		layout.Metrics = append(layout.Metrics, m)
		var row []tableboard.Cell
		for _, store := range []string{"A", "B", ""} {
			filter := tableboard.Filter{Field: "STORE", Op: "EQ", Value: store}
			if store == "" {
				filter.Op = "IS_NULL"
			}
			row = append(row, tableboard.Cell{Kind: "formula", MetricID: m.ID, Period: tableboard.PeriodFilterOnly, Filters: []tableboard.Filter{filter}})
		}
		section.Cells = append(section.Cells, row)
	}
	layout.Sections = []tableboard.Section{section}
	return layout
}

func boardBatchTestValues(r aggregateRequest) map[string]BoardCellResult {
	metric, _ := strconv.Atoi(strings.TrimPrefix(r.metric.ID, "metric"))
	groups := r.groupValues
	if r.groupField == "" {
		groups = []string{""}
	}
	out := map[string]BoardCellResult{}
	for _, group := range groups {
		offset := 2
		if group == "A" {
			offset = 1
		} else if group == "" {
			offset = 3
		}
		value := strconv.Itoa(metric*10 + offset)
		out[group] = BoardCellResult{Status: "ok", Value: &value, Matched: int64(metric + offset)}
	}
	return out
}

func TestBoardBatchPlannerPreservesEveryCellAcrossBatchBoundaries(t *testing.T) {
	var singles, batches atomic.Int32
	run := func(_ context.Context, _ uint, r aggregateRequest, _ time.Time) (map[string]BoardCellResult, error) {
		singles.Add(1)
		return boardBatchTestValues(r), nil
	}
	batch := func(_ context.Context, _ uint, requests []aggregateRequest, _ time.Time) ([]map[string]BoardCellResult, error) {
		batches.Add(1)
		if len(requests) > 32 || len(requests) < 2 {
			t.Errorf("batch size %d", len(requests))
		}
		var results []map[string]BoardCellResult
		for _, r := range requests {
			results = append(results, boardBatchTestValues(r))
		}
		return results, nil
	}
	results := evaluateBoard(t.Context(), 1, boardBatchTestLayout(34), time.Now(), run, nil, batch)
	if batches.Load() != 4 || singles.Load() != 0 || len(results) != 102 {
		t.Fatalf("batches=%d singles=%d cells=%d", batches.Load(), singles.Load(), len(results))
	}
	for i, result := range results {
		want := strconv.Itoa(i/3*10 + i%3 + 1)
		if result.Status != "ok" || result.Value == nil || *result.Value != want || result.Address != tableboard.Address(i/3, i%3) {
			t.Fatalf("cell %d got %+v want %s", i, result, want)
		}
	}
}

func TestBoardBatchFailureKeepsHealthySiblingResults(t *testing.T) {
	var singles atomic.Int32
	run := func(_ context.Context, _ uint, r aggregateRequest, _ time.Time) (map[string]BoardCellResult, error) {
		singles.Add(1)
		if r.metric.ID == "metric0" {
			return nil, errors.New("one mapping failed")
		}
		return boardBatchTestValues(r), nil
	}
	batch := func(context.Context, uint, []aggregateRequest, time.Time) ([]map[string]BoardCellResult, error) {
		return nil, errors.New("batch failed")
	}
	results := evaluateBoard(t.Context(), 1, boardBatchTestLayout(2), time.Now(), run, nil, batch)
	if singles.Load() != 4 {
		t.Fatalf("single retries=%d", singles.Load())
	}
	for i, result := range results {
		want := "error"
		if i >= 3 {
			want = "ok"
		}
		if result.Status != want {
			t.Fatalf("cell %d: %+v", i, result)
		}
	}
}

func TestBoardBatchPlannerKeepsCalendarAndManagedQueriesOnLegacyPath(t *testing.T) {
	layout := boardBatchTestLayout(4)
	layout.Metrics[2].BojunTableID = 99
	for i := range layout.Sections[0].Cells[3] {
		layout.Sections[0].Cells[3][i].Period = "MONTH_TO_DATE"
	}
	var singles, batches atomic.Int32
	run := func(_ context.Context, _ uint, r aggregateRequest, _ time.Time) (map[string]BoardCellResult, error) {
		singles.Add(1)
		return boardBatchTestValues(r), nil
	}
	batch := func(_ context.Context, _ uint, requests []aggregateRequest, _ time.Time) ([]map[string]BoardCellResult, error) {
		batches.Add(1)
		var results []map[string]BoardCellResult
		for _, r := range requests {
			if r.metric.BojunTableID != 0 || r.period != tableboard.PeriodFilterOnly {
				t.Error("ineligible request in batch")
			}
			results = append(results, boardBatchTestValues(r))
		}
		return results, nil
	}
	results := evaluateBoard(t.Context(), 1, layout, time.Now(), run, nil, batch)
	if singles.Load() != 4 || batches.Load() != 2 || len(results) != 12 {
		t.Fatalf("singles=%d batches=%d cells=%d", singles.Load(), batches.Load(), len(results))
	}
}

func TestBoardBatchSourceAdmissionFailureDoesNotRetryEveryMetric(t *testing.T) {
	for _, cancelParent := range []bool{false, true} {
		t.Run(fmt.Sprint("cancelParent=", cancelParent), func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			var singles atomic.Int32
			run := func(context.Context, uint, aggregateRequest, time.Time) (map[string]BoardCellResult, error) {
				singles.Add(1)
				return nil, errors.New("unexpected retry")
			}
			batch := func(ctx context.Context, _ uint, _ []aggregateRequest, _ time.Time) ([]map[string]BoardCellResult, error) {
				if cancelParent {
					cancel()
					return nil, ctx.Err()
				}
				return nil, reportrepo.ErrReportRunBusy
			}
			results := evaluateBoard(ctx, 1, boardBatchTestLayout(8), time.Now(), run, nil, batch)
			if singles.Load() != 0 {
				t.Fatalf("retried %d queries after a source admission/cancellation failure", singles.Load())
			}
			for _, result := range results {
				if result.Status != "error" {
					t.Fatalf("failed source returned %+v", result)
				}
			}
		})
	}
}

func TestBoardBatchPlannerRetainsFiveHundredGroupLimit(t *testing.T) {
	layout := boardBatchTestLayout(1)
	layout.Sections[0].Cells = nil
	for row := range 17 {
		cells := make([]tableboard.Cell, 31)
		for column := range cells {
			index := row*31 + column
			cells[column] = tableboard.Cell{Kind: "text"}
			if index < 501 {
				cells[column] = tableboard.Cell{Kind: "formula", MetricID: "metric0", Period: tableboard.PeriodFilterOnly,
					Filters: []tableboard.Filter{{Field: "STORE", Op: "EQ", Value: fmt.Sprintf("store%03d", index)}}}
			}
		}
		layout.Sections[0].Cells = append(layout.Sections[0].Cells, cells)
	}
	var calls atomic.Int32
	run := func(_ context.Context, _ uint, r aggregateRequest, _ time.Time) (map[string]BoardCellResult, error) {
		calls.Add(1)
		if len(r.groupValues) > 500 {
			t.Errorf("query contains %d values", len(r.groupValues))
		}
		return boardBatchTestValues(r), nil
	}
	batch := func(context.Context, uint, []aggregateRequest, time.Time) ([]map[string]BoardCellResult, error) {
		t.Error("incompatible store chunks must not be fused")
		return nil, nil
	}
	results := evaluateBoard(t.Context(), 1, layout, time.Now(), run, nil, batch)
	if calls.Load() != 2 || len(results) != 501 {
		t.Fatalf("queries=%d cells=%d", calls.Load(), len(results))
	}
}

func TestBoardMultifilterGroupRetainsOtherConditions(t *testing.T) {
	m := boardTestMetric()
	m.Dimensions = []string{"STORE", "SEASON"}
	layout := tableboard.Layout{Metrics: []tableboard.Metric{m}, Parameters: []tableboard.Parameter{{ID: "year", Label: "season", Field: "SEASON", MetricID: m.ID, Value: "one"}}}
	s := tableboard.Section{ID: "sales"}
	for _, season := range []string{"one", "two"} {
		var row []tableboard.Cell
		for _, store := range []string{"A", "B", ""} {
			storeFilter := tableboard.Filter{Field: "STORE", Op: "EQ", Value: store}
			if store == "" {
				storeFilter.Op = "IS_NULL"
			}
			seasonFilter := tableboard.Filter{Field: "SEASON", Op: "EQ", Value: season}
			if season == "one" {
				seasonFilter.Value = ""
				seasonFilter.ParameterID = "year"
			}
			row = append(row, tableboard.Cell{Kind: "formula", MetricID: m.ID, Period: tableboard.PeriodFilterOnly, Filters: []tableboard.Filter{storeFilter, seasonFilter}})
		}
		s.Cells = append(s.Cells, row)
	}
	layout.Sections = []tableboard.Section{s}
	for _, batchEnabled := range []bool{false, true} {
		t.Run(fmt.Sprintf("batch=%v", batchEnabled), func(t *testing.T) {
			all := map[[2]string]string{{"A", "one"}: "1", {"B", "one"}: "2", {"", "one"}: "3", {"A", "two"}: "4", {"B", "two"}: "5", {"", "two"}: "6"}
			var singles, batches int
			read := func(r aggregateRequest) (map[string]BoardCellResult, error) {
				if len(r.filters) != 1 || len(r.groupValues) != 2 {
					return nil, fmt.Errorf("incorrect predicate or group count")
				}
				f := r.filters[0]
				out := map[string]BoardCellResult{}
				for _, group := range r.groupValues {
					var k [2]string
					switch {
					case r.groupField == "STORE" && f.Field == "SEASON" && f.Op == "EQ":
						k = [2]string{group, f.Value}
					case r.groupField == "SEASON" && f.Field == "STORE" && f.Op == "IS_NULL":
						k = [2]string{"", group}
					default:
						return nil, fmt.Errorf("incorrect field/predicate %s %+v", r.groupField, f)
					}
					n := all[k]
					out[group] = BoardCellResult{Status: "ok", Value: &n, Matched: 1}
				}
				return out, nil
			}
			run := func(_ context.Context, _ uint, r aggregateRequest, _ time.Time) (map[string]BoardCellResult, error) {
				singles++
				return read(r)
			}
			var batch boardBatchRunner
			if batchEnabled {
				batch = func(_ context.Context, _ uint, rs []aggregateRequest, _ time.Time) ([]map[string]BoardCellResult, error) {
					batches++
					out := make([]map[string]BoardCellResult, len(rs))
					for i, r := range rs {
						var err error
						out[i], err = read(r)
						if err != nil {
							return nil, err
						}
					}
					return out, nil
				}
			}
			cells := evaluateBoard(t.Context(), 1, layout, time.Now(), run, nil, batch)
			for i, c := range cells {
				if c.Status != "ok" || c.Value == nil || *c.Value != strconv.Itoa(i+1) {
					t.Fatalf("cell %s = %+v", c.Address, c)
				}
			}
			if batchEnabled && (singles != 1 || batches != 1) || !batchEnabled && (singles != 3 || batches != 0) {
				t.Fatalf("singles=%d batches=%d", singles, batches)
			}
		})
	}
}
