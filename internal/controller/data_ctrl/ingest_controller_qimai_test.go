package data_ctrl

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
)

func TestCutoverOnlyStopsQimaiRawCallback(t *testing.T) {
	for _, test := range []struct {
		flag, remark string
		status       int
	}{
		{"true", "qimai_order", http.StatusGone},
		{"true", "another_source", http.StatusBadRequest},
		{"false", "qimai_order", http.StatusBadRequest},
	} {
		t.Run(test.flag+"/"+test.remark, func(t *testing.T) {
			t.Setenv("QIMAI_DELIVERY_ENABLED", test.flag)
			response := httptest.NewRecorder()
			ctx, _ := gin.CreateTestContext(response)
			ctx.Request = httptest.NewRequest(http.MethodPost, "/api/v1/data/ingest/raw?remark="+test.remark, strings.NewReader("invalid json"))
			// A retired callback returns before body parsing or database access.
			new(IngestController).RawIngestData(ctx)
			if response.Code != test.status {
				t.Fatalf("status %d, want %d: %s", response.Code, test.status, response.Body.String())
			}
		})
	}
}
