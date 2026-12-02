package data_ctrl

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"gin-biz-web-api/internal/reportrepo"
	"gin-biz-web-api/internal/service/data_svc"
	"gin-biz-web-api/pkg/logger"

	"github.com/gin-gonic/gin"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
	"go.uber.org/zap/zaptest/observer"
)

func TestBoardMappingErrorSeparatesQueryCapacityFromSourceFailure(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, tc := range []struct {
		name, message string
		err           error
		status        int
		level         zapcore.Level
	}{
		{"query capacity", "数据源查询繁忙", reportrepo.ErrReportRunBusy, http.StatusTooManyRequests, zap.WarnLevel},
		{"wrapped query capacity", "数据源查询繁忙", fmt.Errorf("dimension values: %w", reportrepo.ErrReportRunBusy), http.StatusTooManyRequests, zap.WarnLevel},
		{"invalid mapping", "请选择有效字段", fmt.Errorf("%w: 请选择有效字段", data_svc.ErrBoardSourceInvalid), http.StatusUnprocessableEntity, zap.WarnLevel},
		{"database connection", "读取失败", errors.New("invalid connection; password=private-secret"), http.StatusServiceUnavailable, zap.ErrorLevel},
		{"Oracle unavailable", "读取失败", data_svc.ErrReportDatasourceOracleUnavailable, http.StatusServiceUnavailable, zap.ErrorLevel},
	} {
		t.Run(tc.name, func(t *testing.T) {
			core, logs := observer.New(zap.WarnLevel)
			previous := logger.Logger
			logger.Logger = zap.New(core)
			t.Cleanup(func() { logger.Logger = previous })
			recorder := httptest.NewRecorder()
			ctx, _ := gin.CreateTestContext(recorder)
			ctx.Request = httptest.NewRequest(http.MethodPost, "/api/v1/table-boards/dimension-values", nil)
			boardMappingError(ctx, tc.err)
			var response struct {
				Code int    `json:"code"`
				Msg  string `json:"msg"`
			}
			if err := json.Unmarshal(recorder.Body.Bytes(), &response); err != nil {
				t.Fatal(err)
			}
			if recorder.Code != tc.status || response.Code != 100000+tc.status || !strings.Contains(response.Msg, tc.message) {
				t.Fatalf("status=%d response=%s", recorder.Code, recorder.Body)
			}
			if tc.status == http.StatusTooManyRequests {
				if recorder.Header().Get("Retry-After") != "2" || strings.Contains(response.Msg, "权限") || strings.Contains(response.Msg, "字段") {
					t.Fatalf("capacity response is not retryable: headers=%v body=%s", recorder.Header(), recorder.Body)
				}
			} else if recorder.Header().Get("Retry-After") != "" {
				t.Fatal("unrelated failure was marked as capacity contention")
			}
			for _, private := range []string{"report snapshot", "invalid connection", "private-secret"} {
				if strings.Contains(recorder.Body.String(), private) {
					t.Fatalf("private error leaked: %s", recorder.Body)
				}
			}
			entries := logs.All()
			if len(entries) != 1 || entries[0].Level != tc.level {
				t.Fatalf("unexpected log severity or duplicate logs: %+v", entries)
			}
			if len(ctx.Errors) != 1 || !errors.Is(ctx.Errors[0].Err, tc.err) {
				t.Fatal("private diagnostic cause lost")
			}
		})
	}
}
