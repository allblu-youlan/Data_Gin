package routers

import (
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
)

func TestOpenNoticeRequiresHTTPSOrTrustedProxy(t *testing.T) {
	for _, tt := range []struct {
		url, proto, trust string
		status            int
	}{
		{"https://unit.invalid/", "", "", 204},
		{"http://unit.invalid/", "", "", 403},
		{"http://unit.invalid/", "https", "", 403},
		{"http://unit.invalid/", "https", "192.0.2.0/24", 204},
		{"http://unit.invalid/", "https", "203.0.113.0/24", 403},
	} {
		engine := gin.New()
		engine.POST("/", noticeHTTPS(tt.trust), func(c *gin.Context) { c.Status(204) })
		req := httptest.NewRequest("POST", tt.url, nil)
		req.RemoteAddr = "192.0.2.1:4567"
		req.Header.Set("X-Forwarded-Proto", tt.proto)
		w := httptest.NewRecorder()
		engine.ServeHTTP(w, req)
		if w.Code != tt.status {
			t.Errorf("got %d want %d", w.Code, tt.status)
		}
	}
}
