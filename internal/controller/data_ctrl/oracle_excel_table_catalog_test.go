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
	"gin-biz-web-api/internal/service/data_svc"
	"gin-biz-web-api/pkg/logger"
	"gin-biz-web-api/pkg/responses"

	"github.com/gin-gonic/gin"
	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"
)

type oracleExcelTableCatalogFunc func(context.Context, string, string, int) ([]data_svc.OfficeResultTableOption, error)

func (f oracleExcelTableCatalogFunc) ListResultTableOptions(ctx context.Context, owner, search string, limit int) ([]data_svc.OfficeResultTableOption, error) {
	return f(ctx, owner, search, limit)
}

func TestOracleExcelTablesTimeoutIncludesSafeQueryDiagnostics(t *testing.T) {
	core, logs := observer.New(zap.DebugLevel)
	old := logger.Logger
	logger.Logger = zap.New(core)
	restore := zap.ReplaceGlobals(logger.Logger)
	t.Cleanup(func() { restore(); logger.Logger = old })
	ctrl := &ExcelMatchJobController{tableCatalog: oracleExcelTableCatalogFunc(func(_ context.Context, owner, search string, limit int) ([]data_svc.OfficeResultTableOption, error) {
		if owner != "YL_DBS" || search != "FIN_ANALYSIS" || limit != 100 {
			t.Errorf("unexpected query: %q %q %d", owner, search, limit)
		}
		return nil, fmt.Errorf("list oracle result tables: password=private-secret: %w", context.DeadlineExceeded)
	})}
	router := gin.New()
	router.GET("/oracle-tables", func(c *gin.Context) {
		c.Set(constant.CurrentUserID, uint(3))
		ctrl.ListOracleTables(c)
		responses.LogRequestFailure(c, zap.ErrorLevel, "must not duplicate")
	})
	request := httptest.NewRequest(http.MethodGet, "/oracle-tables?owner=%20yl_dbs%20&search=fin_analysis&limit=100&token=query-secret", nil)
	request.Header.Set("X-Request-ID", "table-catalog-test")
	response := httptest.NewRecorder()
	router.ServeHTTP(response, request)
	if response.Code != http.StatusServiceUnavailable || !strings.Contains(response.Body.String(), "重试") {
		t.Fatalf("response=%d %s", response.Code, response.Body.String())
	}
	entries := logs.All()
	if len(entries) != 1 || entries[0].Level != zap.ErrorLevel {
		t.Fatalf("logs=%+v", entries)
	}
	fields := entries[0].ContextMap()
	for key, want := range map[string]any{"oracle_owner": "YL_DBS", "oracle_search": "FIN_ANALYSIS", "catalog_limit": int64(100), "operation": "oracle_excel_tables", "error_class": "timeout", "request_id": "table-catalog-test", "user_id": "3", "response_status": int64(503)} {
		if fields[key] != want {
			t.Errorf("%s=%v, want %v", key, fields[key], want)
		}
	}
	if _, exists := fields["elapsed_ms"]; !exists {
		t.Error("missing catalog duration")
	}
	encoded, err := json.Marshal(fields)
	if err != nil {
		t.Fatal(err)
	}
	for _, output := range []string{response.Body.String(), string(encoded)} {
		if strings.Contains(output, "private-secret") || strings.Contains(output, "query-secret") {
			t.Fatalf("secret exposed: %s", output)
		}
	}
}

func TestOracleExcelTablesRejectsInvalidQueryBeforeOpeningOracle(t *testing.T) {
	ctrl := &ExcelMatchJobController{tableCatalog: oracleExcelTableCatalogFunc(func(context.Context, string, string, int) ([]data_svc.OfficeResultTableOption, error) {
		t.Error("invalid query reached Oracle")
		return nil, nil
	})}
	router := gin.New()
	router.GET("/oracle-tables", ctrl.ListOracleTables)
	for _, query := range []string{"owner=bad%3Bowner", "search=" + strings.Repeat("A", 129), "limit=101", "limit=0", "limit=abc"} {
		response := httptest.NewRecorder()
		router.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/oracle-tables?"+query, nil))
		if response.Code != http.StatusBadRequest {
			t.Errorf("invalid query returned %d", response.Code)
		}
	}
}

func TestOracleExcelTablesReturnsNameOptions(t *testing.T) {
	calls := 0
	ctrl := &ExcelMatchJobController{tableCatalog: oracleExcelTableCatalogFunc(func(_ context.Context, owner, search string, limit int) ([]data_svc.OfficeResultTableOption, error) {
		calls++
		if owner != "" || search != "" || limit != 50 {
			t.Errorf("unexpected default query: %q %q %d", owner, search, limit)
		}
		return []data_svc.OfficeResultTableOption{{Owner: "YL_DBS", Name: "ADS_JST_FIN_ANALYSIS_REPORT"}}, nil
	})}
	router := gin.New()
	router.GET("/oracle-tables", ctrl.ListOracleTables)
	response := httptest.NewRecorder()
	router.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/oracle-tables", nil))
	if calls != 1 || response.Code != 200 || !strings.Contains(response.Body.String(), `"tables":[{"owner":"YL_DBS","name":"ADS_JST_FIN_ANALYSIS_REPORT"}]`) {
		t.Fatalf("calls=%d response=%d %s", calls, response.Code, response.Body.String())
	}
}
