package send

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

func qimaiKerryTestTarget(t *testing.T, prefix string) QimaiMallTarget {
	t.Helper()
	for suffix, value := range map[string]string{
		"LOGIN_URL":    "https://" + strings.ToLower(prefix) + ".test/login",
		"SALES_URL":    "https://" + strings.ToLower(prefix) + ".test/sales",
		"PROGRAM_NAME": "test-program", "DEVICE_ID": prefix + "-device", "ACTIVATION_CODE": "test-activation",
		"LOCATION_CODE": prefix + "-location", "ITEM_CODE": "test-item", "CASHIER": "test-cashier",
		"STORE_CODE": prefix + "-store", "TILL_ID": "test-till", "STAFF_CODE": "test-staff",
		"TENDER_CODE": "",
	} {
		t.Setenv(prefix+"_"+suffix, value)
	}
	raw, err := json.Marshal(map[string]string{"protocol": "kerry", "kerry_env_prefix": prefix})
	if err != nil {
		t.Fatal(err)
	}
	var target QimaiMallTarget
	if err := json.Unmarshal(raw, &target); err != nil {
		t.Fatal(err)
	}
	return target
}

func interceptQimaiKerry(t *testing.T, loginBody string, saleStatus int, saleBody string, saleErr error, observe func(*http.Request)) {
	t.Helper()
	old := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = old })
	http.DefaultTransport = salesDataTestTransport(func(r *http.Request) (*http.Response, error) {
		if _, ok := r.Context().Deadline(); !ok {
			t.Error("Kerry request had no deadline")
		}
		if observe != nil {
			observe(r)
		}
		status, body := http.StatusOK, loginBody
		if r.URL.Path == "/sales" {
			if saleErr != nil {
				return nil, saleErr
			}
			status, body = saleStatus, saleBody
		}
		return &http.Response{Request: r, StatusCode: status, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body))}, nil
	})
}

func TestQimaiMallKerryUsesEachStoreAndTransactionAmount(t *testing.T) {
	setupSalesDataTestConfig(t)
	date := time.Date(2026, 12, 17, 9, 8, 7, 0, time.FixedZone("CST", 8*60*60))
	for _, tc := range []struct {
		name, prefix, doc, amount string
		refund                    bool
		fen                       int64
		qty                       float64
	}{
		{"Yexuan 1F sale", "QIMAI_KERRY_YEXUAN_1F", "SALE-1", "10.07", false, 1007, 1},
		{"Yexuan 2F refund", "QIMAI_KERRY_YEXUAN_2F", "REFUND-2", "-3.21", true, 321, -1},
		{"Xiaoye signed refund", "QIMAI_KERRY_XIAOYE_TEA", "REFUND-2", "-3.21", true, -321, -1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			target := qimaiKerryTestTarget(t, tc.prefix)
			saleCalls := 0
			interceptQimaiKerry(t, `{"content":{"status":"SUCCESS","loginSecretId":"test-api-key"}}`, 200, `{"error":false,"errorCode":0}`, nil, func(r *http.Request) {
				if r.URL.Host != strings.ToLower(tc.prefix)+".test" {
					t.Errorf("used another store's endpoint: %s", r.URL.Host)
				}
				if r.URL.Path != "/sales" {
					return
				}
				saleCalls++
				var body map[string]any
				if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
					t.Fatal(err)
				}
				header := body["transHeader"].(map[string]any)
				if body["docKey"] != tc.doc || header["docNo"] != "Q"+tc.doc || header["storeCode"] != tc.prefix+"-store" || header["ledgerDatetime"] != "2026-12-17 09:08:07" {
					t.Errorf("incorrect document or store: %+v", header)
				}
				item := body["salesItem"].([]any)[0].(map[string]any)
				for _, key := range []string{"netAmount", "originalPrice", "sellingPrice"} {
					if item[key] != tc.amount {
						t.Errorf("%s = %v, want %s", key, item[key], tc.amount)
					}
				}
				if item["qty"] != tc.qty || item["itemDiscountLess"] != "0.00" {
					t.Errorf("unexpected quantity or discount: %+v", item)
				}
				tender := body["salesTender"].([]any)[0].(map[string]any)
				if tender["payAmount"] != tc.amount || tender["tenderCode"] != "OT" {
					t.Errorf("unexpected tender: %+v", tender)
				}
			})
			result, err := SendQimaiMallOrder(context.Background(), target, QimaiMallOrder{
				OrderNo: "SALE-1", RefundNo: "REFUND-2", OriginalOrderNo: "ORIGINAL-SALE",
				Refund: tc.refund, AmountFen: tc.fen, CompletedAt: &date, TransactionSerial: 55413,
			})
			if err != nil || result == nil || !result.Success || saleCalls != 1 {
				t.Fatalf("result %+v, error %v, sale calls %d", result, err, saleCalls)
			}
			if strings.Contains(result.RequestBody, "test-api-key") || !strings.Contains(result.RequestBody, `"apiKey":"***"`) {
				t.Fatal("Kerry request log was not redacted")
			}
		})
	}
}

func TestQimaiMallKerryPreservesDeliveryOutcomeContract(t *testing.T) {
	setupSalesDataTestConfig(t)
	date := time.Date(2026, 12, 17, 9, 8, 7, 0, time.UTC)
	for _, tc := range []struct {
		name, login, response string
		status                int
		transportErr          error
		result, success, err  bool
	}{
		{"success", `{"content":{"status":"SUCCESS","loginSecretId":"test-api-key"}}`, `{"error":false,"errorCode":0}`, 200, nil, true, true, false},
		{"business rejection", `{"content":{"status":"SUCCESS","loginSecretId":"test-api-key"}}`, `{"error":true,"errorCode":42}`, 200, nil, true, false, false},
		{"duplicate transaction", `{"content":{"status":"SUCCESS","loginSecretId":"test-api-key"}}`, `{"error":true,"errorCode":551510}`, 200, nil, true, true, false},
		{"unknown gateway reply", `{"content":{"status":"SUCCESS","loginSecretId":"test-api-key"}}`, `{"error":false,"errorCode":0}`, 502, nil, true, false, true},
		{"unknown invalid JSON", `{"content":{"status":"SUCCESS","loginSecretId":"test-api-key"}}`, `not-json`, 200, nil, true, false, true},
		{"unknown transport outcome", `{"content":{"status":"SUCCESS","loginSecretId":"test-api-key"}}`, "", 0, context.DeadlineExceeded, true, false, true},
		{"login rejected before sale", `{"content":{"status":"FAILED"}}`, `{"error":false,"errorCode":0}`, 200, nil, false, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			target := qimaiKerryTestTarget(t, "TEST_QIMAI_KERRY_OUTCOME")
			interceptQimaiKerry(t, tc.login, tc.status, tc.response, tc.transportErr, nil)
			result, err := SendQimaiMallOrder(context.Background(), target, QimaiMallOrder{OrderNo: "SALE-1", AmountFen: 101, CompletedAt: &date, TransactionSerial: 55413})
			if (result != nil) != tc.result || (err != nil) != tc.err || (result != nil && result.Success != tc.success) {
				t.Fatalf("result %+v, error %v; want result=%t success=%t error=%t", result, err, tc.result, tc.success, tc.err)
			}
			if tc.transportErr != nil && !errors.Is(err, tc.transportErr) {
				t.Fatalf("transport error identity was lost: %v", err)
			}
		})
	}
}

func TestQimaiMallKerryIncompleteCredentialsDoNotSend(t *testing.T) {
	setupSalesDataTestConfig(t)
	target := qimaiKerryTestTarget(t, "TEST_QIMAI_KERRY_INCOMPLETE")
	t.Setenv("TEST_QIMAI_KERRY_INCOMPLETE_ACTIVATION_CODE", "")
	interceptQimaiKerry(t, "", 200, "", nil, func(*http.Request) { t.Fatal("incomplete credentials contacted Kerry") })
	date := time.Now()
	result, err := SendQimaiMallOrder(context.Background(), target, QimaiMallOrder{OrderNo: "SALE-1", AmountFen: 100, CompletedAt: &date, TransactionSerial: 55413})
	if result != nil || err == nil {
		t.Fatalf("result %+v, error %v", result, err)
	}
}

func TestQimaiMallKerryErrorsExposeOnlySafeFailureReason(t *testing.T) {
	setupSalesDataTestConfig(t)
	date := time.Date(2026, 12, 17, 9, 8, 7, 0, time.UTC)
	for _, tc := range []struct {
		name, login, response, wantReason string
		status                            int
		serial                            uint64
		transportErr                      error
		wantResult                        bool
	}{
		{"empty HTTP500", `{"content":{"status":"SUCCESS","loginSecretId":"test-api-key"}}`, "", "500", 500, 55413, nil, true},
		{"transport deadline", `{"content":{"status":"SUCCESS","loginSecretId":"test-api-key"}}`, "", "request failed", 0, 55414, context.DeadlineExceeded, true},
		{"login rejection", `{"content":{"status":"FAILED"}}`, "", "login", 200, 55415, nil, false},
		{"missing serial", `{"content":{"status":"SUCCESS","loginSecretId":"test-api-key"}}`, "", "serial", 200, 0, nil, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			target := qimaiKerryTestTarget(t, "TEST_QIMAI_KERRY_SAFE_REASON")
			interceptQimaiKerry(t, tc.login, tc.status, tc.response, tc.transportErr, nil)
			order := QimaiMallOrder{OrderNo: "D00325985056315822080", AmountFen: 6800, CompletedAt: &date, TransactionSerial: tc.serial}
			result, err := SendQimaiMallOrder(t.Context(), target, order)
			var safe interface{ SafeFailureReason() string }
			if err == nil || (result != nil) != tc.wantResult || !errors.As(err, &safe) {
				t.Fatalf("result=%+v error=%v; want safe error and result=%t", result, err, tc.wantResult)
			}
			if !strings.Contains(safe.SafeFailureReason(), tc.wantReason) || strings.Contains(safe.SafeFailureReason(), "test-api-key") || strings.Contains(safe.SafeFailureReason(), "test-activation") {
				t.Fatalf("missing safe diagnostic category: %q", safe.SafeFailureReason())
			}
			if tc.name == "empty HTTP500" && (result.HTTPStatus != 500 || result.ResponseBody != "") {
				t.Fatalf("lost empty HTTP500 response: %+v", result)
			}
			if tc.transportErr != nil && !errors.Is(err, tc.transportErr) {
				t.Fatalf("safe error lost original cancellation identity: %v", err)
			}
		})
	}
}
