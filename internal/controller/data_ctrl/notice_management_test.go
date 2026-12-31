package data_ctrl

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
)

func TestNoticeManagementRejectsUnexpectedFieldsAndMalformedFilters(t *testing.T) {
	ctrl := &NoticeManagementController{}
	engine := gin.New()
	engine.POST("/rules/preview", ctrl.Preview)
	engine.GET("/events", ctrl.Events)
	engine.GET("/events/:id", ctrl.Event)
	for _, tt := range []struct{ method, path, body string }{
		{"POST", "/rules/preview", `{"deviceId":1,"eventType":"NOTICE_RECEIVED","unexpected":"synthetic_marker"}`},
		{"POST", "/rules/preview", `{"deviceId":1,"eventType":"NOTICE_RECEIVED"}{}`},
		{"GET", "/events?startAt=synthetic_marker", ""},
		{"GET", "/events?pageSize=5000", ""},
		{"GET", "/events?page=0", ""},
		{"GET", "/events?deviceId=bad", ""},
		{"GET", "/events/bad", ""},
	} {
		t.Run(tt.path, func(t *testing.T) {
			res := httptest.NewRecorder()
			engine.ServeHTTP(res, httptest.NewRequest(tt.method, tt.path, strings.NewReader(tt.body)))
			if res.Code != http.StatusBadRequest || strings.Contains(res.Body.String(), "synthetic_marker") {
				t.Fatalf("invalid error response %d: %s", res.Code, res.Body.String())
			}
		})
	}
}

func TestBindNoticeChangePreservesUpdateID(t *testing.T) {
	for _, tt := range []struct {
		method, path, param string
		want                uint
		ok                  bool
	}{
		{"POST", "/rules", "", 0, true},
		{"PUT", "/rules/17", "17", 17, true},
		{"POST", "/rules/17/update", "17", 17, true},
		{"POST", "/rules/bad/update", "bad", 0, false},
	} {
		t.Run(tt.method+tt.path, func(t *testing.T) {
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			c.Request = httptest.NewRequest(tt.method, tt.path, strings.NewReader("{}"))
			if tt.param != "" {
				c.Params = gin.Params{{Key: "id", Value: tt.param}}
			}
			id, ok := bindNoticeChange(c, &struct{}{})
			if id != tt.want || ok != tt.ok {
				t.Fatalf("id=%d ok=%t, want %d %t", id, ok, tt.want, tt.ok)
			}
		})
	}
}
