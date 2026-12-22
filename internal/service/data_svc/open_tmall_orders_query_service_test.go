package data_svc

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"gin-biz-web-api/internal/openapiadapter"
	"gin-biz-web-api/internal/reportoracle"
	"gin-biz-web-api/internal/requestbody"
)

func TestTmallOrdersServiceNormalizesQueryAndPaginates(t *testing.T) {
	permissions := &tmallTestPermissions{allowed: true}
	size := 1
	service := newOpenTmallQueryService(func(ctx context.Context, dataset reportoracle.TmallDataset, q reportoracle.TmallQuery) ([]reportoracle.TmallRow, error) {
		if dataset != reportoracle.TmallOrders || q.TimeField != "created" || q.StartTime != "2026-11-06 00:00:00" || q.EndTime != "2026-11-07 00:00:00" || q.PageSize != 1 {
			t.Fatalf("query=%+v dataset=%s", q, dataset)
		}
		if deadline, ok := ctx.Deadline(); !ok || time.Until(deadline) > 10*time.Second {
			t.Fatal("missing deadline")
		}
		payment := json.Number("123456789.12345678")
		return []reportoracle.TmallRow{{"PAYMENT": payment}, {"PAYMENT": nil}}, nil
	}, permissions, time.Now)
	result, err := service.Query(t.Context(), 17, reportoracle.TmallOrders, requestbody.OpenTmallQueryRequest{StartTime: " 2026-11-06 00:00:00 ", EndTime: "2026-11-07 00:00:00", PageSize: &size})
	if err != nil {
		t.Fatal(err)
	}
	if permissions.permission != "tmall.orders.read" || len(result.Items) != 1 || !result.Pagination.HasMore || result.Items[0]["PAYMENT"] != json.Number("123456789.12345678") {
		t.Fatalf("result=%+v permission=%s", result, permissions.permission)
	}
}

func TestTmallOrdersServiceRejectsMissingRangeAndUnauthorized(t *testing.T) {
	for _, allowed := range []bool{true, false} {
		service := newOpenTmallQueryService(func(context.Context, reportoracle.TmallDataset, reportoracle.TmallQuery) ([]reportoracle.TmallRow, error) {
			t.Fatal("rejected request reached Oracle")
			return nil, nil
		}, &tmallTestPermissions{allowed: allowed}, time.Now)
		_, err := service.Query(t.Context(), 17, reportoracle.TmallOrders, requestbody.OpenTmallQueryRequest{})
		want := ErrOpenTmallForbidden
		if allowed {
			want = ErrOpenTmallInvalidQuery
		}
		if !errors.Is(err, want) {
			t.Fatalf("error=%v want=%v", err, want)
		}
	}
}

func TestTmallOrdersServiceHidesDefaultColumnsOnlyForNativeCalls(t *testing.T) {
	for _, sourceResponse := range []bool{false, true} {
		name := "native defaults"
		if sourceResponse {
			name = "configured source response"
		}
		t.Run(name, func(t *testing.T) {
			ctx := t.Context()
			if sourceResponse {
				ctx = openapiadapter.WithSourceResponse(ctx)
			}
			service := newOpenTmallQueryService(func(queryCtx context.Context, dataset reportoracle.TmallDataset, query reportoracle.TmallQuery) ([]reportoracle.TmallRow, error) {
				if openapiadapter.IsSourceResponse(queryCtx) != sourceResponse {
					t.Fatal("source response marker lost through query timeout")
				}
				row := reportoracle.TmallRow{}
				for _, column := range reportoracle.TmallColumns(reportoracle.TmallOrders) {
					row[column.Name] = "source-" + column.Name
				}
				return []reportoracle.TmallRow{row}, nil
			}, &tmallTestPermissions{allowed: true}, time.Now)
			result, err := service.Query(ctx, 17, reportoracle.TmallOrders, requestbody.OpenTmallQueryRequest{StartTime: "2026-12-22 00:00:00", EndTime: "2026-12-23 00:00:00"})
			if err != nil {
				t.Fatal(err)
			}
			want := 27
			if sourceResponse {
				want = 36
			}
			if len(result.Items[0]) != want {
				t.Fatalf("response has %d columns, want %d", len(result.Items[0]), want)
			}
			for _, hidden := range []string{"ID", "ETL_PLATFORM_JSON_ID", "MAINORDER_CREATED", "MAINORDER_MODIFIED", "SYCM_DIVIDE_ORDER_FEE", "CREATED_ADS", "MODIFIED_ADS", "DWD_TM_ORDERS_ID", "DWD_TM_ORDERS_ITEM_ID"} {
				value, exists := result.Items[0][hidden]
				if exists != sourceResponse || (exists && value != "source-"+hidden) {
					t.Errorf("%s = %v, present=%v", hidden, value, exists)
				}
			}
			if result.Items[0]["PAYMENT"] != "source-PAYMENT" || result.Items[0]["SYCM_PAYMENT"] != "source-SYCM_PAYMENT" {
				t.Fatal("business amount columns were altered")
			}
		})
	}
}

func TestTmallOrdersSourceResponseMarkerCannotBypassPermission(t *testing.T) {
	service := newOpenTmallQueryService(func(context.Context, reportoracle.TmallDataset, reportoracle.TmallQuery) ([]reportoracle.TmallRow, error) {
		t.Fatal("source response marker bypassed permission")
		return nil, nil
	}, &tmallTestPermissions{allowed: false}, time.Now)
	_, err := service.Query(openapiadapter.WithSourceResponse(t.Context()), 17, reportoracle.TmallOrders, requestbody.OpenTmallQueryRequest{StartTime: "2026-12-22 00:00:00", EndTime: "2026-12-23 00:00:00"})
	if !errors.Is(err, ErrOpenTmallForbidden) {
		t.Fatalf("permission error = %v", err)
	}
}
