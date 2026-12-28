package data_ctrl

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"gin-biz-web-api/constant"
	"gin-biz-web-api/internal/reportoracle"
	"gin-biz-web-api/internal/service/data_svc"
	"gin-biz-web-api/pkg/logger"
	"gin-biz-web-api/pkg/responses"

	"github.com/gin-gonic/gin"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
	"go.uber.org/zap/zaptest/observer"
)

type oracleExcelColumnCatalogFunc func(context.Context, reportoracle.ResultTableRef) ([]data_svc.OfficeResultColumn, error)

func (f oracleExcelColumnCatalogFunc) ResultTableSchema(ctx context.Context, ref reportoracle.ResultTableRef) ([]data_svc.OfficeResultColumn, error) {
	return f(ctx, ref)
}

func TestOracleExcelColumnsClassifiesAndDiagnosesFailures(t *testing.T) {
	for _, tc := range []struct {
		name    string
		err     error
		status  int
		level   zapcore.Level
		message string
	}{
		{"table not visible", fmt.Errorf("%w: no matching result table", reportoracle.ErrMetadataMismatch), 404, zap.WarnLevel, "Owner"},
		{"query timeout", fmt.Errorf("inspect result table: %w", context.DeadlineExceeded), 503, zap.ErrorLevel, "暂时不可用"},
		{"connection failure", fmt.Errorf("ORA-12514 password=private-secret"), 503, zap.ErrorLevel, "暂时不可用"},
		{"server configuration", fmt.Errorf("%w: invalid connection", reportoracle.ErrInvalidConfiguration), 503, zap.ErrorLevel, "暂时不可用"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			core, logs := observer.New(zap.DebugLevel)
			old := logger.Logger
			logger.Logger = zap.New(core)
			restore := zap.ReplaceGlobals(logger.Logger)
			t.Cleanup(func() { restore(); logger.Logger = old })
			ctrl := &ExcelMatchJobController{columnCatalog: oracleExcelColumnCatalogFunc(func(_ context.Context, ref reportoracle.ResultTableRef) ([]data_svc.OfficeResultColumn, error) {
				if ref.Owner != "YL_DBS" || ref.Name != "ADS_JST_FIN_ANALYSIS_REPORT" {
					t.Errorf("catalog received unnormalized target: %+v", ref)
				}
				return nil, tc.err
			})}
			router := gin.New()
			router.GET("/oracle-columns", func(c *gin.Context) {
				c.Set(constant.CurrentUserID, uint(3))
				ctrl.ListOracleColumns(c)
				responses.LogRequestFailure(c, zap.ErrorLevel, "must not duplicate")
			})
			request := httptest.NewRequest(http.MethodGet, "/oracle-columns?owner=%20yl_dbs%20&name=ads_jst_fin_analysis_report&token=query-secret", nil)
			request.Header.Set("X-Request-ID", "catalog-test")
			response := httptest.NewRecorder()
			router.ServeHTTP(response, request)
			if response.Code != tc.status || !strings.Contains(response.Body.String(), tc.message) {
				t.Fatalf("response=%d %s", response.Code, response.Body.String())
			}
			for _, secret := range []string{"private-secret", "query-secret", "ORA-12514", "no matching result table"} {
				if strings.Contains(response.Body.String(), secret) {
					t.Errorf("internal error exposed: %s", response.Body.String())
				}
			}
			entries := logs.All()
			if len(entries) != 1 || entries[0].Level != tc.level {
				t.Fatalf("logs=%+v", entries)
			}
			fields := entries[0].ContextMap()
			for key, want := range map[string]any{"oracle_owner": "YL_DBS", "oracle_table": "ADS_JST_FIN_ANALYSIS_REPORT", "request_id": "catalog-test", "user_id": "3", "response_status": int64(tc.status), "request_path": "/oracle-columns"} {
				if fields[key] != want {
					t.Errorf("%s=%v, want %v", key, fields[key], want)
				}
			}
			encoded, err := json.Marshal(fields)
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(string(encoded), "private-secret") || strings.Contains(string(encoded), "query-secret") {
				t.Fatalf("unsafe diagnostics: %s", encoded)
			}
		})
	}
}

func TestOracleExcelColumnsRejectsIncompleteTargetBeforeOpeningOracle(t *testing.T) {
	ctrl := &ExcelMatchJobController{columnCatalog: oracleExcelColumnCatalogFunc(func(context.Context, reportoracle.ResultTableRef) ([]data_svc.OfficeResultColumn, error) {
		t.Error("invalid target reached Oracle")
		return nil, nil
	})}
	router := gin.New()
	router.GET("/oracle-columns", ctrl.ListOracleColumns)
	for _, query := range []string{"name=ADS_JST_FIN_ANALYSIS_REPORT", "owner=YL_DBS", "owner=YL_DBS&name=bad%3Bname"} {
		response := httptest.NewRecorder()
		router.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/oracle-columns?"+query, nil))
		if response.Code != http.StatusBadRequest {
			t.Errorf("invalid target returned %d", response.Code)
		}
	}
}

func TestOracleExcelColumnsPreservesSuccessResponse(t *testing.T) {
	ctrl := &ExcelMatchJobController{columnCatalog: oracleExcelColumnCatalogFunc(func(context.Context, reportoracle.ResultTableRef) ([]data_svc.OfficeResultColumn, error) {
		return []data_svc.OfficeResultColumn{{Name: "ID", DataType: "NUMBER", Position: 1}}, nil
	})}
	router := gin.New()
	router.GET("/oracle-columns", ctrl.ListOracleColumns)
	response := httptest.NewRecorder()
	router.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/oracle-columns?owner=YL_DBS&name=ADS_JST_FIN_ANALYSIS_REPORT", nil))
	if response.Code != 200 || !strings.Contains(response.Body.String(), `"columns":[{"name":"ID"`) {
		t.Fatalf("response=%d %s", response.Code, response.Body.String())
	}
}
