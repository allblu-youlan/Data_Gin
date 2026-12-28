package data_ctrl

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"time"

	"gin-biz-web-api/internal/msg"
	"gin-biz-web-api/internal/reportoracle"
	"gin-biz-web-api/internal/service/data_svc"
	"gin-biz-web-api/pkg/providerhttp"
	"gin-biz-web-api/pkg/responses"

	"github.com/gin-gonic/gin"
	"go.uber.org/zap"
)

type oracleExcelColumnCatalog interface {
	ResultTableSchema(context.Context, reportoracle.ResultTableRef) ([]data_svc.OfficeResultColumn, error)
}

type oracleExcelTableCatalog interface {
	ListResultTableOptions(context.Context, string, string, int) ([]data_svc.OfficeResultTableOption, error)
}

func (ctrl *ExcelMatchJobController) ListOracleTables(c *gin.Context) {
	started := time.Now()
	limit, err := strconv.Atoi(c.DefaultQuery("limit", "50"))
	if err != nil || limit < 1 || limit > 100 {
		c.JSON(http.StatusBadRequest, msg.ErrResponseStr("表目录数量须为 1–100"))
		return
	}
	query, err := reportoracle.NormalizeResultTableCatalogQuery(reportoracle.ResultTableCatalogQuery{
		Owner: c.Query("owner"), Search: c.Query("search"), Limit: limit,
	})
	if err != nil {
		writeOracleExcelTableFailure(c, reportoracle.ResultTableCatalogQuery{Limit: limit}, started, err, http.StatusBadRequest, "Oracle 所属用户或搜索条件格式无效，请检查 Owner 和搜索词")
		return
	}
	tables, err := ctrl.tableCatalog.ListResultTableOptions(c.Request.Context(), query.Owner, query.Search, query.Limit)
	if err != nil {
		writeOracleExcelTableFailure(c, query, started, err, http.StatusServiceUnavailable, "Oracle 表目录暂时不可用，请稍后重试或指定 Owner 缩小搜索范围")
		return
	}
	c.JSON(http.StatusOK, msg.SuccessResponse("查询 Oracle 表目录成功", &map[string]any{"tables": tables}))
}

func (ctrl *ExcelMatchJobController) ListOracleColumns(c *gin.Context) {
	ref, err := reportoracle.NormalizeResultTableRef(reportoracle.ResultTableRef{Owner: c.Query("owner"), Name: c.Query("name")})
	if err != nil {
		writeOracleExcelColumnFailure(c, reportoracle.ResultTableRef{}, err, http.StatusBadRequest, "Oracle 所属用户和表名格式无效，请填写完整的 Owner 和表名")
		return
	}
	columns, err := ctrl.columnCatalog.ResultTableSchema(c.Request.Context(), ref)
	if err != nil {
		status, message := http.StatusServiceUnavailable, "Oracle 字段目录暂时不可用，请稍后重试"
		if errors.Is(err, reportoracle.ErrMetadataMismatch) {
			status, message = http.StatusNotFound, "未找到指定 Oracle 表或当前数据库账号无权访问，请核对 Owner 和表名，或从目录重新选择"
		}
		writeOracleExcelColumnFailure(c, ref, err, status, message)
		return
	}
	c.JSON(http.StatusOK, msg.SuccessResponse("查询 Oracle 字段成功", &map[string]any{"columns": columns}))
}

func writeOracleExcelColumnFailure(c *gin.Context, ref reportoracle.ResultTableRef, err error, status int, message string) {
	writeOracleExcelCatalogFailure(c, err, status, message,
		zap.String("operation", "oracle_excel_columns"),
		zap.String("oracle_owner", ref.Owner),
		zap.String("oracle_table", ref.Name),
	)
}

func writeOracleExcelTableFailure(c *gin.Context, query reportoracle.ResultTableCatalogQuery, started time.Time, err error, status int, message string) {
	writeOracleExcelCatalogFailure(c, err, status, message,
		zap.String("operation", "oracle_excel_tables"),
		zap.String("oracle_owner", query.Owner),
		zap.String("oracle_search", providerhttp.RedactText(query.Search)),
		zap.Int("catalog_limit", query.Limit),
		zap.Int64("elapsed_ms", time.Since(started).Milliseconds()),
	)
}

func writeOracleExcelCatalogFailure(c *gin.Context, err error, status int, message string, fields ...zap.Field) {
	level := zap.WarnLevel
	if status >= http.StatusInternalServerError {
		level = zap.ErrorLevel
	}
	errorClass := "unavailable"
	switch {
	case errors.Is(err, context.Canceled):
		errorClass, level = "canceled", zap.WarnLevel
	case errors.Is(err, context.DeadlineExceeded):
		errorClass = "timeout"
	case status < http.StatusInternalServerError:
		errorClass = "invalid_request"
	}
	fields = append(fields,
		zap.String("error", providerhttp.RedactText(err.Error())),
		zap.String("error_class", errorClass),
		zap.Int("response_status", status),
	)
	responses.LogRequestFailure(c, level, message, fields...)
	// Preserve the legacy Excel response envelope without emitting another log.
	c.JSON(status, msg.ErrResponseST{Code: 201, Msg: message, Data: &map[string]any{}, Err: ""})
}

func (ctrl *ExcelMatchJobController) CreateOracleExport(c *gin.Context) {
	var input data_svc.OracleExcelExportConfig
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, msg.ErrResponseStr("Oracle 导出参数格式无效"))
		return
	}
	export, err := ctrl.service.CreateOracleExportJob(c.Request.Context(), input)
	if err != nil {
		zap.L().Error("Oracle Excel export creation failed", zap.Error(err))
		c.JSON(http.StatusBadRequest, msg.ErrResponseStr("创建 Oracle 导出任务失败，请检查表字段、筛选值及服务配置"))
		return
	}
	logs, _ := ctrl.service.GetJobLogs(c.Request.Context(), export.ID)
	c.JSON(http.StatusOK, msg.SuccessResponse("Oracle Excel 导出任务已创建", &map[string]any{
		"job": safeExcelMatchJob(*export), "logs": safeExcelMatchJobLogs(logs),
		"downloadPath": "/api/v1/excel-match-jobs/" + strconv.FormatUint(uint64(export.ID), 10) + "/download",
	}))
}
