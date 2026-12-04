package data_ctrl

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"gin-biz-web-api/constant"
	"gin-biz-web-api/internal/reportoracle"
	"gin-biz-web-api/internal/requestbody"
	"gin-biz-web-api/internal/service/data_svc"

	"github.com/gin-gonic/gin"
)

type fakeOpenFeishuAttendanceQueryService struct {
	actor   uint
	dataset reportoracle.FeishuAttendanceDataset
	calls   int
	err     error
	request requestbody.OpenFeishuAttendanceQueryRequest
}

func (service *fakeOpenFeishuAttendanceQueryService) Query(_ context.Context, actor uint, dataset reportoracle.FeishuAttendanceDataset, request requestbody.OpenFeishuAttendanceQueryRequest) (*data_svc.OpenFeishuAttendanceQueryDTO, error) {
	service.actor, service.dataset = actor, dataset
	service.request = request
	service.calls++
	if service.err != nil {
		return nil, service.err
	}
	return &data_svc.OpenFeishuAttendanceQueryDTO{
		Items:      []reportoracle.FeishuAttendanceRow{{"ID": json.Number("9007199254740993123"), "EMPLOYEE_NO": "000123"}},
		Pagination: data_svc.OpenBojunQueryPagination{Page: 1, PageSize: 50},
	}, nil
}

func TestOpenFeishuAttendanceControllerSelectsDatasetAndReturnsEnvelope(t *testing.T) {
	page, pageSize := 2, 25
	wantRequest := requestbody.OpenFeishuAttendanceQueryRequest{
		StartDate: "2026-10-01", EndDate: "2026-10-31",
		Filters: map[string]string{"USER_NAME": "张三", "DEPARTMENT_NAME": "运营部"}, Page: &page, PageSize: &pageSize,
	}
	for _, test := range []struct {
		path    string
		dataset reportoracle.FeishuAttendanceDataset
	}{
		{"daily", reportoracle.FeishuAttendanceDaily},
		{"punch", reportoracle.FeishuAttendancePunch},
		{"item", reportoracle.FeishuAttendanceItem},
	} {
		t.Run(test.path, func(t *testing.T) {
			service := &fakeOpenFeishuAttendanceQueryService{}
			recorder := performOpenFeishuAttendanceControllerRequest(service, "/api/open/feishu/attendance/"+test.path+"/query", `{"startDate":"2026-10-01","endDate":"2026-10-31","filters":{"USER_NAME":"张三","DEPARTMENT_NAME":"运营部"},"page":2,"pageSize":25}`)
			if recorder.Code != http.StatusOK || service.calls != 1 || service.actor != 17 || service.dataset != test.dataset || !reflect.DeepEqual(service.request, wantRequest) {
				t.Fatalf("status=%d service=%+v body=%s", recorder.Code, service, recorder.Body.String())
			}
			var response struct {
				Code int `json:"code"`
				Data struct {
					Items      []json.RawMessage                 `json:"items"`
					Pagination data_svc.OpenBojunQueryPagination `json:"pagination"`
				} `json:"data"`
			}
			if err := json.Unmarshal(recorder.Body.Bytes(), &response); err != nil {
				t.Fatal(err)
			}
			if len(response.Data.Items) != 1 || !strings.Contains(string(response.Data.Items[0]), `"ID":9007199254740993123`) ||
				!strings.Contains(string(response.Data.Items[0]), `"EMPLOYEE_NO":"000123"`) {
				t.Fatalf("incorrect row types: %s", recorder.Body.String())
			}
			if response.Code != 0 || response.Data.Items == nil || strings.Contains(recorder.Body.String(), `"columns"`) ||
				response.Data.Pagination != (data_svc.OpenBojunQueryPagination{Page: 1, PageSize: 50}) {
				t.Fatalf("unexpected response envelope: %s", recorder.Body.String())
			}
		})
	}
}

func TestOpenFeishuAttendanceControllerRejectsInvalidJSONBeforeService(t *testing.T) {
	for _, test := range []struct{ name, query, body string }{
		{"unknown field", "", `{"unknown":true}`},
		{"query parameters", "?page=1", `{}`},
		{"empty query parameters", "?", `{}`},
		{"multiple objects", "", `{} {}`},
		{"numeric start date", "", `{"startDate":20261001}`},
		{"numeric filter value", "", `{"filters":{"USER_NAME":123}}`},
		{"array filters", "", `{"filters":["USER_NAME"]}`},
		{"fractional page", "", `{"page":1.5}`},
		{"array body", "", `[]`},
		{"null body", "", `null`},
		{"empty body", "", ``},
	} {
		t.Run(test.name, func(t *testing.T) {
			service := &fakeOpenFeishuAttendanceQueryService{}
			recorder := performOpenFeishuAttendanceControllerRequest(service, "/api/open/feishu/attendance/daily/query"+test.query, test.body)
			if recorder.Code != http.StatusUnprocessableEntity || service.calls != 0 || !strings.Contains(recorder.Body.String(), `"code":100422`) {
				t.Fatalf("status=%d calls=%d body=%s", recorder.Code, service.calls, recorder.Body.String())
			}
		})
	}
}

func TestOpenFeishuAttendanceControllerReturnsSafeErrors(t *testing.T) {
	for _, test := range []struct {
		name   string
		err    error
		status int
	}{
		{"forbidden", fmt.Errorf("private detail: %w", data_svc.ErrOpenFeishuAttendanceForbidden), http.StatusForbidden},
		{"invalid", fmt.Errorf("private detail: %w", data_svc.ErrOpenFeishuAttendanceInvalidQuery), http.StatusUnprocessableEntity},
		{"unavailable", fmt.Errorf("private detail: %w", data_svc.ErrOpenFeishuAttendanceUnavailable), http.StatusServiceUnavailable},
		{"unexpected", errors.New("private detail: Oracle password and SQL"), http.StatusInternalServerError},
	} {
		t.Run(test.name, func(t *testing.T) {
			service := &fakeOpenFeishuAttendanceQueryService{err: test.err}
			recorder := performOpenFeishuAttendanceControllerRequest(service, "/api/open/feishu/attendance/daily/query", `{}`)
			var response struct {
				Code int             `json:"code"`
				Msg  string          `json:"msg"`
				Data json.RawMessage `json:"data"`
			}
			if err := json.Unmarshal(recorder.Body.Bytes(), &response); err != nil {
				t.Fatal(err)
			}
			if recorder.Code != test.status || response.Code != 100000+test.status || response.Msg == "" ||
				string(response.Data) != "{}" || strings.Contains(recorder.Body.String(), "private detail") {
				t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
			}
		})
	}
}

func TestOpenFeishuAttendanceControllerRequiresJSONContentType(t *testing.T) {
	for _, contentType := range []string{"", "text/plain", "application/x-www-form-urlencoded"} {
		service := &fakeOpenFeishuAttendanceQueryService{}
		recorder := performOpenFeishuAttendanceControllerRequest(service, "/api/open/feishu/attendance/daily/query", `{}`, contentType)
		if recorder.Code != http.StatusUnprocessableEntity || service.calls != 0 {
			t.Fatalf("contentType=%q status=%d calls=%d", contentType, recorder.Code, service.calls)
		}
	}
}

func performOpenFeishuAttendanceControllerRequest(service OpenFeishuAttendanceQueryService, path, body string, contentTypes ...string) *httptest.ResponseRecorder {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.Use(func(c *gin.Context) {
		c.Set(constant.CurrentUserID, "17")
		c.Next()
	})
	controller := NewOpenFeishuAttendanceControllerWithService(service)
	router.POST("/api/open/feishu/attendance/daily/query", controller.QueryDaily)
	router.POST("/api/open/feishu/attendance/punch/query", controller.QueryPunch)
	router.POST("/api/open/feishu/attendance/item/query", controller.QueryItem)
	request := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
	contentType := "application/json"
	if len(contentTypes) > 0 {
		contentType = contentTypes[0]
	}
	request.Header.Set("Content-Type", contentType)
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, request)
	return recorder
}
