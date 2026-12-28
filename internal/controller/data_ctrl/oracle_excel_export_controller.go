package data_ctrl

import (
	"context"
	"errors"
	"net/http"
	"strconv"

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

func (ctrl *ExcelMatchJobController) ListOracleTables(c *gin.Context) {
	limit, err := strconv.Atoi(c.DefaultQuery("limit", "50"))
	if err != nil || limit < 1 || limit > 100 {
		c.JSON(http.StatusBadRequest, msg.ErrResponseStr("表目录数量须为 1–100"))
		return
	}
	tables, err := data_svc.NewOfficeOracleMetadataService().ListResultTables(c.Request.Context(), c.Query("owner"), c.Query("search"), limit)
	if err != nil {
		zap.L().Error("Oracle Excel table catalog failed", zap.Error(err))
		c.JSON(http.StatusBadRequest, msg.ErrResponseStr("读取 Oracle 表目录失败，请检查 Oracle 环境或查询条件"))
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
	level := zap.WarnLevel
	if status >= http.StatusInternalServerError {
		level = zap.ErrorLevel
	}
	responses.LogRequestFailure(c, level, message,
		zap.String("operation", "oracle_excel_columns"),
		zap.String("oracle_owner", ref.Owner),
		zap.String("oracle_table", ref.Name),
		zap.String("error", providerhttp.RedactText(err.Error())),
		zap.Int("response_status", status),
	)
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
