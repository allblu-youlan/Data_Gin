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

func interceptQimaiMall(t *testing.T, status int, body string, observe func(*http.Request)) {
	t.Helper()
	old := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = old })
	http.DefaultTransport = salesDataTestTransport(func(r *http.Request) (*http.Response, error) {
		if _, ok := r.Context().Deadline(); !ok {
			t.Fatal("request had no deadline")
		}
		if observe != nil {
			observe(r)
		}
		return &http.Response{
			Request: r, StatusCode: status, Body: io.NopCloser(strings.NewReader(body)), Header: make(http.Header),
		}, nil
	})
}

func TestQimaiMallHenglong(t *testing.T) {
	setupSalesDataTestConfig(t)
	target := QimaiMallTarget{Protocol: "henglong", StoreCode: "STORE", MallItemCode: "ITEM"}
	date := time.Date(2026, 12, 17, 9, 8, 7, 0, time.UTC)
	for _, tc := range []struct {
		name            string
		refund          bool
		amount          int64
		doc, typ, money string
	}{
		{"sale", false, 1007, "O&amp;1", "SA", "10.07"},
		{"refund", true, 321, "R&lt;2", "SR", "-3.21"},
		{"signed refund", true, -321, "R&lt;2", "SR", "-3.21"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			interceptQimaiMall(t, 200, "<header><responsecode>0</responsecode></header>", nil)
			result, err := SendQimaiMallOrder(context.Background(), target, QimaiMallOrder{
				OrderNo: "O&1", RefundNo: "R<2", Refund: tc.refund, AmountFen: tc.amount, CompletedAt: &date,
			})
			if err != nil || result == nil || !result.Success {
				t.Fatalf("result %v, err %v", result, err)
			}
			for _, part := range []string{
				"<txdocno>" + tc.doc + "</txdocno>", "<salestype>" + tc.typ + "</salestype>",
				"<paidamount>" + tc.money + "</paidamount>", "<payamount>" + tc.money + "</payamount>",
				"<txtime_hhmmss>090807</txtime_hhmmss>", "<password>***</password>",
			} {
				if !strings.Contains(result.RequestBody, part) {
					t.Errorf("missing %s", part)
				}
			}
		})
	}
}

func TestQimaiMallXian(t *testing.T) {
	t.Setenv("TEST_POS_SECRET", "secret-credential")
	target := QimaiMallTarget{
		Protocol: "xian", XianURL: "https://mall.test/sale",
		XianShopID: "west-id", XianShopName: "west", XianAppSecretEnv: "TEST_POS_SECRET",
	}
	date := time.Date(2026, 12, 17, 9, 8, 7, 0, time.UTC)
	for _, tc := range []struct {
		name            string
		refund          bool
		doc, typ, money string
	}{
		{"sale", false, "O-1", "1", "10.07"},

		{"refund by refund number", true, "R-2", "-1", "10.07"},
	} {
		t.Run(tc.name, func(t *testing.T) {

			interceptQimaiMall(t, 200, `{"errorCode":"0","msg":"ok"}`, func(r *http.Request) {
				var data SaleData
				if err := json.NewDecoder(r.Body).Decode(&data); err != nil {
					t.Fatal(err)
				}
				if data.DealNo != tc.doc || data.Type != tc.typ || data.Money != tc.money ||
					data.ReceivableMoney != tc.money || data.ShopName != "west" || data.GoodsList == nil {
					t.Errorf("payload %+v", data)
				}
				if r.Header.Get("signature") != createSign("west-id", "secret-credential", r.Header.Get("timestamp"), tc.doc, data.Time) {
					t.Error("invalid signature")
				}
			})
			result, err := SendQimaiMallOrder(context.Background(), target, QimaiMallOrder{
				Refund: tc.refund, OrderNo: "O-1", RefundNo: "R-2", OriginalOrderNo: "ORIGINAL",
				AmountFen: 1007, CompletedAt: &date,
			})
			if err != nil || result == nil || !result.Success || strings.Contains(result.RequestBody, "secret-credential") {
				t.Fatalf("result %v, err %v", result, err)
			}
		})
	}
}

func TestQimaiMallResponseOutcomes(t *testing.T) {
	setupSalesDataTestConfig(t)
	t.Setenv("TEST_POS_SECRET", "s3cret")
	date := time.Now()
	for _, tc := range []struct {
		name, protocol, body string
		status               int
		success, unknown     bool
	}{
		{"soap rejected", "henglong", strings.Replace(duplicateSalesResponse, "已存在交易流水", "不接受", 1), 200, false, false},
		{"soap duplicate", "henglong", duplicateSalesResponse, 200, true, false},
		{"xml missing code", "henglong", "<other/>", 200, false, true},
		{"malformed xml", "henglong", "<header><responsecode>0</responsecode>", 200, false, true},
		{"gateway error", "henglong", "上传成功", 502, false, true},
		{"json rejected", "xian", `{"errorCode":"42"}`, 200, false, false},
		{"json missing code", "xian", `{"msg":"ok"}`, 200, false, true},
		{"gateway json", "xian", `{"errorCode":"0"}`, 503, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			interceptQimaiMall(t, tc.status, tc.body, nil)
			target := QimaiMallTarget{
				Protocol: tc.protocol, StoreCode: "s", MallItemCode: "i", XianURL: "http://west.test",
				XianShopID: "s", XianShopName: "n", XianAppSecretEnv: "TEST_POS_SECRET",
			}
			result, err := SendQimaiMallOrder(context.Background(), target, QimaiMallOrder{
				OrderNo: "ABCN002A001P12610151236520008", AmountFen: 10, CompletedAt: &date,
			})
			if (err != nil) != tc.unknown || result == nil || result.Success != tc.success ||
				result.HTTPStatus != tc.status || result.ResponseBody != tc.body {
				t.Fatalf("result %+v, err %v", result, err)
			}
		})
	}
}

func TestQimaiMallBlocksRefundWithoutRefundNumber(t *testing.T) {
	date := time.Now()
	interceptQimaiMall(t, 200, `{"errorCode":"0"}`, func(*http.Request) { t.Fatal("unexpected HTTP request") })
	result, err := SendQimaiMallOrder(context.Background(), QimaiMallTarget{Protocol: "xian"}, QimaiMallOrder{OrderNo: "O", OriginalOrderNo: "O", Refund: true, AmountFen: 1007, CompletedAt: &date})
	if result != nil || err == nil {
		t.Fatalf("result %+v, error %v", result, err)
	}
}

func TestQimaiMallXianTransportFailureKeepsRequest(t *testing.T) {
	t.Setenv("TEST_POS_SECRET", "test-merchant-secret")
	old := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = old })
	http.DefaultTransport = salesDataTestTransport(func(r *http.Request) (*http.Response, error) {
		return nil, context.DeadlineExceeded
	})
	date := time.Now()
	target := QimaiMallTarget{
		Protocol: "xian", XianURL: "https://mall.test/sale",
		XianShopID: "id", XianShopName: "name", XianAppSecretEnv: "TEST_POS_SECRET",
	}
	result, err := SendQimaiMallOrder(context.Background(), target, QimaiMallOrder{
		OrderNo: "S-1", AmountFen: 205, CompletedAt: &date,
	})
	if !errors.Is(err, context.DeadlineExceeded) || result == nil || result.Success || result.HTTPStatus != 0 {
		t.Fatalf("network failure: result %+v, error %v", result, err)
	}
	if !strings.Contains(result.RequestBody, `"dealNo":"S-1"`) || strings.Contains(result.RequestBody, "test-merchant-secret") {
		t.Fatalf("unexpected logged request: %s", result.RequestBody)
	}
}
