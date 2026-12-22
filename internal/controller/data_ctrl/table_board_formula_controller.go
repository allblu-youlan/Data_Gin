package data_ctrl

import (
	"errors"
	"time"

	"gin-biz-web-api/internal/reportrepo"
	"gin-biz-web-api/internal/service/data_svc"
	"gin-biz-web-api/internal/tableboard"
	"gin-biz-web-api/pkg/auth"
	"gin-biz-web-api/pkg/errcode"
	"gin-biz-web-api/pkg/responses"

	"github.com/gin-gonic/gin"
)

func boardMappingError(c *gin.Context, err error) {
	_ = c.Error(err).SetType(gin.ErrorTypePrivate)
	switch {
	case errors.Is(err, data_svc.ErrBoardSourceInvalid):
		responses.New(c).ToSafeErrorResponse(errcode.UnprocessableEntity, err.Error())
	case errors.Is(err, reportrepo.ErrReportRunBusy):
		// Board reads share a datasource query budget with report generation.
		// Contention is retryable admission control, not a broken source mapping.
		c.Header("Retry-After", "2")
		responses.New(c).ToSafeErrorResponse(errcode.TooManyRequests, "数据源查询繁忙，请稍后重试")
	default:
		responses.New(c).ToSafeErrorResponse(errcode.ServiceUnavailable, "读取失败，请核对字段、权限和连接状态")
	}
}
func PreviewTableBoard(c *gin.Context) {
	var input struct {
		Parameters []tableboard.Parameter `json:"parameters"`
		Metrics    []tableboard.Metric    `json:"metrics"`
		Metric     tableboard.Metric      `json:"metric"`
		Cell       tableboard.Cell        `json:"cell"`
		ReportDate string                 `json:"reportDate"`
	}
	if err := decodeLimitedJSON(c, &input, tableboard.MaxConfigBytes); err != nil {
		responses.New(c).ToSafeErrorResponse(errcode.BadRequest, "预览配置无效")
		return
	}
	location, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		boardMappingError(c, err)
		return
	}
	asOf := time.Now().In(location)
	layout := tableboard.Layout{Parameters: input.Parameters, Metrics: input.Metrics, ReportDate: input.ReportDate}
	before, after, err := data_svc.PreviewBoardForLayout(c.Request.Context(), auth.CurrentUserID(c), input.Metric, input.Cell, asOf, layout)
	if err != nil {
		responses.New(c).ToSafeErrorResponse(errcode.UnprocessableEntity, err.Error())
		return
	}
	c.Header("Cache-Control", "no-store")
	responses.New(c).ToResponse(gin.H{"asOf": asOf, "before": before, "after": after})
}
func TableBoardDimensionValues(c *gin.Context) {
	var input struct {
		Parameters []tableboard.Parameter `json:"parameters"`
		Metrics    []tableboard.Metric    `json:"metrics"`
		Metric     tableboard.Metric      `json:"metric"`
		Field      string                 `json:"field"`
		Search     string                 `json:"search"`
	}
	if err := decodeLimitedJSON(c, &input, tableboard.MaxConfigBytes); err != nil {
		responses.New(c).ToSafeErrorResponse(errcode.BadRequest, "维度配置无效")
		return
	}
	layout := tableboard.Layout{Parameters: input.Parameters, Metrics: input.Metrics}
	values, err := data_svc.BoardDimensionValuesForLayout(c.Request.Context(), auth.CurrentUserID(c), input.Metric, input.Field, input.Search, layout)
	if err != nil {
		boardMappingError(c, err)
		return
	}
	c.Header("Cache-Control", "no-store")
	responses.New(c).ToResponse(gin.H{"values": values})
}
