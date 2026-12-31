package middleware

import (
	"bytes"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"

	"gin-biz-web-api/pkg/errcode"
	"gin-biz-web-api/pkg/logger"
	"gin-biz-web-api/pkg/responses"
	"github.com/gin-gonic/gin"
	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"
)

func TestNoticePrivacyBeforeAuthentication(t *testing.T) {
	const marker = "synthetic-private-marker"
	for _, status := range []int{200, 401, 403, 429, 500} {
		t.Run(fmt.Sprint(status), func(t *testing.T) {
			var console bytes.Buffer
			prev, old := gin.DefaultWriter, logger.Logger
			core, logs := observer.New(zap.DebugLevel)
			gin.DefaultWriter = &console
			logger.Logger = zap.New(core)
			t.Cleanup(func() { gin.DefaultWriter = prev; logger.Logger = old })
			router := gin.New()
			router.Use(NoticePrivacy(), ConsoleAccessLog(), AccessLog(), Recovery())
			router.POST("/api/open/notice-events", func(c *gin.Context) {
				if c.GetString("request_id") == "" || c.GetString("request_id") == marker {
					t.Fatal("missing server request ID")
				}
				switch status {
				case 500:
					panic(marker)
				case 401:
					responses.New(c).ToSafeErrorResponse(errcode.Unauthorized, "认证失败")
				case 403:
					responses.New(c).ToSafeErrorResponse(errcode.Forbidden, "禁止")
				case 429:
					responses.New(c).ToSafeErrorResponse(errcode.TooManyRequests, "限流")
				default:
					c.JSON(200, gin.H{"synthetic": marker})
				}
			})
			req := httptest.NewRequest("POST", "/api/open/notice-events?q="+marker, strings.NewReader(`{"other":"`+marker+`"}`))
			req.Header.Set("Content-Type", "application/json")
			for _, k := range []string{"User-Agent", "token", "X-Request-ID", "X-Trace"} {
				req.Header.Set(k, marker)
			}
			w := httptest.NewRecorder()
			router.ServeHTTP(w, req)
			if w.Code != status || logs.Len() != 1 || strings.Contains(console.String()+fmt.Sprint(logs.All()), marker) || (status != 200 && strings.Contains(w.Body.String(), marker)) {
				t.Fatalf("unsafe log or status %d, entries %d", w.Code, logs.Len())
			}
		})
	}
}
