package data_ctrl

import (
	"context"
	"errors"
	"net/http/httptest"
	"strings"
	"testing"

	"gin-biz-web-api/constant"
	"gin-biz-web-api/internal/service/data_svc"
	"gin-biz-web-api/model"
	"github.com/gin-gonic/gin"
)

func TestOpenNoticeStrictBodyAndSafeResponse(t *testing.T) {
	const arrival = `{"eventType":"NOTICE_RECEIVED"}`
	const id = "165e9a7e-797a-4f3c-b80d-568e17da8129"
	for _, tt := range []struct {
		name, body, query, media string
		want                     int
	}{
		{"arrival", arrival, "", "application/json", 200},
		{"source", `{"sourceEventId":"` + id + `","eventType":"FINANCE_NOTICE"}`, "", "application/json; charset=utf-8", 200},
		{"extra", `{"eventType":"NOTICE_RECEIVED","extra":"synthetic_marker"}`, "", "application/json", 400},
		{"query", arrival, "?synthetic_marker", "application/json", 400},
		{"empty query", arrival, "?", "application/json", 400},
		{"trailing", arrival + "{}", "", "application/json", 400},
		{"duplicate", `{"eventType":"FINANCE_NOTICE","eventType":"NOTICE_RECEIVED"}`, "", "application/json", 400},
		{"case", `{"EventType":"NOTICE_RECEIVED"}`, "", "application/json", 400},
		{"null", `{"eventType":"NOTICE_RECEIVED","sourceEventId":null}`, "", "application/json", 400},
		{"unknown", `{"eventType":"synthetic_marker"}`, "", "application/json", 400},
		{"invalid uuid", `{"eventType":"NOTICE_RECEIVED","sourceEventId":"synthetic_marker"}`, "", "application/json", 400},
		{"not v4", `{"eventType":"NOTICE_RECEIVED","sourceEventId":"165e9a7e-797a-1f3c-b80d-568e17da8129"}`, "", "application/json", 400},
		{"oversize", arrival + strings.Repeat(" ", 1024), "", "application/json", 400},
		{"content type", arrival, "", "text/plain", 415},
	} {
		t.Run(tt.name, func(t *testing.T) {
			calls := 0
			engine := gin.New()
			engine.POST("/api/open/notice-events", func(c *gin.Context) { c.Set(constant.CurrentUserID, "7") }, OpenNoticeHandler(func(ctx context.Context, account uint, kind, source string) (model.NoticeEvent, error) {
				calls++
				if account != 7 || !model.ValidNoticeType(kind) || (tt.name == "source" && source != id) {
					t.Fatal("invalid input passed to service")
				}
				return model.NoticeEvent{EventID: "accepted-id", TargetName: "synthetic_marker"}, nil
			}))
			req := httptest.NewRequest("POST", "https://unit.invalid/api/open/notice-events"+tt.query, strings.NewReader(tt.body))
			req.Header.Set("Content-Type", tt.media)
			w := httptest.NewRecorder()
			engine.ServeHTTP(w, req)
			b := w.Body.String()
			if w.Code != tt.want || (calls == 1) != (tt.want == 200) || strings.Contains(b, "synthetic_marker") || strings.Contains(b, id) || (tt.want == 200 && !strings.Contains(b, "accepted-id")) {
				t.Fatalf("status=%d calls=%d", w.Code, calls)
			}
		})
	}
}

func TestOpenNoticeErrors(t *testing.T) {
	for _, tt := range []struct {
		err    error
		status int
	}{{data_svc.ErrNoticeForbidden, 403}, {data_svc.ErrNoticeConflict, 409}, {errors.New("synthetic_marker"), 503}} {
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Set(constant.CurrentUserID, "1")
		c.Request = httptest.NewRequest("POST", "https://unit.invalid/api/open/notice-events", strings.NewReader(`{"eventType":"NOTICE_RECEIVED"}`))
		c.Request.Header.Set("Content-Type", "application/json")
		OpenNoticeHandler(func(context.Context, uint, string, string) (model.NoticeEvent, error) {
			return model.NoticeEvent{}, tt.err
		})(c)
		if c.Writer.Status() != tt.status {
			t.Fatalf("got %d", c.Writer.Status())
		}
	}
}
