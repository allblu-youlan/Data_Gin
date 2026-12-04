package data_svc

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"gin-biz-web-api/internal/dao/data_dao"
	"gin-biz-web-api/internal/requestbody"
	"gin-biz-web-api/internal/service/auth_svc"
	"gin-biz-web-api/model"
)

type fakeOpenBojunOrderReader struct {
	query      data_dao.OpenBojunOrderQuery
	orders     []data_dao.OpenBojunOrderRow
	calls      int
	maxID      uint
	countCalls int
	countErr   error
}

type concurrentOpenBojunOrderReader struct {
	fakeOpenBojunOrderReader
	countLoads atomic.Int32
}

func (reader *concurrentOpenBojunOrderReader) CountOpenOrders(ctx context.Context, _ data_dao.OpenBojunOrderQuery) (int64, error) {
	reader.countLoads.Add(1)
	select {
	case <-time.After(20 * time.Millisecond):
		return 42, nil
	case <-ctx.Done():
		return 0, ctx.Err()
	}
}

func TestOpenBojunOrderCountCoalescesConcurrentMisses(t *testing.T) {
	orders := &concurrentOpenBojunOrderReader{}
	service := newOpenBojunOrderQueryService(orders, &fakeOpenBojunPermissionReader{allowed: true}, time.Now)
	query := data_dao.OpenBojunOrderQuery{StartBillDate: 20261001, EndBillDate: 20261031}
	start := make(chan struct{})
	var workers sync.WaitGroup
	for range 32 {
		workers.Add(1)
		go func() {
			defer workers.Done()
			<-start
			count, err := service.countOpenOrders(t.Context(), query)
			if err != nil || count != 42 {
				t.Errorf("count=%d error=%v, want 42", count, err)
			}
		}()
	}
	close(start)
	workers.Wait()
	if calls := orders.countLoads.Load(); calls != 1 {
		t.Fatalf("concurrent count queries=%d, want 1", calls)
	}
}

func (reader *fakeOpenBojunOrderReader) MaxOpenOrderID(_ context.Context, query data_dao.OpenBojunOrderQuery) (uint, error) {
	reader.query = query
	if reader.maxID != 0 {
		return reader.maxID, nil
	}
	for _, order := range reader.orders {
		if order.ID > reader.maxID {
			reader.maxID = order.ID
		}
	}
	return reader.maxID, nil
}

func (reader *fakeOpenBojunOrderReader) CountOpenOrders(context.Context, data_dao.OpenBojunOrderQuery) (int64, error) {
	reader.countCalls++
	return int64(len(reader.orders)), reader.countErr
}

func (reader *fakeOpenBojunOrderReader) ListOpenOrders(
	_ context.Context,
	query data_dao.OpenBojunOrderQuery,
) ([]data_dao.OpenBojunOrderRow, error) {
	reader.calls++
	reader.query = query
	return reader.orders, nil
}

type fakeOpenBojunPermissionReader struct {
	allowed    bool
	permission string
	err        error
	calls      int
}

func (reader *fakeOpenBojunPermissionReader) HasPermission(
	_ context.Context,
	_ uint,
	permission string,
	_ time.Time,
) (bool, error) {
	reader.calls++
	reader.permission = permission
	return reader.allowed, reader.err
}

func TestOpenBojunOrderQueryCachesCountAcrossCursorPages(t *testing.T) {
	orders := &fakeOpenBojunOrderReader{orders: []data_dao.OpenBojunOrderRow{
		{ID: 9, BillDate: 20260915},
		{ID: 8, BillDate: 20260914},
	}}
	permissions := &fakeOpenBojunPermissionReader{allowed: true}
	now := time.Date(2026, 9, 16, 10, 0, 0, 123456789, time.UTC)
	service := newOpenBojunOrderQueryService(orders, permissions, func() time.Time { return now })
	request := requestbody.OpenBojunOrderQueryRequest{StartDate: "2026-09-01", EndDate: "2026-09-16", PageSize: 1}
	first, err := service.Query(t.Context(), 17, request)
	if err != nil || first.Pagination.NextCursor == "" {
		t.Fatalf("first page=%+v err=%v", first, err)
	}
	request.Cursor = first.Pagination.NextCursor
	second, err := service.Query(t.Context(), 17, request)
	if err != nil || second.Pagination.TotalItems != 2 || second.Pagination.TotalPages != 2 || second.Pagination.Page != 2 {
		t.Fatalf("second page=%+v err=%v", second, err)
	}
	if orders.countCalls != 1 || orders.calls != 2 || permissions.calls != 2 {
		t.Fatalf("count=%d list=%d authorization=%d", orders.countCalls, orders.calls, permissions.calls)
	}
	request.Cursor, request.PageSize = "", 2
	resized, err := service.Query(t.Context(), 17, request)
	if err != nil || resized.Pagination.TotalItems != 2 || resized.Pagination.TotalPages != 1 || orders.countCalls != 1 {
		t.Fatalf("resized page=%+v count=%d err=%v", resized, orders.countCalls, err)
	}
	permissions.allowed = false
	if _, err := service.Query(t.Context(), 17, request); !errors.Is(err, ErrOpenBojunOrderForbidden) {
		t.Fatalf("cached count bypassed authorization: %v", err)
	}
}

func TestOpenBojunOrderQueryDoesNotCacheCountFailures(t *testing.T) {
	orders := &fakeOpenBojunOrderReader{countErr: errors.New("database unavailable")}
	now := time.Date(2026, 9, 16, 10, 0, 0, 0, time.UTC)
	service := newOpenBojunOrderQueryService(orders, &fakeOpenBojunPermissionReader{allowed: true}, func() time.Time { return now })
	request := requestbody.OpenBojunOrderQueryRequest{StartDate: "2026-09-01", EndDate: "2026-09-16"}
	if _, err := service.Query(t.Context(), 17, request); !errors.Is(err, orders.countErr) {
		t.Fatalf("failed count error=%v", err)
	}
	orders.countErr = nil
	for range 2 {
		result, err := service.Query(t.Context(), 17, request)
		if err != nil || result.Pagination.TotalItems != 0 {
			t.Fatalf("recovered count=%+v err=%v", result, err)
		}
	}
	if orders.countCalls != 2 {
		t.Fatalf("count calls=%d, want failed attempt plus one successful count", orders.countCalls)
	}
}

func TestOpenBojunOrderCountCacheSeparatesAuthorizedScopes(t *testing.T) {
	orders := &fakeOpenBojunOrderReader{maxID: 100, orders: []data_dao.OpenBojunOrderRow{{}}}
	scope := &fakeOpenBojunOrderDetailMallScope{codes: []string{"MALL-A"}}
	now := time.Date(2026, 9, 16, 10, 0, 0, 0, time.UTC)
	service := newOpenBojunOrderQueryService(orders, &fakeOpenBojunPermissionReader{allowed: true}, func() time.Time { return now })
	service.mallScope = scope
	request := requestbody.OpenBojunOrderQueryRequest{StartDate: "2026-09-01", EndDate: "2026-09-16"}
	if _, err := service.Query(t.Context(), 17, request); err != nil {
		t.Fatal(err)
	}
	scope.codes = []string{"MALL-B"}
	orders.orders = append(orders.orders, data_dao.OpenBojunOrderRow{})
	for range 2 {
		result, err := service.Query(t.Context(), 18, request)
		if err != nil || result.Pagination.TotalItems != 2 {
			t.Fatalf("second scope result=%+v err=%v", result, err)
		}
	}
	if orders.countCalls != 2 || scope.calls != 3 {
		t.Fatalf("count=%d scope=%d", orders.countCalls, scope.calls)
	}
	scope.err = auth_svc.ErrMallScopeForbidden
	if _, err := service.Query(t.Context(), 18, request); !errors.Is(err, ErrOpenBojunOrderForbidden) {
		t.Fatalf("cached count bypassed revoked scope: %v", err)
	}
}

func TestOpenBojunOrderCountCacheSeparatesFiltersAndSnapshots(t *testing.T) {
	for _, test := range []struct {
		name   string
		change func(*requestbody.OpenBojunOrderQueryRequest, *fakeOpenBojunOrderReader, *time.Time)
	}{
		{"completed start", func(r *requestbody.OpenBojunOrderQueryRequest, _ *fakeOpenBojunOrderReader, _ *time.Time) {
			r.StartTime = "2026-09-02 00:00:00"
		}},
		{"completed end", func(r *requestbody.OpenBojunOrderQueryRequest, _ *fakeOpenBojunOrderReader, _ *time.Time) {
			r.EndTime = "2026-09-15 00:00:00"
		}},
		{"bill date start", func(r *requestbody.OpenBojunOrderQueryRequest, _ *fakeOpenBojunOrderReader, _ *time.Time) {
			r.StartDate = "2026-09-02"
		}},
		{"bill date end", func(r *requestbody.OpenBojunOrderQueryRequest, _ *fakeOpenBojunOrderReader, _ *time.Time) {
			r.EndDate = "2026-09-15"
		}},
		{"mall", func(r *requestbody.OpenBojunOrderQueryRequest, _ *fakeOpenBojunOrderReader, _ *time.Time) {
			r.MallCodes = []string{"MALL-B"}
		}},
		{"order type", func(r *requestbody.OpenBojunOrderQueryRequest, _ *fakeOpenBojunOrderReader, _ *time.Time) {
			r.OrderTypes = []string{"RET"}
		}},
		{"updated mode", func(r *requestbody.OpenBojunOrderQueryRequest, _ *fakeOpenBojunOrderReader, _ *time.Time) {
			r.StartTime, r.EndTime, r.StartDate, r.EndDate = "", "", "", ""
			r.UpdatedStartTime, r.UpdatedEndTime = "2026-09-01 00:00:00", "2026-09-16 00:00:00"
		}},
		{"snapshot ID", func(_ *requestbody.OpenBojunOrderQueryRequest, orders *fakeOpenBojunOrderReader, _ *time.Time) {
			orders.maxID++
		}},
		{"snapshot time", func(_ *requestbody.OpenBojunOrderQueryRequest, _ *fakeOpenBojunOrderReader, now *time.Time) {
			*now = now.Add(time.Second)
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			orders := &fakeOpenBojunOrderReader{maxID: 100, orders: []data_dao.OpenBojunOrderRow{{}}}
			now := time.Date(2026, 9, 16, 10, 0, 0, 0, time.UTC)
			service := newOpenBojunOrderQueryService(orders, &fakeOpenBojunPermissionReader{allowed: true}, func() time.Time { return now })
			request := requestbody.OpenBojunOrderQueryRequest{
				StartTime: "2026-09-01 00:00:00", EndTime: "2026-09-16 00:00:00",
				StartDate: "2026-09-01", EndDate: "2026-09-16", MallCodes: []string{"MALL-A"}, OrderTypes: []string{"CMR"},
			}
			if _, err := service.Query(t.Context(), 17, request); err != nil {
				t.Fatal(err)
			}
			test.change(&request, orders, &now)
			orders.orders = append(orders.orders, data_dao.OpenBojunOrderRow{})
			result, err := service.Query(t.Context(), 17, request)
			if err != nil || result.Pagination.TotalItems != 2 || orders.countCalls != 2 {
				t.Fatalf("changed query result=%+v count=%d err=%v", result, orders.countCalls, err)
			}
		})
	}
}

func TestOpenBojunOrderCountCacheSupportsLegacyCursors(t *testing.T) {
	for _, version := range []int{0, 2} {
		t.Run(fmt.Sprintf("version %d", version), func(t *testing.T) {
			orders := &fakeOpenBojunOrderReader{}
			service := newOpenBojunOrderQueryService(orders, &fakeOpenBojunPermissionReader{allowed: true}, time.Now)
			request := requestbody.OpenBojunOrderQueryRequest{StartDate: "2026-09-01", EndDate: "2026-09-16"}
			query, _, pageSize, err := normalizeOpenBojunOrderQuery(request)
			if err != nil {
				t.Fatal(err)
			}
			cursor := openBojunOrderCursor{Version: version, BillDate: 20260915, ID: 9, Page: 2}
			if version == 2 {
				cursor.QueryHash = openBojunOrderQueryHash(query, pageSize)
			}
			for page := 2; page <= 3; page++ {
				cursor.ID--
				cursor.Page = page
				request.Cursor, err = encodeOpenBojunOrderCursor(cursor)
				if err != nil {
					t.Fatal(err)
				}
				result, err := service.Query(t.Context(), 17, request)
				if err != nil || result.Pagination.Page != page {
					t.Fatalf("legacy page=%+v err=%v", result, err)
				}
			}
			if orders.countCalls != 1 {
				t.Fatalf("legacy count calls=%d", orders.countCalls)
			}
		})
	}
}

func TestOpenBojunOrderQueryServiceReturnsSanitizedCursorPage(t *testing.T) {
	completedAt := time.Date(2026, 7, 3, 12, 40, 27, 0, time.FixedZone("Asia/Shanghai", 8*60*60))
	olderCompletedAt := completedAt.Add(-time.Hour)
	orders := &fakeOpenBojunOrderReader{orders: []data_dao.OpenBojunOrderRow{
		{
			ID: 9, DocNo: "B001", OtherDocNo: "EXT001",
			OrderPhone: "18616613488",
			BillDate:   20260703, CompletedAt: &completedAt, StoreCode: "ABCN001P012", StoreName: "前滩",
			OrderTypeCode: "CMR", OrderTypeName: "正常零售", TotalLines: 1,
			TotalAmtList: "500", TotalAmtActual: "446.4", PaidAmount: "446.4", PushAmount: "420", AvgDiscount: "0.8928",
			ItemsJSON: `[{
				"no":"SKU001","mProductName":"商品","qty":2,"totAmtActual":446.4,"vipno":"secret",
				"type":1,"docno":"B001","amtAcc":446.4,"value1":"中灰","value2":"130CM",
				"markdis":0,"discount":0.8928,"pricelist":250,"prodColor":"SKU001-COLOR",
				"totAmtAcc":446.4,"totAmtList":500,"dmAmtRetail":null,"priceactual":223.2,
				"productValue":"儿童|长裤"
			}]`,
			PayItemsJSON: `[{"cPaywayId":25,"payamount":446.4,"cPaywayName":"支付宝"}]`,
		},
		{ID: 8, DocNo: "B002", BillDate: 20260702, CompletedAt: &olderCompletedAt},
	}}
	permissions := &fakeOpenBojunPermissionReader{allowed: true}
	service := newOpenBojunOrderQueryService(orders, permissions, time.Now)
	result, err := service.Query(t.Context(), 17, requestbody.OpenBojunOrderQueryRequest{
		StartTime: "2026-07-01 00:00:00", EndTime: "2026-08-01 00:00:00",
		MallCodes:  []string{" abcn001p012 ", "ABCN001P012"},
		OrderTypes: []string{"cmr"}, PageSize: 1,
	})
	if err != nil {
		t.Fatalf("Query() error=%v", err)
	}
	if permissions.permission != model.PermissionBojunOrderRead || orders.calls != 1 {
		t.Fatalf("permission=%q calls=%d", permissions.permission, orders.calls)
	}
	if orders.query.StartCompletedAt.Format(openBojunOrderDateTimeFormat) != "2026-07-01 00:00:00" ||
		orders.query.EndCompletedAt.Format(openBojunOrderDateTimeFormat) != "2026-08-01 00:00:00" ||
		len(orders.query.StoreCodes) != 1 || orders.query.StoreCodes[0] != "ABCN001P012" ||
		orders.query.Limit != 2 {
		t.Fatalf("query=%+v", orders.query)
	}
	if len(result.Items) != 1 || result.Items[0].OrderDate != "2026-07-03 00:00:00" ||
		result.Items[0].OrderPhone != "18616613488" ||
		result.Items[0].CompletedAt == nil || *result.Items[0].CompletedAt != "2026-07-03 12:40:27" ||
		result.Items[0].MallCode != "ABCN001P012" || result.Items[0].MallName != "前滩" ||
		result.Items[0].ActualAmount != "446.4" || result.Items[0].BusinessAmount != "446.4" ||
		result.Items[0].PerformanceAmount != "420" || len(result.Items[0].Items) != 1 ||
		result.Items[0].Items[0].SKUNo != "SKU001" ||
		result.Items[0].Items[0].ProductName != "商品" ||
		result.Items[0].Items[0].Quantity != "2" ||
		result.Items[0].Items[0].ActualAmount != "446.4" ||
		result.Items[0].Items[0].Type == nil || *result.Items[0].Items[0].Type != "1" ||
		result.Items[0].Items[0].DocNo != "B001" ||
		result.Items[0].Items[0].AmtAcc == nil || *result.Items[0].Items[0].AmtAcc != "446.4" ||
		result.Items[0].Items[0].Value1 != "中灰" ||
		result.Items[0].Items[0].Value2 != "130CM" ||
		result.Items[0].Items[0].MarkDis == nil || *result.Items[0].Items[0].MarkDis != "0" ||
		result.Items[0].Items[0].Discount == nil || *result.Items[0].Items[0].Discount != "0.8928" ||
		result.Items[0].Items[0].PriceList == nil || *result.Items[0].Items[0].PriceList != "250" ||
		result.Items[0].Items[0].ProductColor != "SKU001-COLOR" ||
		result.Items[0].Items[0].TotalAmtAcc == nil || *result.Items[0].Items[0].TotalAmtAcc != "446.4" ||
		result.Items[0].Items[0].TotalListAmount == nil || *result.Items[0].Items[0].TotalListAmount != "500" ||
		result.Items[0].Items[0].DMAmtRetail != nil ||
		result.Items[0].Items[0].ActualPrice == nil || *result.Items[0].Items[0].ActualPrice != "223.2" ||
		result.Items[0].Items[0].ProductValue != "儿童|长裤" ||
		!result.Items[0].ItemsMeta.Complete || result.Items[0].ItemsMeta.Status != "COMPLETE" ||
		result.Items[0].ItemsMeta.ExpectedCount == nil || *result.Items[0].ItemsMeta.ExpectedCount != 1 ||
		result.Items[0].ItemsMeta.SourceCount == nil || *result.Items[0].ItemsMeta.SourceCount != 1 ||
		result.Items[0].ItemsMeta.ReturnedCount != 1 ||
		len(result.Items[0].Payments) != 1 ||
		result.Items[0].Payments[0].PaymentMethodName != "支付宝" ||
		result.Items[0].Payments[0].Amount == nil || *result.Items[0].Payments[0].Amount != "446.4" ||
		!result.Items[0].PaymentsMeta.Complete || result.Items[0].PaymentsMeta.Status != "COMPLETE" ||
		result.Items[0].PaymentsMeta.SourceCount == nil || *result.Items[0].PaymentsMeta.SourceCount != 1 ||
		result.Items[0].PaymentsMeta.ReturnedCount != 1 {
		t.Fatalf("result=%+v", result)
	}
	if !result.Pagination.HasMore || result.Pagination.NextCursor == "" {
		t.Fatalf("pagination=%+v", result.Pagination)
	}
	if result.Pagination.Page != 1 || result.Pagination.PageSize != 1 || result.Pagination.CurrentItems != 1 ||
		result.Pagination.TotalItems != 2 || result.Pagination.TotalPages != 2 {
		t.Fatalf("pagination totals=%+v", result.Pagination)
	}
	payload, err := json.Marshal(result)
	if err != nil {
		t.Fatalf("marshal result: %v", err)
	}
	if !strings.Contains(string(payload), `"order_phone":"18616613488"`) {
		t.Fatalf("response missing order_phone: %s", payload)
	}
	if strings.Contains(string(payload), `"totalQuantity"`) {
		t.Fatalf("response unexpectedly contains totalQuantity: %s", payload)
	}
	for _, field := range []string{
		`"businessAmount":446.4`, `"performanceAmount":420`,
		`"type":1`, `"docNo":"B001"`, `"amtAcc":446.4`, `"value1":"中灰"`,
		`"value2":"130CM"`, `"markDis":0`, `"discount":0.8928`,
		`"priceList":250`, `"productColor":"SKU001-COLOR"`,
		`"totalAmtAcc":446.4`, `"totalListAmount":500`, `"dmAmtRetail":null`,
		`"actualPrice":223.2`, `"productValue":"儿童|长裤"`,
		`"itemsMeta":{"complete":true,"status":"COMPLETE","expectedCount":1,"sourceCount":1,"returnedCount":1}`,
		`"payments":[`, `"paymentMethodName":"支付宝"`, `"amount":446.4`,
		`"paymentsMeta":{"complete":true,"status":"COMPLETE","expectedCount":null,"sourceCount":1,"returnedCount":1}`,
	} {
		if !strings.Contains(string(payload), field) {
			t.Fatalf("response missing %s: %s", field, payload)
		}
	}
	for _, sensitive := range []string{"member-secret", "must-not-leak", "vipno", "cPaywayId"} {
		if strings.Contains(string(payload), sensitive) {
			t.Fatalf("response leaked %q: %s", sensitive, payload)
		}
	}
	cursor, err := decodeOpenBojunOrderCursor(result.Pagination.NextCursor)
	if err != nil || cursor.Version != 3 || len(cursor.QueryHash) != sha256.Size*2 ||
		cursor.CompletedAtUnix != completedAt.Unix() || cursor.BillDate != 0 || cursor.ID != 9 || cursor.Page != 2 {
		t.Fatalf("cursor=%+v error=%v", cursor, err)
	}
}

func TestOpenBojunOrderQueryServiceRestoresSnapshotFromCursor(t *testing.T) {
	snapshotAt := time.Date(2026, 9, 16, 10, 0, 0, 0, time.UTC)
	request := requestbody.OpenBojunOrderQueryRequest{
		StartTime: "2026-09-01 00:00:00", EndTime: "2026-09-17 00:00:00", PageSize: 10,
	}
	query, _, pageSize, err := normalizeOpenBojunOrderQuery(request)
	if err != nil {
		t.Fatalf("normalize initial query: %v", err)
	}
	request.Cursor, err = encodeOpenBojunOrderCursor(openBojunOrderCursor{
		Version: 3, QueryHash: openBojunOrderQueryHash(query, pageSize),
		CompletedAtUnix: time.Date(2026, 9, 15, 9, 0, 0, 0, time.FixedZone("Asia/Shanghai", 8*60*60)).Unix(),
		ID:              90, Page: 2, SnapshotMaxID: 100, SnapshotAtUnix: snapshotAt.Unix(),
	})
	if err != nil {
		t.Fatalf("encode cursor: %v", err)
	}
	restored, page, _, err := normalizeOpenBojunOrderQuery(request)
	if err != nil {
		t.Fatalf("normalize continued query: %v", err)
	}
	if restored.SnapshotMaxID == nil || *restored.SnapshotMaxID != 100 ||
		!restored.SnapshotAt.Equal(snapshotAt) || page != 2 {
		t.Fatalf("query=%+v page=%d", restored, page)
	}
}

func TestOpenBojunOrderQueryServiceRejectsInvalidFiltersBeforeDAO(t *testing.T) {
	orders := &fakeOpenBojunOrderReader{}
	service := newOpenBojunOrderQueryService(
		orders,
		&fakeOpenBojunPermissionReader{allowed: true},
		time.Now,
	)
	tests := []requestbody.OpenBojunOrderQueryRequest{
		{},
		{StartTime: "2026-07-01 00:00:00"},
		{StartTime: "2026-07-31 00:00:00", EndTime: "2026-07-01 00:00:00"},
		{StartTime: "2026-07-01 00:00:00", EndTime: "2026-08-01 00:00:01"},
		{StartTime: "2026-07-01", EndTime: "2026-07-31 00:00:00"},
		{StartTime: "2026-07-01 00:00:00", EndTime: "2026-07-31 00:00:00", MallCodes: []string{"bad code"}},
		{StartTime: "2026-07-01 00:00:00", EndTime: "2026-07-31 00:00:00", MallCodes: []string{"A"}, StoreCodes: []string{"B"}},
		{StartTime: "2026-07-01 00:00:00", EndTime: "2026-07-31 00:00:00", UpdatedStartTime: "2026-07-01 00:00:00", UpdatedEndTime: "2026-07-31 00:00:00"},
		{UpdatedStartTime: "2026-07-01 00:00:00", UpdatedEndTime: "2026-07-31 00:00:00", StartDate: "2026-07-01", EndDate: "2026-07-31"},
		{StartTime: "2026-07-01 00:00:00", EndTime: "2026-07-31 00:00:00", OrderTypes: []string{"OTHER"}},
		{StartTime: "2026-07-01 00:00:00", EndTime: "2026-07-31 00:00:00", PageSize: 101},
	}
	for _, request := range tests {
		if _, err := service.Query(t.Context(), 17, request); err == nil {
			t.Fatalf("Query(%+v) error=nil", request)
		}
	}
	if orders.calls != 0 {
		t.Fatalf("DAO calls=%d", orders.calls)
	}
}

func TestNormalizeOpenBojunOrderQueryCombinesBillDateAndCompletedAt(t *testing.T) {
	query, _, _, err := normalizeOpenBojunOrderQuery(requestbody.OpenBojunOrderQueryRequest{
		StartDate: "2026-07-11", EndDate: "2026-07-11",
		StartTime: "2026-07-11 00:00:00", EndTime: "2026-07-11 13:00:00",
	})
	if err != nil {
		t.Fatalf("normalize combined query: %v", err)
	}
	if query.StartBillDate != 20260711 || query.EndBillDate != 20260711 ||
		query.StartCompletedAt.Format(openBojunOrderDateTimeFormat) != "2026-07-11 00:00:00" ||
		query.EndCompletedAt.Format(openBojunOrderDateTimeFormat) != "2026-07-11 13:00:00" {
		t.Fatalf("query=%+v", query)
	}
}

func TestOpenBojunOrderQueryHashPreservesSingleModeContract(t *testing.T) {
	location := time.FixedZone("Asia/Shanghai", 8*60*60)
	query := data_dao.OpenBojunOrderQuery{
		StartCompletedAt: time.Date(2026, 7, 11, 0, 0, 0, 0, location),
		EndCompletedAt:   time.Date(2026, 7, 12, 0, 0, 0, 0, location),
		StoreCodes:       []string{"ABCN001P014"},
		OrderTypes:       []string{"CMR"},
	}
	payload := strings.Join([]string{
		"completedAt", "2026-07-11 00:00:00", "2026-07-12 00:00:00", "ABCN001P014", "CMR", "50",
	}, "|")
	expected := sha256.Sum256([]byte(payload))
	if got := openBojunOrderQueryHash(query, 50); got != fmt.Sprintf("%x", expected) {
		t.Fatalf("hash=%q want=%x", got, expected)
	}
}

func TestNormalizeOpenBojunOrderQuerySupportsUpdatedAtMode(t *testing.T) {
	request := requestbody.OpenBojunOrderQueryRequest{
		UpdatedStartTime: "2026-09-15 00:00:00", UpdatedEndTime: "2026-09-16 00:00:00", PageSize: 10,
	}
	query, _, pageSize, err := normalizeOpenBojunOrderQuery(request)
	if err != nil {
		t.Fatalf("normalize updated query: %v", err)
	}
	request.Cursor, err = encodeOpenBojunOrderCursor(openBojunOrderCursor{
		Version: 3, QueryHash: openBojunOrderQueryHash(query, pageSize), UpdatedAtUnix: query.EndUpdatedAt - 1,
		ID: 90, Page: 2, SnapshotMaxID: 100, SnapshotAtUnix: query.EndUpdatedAt,
	})
	if err != nil {
		t.Fatalf("encode cursor: %v", err)
	}
	restored, page, _, err := normalizeOpenBojunOrderQuery(request)
	if err != nil {
		t.Fatalf("normalize continued updated query: %v", err)
	}
	if restored.BeforeUpdatedAt != query.EndUpdatedAt-1 || restored.SnapshotMaxID == nil ||
		*restored.SnapshotMaxID != 100 || page != 2 {
		t.Fatalf("query=%+v page=%d", restored, page)
	}
}

func TestOpenBojunOrderQueryServiceAllowsOmittedMallCodes(t *testing.T) {
	orders := &fakeOpenBojunOrderReader{orders: []data_dao.OpenBojunOrderRow{}}
	service := newOpenBojunOrderQueryService(
		orders,
		&fakeOpenBojunPermissionReader{allowed: true},
		time.Now,
	)
	result, err := service.Query(t.Context(), 17, requestbody.OpenBojunOrderQueryRequest{
		StartTime: "2026-07-11 00:00:00",
		EndTime:   "2026-07-12 00:00:00",
	})
	if err != nil {
		t.Fatalf("Query() error=%v", err)
	}
	if len(orders.query.StoreCodes) != 0 || result.Pagination.CurrentItems != 0 || result.Items == nil {
		t.Fatalf("query=%+v result=%+v", orders.query, result)
	}
}

func TestNormalizeOpenBojunOrderQueryAcceptsLegacyAliases(t *testing.T) {
	query, page, pageSize, err := normalizeOpenBojunOrderQuery(requestbody.OpenBojunOrderQueryRequest{
		StartDate:  "2026-07-01",
		EndDate:    "2026-07-31",
		StoreCodes: []string{"abcn001p012"},
	})
	if err != nil {
		t.Fatalf("normalizeOpenBojunOrderQuery() error=%v", err)
	}
	if query.StartBillDate != 20260701 || query.EndBillDate != 20260731 ||
		len(query.StoreCodes) != 1 || query.StoreCodes[0] != "ABCN001P012" || page != 1 || pageSize != 50 {
		t.Fatalf("query=%+v page=%d pageSize=%d", query, page, pageSize)
	}
}

func TestNormalizeOpenBojunOrderQueryRejectsCursorAfterFiltersChange(t *testing.T) {
	request := requestbody.OpenBojunOrderQueryRequest{
		StartTime: "2026-07-11 00:00:00",
		EndTime:   "2026-07-12 00:00:00",
		MallCodes: []string{"ABCN001P014"},
		PageSize:  10,
	}
	query, _, pageSize, err := normalizeOpenBojunOrderQuery(request)
	if err != nil {
		t.Fatalf("normalize initial query: %v", err)
	}
	completedAt := time.Date(2026, 7, 11, 10, 31, 22, 0, time.FixedZone("Asia/Shanghai", 8*60*60))
	request.Cursor, err = encodeOpenBojunOrderCursor(openBojunOrderCursor{
		Version:         2,
		QueryHash:       openBojunOrderQueryHash(query, pageSize),
		CompletedAtUnix: completedAt.Unix(),
		ID:              9,
		Page:            2,
	})
	if err != nil {
		t.Fatalf("encode cursor: %v", err)
	}
	request.PageSize = 20
	if _, _, _, err := normalizeOpenBojunOrderQuery(request); err == nil {
		t.Fatal("normalizeOpenBojunOrderQuery() accepted a cursor for different filters")
	}
}

func TestNormalizeOpenBojunOrderQueryRestoresCompletedAtCursor(t *testing.T) {
	request := requestbody.OpenBojunOrderQueryRequest{
		StartTime: "2026-07-11 00:00:00",
		EndTime:   "2026-07-12 00:00:00",
		PageSize:  10,
	}
	query, _, pageSize, err := normalizeOpenBojunOrderQuery(request)
	if err != nil {
		t.Fatalf("normalize initial query: %v", err)
	}
	completedAt := time.Date(2026, 7, 11, 10, 31, 22, 0, time.FixedZone("Asia/Shanghai", 8*60*60))
	request.Cursor, err = encodeOpenBojunOrderCursor(openBojunOrderCursor{
		Version:         2,
		QueryHash:       openBojunOrderQueryHash(query, pageSize),
		CompletedAtUnix: completedAt.Unix(),
		ID:              9,
		Page:            2,
	})
	if err != nil {
		t.Fatalf("encode cursor: %v", err)
	}
	continued, page, _, err := normalizeOpenBojunOrderQuery(request)
	if err != nil {
		t.Fatalf("normalize continued query: %v", err)
	}
	if continued.BeforeCompletedAt == nil || !continued.BeforeCompletedAt.Equal(completedAt) ||
		continued.BeforeID != 9 || page != 2 {
		t.Fatalf("query=%+v page=%d", continued, page)
	}
}

func TestNormalizeOpenBojunOrderQueryRejectsLegacyCursorForCompletedAtQuery(t *testing.T) {
	cursor, err := encodeOpenBojunOrderCursor(openBojunOrderCursor{
		BillDate: 20260711,
		ID:       9,
		Page:     2,
	})
	if err != nil {
		t.Fatalf("encode legacy cursor: %v", err)
	}
	_, _, _, err = normalizeOpenBojunOrderQuery(requestbody.OpenBojunOrderQueryRequest{
		StartTime: "2026-07-11 00:00:00",
		EndTime:   "2026-07-12 00:00:00",
		Cursor:    cursor,
	})
	if err == nil {
		t.Fatal("normalizeOpenBojunOrderQuery() accepted a legacy cursor for completed-at mode")
	}
}

func TestFormatOpenBojunCompletedAtUsesShanghaiTime(t *testing.T) {
	completedAt := time.Date(2026, 7, 11, 2, 31, 22, 0, time.UTC)
	formatted := formatOpenBojunCompletedAt(&completedAt)
	if formatted == nil || *formatted != "2026-07-11 10:31:22" {
		t.Fatalf("formatted=%v", formatted)
	}
}

func TestOpenBojunOrderQueryServiceRequiresDedicatedPermission(t *testing.T) {
	orders := &fakeOpenBojunOrderReader{}
	service := newOpenBojunOrderQueryService(
		orders,
		&fakeOpenBojunPermissionReader{allowed: false},
		time.Now,
	)
	_, err := service.Query(t.Context(), 17, requestbody.OpenBojunOrderQueryRequest{})
	if err == nil || !errors.Is(err, ErrOpenBojunOrderForbidden) || orders.calls != 0 {
		t.Fatalf("error=%v DAO calls=%d", err, orders.calls)
	}
}

func TestOpenBojunOrderLinesFailsClosedOnInvalidJSON(t *testing.T) {
	items, meta := openBojunOrderLines(`{"vipno":"secret"}`)
	if items == nil || len(items) != 0 || meta.Complete || meta.Status != openBojunDetailInvalid || meta.SourceCount != nil {
		t.Fatalf("items=%+v meta=%+v", items, meta)
	}
}

func TestOpenBojunOrderPaymentsFailsClosedOnInvalidJSON(t *testing.T) {
	payments, meta := openBojunOrderPayments(`{"cPaywayName":"支付宝"}`)
	if payments == nil || len(payments) != 0 || meta.Complete || meta.Status != openBojunDetailInvalid || meta.SourceCount != nil {
		t.Fatalf("payments=%+v meta=%+v", payments, meta)
	}
}

func TestOpenBojunOrderDTOReportsItemCountMismatch(t *testing.T) {
	dto := openBojunOrderDTO(&data_dao.OpenBojunOrderRow{TotalLines: 2, ItemsJSON: `[{"no":"SKU"}]`, PayItemsJSON: `[]`})
	if dto.ItemsMeta.Complete || dto.ItemsMeta.Status != openBojunDetailCountMismatch ||
		dto.ItemsMeta.ExpectedCount == nil || *dto.ItemsMeta.ExpectedCount != 2 ||
		dto.ItemsMeta.SourceCount == nil || *dto.ItemsMeta.SourceCount != 1 || dto.ItemsMeta.ReturnedCount != 1 {
		t.Fatalf("items meta=%+v", dto.ItemsMeta)
	}
}

func TestOpenBojunDetailMetaReportsEmptyMissingLargeAndTruncatedPayloads(t *testing.T) {
	tests := []struct {
		name         string
		raw          string
		wantStatus   string
		wantComplete bool
		wantSource   *int
		wantReturned int
	}{
		{name: "empty array", raw: `[]`, wantStatus: openBojunDetailComplete, wantComplete: true, wantSource: intPointer(0)},
		{name: "missing", raw: "", wantStatus: openBojunDetailMissing},
		{name: "null", raw: "null", wantStatus: openBojunDetailMissing},
		{name: "too large", raw: strings.Repeat(" ", openBojunOrderMaxItemsBytes+1), wantStatus: openBojunDetailTooLarge},
		{name: "truncated", raw: bojunDetailJSON(t, openBojunOrderMaxLines+1), wantStatus: openBojunDetailTruncated, wantSource: intPointer(openBojunOrderMaxLines + 1), wantReturned: openBojunOrderMaxLines},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			items, meta := openBojunOrderLines(tt.raw)
			if meta.Status != tt.wantStatus || meta.Complete != tt.wantComplete || meta.ReturnedCount != tt.wantReturned ||
				!equalOptionalInt(meta.SourceCount, tt.wantSource) || len(items) != tt.wantReturned {
				t.Fatalf("items=%d meta=%+v", len(items), meta)
			}
		})
	}
}

func bojunDetailJSON(t *testing.T, count int) string {
	t.Helper()
	values := make([]map[string]interface{}, count)
	for index := range values {
		values[index] = map[string]interface{}{"no": "SKU"}
	}
	payload, err := json.Marshal(values)
	if err != nil {
		t.Fatalf("marshal detail JSON: %v", err)
	}
	return string(payload)
}

func intPointer(value int) *int { return &value }

func equalOptionalInt(left, right *int) bool {
	if left == nil || right == nil {
		return left == right
	}
	return *left == *right
}

func TestFormatOpenBojunOrderNullableNumberRejectsInvalidValues(t *testing.T) {
	tests := []struct {
		name  string
		value interface{}
	}{
		{name: "nil", value: nil},
		{name: "invalid string", value: "abc"},
		{name: "NaN", value: "NaN"},
		{name: "boolean", value: true},
		{name: "object", value: map[string]interface{}{"bad": true}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := openBojunOrderNullableNumber(test.value); got != nil {
				t.Fatalf("formatOpenBojunOrderNullableNumber(%v)=%q, want nil", test.value, *got)
			}
		})
	}
	zero := openBojunOrderNullableNumber(json.Number("0"))
	if zero == nil || *zero != "0" {
		t.Fatalf("zero=%v", zero)
	}
}

func TestOpenBojunOrderDetailNumbersRetainDatabasePrecision(t *testing.T) {
	const raw = `[{"qty":9007199254740993,"totAmtActual":"-123456789012.123456","no":"0007"}]`
	preview, meta := openBojunOrderLines(raw)
	values, _, err := pageOpenBojunOrderDetailValues(t.Context(), raw, 0, 1)
	if err != nil || !meta.Complete || len(preview) != 1 || len(values) != 1 {
		t.Fatalf("decode details: %v, %+v", err, meta)
	}
	for _, line := range []OpenBojunOrderLineDTO{preview[0], openBojunOrderLineDTO(values[0])} {
		payload, err := json.Marshal(line)
		if err != nil || !strings.Contains(string(payload), `"quantity":9007199254740993`) ||
			!strings.Contains(string(payload), `"actualAmount":-123456789012.123456`) || line.SKUNo != "0007" {
			t.Fatalf("incorrect numeric detail: %s, %v", payload, err)
		}
	}
}
