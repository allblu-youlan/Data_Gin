package data_ctrl

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"gin-biz-web-api/constant"
	"gin-biz-web-api/internal/reportoracle"
	"gin-biz-web-api/internal/requestbody"

	"github.com/gin-gonic/gin"
)

func TestOpenTmallQztgHourlyControllerReturnsNumericMetricsAndTextIdentifiers(t *testing.T) {
	roi, cost, productID := json.Number("0"), json.Number("16.02"), "90071992547409931234567890"
	service := &fakeOpenTmallQueryService{items: []reportoracle.TmallRow{{
		"ADD_CART_COST":            (*json.Number)(nil),
		"PLATFORM_BOOST_CLICK_CNT": (*json.Number)(nil),
		"ACTUAL_ROI":               roi,
		"COST":                     cost,
		"PRODUCT_ID":               productID,
	}}}
	recorder := performOpenTmallControllerRequest(service, "/api/open/tmall/qztg/hourly/query", `{"batchNo":"202611041300"}`)
	var response struct {
		Code int `json:"code"`
		Data struct {
			Items []map[string]any `json:"items"`
		} `json:"data"`
	}
	decoder := json.NewDecoder(recorder.Body)
	decoder.UseNumber()
	if err := decoder.Decode(&response); err != nil {
		t.Fatal(err)
	}
	if recorder.Code != http.StatusOK || response.Code != 0 || len(response.Data.Items) != 1 {
		t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
	}
	want := map[string]any{
		"ADD_CART_COST":            json.Number("0"),
		"PLATFORM_BOOST_CLICK_CNT": json.Number("0"),
		"ACTUAL_ROI":               roi,
		"COST":                     cost,
		"PRODUCT_ID":               productID,
	}
	if !reflect.DeepEqual(response.Data.Items[0], want) {
		t.Fatalf("row=%#v want=%#v", response.Data.Items[0], want)
	}
}

func TestOpenTmallRqtgHourlyControllerReturnsSnapshotBatch(t *testing.T) {
	const batch = "202612071500"
	const download = "2026-12-07 16:04:24"
	service := &fakeOpenTmallQueryService{items: []reportoracle.TmallRow{{
		"BATCH_NO": batch, "DOWNLOAD_TIME": download, "PLAN_ID": "001", "PRODUCT_ID": "009",
	}}}
	response := performOpenTmallControllerRequest(service, "/api/open/tmall/rqtg/hourly/query",
		`{"batchNo":"202612071500","filters":{"PLAN_ID":"001"}}`)
	if response.Code != http.StatusOK || service.dataset != reportoracle.TmallRqtgHourly ||
		service.request.BatchNo != batch || service.request.Filters["PLAN_ID"] != "001" {
		t.Fatalf("status=%d service=%+v", response.Code, service)
	}
	var payload struct {
		Data struct {
			Items []map[string]string `json:"items"`
		} `json:"data"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &payload); err != nil {
		t.Fatal(err)
	}
	if len(payload.Data.Items) != 1 || payload.Data.Items[0]["BATCH_NO"] != batch ||
		payload.Data.Items[0]["DOWNLOAD_TIME"] != download || payload.Data.Items[0]["PRODUCT_ID"] != "009" {
		t.Fatalf("unexpected snapshot: %s", response.Body.String())
	}
}

func TestOpenTmallHourlyControllerMapsBatchAndPagination(t *testing.T) {
	page, size := 2, 25
	want := requestbody.OpenTmallQueryRequest{
		BatchNo: "202611041300", Filters: map[string]string{"PRODUCT_ID": "9007199254740993"},
		Page: &page, PageSize: &size,
	}
	for _, test := range []struct {
		path    string
		dataset reportoracle.TmallDataset
	}{
		{"qztg", reportoracle.TmallQztgHourly},
		{"sycm", reportoracle.TmallSycmHourly},
	} {
		t.Run(test.path, func(t *testing.T) {
			service := &fakeOpenTmallQueryService{}
			response := performOpenTmallControllerRequest(service, "/api/open/tmall/"+test.path+"/hourly/query",
				`{"batchNo":"202611041300","filters":{"PRODUCT_ID":"9007199254740993"},"page":2,"pageSize":25}`)
			if response.Code != http.StatusOK || service.calls != 1 || service.actor != 17 || service.dataset != test.dataset || !reflect.DeepEqual(service.request, want) {
				t.Fatalf("status=%d service=%+v body=%s", response.Code, service, response.Body.String())
			}
			var payload struct {
				Data map[string]json.RawMessage `json:"data"`
			}
			if err := json.Unmarshal(response.Body.Bytes(), &payload); err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(response.Body.String(), `"items":[]`) || len(payload.Data) != 2 || payload.Data["pagination"] == nil || payload.Data["columns"] != nil {
				t.Fatalf("unexpected response: %s", response.Body.String())
			}
		})
	}
}

func TestOpenTmallHourlyControllerRejectsWrongRequestShape(t *testing.T) {
	for _, test := range []struct{ name, query, body string }{
		{"daily dates", "", `{"batchNo":"202611041300","startDate":"2026-11-04","endDate":"2026-11-04"}`},
		{"numeric batch", "", `{"batchNo":202611041300}`},
		{"numeric product", "", `{"batchNo":"202611041300","filters":{"PRODUCT_ID":123}}`},
		{"query parameters", "?batchNo=202611041300", `{}`},
		{"null", "", `null`},
		{"trailing object", "", `{} {}`},
	} {
		t.Run(test.name, func(t *testing.T) {
			service := &fakeOpenTmallQueryService{}
			response := performOpenTmallControllerRequest(service, "/api/open/tmall/sycm/hourly/query"+test.query, test.body)
			if response.Code != http.StatusUnprocessableEntity || service.calls != 0 {
				t.Fatalf("status=%d calls=%d body=%s", response.Code, service.calls, response.Body.String())
			}
		})
	}
}

func TestOpenTmallHourlyControllerRequiresJSONContentType(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, contentType := range []string{"", "text/plain", "application/x-www-form-urlencoded"} {
		t.Run(contentType, func(t *testing.T) {
			service := &fakeOpenTmallQueryService{}
			router := gin.New()
			router.Use(func(c *gin.Context) { c.Set(constant.CurrentUserID, "17"); c.Next() })
			router.POST("/query", NewOpenTmallControllerWithService(service).QuerySycmHourly)
			request := httptest.NewRequest(http.MethodPost, "/query", strings.NewReader(`{"batchNo":"202611041300"}`))
			request.Header.Set("Content-Type", contentType)
			response := httptest.NewRecorder()
			router.ServeHTTP(response, request)
			if response.Code != http.StatusUnprocessableEntity || service.calls != 0 {
				t.Fatalf("status=%d calls=%d body=%s", response.Code, service.calls, response.Body.String())
			}
		})
	}
}
