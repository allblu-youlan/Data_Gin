package data_svc

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"gin-biz-web-api/internal/reportoracle"
	"gin-biz-web-api/internal/requestbody"
)

func TestOpenTmallFailureIncludesNormalizedQueryWithoutFilterValues(t *testing.T) {
	page, size := 3, 25
	for _, tc := range []struct {
		name    string
		dataset reportoracle.TmallDataset
		request requestbody.OpenTmallQueryRequest
		want    []string
	}{
		{"orders", reportoracle.TmallOrders, requestbody.OpenTmallQueryRequest{StartTime: " 2026-12-21 00:00:00 ", EndTime: "2026-12-22 00:00:00", Filters: map[string]string{"SKU_8": "private-sku", "TID": "private-order"}, Page: &page, PageSize: &size}, []string{`dataset=orders`, `time_field="created"`, `start="2026-12-21 00:00:00"`, `end="2026-12-22 00:00:00"`, `page=3`, `page_size=25`, `offset=50`, `filter_fields=[SKU_8 TID]`}},
		{"daily", reportoracle.TmallSycm, requestbody.OpenTmallQueryRequest{StartDate: "2026-12-21", EndDate: "2026-12-21"}, []string{`dataset=sycm`, `start="2026-12-21"`, `end="2026-12-21"`, `page=1`, `offset=0`}},
		{"hourly", reportoracle.TmallQztgHourly, requestbody.OpenTmallQueryRequest{BatchNo: "202612210100"}, []string{`dataset=qztg_hourly`, `batch_no="202612210100"`}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			service := newOpenTmallQueryService(func(ctx context.Context, _ reportoracle.TmallDataset, _ reportoracle.TmallQuery) ([]reportoracle.TmallRow, error) {
				calls++
				if deadline, ok := ctx.Deadline(); !ok || time.Until(deadline) > 10*time.Second {
					t.Fatal("query budget was relaxed")
				}
				return nil, context.DeadlineExceeded
			}, &tmallTestPermissions{allowed: true}, time.Now)
			result, err := service.Query(t.Context(), 17, tc.dataset, tc.request)
			if result != nil || calls != 1 || !errors.Is(err, ErrOpenTmallUnavailable) || !errors.Is(err, context.DeadlineExceeded) {
				t.Fatalf("lost failure or retried query: result=%v calls=%d err=%v", result, calls, err)
			}
			for _, part := range append(tc.want, "service_elapsed_ms=", "query_budget_ms=10000", "query_context_error=") {
				if !strings.Contains(err.Error(), part) {
					t.Errorf("missing %s in %v", part, err)
				}
			}
			for _, private := range []string{"private-sku", "private-order", "SELECT ", "filters=map"} {
				if strings.Contains(err.Error(), private) {
					t.Fatalf("private query contents leaked: %v", err)
				}
			}
		})
	}
}
