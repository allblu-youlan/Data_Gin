package data_svc

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	send "gin-biz-web-api/Trigger/Send_Data"
	"gin-biz-web-api/config"
	"gin-biz-web-api/internal/qimaisync"
	"gin-biz-web-api/model"
	"gin-biz-web-api/pkg/orderpush"
)

type qimaiKerryLogIDFixture struct {
	qimaiDeliveryFixture
	nextID uint
}

type qimaiSafeFailureTestError struct {
	cause  error
	reason string
}

func (e qimaiSafeFailureTestError) Error() string             { return e.cause.Error() }
func (e qimaiSafeFailureTestError) SafeFailureReason() string { return e.reason }

func TestQimaiDeliveryRecordsOnlyExplicitlySafeFailureReasons(t *testing.T) {
	for _, tc := range []struct {
		name, protocol, wantStatus, wantReason string
		result                                 *send.SalesDataResult
		sendErr                                error
	}{
		{"unknown safe failure", "kerry", "unknown", "商场请求结果待核对；kerry sales returned http status 500", &send.SalesDataResult{HTTPStatus: 500}, qimaiSafeFailureTestError{errors.New("private-token"), "kerry sales returned http status 500"}},
		{"not sent safe failure", "kerry", "not_sent", "商场请求发送前校验失败；kerry transaction serial is required", nil, qimaiSafeFailureTestError{errors.New("private-token"), "kerry transaction serial is required"}},
		{"other protocol unknown raw failure", "xian", "unknown", "商场请求结果待核对", &send.SalesDataResult{}, errors.New("private-token")},
		{"other protocol not sent raw failure", "henglong", "not_sent", "商场请求发送前校验失败", nil, errors.New("private-token")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			row := qimaisync.DeliveryRow{ID: 1, Kind: qimaisync.SaleDelivery, StoreCode: "shop", BusinessNo: "D00325985056315822080", OrderNo: "D00325985056315822080", CompletedAt: time.Now()}
			f := qimaiDeliveryFixture{rows: []qimaisync.DeliveryRow{row}, logs: map[uint]model.DeliveryLog{}, complete: map[int64]bool{}}
			s := qimaiMallDelivery{
				store: &f, logs: &f, target: config.QimaiMallTarget{Protocol: tc.protocol},
				send: func(context.Context, config.QimaiMallTarget, send.QimaiMallOrder) (*send.SalesDataResult, error) {
					return tc.result, tc.sendErr
				},
				notify: func(context.Context, config.QimaiMallTarget, string) error { return nil },
			}
			var totals qimaiCounts
			if err := s.deliver(t.Context(), row, false, &totals); err != nil {
				t.Fatal(err)
			}
			log := f.logs[1]
			if log.Status != tc.wantStatus || log.ErrorMessage != tc.wantReason || strings.Contains(log.ErrorMessage, "private-token") {
				t.Errorf("status=%s reason=%q; want status=%s reason=%q", log.Status, log.ErrorMessage, tc.wantStatus, tc.wantReason)
			}
		})
	}
}

func (f *qimaiKerryLogIDFixture) Create(_ context.Context, log *model.DeliveryLog) (uint, error) {
	f.nextID++
	f.logs[f.nextID] = *log
	return f.nextID, nil
}

func TestQimaiKerryProductionShapesUsePersistedLogSerialAndKeepUnknown(t *testing.T) {
	const prefix = "TEST_QIMAI_KERRY_PRODUCTION_SHAPE"
	for suffix, value := range map[string]string{
		"LOGIN_URL": "https://kerry.test/login", "SALES_URL": "https://kerry.test/sales",
		"PROGRAM_NAME": "test-program", "DEVICE_ID": "test-device", "ACTIVATION_CODE": "test-activation",
		"LOCATION_CODE": "test-location", "ITEM_CODE": "test-item", "CASHIER": "test-cashier",
		"STORE_CODE": "test-store", "TILL_ID": "01", "STAFF_CODE": "ADMIN", "TENDER_CODE": "CH",
	} {
		t.Setenv(prefix+"_"+suffix, value)
	}
	f := qimaiKerryLogIDFixture{qimaiDeliveryFixture: qimaiDeliveryFixture{logs: map[uint]model.DeliveryLog{}, complete: map[int64]bool{}}, nextID: 55412}
	for _, row := range []qimaisync.DeliveryRow{
		{ID: 28865417, Kind: qimaisync.SaleDelivery, BusinessNo: "D00325985056315822080", OrderNo: "D00325985056315822080", AmountFen: 6800},
		{ID: 30454394, Kind: qimaisync.SaleDelivery, BusinessNo: "D00326011370468328192", OrderNo: "D00326011370468328192", AmountFen: 3600},
		{ID: 362430, Kind: qimaisync.RefundDelivery, BusinessNo: "R00325985471786242048", OrderNo: "D00325985056315822080", OriginalOrderNo: "D00325985056315822080", AmountFen: 6800},
		{ID: 382592, Kind: qimaisync.RefundDelivery, BusinessNo: "R00326011718754956032", OrderNo: "D00326011370468328192", OriginalOrderNo: "D00326011370468328192", AmountFen: -3600},
	} {
		row.StoreID, row.StoreCode, row.RowHash = "store", "XYSHR007", "test-hash"
		row.CompletedAt = time.Date(2026, 12, 17, 13, 9, 3, 0, time.FixedZone("CST", 8*60*60))
		f.rows = append(f.rows, row)
	}
	salesCalls := 0
	originalTransport := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = originalTransport })
	http.DefaultTransport = bojunHenglongTestTransport(func(request *http.Request) (*http.Response, error) {
		if request.URL.Path == "/login" {
			return &http.Response{Request: request, StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(`{"content":{"status":"SUCCESS","loginSecretId":"test-api-key"}}`))}, nil
		}
		row := f.rows[salesCalls]
		serial := strconv.Itoa(55413 + salesCalls)
		salesCalls++
		var body map[string]any
		if err := json.NewDecoder(request.Body).Decode(&body); err != nil {
			t.Fatal(err)
		}
		header := body["transHeader"].(map[string]any)
		if header["docNo"] != "Q"+row.BusinessNo || body["docKey"] != row.BusinessNo || header["txSerial"] != serial {
			t.Errorf("transaction identity docNo=%v docKey=%v serial=%v; want Q-prefixed document, original key and %s", header["docNo"], body["docKey"], header["txSerial"], serial)
		}
		item := body["salesItem"].([]any)[0].(map[string]any)
		wantAmount, wantQty := "68.00", float64(1)
		if row.ID == 30454394 {
			wantAmount = "36.00"
		} else if row.Kind == qimaisync.RefundDelivery {
			wantQty = -1
			wantAmount = "-68.00"
			if row.ID == 382592 {
				wantAmount = "-36.00"
			}
		}
		if item["netAmount"] != wantAmount || item["originalPrice"] != wantAmount || item["qty"] != wantQty {
			t.Errorf("amount or quantity changed: %+v", item)
		}
		return &http.Response{Request: request, StatusCode: 500, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(""))}, nil
	})
	s := qimaiMallDelivery{
		store: &f, logs: &f, target: config.QimaiMallTarget{Code: "qimai_hangzhou_kerry_xiaoye_tea", Protocol: "kerry", ShopCode: "XYSHR007", KerryEnvPrefix: prefix},
		send: send.SendQimaiMallOrder, notify: func(context.Context, config.QimaiMallTarget, string) error { return nil },
	}
	var totals qimaiCounts
	for _, row := range f.rows {
		if err := s.deliver(t.Context(), row, false, &totals); err != nil {
			t.Fatal(err)
		}
	}
	if salesCalls != 4 || totals.failed != 4 || len(f.complete) != 0 {
		t.Fatalf("sales calls=%d failed=%d acknowledgements=%d", salesCalls, totals.failed, len(f.complete))
	}
	for i, row := range f.rows {
		id := uint(55413 + i)
		log := f.logs[id]
		if log.BusinessKey != row.BusinessNo || log.CleanRecordID != uint(row.ID) || row.PushLogID != id || log.Status != "unknown" || log.HTTPStatus != 500 || log.ResponseBody != "" || !strings.Contains(log.ErrorMessage, "500") {
			t.Errorf("log %d lost source identity, empty HTTP500 diagnostics or unknown status: %+v", id, log)
		}
		if strings.Contains(log.RequestBody, "test-api-key") || strings.Contains(log.ErrorMessage, "test-api-key") {
			t.Error("diagnostics exposed a credential")
		}
		if _, err := retryQimaiDeliveryLog(t.Context(), &log); err == nil {
			t.Fatal("unknown attempt was eligible for direct manual resend")
		}
	}
	for _, kind := range []qimaisync.DeliveryKind{qimaisync.SaleDelivery, qimaisync.RefundDelivery} {
		if err := s.scan(t.Context(), kind, "70", 10, orderpush.SkipPolicy{}, &totals); err != nil {
			t.Fatal(err)
		}
	}
	if salesCalls != 4 {
		t.Fatal("unknown attempts were automatically resent")
	}
}
